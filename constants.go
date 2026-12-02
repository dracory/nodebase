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
