package nodebase

import (
	"encoding/json"
	"fmt"
	"strings"

	nodestore "github.com/dracory/nodestore"
)

// Message-path helpers shared by the data-transform nodes (change,
// switch, range, rbe, split, join, csv, json, db, exec, file, html):
// dotted paths into a map-typed payload plus the "msg." prefix that
// targets metadata.

// parseJSONOrString returns the decoded JSON value when s parses as
// JSON, otherwise s itself
func ParseJSONOrString(s string) interface{} {
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err == nil {
		return v
	}
	return s
}

// msgPath strips the "msg." prefix that targets message-level
// properties (Metadata), e.g. "msg.statusCode" -> "statusCode".
func MsgPath(field string) (string, bool) {
	rest, ok := strings.CutPrefix(field, "msg.")
	return rest, ok && rest != ""
}

// splitPath splits a dotted field path into non-empty segments
func SplitPath(path string) []string {
	parts := strings.Split(path, ".")
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// setPath sets value at the dotted path inside m, creating nested maps
// as needed
func SetPath(m map[string]interface{}, path string, value interface{}) {
	parts := SplitPath(path)
	if len(parts) == 0 {
		return
	}
	cur := m
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]interface{})
		if !ok {
			next = map[string]interface{}{}
			cur[p] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = value
}

// getPath reads the value at the dotted path inside m
func GetPath(m map[string]interface{}, path string) (interface{}, bool) {
	parts := SplitPath(path)
	if len(parts) == 0 {
		return nil, false
	}
	cur := m
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]interface{})
		if !ok {
			return nil, false
		}
		cur = next
	}
	v, ok := cur[parts[len(parts)-1]]
	return v, ok
}

// deletePath removes the value at the dotted path inside data
func DeletePath(data interface{}, path string) {
	m, ok := data.(map[string]interface{})
	if !ok {
		return
	}
	parts := SplitPath(path)
	if len(parts) == 0 {
		return
	}
	cur := m
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]interface{})
		if !ok {
			return
		}
		cur = next
	}
	delete(cur, parts[len(parts)-1])
}

// GetPathIdx resolves a Node-RED message property path with bracket
// selectors: "uri[0]", "req.query[\"cmd\"]", "a.b[1].c". Dot-separated
// names index maps; "[n]" indexes arrays (or map keys spelled as
// numbers); "[\"k\"]"/"['k']" index map keys containing dots or spaces.
// Paths without brackets behave exactly like GetPath.
func GetPathIdx(m map[string]interface{}, path string) (interface{}, bool) {
	if !strings.ContainsAny(path, "[\"'") {
		return GetPath(m, path)
	}
	cur := m
	segs := splitMsgPath(path)
	for i, seg := range segs {
		// First selector of a segment reads the map key; bracket
		// selectors then descend into the resolved value.
		if seg.name == "" {
			// unreachable for well-formed paths; safety net
			return nil, false
		}
		v, ok := cur[seg.name]
		if !ok {
			return nil, false
		}
		for _, sel := range seg.selectors {
			v, ok = applySelector(v, sel)
			if !ok {
				return nil, false
			}
		}
		if i == len(segs)-1 {
			return v, true
		}
		cur, ok = v.(map[string]interface{})
		if !ok {
			return nil, false
		}
	}
	return nil, false
}

type msgPathSeg struct {
	name      string
	selectors []string // raw bracket contents, quotes stripped for strings
}

// splitMsgPath tokenizes "a.b[0].c[\"d e\"]" into named segments with
// their bracket selectors. Bracket contents keep their raw spelling;
// applySelector interprets numerics as indexes.
func splitMsgPath(path string) []msgPathSeg {
	var segs []msgPathSeg
	i := 0
	for i < len(path) {
		// read name up to '.' or '['
		j := i
		for j < len(path) && path[j] != '.' && path[j] != '[' {
			j++
		}
		seg := msgPathSeg{name: path[i:j]}
		i = j
		// read bracket selectors
		for i < len(path) && path[i] == '[' {
			k := strings.IndexByte(path[i:], ']')
			if k < 0 {
				// unclosed bracket: blank the name so GetPathIdx
				// rejects the path, and stop — i cannot advance
				seg.name = ""
				i = len(path)
				break
			}
			inner := path[i+1 : i+k]
			seg.selectors = append(seg.selectors, strings.Trim(inner, "\"'"))
			i += k + 1
		}
		segs = append(segs, seg)
		if i < len(path) && path[i] == '.' {
			i++
		}
	}
	return segs
}

