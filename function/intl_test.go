package function

import (
	"testing"
	"time"
)

// Regression: the legacy "links format" flow node uses en-GB with
// day/month/year/hour/minute and ICU renders "12 Dec 2026, 09:40" —
// date components space-joined, comma before the time part.
func TestIntlDateTimeFormatEnGBSpacing(t *testing.T) {
	dtf, err := newDateTimeFormat(dtfOptions{
		locale: "en-GB", day: "2-digit", month: "short", year: "numeric",
		hour: "2-digit", minute: "2-digit", timeZone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	tm := time.Date(2026, 12, 12, 9, 40, 0, 0, time.UTC)
	got := dtf.formatTime(tm)
	want := "12 Dec 2026, 09:40"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestIntlDateTimeFormatTimeOnly(t *testing.T) {
	dtf, err := newDateTimeFormat(dtfOptions{
		locale: "en-GB", hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	tm := time.Date(2026, 12, 12, 9, 40, 5, 0, time.UTC)
	if got := dtf.formatTime(tm); got != "09:40:05" {
		t.Fatalf("got %q", got)
	}
}

func TestIntlDateTimeFormatDateOnly(t *testing.T) {
	dtf, err := newDateTimeFormat(dtfOptions{
		locale: "en-GB", day: "numeric", month: "long", year: "numeric", timeZone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	tm := time.Date(2026, 12, 12, 9, 40, 0, 0, time.UTC)
	if got := dtf.formatTime(tm); got != "12 December 2026" {
		t.Fatalf("got %q", got)
	}
}
