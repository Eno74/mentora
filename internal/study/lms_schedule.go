package study

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"harness/internal/study/store"
)

// When a connection syncs by itself. The student picks every day or one
// weekday, and a time of day in their time zone (06:00 every day, Seoul time,
// unless they change it). Each user's sync starts a few minutes after that
// time (lmsSpread, the same offset every time), so a school's students do not
// all start at once; the per-school limit on requests holds as well.
//
// The scheduler does not keep the next time. A connection is due when a
// scheduled time has come since it last synced (or was made): a sync the
// server missed, down or busy, runs once at the next tick, however many
// times were missed.

const (
	// lmsSpread is the most a user's syncs start after the time they chose.
	lmsSpread = 20 * time.Minute
	// lmsDefaultZone and lmsDefaultMinute are the schedule of a new
	// connection: every day at 06:00, Seoul time.
	lmsDefaultZone   = "Asia/Seoul"
	lmsDefaultMinute = 6 * 60
)

// defaultLMSSchedule is the schedule of a new connection.
func defaultLMSSchedule() store.LMSSchedule {
	return store.LMSSchedule{Weekday: -1, Minute: lmsDefaultMinute, Zone: lmsDefaultZone}
}

// lmsOffset is how long after the chosen time the user's syncs start.
func lmsOffset(userID int64) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strconv.FormatInt(userID, 10)))
	return time.Duration(h.Sum32()%uint32(lmsSpread/time.Second)) * time.Second
}

// lmsZone is the schedule's time zone; Seoul's when the name does not load.
func lmsZone(name string) *time.Location {
	if loc, err := time.LoadLocation(name); err == nil && name != "" && name != "Local" {
		return loc
	}
	loc, err := time.LoadLocation(lmsDefaultZone)
	if err != nil {
		return time.FixedZone("KST", 9*60*60)
	}
	return loc
}

// lmsAt is the scheduled time on the given day (in the schedule's zone), and
// whether the schedule has one that day.
func lmsAt(sc store.LMSSchedule, loc *time.Location, y int, m time.Month, d int, offset time.Duration) (time.Time, bool) {
	day := time.Date(y, m, d, 0, 0, 0, 0, loc)
	if sc.Weekday >= 0 && int(day.Weekday()) != sc.Weekday {
		return time.Time{}, false
	}
	return time.Date(y, m, d, sc.Minute/60, sc.Minute%60, 0, 0, loc).Add(offset), true
}

// lmsPrev is the latest scheduled time at or before t.
func lmsPrev(sc store.LMSSchedule, offset time.Duration, t time.Time) time.Time {
	loc := lmsZone(sc.Zone)
	local := t.In(loc)
	// From the day after (an offset may carry a time past midnight back
	// before t) back over a week.
	for i := 1; i >= -8; i-- {
		y, m, d := local.AddDate(0, 0, i).Date()
		if at, ok := lmsAt(sc, loc, y, m, d, offset); ok && !at.After(t) {
			return at
		}
	}
	return time.Time{}
}

// lmsNext is the first scheduled time after t.
func lmsNext(sc store.LMSSchedule, offset time.Duration, t time.Time) time.Time {
	loc := lmsZone(sc.Zone)
	local := t.In(loc)
	for i := -1; i <= 8; i++ {
		y, m, d := local.AddDate(0, 0, i).Date()
		if at, ok := lmsAt(sc, loc, y, m, d, offset); ok && at.After(t) {
			return at
		}
	}
	return time.Time{}
}

// lmsDue says whether a scheduled time has come since the connection last
// synced or was made.
func lmsDue(sc store.LMSSchedule, offset time.Duration, since, now time.Time) bool {
	return lmsPrev(sc, offset, now).After(since)
}

// lmsNextSync is when the connection syncs by itself next: the time missed,
// when one is due, else the next one.
func lmsNextSync(sc store.LMSSchedule, offset time.Duration, since, now time.Time) time.Time {
	if prev := lmsPrev(sc, offset, now); prev.After(since) {
		return prev
	}
	return lmsNext(sc, offset, now)
}

func lmsSince(syncedAt, createdAt int64) time.Time {
	return time.UnixMilli(max(syncedAt, createdAt))
}

// SetLMSSchedule sets when the LMS syncs by itself: weekday -1 every day,
// else 0 (Sunday) to 6; clock "HH:MM"; zone an IANA time zone ("" is Seoul).
func (s *Service) SetLMSSchedule(ctx context.Context, us *store.UserStore, weekday int, clock, zone string) error {
	minute, ok := parseClock(clock)
	if !ok || weekday < -1 || weekday > 6 {
		return problem(http.StatusBadRequest, "lms_invalid_schedule", "Choose every day or a weekday, and a time HH:MM.")
	}
	if zone == "" {
		zone = lmsDefaultZone
	}
	if _, err := time.LoadLocation(zone); err != nil || zone == "Local" || len(zone) > 64 {
		return problem(http.StatusBadRequest, "lms_invalid_schedule", "Unknown time zone.")
	}
	err := us.SetLMSSchedule(ctx, store.LMSSchedule{Weekday: weekday, Minute: minute, Zone: zone})
	if errors.Is(err, store.ErrNotFound) {
		return errLMSNotConnected
	}
	return err
}

// parseClock reads "HH:MM" as minutes after midnight.
func parseClock(s string) (int, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || len(m) != 2 || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// dayClock writes minutes after midnight as "HH:MM".
func dayClock(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

// RunLMSSchedule queues the sync of every connection that is due, until ctx
// ends.
func (s *Service) RunLMSSchedule(ctx context.Context) {
	if s.Box == nil {
		return
	}
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.queueDueLMS(ctx, time.Now())
		timer.Reset(lmsTick)
	}
}

func (s *Service) queueDueLMS(ctx context.Context, now time.Time) {
	conns, err := s.Store.ScheduledLMS(ctx)
	if err != nil {
		log.Printf("study: lms schedule: %s", LMSCode(err))
		return
	}
	for _, c := range conns {
		if !lmsDue(c.Schedule, lmsOffset(c.UserID), lmsSince(c.SyncedAt, c.CreatedAt), now) {
			continue
		}
		// The sync marks itself synced when it starts; one already waiting
		// or running for the user is left to do it.
		err := s.startLMS(ctx, s.Store.ForUser(c.UserID), LMSSync, lmsJob{})
		var p *Problem
		if err != nil && !errors.As(err, &p) {
			log.Printf("study: lms schedule: %s", LMSCode(err))
		}
	}
}
