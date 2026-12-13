package nodebase

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"uuid"

	nodestore "github.com/dracory/nodestore"
)

// Shared helpers used across node implementations and by hosts
// embedding this package's contracts.

// GenerateID returns a fresh unique ID (UUIDv7 — time-ordered, so
// persisted rows sort by creation).
func GenerateID() string {
	return uuid.NewV7().String()
}

// NewID returns a fresh unique ID for workflow elements.
func NewID() string {
	return GenerateID()
}

// StringOf returns v as a string when it is one, "" otherwise.
func StringOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// PayloadBytes normalizes a message payload to bytes for byte-oriented
// consumers: strings are their UTF-8 bytes, []byte passes through unchanged,
// and every other JSON-serializable value is encoded as JSON. A nil payload
// therefore becomes the JSON document "null"; consumers for which nil means
// "missing" must reject it before calling this helper.
func PayloadBytes(data any) ([]byte, error) {
	switch v := data.(type) {
	case string:
		return []byte(v), nil
	case []byte:
		return v, nil
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("payload cannot serialize as JSON: %w", err)
		}
		return raw, nil
	}
}

// ParseLinkList accepts links configured either as a JSON array of node
// ids or as a comma-separated string (the editor's textarea first pass).
func ParseLinkList(v interface{}) []string {
	var links []string
	switch t := v.(type) {
	case string:
		for _, s := range strings.Split(t, ",") {
			if s = strings.TrimSpace(s); s != "" {
				links = append(links, s)
			}
		}
	case []interface{}:
		for _, item := range t {
			if s, ok := item.(string); ok && s != "" {
				links = append(links, s)
			}
		}
	}
	return links
}

// NodeName returns the display name of a workflow node.
func NodeName(node nodestore.NodeInterface) string {
	if name, ok := node.GetData()["name"].(string); ok && name != "" {
		return name
	}
	return node.GetID()
}

// OverflowPolicy selects what happens when a message is offered to a
// node inbox that has reached its configured capacity.
type OverflowPolicy string

const (
	// OverflowBlock parks the message until the node's pending count
	// drops below capacity.
	OverflowBlock OverflowPolicy = "block"
	// OverflowDropNewest discards the incoming message.
	OverflowDropNewest OverflowPolicy = "drop-newest"
	// OverflowDropOldest evicts the node's oldest queued message to
	// make room for the incoming one.
	OverflowDropOldest OverflowPolicy = "drop-oldest"
	// OverflowRouteToCatch discards the incoming message and reports it
	// to in-scope catch nodes as an error event.
	OverflowRouteToCatch OverflowPolicy = "route-to-catch"
)

// ParseOverflowPolicy normalizes a config value into an OverflowPolicy.
func ParseOverflowPolicy(value interface{}) (OverflowPolicy, bool) {
	s, _ := value.(string)
	switch OverflowPolicy(strings.ToLower(strings.TrimSpace(s))) {
	case OverflowBlock:
		return OverflowBlock, true
	case OverflowDropNewest:
		return OverflowDropNewest, true
	case OverflowDropOldest:
		return OverflowDropOldest, true
	case OverflowRouteToCatch:
		return OverflowRouteToCatch, true
	}
	return "", false
}

// messageWithError sets a *string error on a message built via the
// fluent nodestore.NewMessage() chain.
func messageWithError(m nodestore.MessageInterface, err *string) nodestore.MessageInterface {
	if err != nil {
		m.SetError(*err)
	}
	return m
}

// ClonePayload deep-copies a payload for a fan-out branch: Payload is
// copied through the shared durable payload JSON codec (so sibling branches
// can't share maps and []byte values survive as bytes), Metadata is
// deep-copied preserving concrete Go types (url.Values, http.Header,
// nested maps) — sibling branches must never share mutable nested state:
// a node writing msg.req.x on one branch would otherwise race with any
// concurrent reader (run journal, sibling traversal) of the same map.
// A clone is a new message instance: it gets a fresh envelope ID and
// records the producing instance's ID in metadata.parentMsgId.
func ClonePayload(p nodestore.MessageInterface) nodestore.MessageInterface {
	if p == nil {
		return nil
	}
	clone := messageWithError(nodestore.NewMessage().SetID(GenerateID()), p.GetError()).SetTimestamp(p.GetTimestamp())
	if p.GetPayload() != nil {
		raw, err := nodestore.MarshalPayloadJSON(p.GetPayload())
		if err == nil {
			data, err := nodestore.UnmarshalPayloadJSON(raw)
			if err == nil {
				clone.SetPayload(data)
			}
		}
		if clone.GetPayload() == nil {
			clone.SetPayload(p.GetPayload()) // non-JSON data: share rather than drop
		}
	}
	if p.GetMetadata() != nil {
		clone.SetMetadata(DeepCopyMetadata(p.GetMetadata()))
	}
	if p.GetID() != "" {
		if clone.GetMetadata() == nil {
			clone.SetMetadata(map[string]interface{}{})
		}
		clone.GetMetadata()["parentMsgId"] = p.GetID()
	}
	return clone
}