// applySelector descends one level: on slices the selector must parse as
// a non-negative index; on maps it is used as the literal key (quotes
// already stripped), so both m[0] and m["0"] address key "0".
func applySelector(v interface{}, sel string) (interface{}, bool) {
	switch t := v.(type) {
	case []interface{}:
		if n, err := ToFloat(sel); err == nil {
			idx := int(n)
			if idx >= 0 && idx < len(t) {
				return t[idx], true
			}
		}
		return nil, false
	case map[string]interface{}:
		if out, ok := t[sel]; ok {
			return out, true
		}
		return nil, false
	}
	return nil, false
}

// lookupProperty resolves a simple property path against the payload:
// "payload" → Data; otherwise checks Metadata[key] first, then a dotted
// path inside a map-typed Data.
func LookupProperty(input nodestore.MessageInterface, path string) (interface{}, bool) {
	if input == nil || path == "" {
		return nil, false
	}
	if path == "payload" {
		return input.GetPayload(), true
	}
	if v, ok := input.GetMetadata()[path]; ok {
		return v, true
	}
	current := input.GetPayload()
	for _, key := range strings.Split(path, ".") {
		m, ok := current.(map[string]interface{})
		if !ok {
			return nil, false
		}
		current, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

// LookupMessageProperty resolves the configurable property convention used
// by whole-property transform nodes: "payload" is the root payload, "msg.*"
// reads metadata, "payload.*" reads a nested payload-map path, and any other
// dotted path reads inside a map payload. As a compatibility fallback,
// LookupProperty's direct metadata and payload-path lookup is used for other
// single-segment names.
func LookupMessageProperty(input nodestore.MessageInterface, property string) (interface{}, bool) {
	if input == nil || property == "" {
		return nil, false
	}
	if property == "payload" {
		return input.GetPayload(), true
	}
	if rest, ok := MsgPath(property); ok {
		return GetPath(input.GetMetadata(), rest)
	}
	if rest, ok := strings.CutPrefix(property, "payload."); ok && rest != "" {
		payload, ok := input.GetPayload().(map[string]interface{})
		if !ok {
			return nil, false
		}
		return GetPath(payload, rest)
	}
	return LookupProperty(input, property)
}

// SetMessageProperty writes a value using the same property convention as
// LookupMessageProperty. Nested non-payload properties require a map payload;
// metadata paths are created as needed.
func SetMessageProperty(input nodestore.MessageInterface, property string, value interface{}) error {
	if input == nil || property == "" {
		return fmt.Errorf("message property is required")
	}
	if property == "payload" {
		input.SetPayload(value)
		return nil
	}
	if rest, ok := MsgPath(property); ok {
		metadata := input.GetMetadata()
		if metadata == nil {
			metadata = map[string]interface{}{}
		}
		SetPath(metadata, rest, value)
		input.SetMetadata(metadata)
		return nil
	}
	path := property
	if rest, ok := strings.CutPrefix(property, "payload."); ok && rest != "" {
		path = rest
	}
	payload, ok := input.GetPayload().(map[string]interface{})
	if !ok {
		return fmt.Errorf("message property %q requires a map payload", property)
	}
	SetPath(payload, path, value)
	input.SetPayload(payload)
	return nil
}

// rangeProperty extracts the watched value: "payload" returns the whole
// Data, other paths read a dotted path inside the data map.
func RangeProperty(input nodestore.MessageInterface, property string) (interface{}, bool) {
	if property == "payload" {
		return input.GetPayload(), input.GetPayload() != nil
	}
	if m, ok := input.GetPayload().(map[string]interface{}); ok {
		return GetPath(m, property)
	}
	return nil, false
}
