package function

// Minimal Intl polyfill for the goja sandbox. Node-RED runs scripts on
// V8, which ships the full Intl API; goja implements none of it. The
// legacy Kuikie flows use Intl.DateTimeFormat for human-readable dates
// ("links format" node), so a Go-backed subset is provided here:
// DateTimeFormat with the date/time component options, hour12,
// timeZone (IANA names via the tzdata package or "UTC"), and
// formatToParts/resolvedOptions for completeness.

import (
	"fmt"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// intlDTFFactory returns the Go side of the Intl.DateTimeFormat shim:
// scripts call `new Intl.DateTimeFormat(locale, options)` which the
// JS wrapper forwards here; the returned object exposes format /
// formatToParts / resolvedOptions.
func intlDTFFactory(vm *goja.Runtime) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		var locale string
		if len(call.Arguments) > 0 && !goja.IsUndefined(call.Arguments[0]) && !goja.IsNull(call.Arguments[0]) {
			locale = call.Arguments[0].String()
		}
		opts := dtfOptions{locale: locale}
		if len(call.Arguments) > 1 {
			if obj, ok := call.Arguments[1].(*goja.Object); ok {
				opts.read(obj)
			}
		}
		dtf, err := newDateTimeFormat(opts)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(dtf.jsObject(vm))
	}
}

type dtfOptions struct {
	locale       string
	weekday      string
	era          string
	year         string
	month        string
	day          string
	hour         string
	minute       string
	second       string
	hour12       *bool
	timeZone     string
	timeZoneName string
}

func (o *dtfOptions) read(obj *goja.Object) {
	get := func(name string) (string, bool) {
		v := obj.Get(name)
		if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
			return "", false
		}
		return v.String(), true
	}
	if v, ok := get("weekday"); ok {
		o.weekday = v
	}
	if v, ok := get("era"); ok {
		o.era = v
	}
	if v, ok := get("year"); ok {
		o.year = v
	}
	if v, ok := get("month"); ok {
		o.month = v
	}
	if v, ok := get("day"); ok {
		o.day = v
	}
	if v, ok := get("hour"); ok {
		o.hour = v
	}
	if v, ok := get("minute"); ok {
		o.minute = v
	}
	if v, ok := get("second"); ok {
		o.second = v
	}
	if v := obj.Get("hour12"); v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
		b := v.ToBoolean()
		o.hour12 = &b
	}
	if v, ok := get("timeZone"); ok {
		o.timeZone = v
	}
	if v, ok := get("timeZoneName"); ok {
		o.timeZoneName = v
	}
}

type dateTimeFormat struct {
	opts   dtfOptions
	loc    *time.Location
	fields []dtfField
}

type dtfField struct {
	kind  string // weekday, year, month, day, hour, minute, second, literal
	value string
}

var monthShort = []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
var monthLong = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
var weekdayShort = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
var weekdayLong = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

func newDateTimeFormat(opts dtfOptions) (*dateTimeFormat, error) {
	loc := time.UTC
	if opts.timeZone != "" && !strings.EqualFold(opts.timeZone, "UTC") {
		l, err := time.LoadLocation(opts.timeZone)
		if err != nil {
			return nil, fmt.Errorf("Invalid time zone specified: %s", opts.timeZone)
		}
		loc = l
	}
	d := &dateTimeFormat{opts: opts, loc: loc}
	d.fields = d.buildFields()
	return d, nil
}

