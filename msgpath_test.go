package nodebase

// Unit tests for the message-path helpers, focused on GetPathIdx's
// bracket-selector syntax ("a.b[0]", 'a["k k"]') which the switch node's
// rule evaluation relies on.

import (
	"reflect"
	"testing"
)

func TestGetPathIdx(t *testing.T) {
	payload := map[string]interface{}{
		"a": map[string]interface{}{
			"b": []interface{}{
				"zero",
				map[string]interface{}{"c": "deep"},
			},
		},
		"req": map[string]interface{}{
			"query": map[string]interface{}{
				"cmd":   "run",
				"k k":   "spaced",
				"0":     "numeric-key",
				"inner": map[string]interface{}{"x": 1.0},
			},
		},
		"m": map[string]interface{}{
			"0": "zero-key",
		},
	}

	cases := []struct {
		name string
		path string
		want interface{}
		ok   bool
	}{
		{"plain dotted path uses GetPath", "a.b", []interface{}{"zero", map[string]interface{}{"c": "deep"}}, true},
		{"array index", "a.b[0]", "zero", true},
		{"array index then descend", "a.b[1].c", "deep", true},
		{"double-quoted key", `req.query["cmd"]`, "run", true},
		{"key with space", `req.query["k k"]`, "spaced", true},
		{"single-quoted key", "req.query['cmd']", "run", true},
		{"numeric map key unquoted", "req.query[0]", "numeric-key", true},
		{"map key via bracket then descend", `req.query["inner"].x`, 1.0, true},
		{"top-level map numeric key", "m[0]", "zero-key", true},
		{"missing key", "a.nope", nil, false},
		{"missing bracketed key", `req.query["nope"]`, nil, false},
		{"index out of range", "a.b[5]", nil, false},
		{"negative index", "a.b[-1]", nil, false},
		{"selector on scalar", "a.b[0][0]", nil, false},
		{"empty segment", "a..b[0]", nil, false},
		{"empty segment before bracket", "a.[0]", nil, false},
		{"unclosed bracket", "a.b[0", nil, false},
		{"trailing dot", "a.", map[string]interface{}{"b": []interface{}{"zero", map[string]interface{}{"c": "deep"}}}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := GetPathIdx(payload, tc.path)
			if ok != tc.ok {
				t.Fatalf("GetPathIdx(%q) ok = %v, want %v", tc.path, ok, tc.ok)
			}
			if ok && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("GetPathIdx(%q) = %#v, want %#v", tc.path, got, tc.want)
			}
		})
	}
}

func TestSplitMsgPath(t *testing.T) {
	segs := splitMsgPath(`a.b[0].c["d e"]['f']`)
	want := []msgPathSeg{
		{name: "a"},
		{name: "b", selectors: []string{"0"}},
		{name: "c", selectors: []string{"d e", "f"}},
	}
	if !reflect.DeepEqual(segs, want) {
		t.Fatalf("splitMsgPath = %#v, want %#v", segs, want)
	}
}
