package store

import (
	"context"
	"errors"
	"testing"

	"harness/internal/semester"
)

// A source of a course's semester does not replace a stronger one's, and
// nothing automatic replaces the student's own choice, not even no semester.
func TestCourseTermKeepsTheStrongerSource(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob := account(t, s, "alice@example.com"), account(t, s, "bob@example.com")
	c, _ := alice.CreateCourse(ctx, "OS")
	fall, spring := semester.Term{Year: 2026, Season: semester.Second}, semester.Term{Year: 2026, Season: semester.First}
	steps := []struct {
		term     semester.Term
		by       string
		want     semester.Term
		wantBy   string
		scenario string
	}{
		{spring, TermBySyllabus, spring, TermBySyllabus, "the first source"},
		{fall, TermByLMS, fall, TermByLMS, "a stronger source"},
		{spring, TermBySyllabus, fall, TermByLMS, "a weaker source"},
		{fall, TermByEverytime, fall, TermByEverytime, "the timetable"},
		{semester.Term{}, TermByUser, semester.Term{}, TermByUser, "the student: none"},
		{spring, TermByEverytime, semester.Term{}, TermByUser, "the timetable after the student"},
		{spring, TermByUser, spring, TermByUser, "the student again"},
	}
	for _, st := range steps {
		if err := alice.SetCourseTerm(ctx, c.ID, st.term, st.by); err != nil {
			t.Fatalf("%s: %v", st.scenario, err)
		}
		got, err := alice.Course(ctx, c.ID)
		if err != nil || got.Term != st.want || got.TermBy != st.wantBy {
			t.Errorf("%s: %v %q %v, want %v %q", st.scenario, got.Term, got.TermBy, err, st.want, st.wantBy)
		}
	}
	if err := bob.SetCourseTerm(ctx, c.ID, fall, TermByUser); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob set alice's course: %v", err)
	}
	if got, _ := alice.Course(ctx, c.ID); got.Term != spring {
		t.Errorf("after bob: %v", got.Term)
	}
}

// The migration puts existing courses in a semester: from an e-Class
// course's key, else from the days of the week table, else from the dates of
// the exams. A course with none of these is left for the list's estimate.
func TestMigrationFillsCourseTerms(t *testing.T) {
	ctx := context.Background()
	db := databaseBefore(t, "019")
	old := &Store{db: db}
	alice := account(t, old, "alice@example.com")
	course := func(name string) int64 {
		var id int64
		if err := db.QueryRow(`INSERT INTO courses (user_id, name, created_at) VALUES (?, ?, 0) RETURNING id`, alice.UserID(), name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	eclass, weeks, exams, bare := course("자료구조"), course("운영체제"), course("계절학기"), course("토익")
	exec(`INSERT INTO lms_courses (user_id, lms_id, name, course_id) VALUES (?, 'A20263109829011001', '자료구조', ?)`, alice.UserID(), eclass)
	exec(`INSERT INTO course_weeks (user_id, course_id, week, date) VALUES (?1, ?2, 1, '2026-03-02'), (?1, ?2, 2, '2026-03-09')`, alice.UserID(), eclass)
	// The first week in late August, the rest in the fall.
	for i, d := range []string{"2026-08-31", "2026-09-07", "2026-10-19", "2026-12-14", ""} {
		exec(`INSERT INTO course_weeks (user_id, course_id, week, date) VALUES (?, ?, ?, ?)`, alice.UserID(), weeks, i+1, d)
	}
	exec(`INSERT INTO course_events (user_id, course_id, kind, title, date, created_at) VALUES (?1, ?2, 'exam', '기말', '2027-01-15', 0), (?1, ?2, 'quiz', '퀴즈', '', 0)`, alice.UserID(), exams)
	exec(`INSERT INTO course_weeks (user_id, course_id, week, date) VALUES (?, ?, 1, '')`, alice.UserID(), bare)

	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	us := s.ForUser(alice.UserID())
	for _, c := range []struct {
		id   int64
		want semester.Term
		by   string
	}{
		{eclass, semester.Term{Year: 2026, Season: semester.Second}, TermByLMS},
		{weeks, semester.Term{Year: 2026, Season: semester.Second}, TermBySyllabus},
		{exams, semester.Term{Year: 2026, Season: semester.Winter}, TermBySyllabus},
		{bare, semester.Term{}, ""},
	} {
		got, err := us.Course(ctx, c.id)
		if err != nil || got.Term != c.want || got.TermBy != c.by {
			t.Errorf("%s: %v %q %v, want %v %q", got.Name, got.Term, got.TermBy, err, c.want, c.by)
		}
	}
}