// buildFields orders the components the way en-* locales print them:
// weekday, day month year, then time — joined with the locale's
// separators (", " before the time part, ":" inside it, space before
// a trailing timezone name).
func (d *dateTimeFormat) buildFields() []dtfField {
	var f []dtfField
	addDate := func() {
		if d.opts.weekday != "" {
			f = append(f, dtfField{kind: "weekday"})
		}
		if d.opts.day != "" {
			f = append(f, dtfField{kind: "day"})
		}
		if d.opts.month != "" {
			f = append(f, dtfField{kind: "month"})
		}
		if d.opts.year != "" {
			f = append(f, dtfField{kind: "year"})
		}
	}
	addTime := func() {
		if d.opts.hour != "" {
			f = append(f, dtfField{kind: "hour"})
		}
		if d.opts.minute != "" {
			f = append(f, dtfField{kind: "minute"})
		}
		if d.opts.second != "" {
			f = append(f, dtfField{kind: "second"})
		}
		if d.opts.timeZoneName != "" {
			f = append(f, dtfField{kind: "tz"})
		}
	}
	hasDate := d.opts.weekday != "" || d.opts.day != "" || d.opts.month != "" || d.opts.year != ""
	hasTime := d.opts.hour != "" || d.opts.minute != "" || d.opts.second != "" || d.opts.timeZoneName != ""
	switch {
	case hasDate && hasTime:
		addDate()
		f = append(f, dtfField{kind: "lit", value: ", "})
		addTime()
	case hasDate:
		addDate()
	case hasTime:
		addTime()
	default:
		// Node defaults to a date+time style when nothing is given.
		d.opts.day, d.opts.month, d.opts.year = "numeric", "short", "numeric"
		addDate()
		f = append(f, dtfField{kind: "lit", value: ", "})
		addTime()
	}
	return f
}

// parseInputDate accepts the shapes scripts hand us: time.Time (via
// export), JS Date objects, epoch milliseconds, and the "YYYY-MM-DD
// HH:MM:SS" strings MySQL drivers produce.
func parseInputDate(v goja.Value) (time.Time, error) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return time.Time{}, fmt.Errorf("Invalid time value")
	}
	exported := v.Export()
	switch t := exported.(type) {
	case time.Time:
		return t, nil
	}
	if obj, ok := v.(*goja.Object); ok {
		if dateCls := obj.ClassName(); dateCls == "Date" {
			if ms := obj.Get("getTime"); ms != nil {
				if fn, ok := goja.AssertFunction(ms); ok {
					if res, err := fn(goja.Undefined()); err == nil {
						return time.UnixMilli(res.ToInteger()).UTC(), nil
					}
				}
			}
		}
	}
	s := v.String()
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if tm, err := time.Parse(layout, s); err == nil {
			return tm, nil
		}
	}
	// epoch millis as a bare number string
	if n, err := time.ParseDuration(s + "ms"); err == nil {
		return time.Unix(0, int64(n)).UTC(), nil
	}
	return time.Time{}, fmt.Errorf("Invalid time value: %s", s)
}

func pad2(n int) string { return fmt.Sprintf("%02d", n) }

func (d *dateTimeFormat) formatTime(t time.Time) string {
	t = t.In(d.loc)
	var b strings.Builder
	prevTime := false
	prevDate := false
	for _, fld := range d.fields {
		switch fld.kind {
		case "lit":
			b.WriteString(fld.value)
			prevTime = false
			prevDate = false
		case "hour", "minute", "second":
			if prevTime {
				b.WriteByte(':')
			}
			b.WriteString(d.renderComponent(fld.kind, t))
			prevTime = true
			prevDate = false
		default:
			// ICU en-GB joins adjacent date components with spaces
			// ("12 Dec 2026"); the comma before the time part is a
			// literal field emitted by buildFields.
			if prevDate {
				b.WriteByte(' ')
			}
			b.WriteString(d.renderComponent(fld.kind, t))
			prevTime = false
			prevDate = true
		}
	}
	return b.String()
}

