package nodebase

import nodestore "github.com/dracory/nodestore"

// Canonical typed-input/value-type values shared by node schemas,
// runtime coercion, and flow-constructing code. Node-specific
// extensions (for example inject's timestamp or random payload types)
// belong in their node packages rather than in this shared vocabulary.
const (
	ValueTypeString      = "string"
	ValueTypeNumber      = "number"
	ValueTypeBoolean     = "boolean"
	ValueTypeJSON        = "json"
	ValueTypeMessage     = "message"
	ValueTypeEnvironment = "environment"
	ValueTypeFlow        = ContextScopeFlow
	ValueTypeGlobal      = ContextScopeGlobal
	ValueTypeJSONata     = "jsonata"
	ValueTypeDate        = "date"
	ValueTypeBinary      = "binary"
	ValueTypePayload     = "payload"
	ValueTypeRegex       = "regex"
)

// NormalizeValueType maps legacy Node-RED typed-input abbreviations
// onto the canonical values above. Node-RED import/export boundaries
// use the abbreviated spellings; canonical flow data and runtime
// comparisons use the full words.
func NormalizeValueType(value string) string {
	return nodestore.NodeREDValueTypeToCanonical(value)
}

// NodeREDValueType maps a canonical value type back to Node-RED's
// serialized spelling for export. Values already in Node-RED form (or
// outside the typed-input vocabulary) pass through unchanged.
func NodeREDValueType(value string) string {
	return nodestore.CanonicalValueTypeToNodeRED(value)
}

// Property-scope selectors name where a node property resolves. They are
// a different vocabulary from typed-input value types even though the
// flow/global spellings coincide: Node-RED writes the message scope as
// "msg" and does not treat it as an abbreviation of the typed-input
// value type "msg"/canonical "message".
const (
	PropertyScopeMessage = "msg"
	PropertyScopeFlow    = ContextScopeFlow
	PropertyScopeGlobal  = ContextScopeGlobal
)

// NormalizePropertyScope accepts the transient full-word message spelling
// once produced by the shared value-type normalizer and returns the
// property-scope vocabulary. Unknown values pass through unchanged so
// invalid configuration still fails at validation/deploy time.
func NormalizePropertyScope(value string) string {
	if value == ValueTypeMessage {
		return PropertyScopeMessage
	}
	return value
}
