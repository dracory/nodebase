package sqlstringformat

import "testing"

func TestFormatQuery(t *testing.T) {
	cases := []struct {
		name   string
		query  string
		values []any
		want   string
	}{
		{"no placeholders", "SELECT 1", nil, "SELECT 1"},
		{"string value", "SELECT * FROM t WHERE alias=?", []any{"foo'bar"}, "SELECT * FROM t WHERE alias='foo\\'bar'"},
		{"number value", "SELECT * FROM t LIMIT ?, ?", []any{float64(10), float64(20)}, "SELECT * FROM t LIMIT 10, 20"},
		{"nil value", "SELECT * FROM t WHERE a=?", []any{nil}, "SELECT * FROM t WHERE a=NULL"},
		{"bool value", "SELECT * FROM t WHERE a=?", []any{true}, "SELECT * FROM t WHERE a=true"},
		{"newline escape", "SELECT * FROM t WHERE a=?", []any{"x\ny"}, "SELECT * FROM t WHERE a='x\\ny'"},
		{"double placeholder is identifier", "SELECT * FROM t WHERE ??=?", []any{"weird.col", "v"}, "SELECT * FROM t WHERE `weird`.`col`='v'"},
		{"triple placeholder untouched", "SELECT ??? WHERE a=?", []any{"v"}, "SELECT ??? WHERE a='v'"},
		{"fewer values than placeholders", "SELECT * FROM t WHERE a=? AND b=?", []any{"x"}, "SELECT * FROM t WHERE a='x' AND b=?"},
		{"array value", "SELECT * FROM t WHERE id IN (?)", []any{[]any{float64(1), "two", nil}}, "SELECT * FROM t WHERE id IN (1, 'two', NULL)"},
		{"nil values list returns query", "SELECT * FROM t WHERE a=?", nil, "SELECT * FROM t WHERE a=?"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatQuery(tc.query, tc.values); got != tc.want {
				t.Fatalf("formatQuery(%q, %v) = %q, want %q", tc.query, tc.values, got, tc.want)
			}
		})
	}
}

func TestEscapeString(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain", "'plain'"},
		{"a'b", "'a\\'b'"},
		{`a"b`, `'a\"b'`},
		{"a\nb", "'a\\nb'"},
		{"a\tb", "'a\\tb'"},
		{`a\b`, "'a\\\\b'"},
		{"a\x1ab", "'a\\Zb'"},
	}
	for _, tc := range cases {
		if got := escapeString(tc.in); got != tc.want {
			t.Errorf("escapeString(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
