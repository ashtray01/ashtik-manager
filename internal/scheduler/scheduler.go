// Package scheduler contains time and window calculations used by the update
// and backup schedulers. All stored timestamps are UTC; schedules are wall
// clock times interpreted in the configured IANA timezone.
package scheduler

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ParseClock parses "HH:MM" into hour and minute.
func ParseClock(v string) (int, int, error) {
	if len(v) != 5 || v[2] != ':' {
		return 0, 0, fmt.Errorf("invalid time %q, expected HH:MM", v)
	}
	h, err1 := strconv.Atoi(v[0:2])
	m, err2 := strconv.Atoi(v[3:5])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("invalid time %q", v)
	}
	return h, m, nil
}

// Window describes a maintenance window. When End <= Start the window crosses
// midnight and belongs to the day it starts on.
type Window struct {
	Start    string
	End      string
	Weekdays map[int]bool // ISO: 1=Monday..7=Sunday; nil means every day
}

// ISOWeekday returns the ISO weekday number (1..7) of t.
func ISOWeekday(t time.Time) int {
	wd := int(t.Weekday())
	if wd == 0 {
		return 7
	}
	return wd
}

func (w Window) dayAllowed(t time.Time) bool {
	if len(w.Weekdays) == 0 {
		return true
	}
	return w.Weekdays[ISOWeekday(t)]
}

// Contains reports whether now is inside the window.
func (w Window) Contains(now time.Time) bool {
	sh, sm, err1 := ParseClock(w.Start)
	eh, em, err2 := ParseClock(w.End)
	if err1 != nil || err2 != nil {
		return false
	}
	startToday := time.Date(now.Year(), now.Month(), now.Day(), sh, sm, 0, 0, now.Location())
	endToday := time.Date(now.Year(), now.Month(), now.Day(), eh, em, 0, 0, now.Location())

	if !endToday.After(startToday) {
		// Crosses midnight: [start today, end tomorrow) or [start yesterday, end today).
		if !now.Before(startToday) {
			return w.dayAllowed(now)
		}
		yesterday := now.AddDate(0, 0, -1)
		startYesterday := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), sh, sm, 0, 0, now.Location())
		endTodayFromYesterday := time.Date(now.Year(), now.Month(), now.Day(), eh, em, 0, 0, now.Location())
		if now.Before(endTodayFromYesterday) && !now.Before(startYesterday) {
			return w.dayAllowed(yesterday)
		}
		return false
	}
	return !now.Before(startToday) && now.Before(endToday) && w.dayAllowed(now)
}

// NextStart returns the next moment the window opens at or after now.
// If now is inside the window, now is returned.
func (w Window) NextStart(now time.Time) time.Time {
	if w.Contains(now) {
		return now
	}
	sh, sm, err := ParseClock(w.Start)
	if err != nil {
		return now.AddDate(0, 0, 1)
	}
	for d := 0; d <= 8; d++ {
		day := now.AddDate(0, 0, d)
		candidate := time.Date(day.Year(), day.Month(), day.Day(), sh, sm, 0, 0, now.Location())
		if !candidate.After(now) {
			continue
		}
		if len(w.Weekdays) > 0 && !w.Weekdays[ISOWeekday(candidate)] {
			continue
		}
		return candidate
	}
	// Unreachable with a valid weekday set, but keep a sane fallback.
	return now.AddDate(0, 0, 1)
}

// NextDaily returns the next occurrence of a daily wall-clock time.
func NextDaily(now time.Time, clock string) time.Time {
	h, m, err := ParseClock(clock)
	if err != nil {
		return now.Add(24 * time.Hour)
	}
	candidate := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if !candidate.After(now) {
		candidate = candidate.AddDate(0, 0, 1)
	}
	return candidate
}

// PreviousDaily returns the most recent occurrence of a daily wall-clock time
// at or before now (used to decide whether a daily task already ran).
func PreviousDaily(now time.Time, clock string) time.Time {
	h, m, err := ParseClock(clock)
	if err != nil {
		return now
	}
	candidate := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if candidate.After(now) {
		candidate = candidate.AddDate(0, 0, -1)
	}
	return candidate
}

// Backup schedule frequencies.
const (
	FrequencyDaily   = "daily"
	FrequencyWeekly  = "weekly"
	FrequencyMonthly = "monthly"
)

// NormalizeFrequency validates a schedule frequency. An empty value means the
// daily default.
func NormalizeFrequency(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", FrequencyDaily:
		return FrequencyDaily, nil
	case FrequencyWeekly:
		return FrequencyWeekly, nil
	case FrequencyMonthly:
		return FrequencyMonthly, nil
	default:
		return "", fmt.Errorf("frequency must be daily, weekly or monthly")
	}
}

// PreviousOccurrence returns the most recent scheduled moment at or before now
// for the given frequency, ISO weekday (1..7) and day of month (1..31). A day
// that does not exist in a month falls back to that month's last day.
func PreviousOccurrence(now time.Time, frequency string, weekday, monthday int, clock string) time.Time {
	h, m, err := ParseClock(clock)
	if err != nil {
		return now
	}
	loc := now.Location()
	at := func(year int, month time.Month, day int) time.Time {
		return time.Date(year, month, day, h, m, 0, 0, loc)
	}
	switch frequency {
	case FrequencyWeekly:
		if weekday < 1 || weekday > 7 {
			weekday = 1
		}
		back := (ISOWeekday(now) - weekday + 7) % 7
		day := now.AddDate(0, 0, -back)
		candidate := at(day.Year(), day.Month(), day.Day())
		if candidate.After(now) {
			candidate = candidate.AddDate(0, 0, -7)
		}
		return candidate
	case FrequencyMonthly:
		if monthday < 1 || monthday > 31 {
			monthday = 1
		}
		year, month, _ := now.Date()
		candidate := at(year, month, clampMonthDay(year, month, monthday))
		if candidate.After(now) {
			prev := time.Date(year, month, 1, 0, 0, 0, 0, loc).AddDate(0, -1, 0)
			candidate = at(prev.Year(), prev.Month(), clampMonthDay(prev.Year(), prev.Month(), monthday))
		}
		return candidate
	default:
		return PreviousDaily(now, clock)
	}
}

// clampMonthDay limits day to the last day of the month.
func clampMonthDay(year int, month time.Month, day int) int {
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day > last {
		return last
	}
	return day
}

// SameDay reports whether two instants fall on the same calendar day in loc.
func SameDay(a, b time.Time, loc *time.Location) bool {
	ay, am, ad := a.In(loc).Date()
	by, bm, bd := b.In(loc).Date()
	return ay == by && am == bm && ad == bd
}

// ParseWeekdays parses "1,2,3" into a set.
func ParseWeekdays(v string) (map[int]bool, error) {
	out := map[int]bool{}
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > 7 {
			return nil, fmt.Errorf("weekdays must be numbers 1..7")
		}
		out[n] = true
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one weekday is required")
	}
	return out, nil
}
