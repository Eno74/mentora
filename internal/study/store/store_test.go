package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"harness/internal/sqlitedb"
)

func open(t *testing.T) *Store {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(t.TempDir(), "study.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func account(t *testing.T, s *Store, email string) *UserStore {
	t.Helper()
	u, err := s.SignIn(context.Background(), "sub-"+email, email)
	if err != nil {
		t.Fatal(err)
	}
	return s.ForUser(u.ID)
}

func add(t *testing.T, u *UserStore, courseID int64, file, text string) Material {
	t.Helper()
	m, err := u.AddMaterial(context.Background(), courseID, NewMaterial{Name: file + ".txt", Kind: "text", File: file, Size: int64(len(text)), Chars: len(text), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// What a running job is given: only materials of the named course of that
// user. One of the user's own from another course is refused like a stranger's.
func TestMaterialTextsComeOnlyFromTheNamedCourseOfTheUser(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	os, _ := alice.CreateCourse(ctx, "OS")
	db, _ := alice.CreateCourse(ctx, "DB")
	bobs, _ := bob.CreateCourse(ctx, "Bob's")
	inOS1, inOS2 := add(t, alice, os.ID, "f1", "os one"), add(t, alice, os.ID, "f2", "os two")
	inDB := add(t, alice, db.ID, "f3", "db one")
	bobsMaterial := add(t, bob, bobs.ID, "f4", "bob one")

	got, err := alice.MaterialTexts(ctx, os.ID, []int64{inOS2.ID, inOS1.ID})
	if err != nil || len(got) != 2 || got[0].Text != "os two" || got[1].Text != "os one" {
		t.Fatalf("own materials in the asked order: %+v %v", got, err)
	}
	for name, ids := range map[string][]int64{
		"own material of another course": {inOS1.ID, inDB.ID},
		"another user's material":        {inOS1.ID, bobsMaterial.ID},
		"an ID that does not exist":      {inOS1.ID, 999},
		"nothing":                        {},
	} {
		if got, err := alice.MaterialTexts(ctx, os.ID, ids); !errors.Is(err, ErrNotFound) || got != nil {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	if got, err := bob.MaterialTexts(ctx, os.ID, []int64{inOS1.ID}); !errors.Is(err, ErrNotFound) || got != nil {
		t.Errorf("bob read alice's course: %+v %v", got, err)
	}
}

// The schema itself ties a material to a course of the same user. Even a
// statement that bypasses UserStore cannot file one user's material under
// another user's course.
func TestSchemaRefusesAMaterialInAnotherUsersCourse(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	alices, _ := alice.CreateCourse(ctx, "OS")
	insert := `INSERT INTO materials (user_id, course_id, name, kind, file, size, pages, text_pages, chars, tokens, text, created_at) VALUES (?, ?, 'x', 'text', ?, 1, 0, 0, 1, 1, 'x', 0)`
	if _, err := s.db.ExecContext(ctx, insert, bob.UserID(), alices.ID, "planted"); err == nil {
		t.Fatal("bob's material was accepted into alice's course")
	}
	if _, err := s.db.ExecContext(ctx, insert, alice.UserID(), alices.ID, "own"); err != nil {
		t.Fatalf("alice's own material was refused: %v", err)
	}
}

func TestAccountLimits(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	for range MaxTokens {
		if _, _, err := alice.CreateToken(ctx, "t"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := alice.CreateToken(ctx, "one more"); !errors.Is(err, ErrLimit) {
		t.Errorf("token over the limit: %v", err)
	}
	for range MaxCourses {
		if _, err := alice.CreateCourse(ctx, "c"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := alice.CreateCourse(ctx, "one more"); !errors.Is(err, ErrLimit) {
		t.Errorf("course over the limit: %v", err)
	}
	// One account's limits are not another's.
	if _, err := bob.CreateCourse(ctx, "c"); err != nil {
		t.Errorf("bob is held to alice's limit: %v", err)
	}
	if _, _, err := bob.CreateToken(ctx, "t"); err != nil {
		t.Errorf("bob is held to alice's limit: %v", err)
	}
}

func TestSignInKeepsOneAccountPerGoogleSubject(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	first, err := s.SignIn(ctx, "sub-1", "old@example.com")
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.SignIn(ctx, "sub-1", "new@example.com")
	if err != nil || again.ID != first.ID || again.Email != "new@example.com" {
		t.Fatalf("second sign-in: %+v %v", again, err)
	}
	// Same address, different Google account: a different user.
	other, err := s.SignIn(ctx, "sub-2", "new@example.com")
	if err != nil || other.ID == first.ID {
		t.Fatalf("another subject got the same account: %+v %v", other, err)
	}
}