func (d *dateTimeFormat) renderComponent(kind string, t time.Time) string {
	switch kind {
	case "weekday":
		if d.opts.weekday == "long" {
			return weekdayLong[int(t.Weekday())]
		}
		return weekdayShort[int(t.Weekday())]
	case "day":
		if d.opts.day == "2-digit" {
			return pad2(t.Day())
		}
		return fmt.Sprintf("%d", t.Day())
	case "month":
		switch d.opts.month {
		case "2-digit":
			return pad2(int(t.Month()))
		case "long":
			return monthLong[int(t.Month())-1]
		case "short", "narrow":
			return monthShort[int(t.Month())-1]
		default:
			return fmt.Sprintf("%d", int(t.Month()))
		}
	case "year":
		if d.opts.year == "2-digit" {
			return fmt.Sprintf("%02d", t.Year()%100)
		}
		return fmt.Sprintf("%d", t.Year())
	case "hour":
		h := t.Hour()
		if d.hour12Mode() {
			h = h % 12
			if h == 0 {
				h = 12
			}
		}
		if d.opts.hour == "2-digit" || d.opts.hour == "numeric" {
			return pad2(h)
		}
		return fmt.Sprintf("%d", h)
	case "minute":
		if d.opts.minute == "2-digit" {
			return pad2(t.Minute())
		}
		return fmt.Sprintf("%d", t.Minute())
	case "second":
		if d.opts.second == "2-digit" {
			return pad2(t.Second())
		}
		return fmt.Sprintf("%d", t.Second())
	case "tz":
		return d.loc.String()
	}
	return ""
}

func (d *dateTimeFormat) hour12Mode() bool {
	// Recompute cheaply: en-GB-style locales default to h23.
	if d.opts.hour12 != nil {
		return *d.opts.hour12
	}
	l := d.opts.locale
	return !(strings.HasPrefix(l, "en-GB") || strings.HasPrefix(l, "en-CA") || strings.HasPrefix(l, "en-AU"))
}

// jsObject exposes format/formatToParts/resolvedOptions to scripts.
func (d *dateTimeFormat) jsObject(vm *goja.Runtime) map[string]interface{} {
	return map[string]interface{}{
		"format": func(call goja.FunctionCall) goja.Value {
			if len(call.Arguments) == 0 {
				panic(vm.NewTypeError("1 argument required, but only 0 present"))
			}
			t, err := parseInputDate(call.Arguments[0])
			if err != nil {
				panic(vm.NewGoError(err))
			}
			return vm.ToValue(d.formatTime(t))
		},
		"formatToParts": func(call goja.FunctionCall) goja.Value {
			if len(call.Arguments) == 0 {
				panic(vm.NewTypeError("1 argument required, but only 0 present"))
			}
			t, err := parseInputDate(call.Arguments[0])
			if err != nil {
				panic(vm.NewGoError(err))
			}
			tt := t.In(d.loc)
			parts := []interface{}{}
			prevTime := false
			for _, fld := range d.fields {
				switch fld.kind {
				case "lit":
					parts = append(parts, map[string]interface{}{"type": "literal", "value": fld.value})
					prevTime = false
				case "hour", "minute", "second":
					if prevTime {
						parts = append(parts, map[string]interface{}{"type": "literal", "value": ":"})
					}
					parts = append(parts, map[string]interface{}{"type": fld.kind, "value": d.renderComponent(fld.kind, tt)})
					prevTime = true
				default:
					parts = append(parts, map[string]interface{}{"type": fld.kind, "value": d.renderComponent(fld.kind, tt)})
					prevTime = false
				}
			}
			return vm.ToValue(parts)
		},
		"resolvedOptions": func(call goja.FunctionCall) goja.Value {
			return vm.ToValue(map[string]interface{}{
				"locale":          d.opts.locale,
				"calendar":        "gregory",
				"numberingSystem": "latn",
				"timeZone":        d.loc.String(),
				"hour12":          d.hour12Mode(),
				"weekday":         d.opts.weekday,
				"era":             d.opts.era,
				"year":            d.opts.year,
				"month":           d.opts.month,
				"day":             d.opts.day,
				"hour":            d.opts.hour,
				"minute":          d.opts.minute,
				"second":          d.opts.second,
				"timeZoneName":    d.opts.timeZoneName,
			})
		},
	}
}
