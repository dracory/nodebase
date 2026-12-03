package nodebase

import (
	"testing"
	"time"
)

func mustCompileRecurrence(t *testing.T, input, timezone string, start time.Time) *Recurrence {
	t.Helper()
	recurrence, err := CompileRecurrence(input, timezone, start)
	if err != nil {
		t.Fatalf("CompileRecurrence() error = %v", err)
	}
	return recurrence
}

func TestCompileRecurrenceValidation(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		input    string
		timezone string
	}{
		{"empty", "", ""},
		{"missing frequency", "INTERVAL=1", ""},
		{"unknown frequency", "FREQ=NOPE", ""},
		{"zero interval", "FREQ=DAILY;INTERVAL=0", ""},
		{"negative interval", "FREQ=DAILY;INTERVAL=-1", ""},
		{"zero count", "FREQ=DAILY;COUNT=0", ""},
		{"negative count", "FREQ=DAILY;COUNT=-1", ""},
		{"invalid timezone", "FREQ=DAILY", "Not/AZone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := CompileRecurrence(tt.input, tt.timezone, start); err == nil {
				t.Fatal("CompileRecurrence() error = nil, want error")
			}
		})
	}
}

func TestRecurrenceStrictlyAfterFrequencies(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		freq  string
		after time.Duration
	}{
		{"secondly", "SECONDLY", time.Second},
		{"minutely", "MINUTELY", time.Minute},
		{"hourly", "HOURLY", time.Hour},
		{"daily", "DAILY", 24 * time.Hour},
		{"weekly", "WEEKLY", 7 * 24 * time.Hour},
		{"monthly", "MONTHLY", 31 * 24 * time.Hour},
		{"yearly", "YEARLY", 365 * 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recurrence := mustCompileRecurrence(t, "FREQ="+tt.freq, "UTC", start)
			next, ok := recurrence.After(start)
			if !ok {
				t.Fatal("After() ok = false, want true")
			}
			if got := next.Sub(start); got != tt.after {
				t.Fatalf("After() interval = %v, want %v (next %s)", got, tt.after, next)
			}
		})
	}
}

func TestRecurrenceIntervalWeekdayAndMonthdayFilters(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	hourly := mustCompileRecurrence(t, "FREQ=HOURLY;INTERVAL=2", "UTC", start)
	next, ok := hourly.After(start)
	if !ok || !next.Equal(start.Add(2*time.Hour)) {
		t.Fatalf("hourly interval next = %s, %v; want %s", next, ok, start.Add(2*time.Hour))
	}

	weekday := mustCompileRecurrence(t, "FREQ=WEEKLY;BYDAY=MO,WE", "UTC", start)
	next, ok = weekday.After(time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)) // Monday
	if !ok || !next.Equal(time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("weekday next = %s, %v; want Wednesday 2026-01-07", next, ok)
	}

	monthday := mustCompileRecurrence(t, "FREQ=MONTHLY;BYMONTHDAY=15", "UTC", start)
	next, ok = monthday.After(time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC))
	if !ok || !next.Equal(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("monthday next = %s, %v; want 2026-01-15", next, ok)
	}
}

func TestRecurrenceUntilAndCountTerminate(t *testing.T) {
	start := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

	until := mustCompileRecurrence(t, "DTSTART:20260101T090000Z\nRRULE:FREQ=DAILY;UNTIL=20260103T090000Z", "UTC", start)
	if next, ok := until.After(time.Date(2026, 1, 3, 9, 0, 0, 0, time.UTC)); ok {
		t.Fatalf("until After() = %s, true; want terminal false", next)
	}

	count := mustCompileRecurrence(t, "DTSTART:20260101T090000Z\nRRULE:FREQ=DAILY;COUNT=2", "UTC", start)
	if next, ok := count.After(time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)); ok {
		t.Fatalf("count After() = %s, true; want terminal false", next)
	}
}

func TestRecurrenceTimezoneAndDTSTART(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	floating := mustCompileRecurrence(t, "DTSTART:20260101T090000\nRRULE:FREQ=DAILY", "America/New_York", start)
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation() error = %v", err)
	}
	exactStart := time.Date(2026, 1, 1, 9, 0, 0, 0, newYork)
	next, ok := floating.After(exactStart)
	if !ok {
		t.Fatal("After() ok = false, want true")
	}
	if next.Location().String() != "America/New_York" {
		t.Fatalf("floating DTSTART location = %s, want America/New_York", next.Location())
	}
	if next.Hour() != 9 || next.Day() != 2 {
		t.Fatalf("floating DTSTART next = %s, want 2026-01-02 09:00 New York", next)
	}

	utc := mustCompileRecurrence(t, "DTSTART:20260101T090000Z\nRRULE:FREQ=DAILY", "America/New_York", start)
	next, ok = utc.After(start)
	if !ok {
		t.Fatal("After() ok = false, want true")
	}
	if next.Location() != time.UTC || next.Hour() != 9 {
		t.Fatalf("UTC DTSTART next = %s, want 09:00 UTC", next)
	}
}

func TestRecurrenceStrictlyAfterSuppliedTime(t *testing.T) {
	start := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	recurrence := mustCompileRecurrence(t, "DTSTART:20260101T090000Z\nRRULE:FREQ=DAILY", "UTC", start)
	next, ok := recurrence.After(start)
	if !ok {
		t.Fatal("After() ok = false, want true")
	}
	if !next.Equal(start.Add(24 * time.Hour)) {
		t.Fatalf("After(exact occurrence) = %s, want next day (exact occurrence excluded)", next)
	}
}

func TestRecurrenceAcceptsBareAndPrefixedForms(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, input := range []string{"FREQ=DAILY", "RRULE:FREQ=DAILY"} {
		if _, err := CompileRecurrence(input, "UTC", start); err != nil {
			t.Fatalf("CompileRecurrence(%q) error = %v", input, err)
		}
	}
}
