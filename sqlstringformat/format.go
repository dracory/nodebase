// Package sqlstringformat ports the node-red-contrib-sqlstring
// "sqlstring-format" node to the dracory engine so legacy Kuikie flows
// can format SQL queries with msg-derived bind values.
//
// Behavior mirrors the contrib node: config.vars is a comma-separated
// list of msg property paths (evaluated like eval("msg."+v) in the
// original), each resolved against the merged message view
// (metadata + payload). The values are substituted into config.query
// with sqlstring-style escaping and the result is written to
// msg.<outField> (default "topic").
package sqlstringformat

import (
	"fmt"
	"strconv"
	"strings"
)

// formatQuery implements the subset of the `sqlstring` npm package's
// SqlString.format used by the contrib node: single '?' placeholders
// are replaced by escape(value), '??' by escapeId(value), runs of 3+
// '?' are left alone, and at most len(values) placeholders are
// replaced (leftover '?' stay verbatim).
func formatQuery(query string, values []any) string {
	if values == nil {
		return query
	}
	var b strings.Builder
	chunk := 0
	valuesIndex := 0
	i := 0
	for i < len(query) && valuesIndex < len(values) {
		if query[i] != '?' {
			i++
			continue
		}
		j := i
		for j < len(query) && query[j] == '?' {
			j++
		}
		length := j - i
		if length > 2 {
			i = j
			continue
		}
		var replacement string
		if length == 2 {
			replacement = escapeID(values[valuesIndex])
		} else {
			replacement = escape(values[valuesIndex])
		}
		b.WriteString(query[chunk:i])
		b.WriteString(replacement)
		chunk = j
		i = j
		valuesIndex++
	}
	if chunk == 0 {
		return query
	}
	b.WriteString(query[chunk:])
	return b.String()
}

// escape mirrors SqlString.escape with stringifyObjects unset: nil →
// NULL, bool → true/false, numbers → JS-style literal, strings and
// other scalars → single-quoted escaped, arrays → (a, b, c), objects →
// `key` = value pairs, []byte → X'hex'.
func escape(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case string:
		return escapeString(t)
	case float64:
		return jsNumber(t)
	case float32:
		return jsNumber(float64(t))
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case []byte:
		return "X" + escapeString(hexEncode(t))
	case []any:
		// arrayToList joins with ", " and adds parentheses only for
		// nested arrays.
		parts := make([]string, len(t))
		for i, item := range t {
			if nested, ok := item.([]any); ok {
				parts[i] = "(" + arrayToList(nested) + ")"
			} else {
				parts[i] = escape(item)
			}
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		var parts []string
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		// JS for..in order: integer-like keys first (numeric), then
		// insertion order. JSON-decoded maps lose insertion order, so
		// sort for determinism; key order rarely matters for SQL.
		sortStrings(keys)
		for _, k := range keys {
			parts = append(parts, escapeID(k)+" = "+escape(t[k]))
		}
		return strings.Join(parts, ", ")
	default:
		return escapeString(fmt.Sprint(t))
	}
}

// arrayToList mirrors SqlString.arrayToList for nested arrays.
func arrayToList(arr []any) string {
	parts := make([]string, len(arr))
	for i, item := range arr {
		if nested, ok := item.([]any); ok {
			parts[i] = "(" + arrayToList(nested) + ")"
		} else {
			parts[i] = escape(item)
		}
	}
	return strings.Join(parts, ", ")
}

// escapeID mirrors SqlString.escapeID: backtick-quoted identifier with
// backticks doubled and dots split into qualified segments.
func escapeID(v any) string {
	s := fmt.Sprint(v)
	s = strings.ReplaceAll(s, "`", "``")
	parts := strings.Split(s, ".")
	for i, p := range parts {
		parts[i] = "`" + p + "`"
	}
	return strings.Join(parts, ".")
}

// escapeString mirrors the npm package's escapeString: single-quote
// wrap plus the CHARS_ESCAPE_MAP substitutions.
func escapeString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case 0:
			b.WriteString(`\0`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case 0x1a:
			b.WriteString(`\Z`)
		case '"':
			b.WriteString(`\"`)
		case '\'':
			b.WriteString(`\'`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// jsNumber formats a float the way JS String(number) does for the
// magnitudes flows actually carry: integers without a fraction,
// otherwise shortest round-trip representation.
func jsNumber(f float64) string {
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func hexEncode(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2] = digits[c>>4]
		out[i*2+1] = digits[c&0x0f]
	}
	return string(out)
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
