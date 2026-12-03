package nodebase

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	rrule "github.com/kentonium3/rrule-go"
)

// Recurrence is the reusable, node-independent recurrence-evaluator seam.
// It wraps a validated RFC 5545 RRULE and exposes only the operation the
// runtime needs: the first occurrence strictly after a supplied time.
type Recurrence struct {
	rule       *rrule.RRule
	location   *time.Location
	normalized string
}

// CompileRecurrence validates and compiles an RFC 5545 recurrence rule.
// The input may be either a bare rule ("FREQ=DAILY"), a one-line rule with
// the "RRULE:" prefix, or the two-line DTSTART/RRULE form. Empty timezone
// means server-local time; otherwise it must be a valid IANA timezone name
// ("UTC" and "Z" are accepted as UTC). Floating DTSTART/UNTIL values are
// interpreted in that location, while explicit UTC ("Z") and TZID forms keep
// their declared zone semantics. When input has no DTSTART, start is used.
func CompileRecurrence(input, timezone string, start time.Time) (*Recurrence, error) {
	location, err := recurrenceLocation(timezone)
	if err != nil {
		return nil, err
	}
	normalized := normalizeRecurrenceInput(input)
	if normalized == "" {
		return nil, fmt.Errorf("rrule is required")
	}
	if err := validatePositiveRecurrenceAttributes(normalized); err != nil {
		return nil, err
	}

	option, err := rrule.StrToROptionInLocation(normalized, location)
	if err != nil {
		return nil, fmt.Errorf("invalid rrule: %w", err)
	}
	if option.Dtstart.IsZero() {
		if start.IsZero() {
			start = time.Now()
		}
		option.Dtstart = start.In(location)
	}
	rule, err := rrule.NewRRule(*option)
	if err != nil {
		return nil, fmt.Errorf("invalid rrule: %w", err)
	}
	return &Recurrence{rule: rule, location: location, normalized: normalized}, nil
}

// After returns the first recurrence strictly after t. The boolean is false
// when the rule is exhausted or has no further occurrences. An occurrence
// exactly equal to t is therefore excluded by contract.
func (r *Recurrence) After(t time.Time) (time.Time, bool) {
	if r == nil || r.rule == nil {
		return time.Time{}, false
	}
	next := r.rule.After(t, false)
	if next.IsZero() {
		return time.Time{}, false
	}
	return next, true
}

// Location returns the timezone used for floating recurrence values.
func (r *Recurrence) Location() *time.Location {
	if r == nil || r.location == nil {
		return time.Local
	}
	return r.location
}

// String returns the normalized recurrence input.
func (r *Recurrence) String() string {
	if r == nil {
		return ""
	}
	return r.normalized
}

func recurrenceLocation(timezone string) (*time.Location, error) {
	trimmed := strings.TrimSpace(timezone)
	if trimmed == "" {
		return time.Local, nil
	}
	if trimmed == "UTC" || trimmed == "Z" {
		return time.UTC, nil
	}
	location, err := time.LoadLocation(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone %q: must be empty (server local), UTC, Z, or a valid IANA timezone", timezone)
	}
	return location, nil
}

func normalizeRecurrenceInput(input string) string {
	normalized := strings.ReplaceAll(input, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// validatePositiveRecurrenceAttributes rejects invalid zero/negative values
// before the RRULE library's compatibility normalization can hide them.
func validatePositiveRecurrenceAttributes(input string) error {
	for _, line := range strings.Split(input, "\n") {
		rule := strings.TrimSpace(line)
		if strings.HasPrefix(rule, "RRULE:") {
			rule = strings.TrimPrefix(rule, "RRULE:")
		} else if strings.HasPrefix(rule, "DTSTART") {
			continue
		}
		for _, attribute := range strings.Split(rule, ";") {
			key, value, ok := strings.Cut(attribute, "=")
			if !ok {
				continue
			}
			if key != "INTERVAL" && key != "COUNT" {
				continue
			}
			parsed, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("invalid rrule: %s must be an integer", key)
			}
			if parsed <= 0 {
				return fmt.Errorf("invalid rrule: %s must be a positive integer", key)
			}
		}
	}
	return nil
}
