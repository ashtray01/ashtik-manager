package scheduler

import (
	"testing"
	"time"
)

func mustLoc(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Skip("timezone database unavailable")
	}
	return loc
}

func TestWindowSimple(t *testing.T) {
	loc := time.UTC
	w := Window{Start: "03:00", End: "05:00", Weekdays: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true}}

	inside := time.Date(2026, 11, 26, 4, 0, 0, 0, loc)
	if !w.Contains(inside) {
		t.Fatal("04:00 must be inside 03:00-05:00")
	}
	if w.Contains(time.Date(2026, 11, 26, 2, 59, 0, 0, loc)) {
		t.Fatal("02:59 must be outside")
	}
	if w.Contains(time.Date(2026, 11, 26, 5, 0, 0, 0, loc)) {
		t.Fatal("end must be exclusive")
	}
}

func TestWindowCrossesMidnight(t *testing.T) {
	loc := time.UTC
	w := Window{Start: "22:00", End: "02:00", Weekdays: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true}}

	if !w.Contains(time.Date(2026, 11, 26, 23, 30, 0, 0, loc)) {
		t.Fatal("23:30 inside")
	}
	if !w.Contains(time.Date(2026, 11, 26, 1, 30, 0, 0, loc)) {
		t.Fatal("01:30 inside (window started previous day)")
	}
	if w.Contains(time.Date(2026, 11, 26, 2, 30, 0, 0, loc)) {
		t.Fatal("02:30 outside")
	}
	if w.Contains(time.Date(2026, 11, 26, 12, 0, 0, 0, loc)) {
		t.Fatal("12:00 outside")
	}
}

func TestWindowCrossMidnightWeekdayBoundary(t *testing.T) {
	loc := time.UTC
	// Monday 2026-11-23. Window starts Monday 22:00 and ends Tuesday 02:00.
	w := Window{Start: "22:00", End: "02:00", Weekdays: map[int]bool{1: true}}

	if !w.Contains(time.Date(2026, 11, 23, 23, 0, 0, 0, loc)) {
		t.Fatal("Monday 23:00 inside")
	}
	if !w.Contains(time.Date(2026, 11, 24, 1, 0, 0, 0, loc)) {
		t.Fatal("Tuesday 01:00 belongs to Monday window")
	}
	if w.Contains(time.Date(2026, 11, 24, 23, 0, 0, 0, loc)) {
		t.Fatal("Tuesday 23:00 outside")
	}
}

func TestNextStart(t *testing.T) {
	loc := time.UTC
	w := Window{Start: "03:00", End: "05:00", Weekdays: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true}}

	// Friday 2026-11-27 after the window: next is Monday 03:00.
	now := time.Date(2026, 11, 27, 6, 0, 0, 0, loc)
	next := w.NextStart(now)
	want := time.Date(2026, 11, 30, 3, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("next = %v, want %v", next, want)
	}

	inside := time.Date(2026, 11, 27, 4, 0, 0, 0, loc)
	if got := w.NextStart(inside); !got.Equal(inside) {
		t.Fatalf("inside window must return now, got %v", got)
	}
}

func TestWindowInTimezone(t *testing.T) {
	loc := mustLoc(t)
	w := Window{Start: "03:00", End: "05:00", Weekdays: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true}}
	// 00:30 UTC is 03:30 Moscow.
	now := time.Date(2026, 11, 26, 0, 30, 0, 0, time.UTC).In(loc)
	if !w.Contains(now) {
		t.Fatal("03:30 local must be inside")
	}
}

func TestNextDaily(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 11, 26, 11, 0, 0, 0, loc)
	next := NextDaily(now, "10:00")
	want := time.Date(2026, 11, 27, 10, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("next = %v, want %v", next, want)
	}
	prev := PreviousDaily(now, "10:00")
	if !prev.Equal(time.Date(2026, 11, 26, 10, 0, 0, 0, loc)) {
		t.Fatalf("prev = %v", prev)
	}
}

func TestParseWeekdays(t *testing.T) {
	wd, err := ParseWeekdays("1,3,5")
	if err != nil || len(wd) != 3 || !wd[3] {
		t.Fatalf("%v %v", wd, err)
	}
	if _, err := ParseWeekdays("8"); err == nil {
		t.Fatal("expected error")
	}
	if _, err := ParseWeekdays(""); err == nil {
		t.Fatal("expected error for empty")
	}
}

func TestNormalizeFrequency(t *testing.T) {
	for _, value := range []string{"", "daily", "DAILY", " weekly ", "monthly"} {
		if _, err := NormalizeFrequency(value); err != nil {
			t.Fatalf("NormalizeFrequency(%q): %v", value, err)
		}
	}
	if _, err := NormalizeFrequency("hourly"); err == nil {
		t.Fatal("expected an error for hourly")
	}
}

func TestPreviousOccurrenceWeekly(t *testing.T) {
	loc := time.UTC
	// Tuesday 2026-12-08 11:00.
	now := time.Date(2026, 12, 8, 11, 0, 0, 0, loc)
	got := PreviousOccurrence(now, FrequencyWeekly, 1, 0, "03:00")
	want := time.Date(2026, 12, 7, 3, 0, 0, 0, loc) // Monday
	if !got.Equal(want) {
		t.Fatalf("weekly prev = %v, want %v", got, want)
	}

	// Monday before the scheduled time belongs to the previous week.
	early := time.Date(2026, 12, 7, 2, 0, 0, 0, loc)
	got = PreviousOccurrence(early, FrequencyWeekly, 1, 0, "03:00")
	want = time.Date(2026, 11, 30, 3, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("weekly prev before time = %v, want %v", got, want)
	}
}

func TestPreviousOccurrenceMonthly(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 8, 11, 0, 0, 0, loc)
	got := PreviousOccurrence(now, FrequencyMonthly, 0, 15, "03:00")
	want := time.Date(2026, 11, 15, 3, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("monthly prev = %v, want %v", got, want)
	}

	// Day 31 falls back to the last day of a short month.
	got = PreviousOccurrence(now, FrequencyMonthly, 0, 31, "03:00")
	want = time.Date(2026, 11, 30, 3, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("monthly clamp = %v, want %v", got, want)
	}

	// April has 30 days: the 31st becomes 30 April.
	apr := time.Date(2026, 4, 30, 4, 0, 0, 0, loc)
	got = PreviousOccurrence(apr, FrequencyMonthly, 0, 31, "03:00")
	want = time.Date(2026, 4, 30, 3, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("monthly april = %v, want %v", got, want)
	}

	// Before this month's day, the previous month is used.
	early := time.Date(2026, 12, 3, 11, 0, 0, 0, loc)
	got = PreviousOccurrence(early, FrequencyMonthly, 0, 15, "03:00")
	want = time.Date(2026, 11, 15, 3, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("monthly previous month = %v, want %v", got, want)
	}
}