// maxMetadataCopyDepth bounds the metadata deep copy so a pathological
// self-referential value cannot recurse forever.
const maxMetadataCopyDepth = 64

// DeepCopyMetadata returns a deep copy of a message metadata map.
// Containers (maps, slices, arrays, structs' exported fields, pointers,
// interfaces) are copied recursively with their concrete types preserved;
// scalars, []byte, funcs, chans and other opaque values are shared as-is.
func DeepCopyMetadata(in map[string]interface{}) map[string]interface{} {
	if in == nil {
		return nil
	}
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = deepCopyMetadataValue(v, 0)
	}
	return out
}

func deepCopyMetadataValue(v interface{}, depth int) interface{} {
	if v == nil || depth >= maxMetadataCopyDepth {
		return v
	}
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, val := range t {
			out[k] = deepCopyMetadataValue(val, depth+1)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, val := range t {
			out[i] = deepCopyMetadataValue(val, depth+1)
		}
		return out
	case []byte:
		return t
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return v
		}
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			cv := deepCopyMetadataValue(iter.Value().Interface(), depth+1)
			if cv == nil {
				out.SetMapIndex(iter.Key(), reflect.Zero(rv.Type().Elem()))
			} else {
				out.SetMapIndex(iter.Key(), reflect.ValueOf(cv))
			}
		}
		return out.Interface()
	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return v
		}
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			iv := rv.Index(i).Interface()
			cv := deepCopyMetadataValue(iv, depth+1)
			if cv == nil {
				out.Index(i).Set(reflect.Zero(rv.Type().Elem()))
			} else {
				out.Index(i).Set(reflect.ValueOf(cv))
			}
		}
		return out.Interface()
	case reflect.Array:
		out := reflect.New(rv.Type()).Elem()
		for i := 0; i < rv.Len(); i++ {
			iv := rv.Index(i).Interface()
			cv := deepCopyMetadataValue(iv, depth+1)
			if cv == nil {
				out.Index(i).Set(reflect.Zero(rv.Type().Elem()))
			} else {
				out.Index(i).Set(reflect.ValueOf(cv))
			}
		}
		return out.Interface()
	case reflect.Struct:
		out := reflect.New(rv.Type()).Elem()
		out.Set(rv) // unexported fields stay shallow: reflect cannot read or write them
		for i := 0; i < rv.NumField(); i++ {
			ft := rv.Type().Field(i)
			if !ft.IsExported() {
				continue
			}
			cv := deepCopyMetadataValue(rv.Field(i).Interface(), depth+1)
			if cv == nil {
				out.Field(i).Set(reflect.Zero(ft.Type))
			} else {
				out.Field(i).Set(reflect.ValueOf(cv))
			}
		}
		return out.Interface()
	case reflect.Ptr, reflect.Interface:
		if rv.IsNil() {
			return v
		}
		cv := deepCopyMetadataValue(rv.Elem().Interface(), depth+1)
		if cv == nil {
			return v
		}
		cp := reflect.New(rv.Type().Elem())
		if cp.Elem().Type() == reflect.TypeOf(cv) {
			cp.Elem().Set(reflect.ValueOf(cv))
			return cp.Interface()
		}
		return v
	}
	return v
}

// cloneMetadata deep-copies a payload's metadata so the delayed
// timer's payload doesn't share the (later mutated) map.
func CloneMetadata(input nodestore.MessageInterface) map[string]interface{} {
	if input == nil {
		return map[string]interface{}{}
	}
	if md := DeepCopyMetadata(input.GetMetadata()); md != nil {
		return md
	}
	return map[string]interface{}{}
}
