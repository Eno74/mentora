package study

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"harness/internal/study/planner"
	"harness/internal/study/store"
)

// Calendar writes the user's exams, assignments and plan as an iCalendar
// file (RFC 5545) for another calendar app to import. Times have no time
// zone ("floating"): they are the student's own clock, as everywhere else.
func (s *Service) Calendar(ctx context.Context, us *store.UserStore) (string, error) {
	courses, err := us.Courses(ctx)
	if err != nil {
		return "", err
	}
	names := map[int64]string{}
	for _, c := range courses {
		names[c.ID] = c.Name
	}
	events, err := us.AllEvents(ctx)
	if err != nil {
		return "", err
	}
	items, err := us.PlanItems(ctx, "0000-01-01", "9999-12-31")
	if err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	var b strings.Builder
	line := func(s string) { b.WriteString(fold(s)) }
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//Mentora//Planner//KO")
	line("CALSCALE:GREGORIAN")
	for _, e := range events {
		day, ok := planner.ParseDay(e.Date)
		if !ok {
			continue
		}
		line("BEGIN:VEVENT")
		line(fmt.Sprintf("UID:event-%d@mentora", e.ID))
		line("DTSTAMP:" + stamp)
		if start, ok := clockMinutes(e.Time); ok && e.Time != "" {
			line("DTSTART:" + icsTime(day, start))
			line("DTEND:" + icsTime(day, min(start+60, 24*60-1)))
		} else {
			line("DTSTART;VALUE=DATE:" + icsDate(day))
			line("DTEND;VALUE=DATE:" + icsDate(day+1))
		}
		line("SUMMARY:" + icsText(names[e.CourseID]+" "+e.Title))
		if e.ScopeText != "" {
			line("DESCRIPTION:" + icsText(e.ScopeText))
		}
		line("END:VEVENT")
	}
	for _, p := range items {
		day, ok := planner.ParseDay(p.Date)
		if !ok {
			continue
		}
		line("BEGIN:VEVENT")
		line(fmt.Sprintf("UID:plan-%d@mentora", p.ID))
		line("DTSTAMP:" + stamp)
		line("DTSTART:" + icsTime(day, p.Start))
		line("DTEND:" + icsTime(day, min(p.End, 24*60-1)))
		line("SUMMARY:" + icsText(names[p.CourseID]+" "+p.Title))
		if p.Done {
			line("STATUS:CONFIRMED")
		}
		line("END:VEVENT")
	}
	line("END:VCALENDAR")
	return b.String(), nil
}

func icsDate(d planner.Day) string { return strings.ReplaceAll(d.String(), "-", "") }

func icsTime(d planner.Day, minutes int) string {
	return fmt.Sprintf("%sT%02d%02d00", icsDate(d), minutes/60, minutes%60)
}

// icsText escapes a TEXT value.
func icsText(s string) string {
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`, "\r", "").Replace(strings.TrimSpace(s))
}

// fold ends a content line with CRLF, breaking it into lines of at most 75
// octets without splitting a character.
func fold(s string) string {
	var b strings.Builder
	limit := 75
	for len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		b.WriteString(s[:cut])
		b.WriteString("\r\n ")
		s = s[cut:]
		limit = 74 // the leading space counts
	}
	b.WriteString(s)
	b.WriteString("\r\n")
	return b.String()
}
