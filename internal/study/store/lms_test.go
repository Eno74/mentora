package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

// The scheduler queues a sync only for a signed-in connection whose interval
// has passed and that has a course to sync.
func TestDueLMSUsers(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	hour := int64(time.Hour / time.Millisecond)
	connect := func(email string, session []byte, hours int, syncedAgo int64, selected bool) int64 {
		u := account(t, s, email)
		if err := u.CreateLMSConnection(ctx, LMSConnection{Name: "x", URL: "https://eclass.example/", Kind: "ilos", DataKey: []byte{1}, Session: session, IntervalHours: hours}); err != nil {
			t.Fatal(err)
		}
		if err := u.SetLMS(ctx, "synced_at", now-syncedAgo); err != nil {
			t.Fatal(err)
		}
		if err := u.ListLMSCourses(ctx, []LMSCourse{{ID: "c1", Name: "자료구조"}}); err != nil {
			t.Fatal(err)
		}
		if err := u.ChooseLMSCourses(ctx, []LMSCourse{{ID: "c1", Selected: selected}}); err != nil {
			t.Fatal(err)
		}
		return u.UserID()
	}
	due := connect("due@example.com", []byte{2}, 6, 7*hour, true)
	connect("recent@example.com", []byte{2}, 6, hour, true)
	connect("signed-out@example.com", nil, 6, 7*hour, true)
	connect("nothing-chosen@example.com", []byte{2}, 6, 7*hour, false)
	got, err := s.DueLMSUsers(ctx, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []int64{due}) {
		t.Errorf("due = %v, want [%d]", got, due)
	}
	if err := account(t, s, "due@example.com").CreateLMSConnection(ctx, LMSConnection{Name: "y", URL: "https://b.example/", Kind: "ilos", DataKey: []byte{1}}); err != ErrExists {
		t.Errorf("a second connection: %v", err)
	}
}
