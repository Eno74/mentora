package study

import (
	"testing"
	"time"

	"harness/internal/study/store"
)

func TestLMSScheduleTimes(t *testing.T) {
	seoul := lmsZone("Asia/Seoul")
	at := func(y int, m time.Month, d, h, mi int) time.Time { return time.Date(y, m, d, h, mi, 0, 0, seoul) }
	daily := store.LMSSchedule{Weekday: -1, Minute: 6 * 60, Zone: "Asia/Seoul"}
	// 2026-12-12 is a Saturday.
	cases := []struct {
		name       string
		sc         store.LMSSchedule
		offset     time.Duration
		now        time.Time
		prev, next time.Time
	}{
		{"daily, before the time", daily, 0, at(2026, 12, 12, 5, 59), at(2026, 12, 11, 6, 0), at(2026, 12, 12, 6, 0)},
		{"daily, at the time", daily, 0, at(2026, 12, 12, 6, 0), at(2026, 12, 12, 6, 0), at(2026, 12, 13, 6, 0)},
		{"daily, with the user's offset", daily, 7 * time.Minute, at(2026, 12, 12, 6, 5), at(2026, 12, 11, 6, 7), at(2026, 12, 12, 6, 7)},
		{"daily, over the month's end", daily, 0, at(2026, 12, 31, 23, 0), at(2026, 12, 31, 6, 0), at(2027, 1, 1, 6, 0)},
		{"weekly on Monday, from Saturday", store.LMSSchedule{Weekday: 1, Minute: 9*60 + 30, Zone: "Asia/Seoul"}, 0,
			at(2026, 12, 12, 12, 0), at(2026, 12, 7, 9, 30), at(2026, 12, 14, 9, 30)},
		{"weekly on Saturday, later that day", store.LMSSchedule{Weekday: 6, Minute: 20 * 60, Zone: "Asia/Seoul"}, 0,
			at(2026, 12, 12, 12, 0), at(2026, 12, 5, 20, 0), at(2026, 12, 12, 20, 0)},
		// 23:50 plus an offset of 15 minutes is 00:05 of the next day.
		{"past midnight, just after it", store.LMSSchedule{Weekday: -1, Minute: 23*60 + 50, Zone: "Asia/Seoul"}, 15 * time.Minute,
			at(2026, 12, 12, 0, 10), at(2026, 12, 12, 0, 5), at(2026, 12, 13, 0, 5)},
		{"past midnight, just before it", store.LMSSchedule{Weekday: -1, Minute: 23*60 + 50, Zone: "Asia/Seoul"}, 15 * time.Minute,
			at(2026, 12, 12, 0, 1), at(2026, 12, 11, 0, 5), at(2026, 12, 12, 0, 5)},
		{"weekly past midnight: Friday 23:50 runs Saturday 00:05", store.LMSSchedule{Weekday: 5, Minute: 23*60 + 50, Zone: "Asia/Seoul"}, 15 * time.Minute,
			at(2026, 12, 12, 0, 6), at(2026, 12, 12, 0, 5), at(2026, 12, 19, 0, 5)},
	}
	for _, c := range cases {
		if got := lmsPrev(c.sc, c.offset, c.now); !got.Equal(c.prev) {
			t.Errorf("%s: prev = %v, want %v", c.name, got.In(seoul), c.prev)
		}
		if got := lmsNext(c.sc, c.offset, c.now); !got.Equal(c.next) {
			t.Errorf("%s: next = %v, want %v", c.name, got.In(seoul), c.next)
		}
	}

	// Another time zone: 06:00 in New York is 20:00 in Seoul (winter).
	ny := store.LMSSchedule{Weekday: -1, Minute: 6 * 60, Zone: "America/New_York"}
	if got := lmsNext(ny, 0, at(2026, 12, 12, 12, 0)); !got.Equal(at(2026, 12, 12, 20, 0)) {
		t.Errorf("New York: next = %v", got.In(seoul))
	}
	// A clock change: on 2027-03-14 New York moves from UTC-5 to UTC-4, and
	// 06:00 is still 06:00 there.
	nyLoc := lmsZone("America/New_York")
	if got := lmsNext(ny, 0, time.Date(2027, 3, 14, 1, 0, 0, 0, nyLoc)); !got.Equal(time.Date(2027, 3, 14, 6, 0, 0, 0, nyLoc)) || got.UTC().Hour() != 10 {
		t.Errorf("over the clock change: next = %v", got)
	}
	// An unknown zone falls back to Seoul.
	if got := lmsNext(store.LMSSchedule{Weekday: -1, Minute: 360, Zone: "Nowhere/City"}, 0, at(2026, 12, 12, 5, 0)); !got.Equal(at(2026, 12, 12, 6, 0)) {
		t.Errorf("unknown zone: next = %v", got)
	}
}

// A run the server missed (down for days) is made up once at the next
// chance; after it, nothing is due until the next scheduled time.
func TestLMSMissedRunsAreMadeUpOnce(t *testing.T) {
	seoul := lmsZone("Asia/Seoul")
	at := func(d, h, mi int) time.Time { return time.Date(2026, 12, d, h, mi, 0, 0, seoul) }
	daily := store.LMSSchedule{Weekday: -1, Minute: 6 * 60, Zone: "Asia/Seoul"}
	synced := at(8, 6, 1) // the last sync, before the server went down
	now := at(12, 14, 0)  // back four days later
	if !lmsDue(daily, 0, synced, now) {
		t.Fatal("not due after missed runs")
	}
	if got := lmsNextSync(daily, 0, synced, now); !got.Equal(at(12, 6, 0)) {
		t.Errorf("next sync shown while due = %v, want the missed 06:00", got.In(seoul))
	}
	synced = now // the one catch-up sync ran
	for _, later := range []time.Time{now.Add(5 * time.Minute), at(13, 5, 59)} {
		if lmsDue(daily, 0, synced, later) {
			t.Errorf("due again at %v after catching up", later)
		}
	}
	if !lmsDue(daily, 0, synced, at(13, 6, 0)) {
		t.Errorf("not due at the next scheduled time")
	}
	if got := lmsNextSync(daily, 0, synced, now); !got.Equal(at(13, 6, 0)) {
		t.Errorf("next sync = %v", got.In(seoul))
	}
	// A connection made after today's time waits for tomorrow's.
	if lmsDue(daily, 0, at(12, 9, 0), at(12, 9, 5)) {
		t.Errorf("a new connection is due at once")
	}
}

func TestLMSOffsetsSpreadUsers(t *testing.T) {
	seen := map[time.Duration]bool{}
	for id := int64(1); id <= 50; id++ {
		o := lmsOffset(id)
		if o < 0 || o >= lmsSpread {
			t.Fatalf("offset of %d = %v", id, o)
		}
		if o != lmsOffset(id) {
			t.Fatalf("offset of %d changes", id)
		}
		seen[o] = true
	}
	if len(seen) < 40 {
		t.Errorf("50 users share %d start times", len(seen))
	}
}

func TestParseClock(t *testing.T) {
	for in, want := range map[string]int{"06:00": 360, "00:00": 0, "23:59": 1439, "9:05": 545} {
		if got, ok := parseClock(in); !ok || got != want {
			t.Errorf("parseClock(%q) = %d %v", in, got, ok)
		}
	}
	for _, in := range []string{"24:00", "12:60", "6", "6:5", "", "ab:cd", "-1:00"} {
		if _, ok := parseClock(in); ok {
			t.Errorf("parseClock(%q) accepted", in)
		}
	}
}
