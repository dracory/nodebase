package nodebase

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
	switch value {
	case "str":
		return ValueTypeString
	case "num":
		return ValueTypeNumber
	case "bool":
		return ValueTypeBoolean
	case "msg":
		return ValueTypeMessage
	case "env":
		return ValueTypeEnvironment
	case "bin":
		return ValueTypeBinary
	case "re":
		return ValueTypeRegex
	default:
		return value
	}
}

// NodeREDValueType maps a canonical value type back to Node-RED's
// serialized spelling for export. Values already in Node-RED form (or
// outside the typed-input vocabulary) pass through unchanged.
func NodeREDValueType(value string) string {
	switch value {
	case ValueTypeString:
		return "str"
	case ValueTypeNumber:
		return "num"
	case ValueTypeBoolean:
		return "bool"
	case ValueTypeMessage:
		return "msg"
	case ValueTypeEnvironment:
		return "env"
	case ValueTypeBinary:
		return "bin"
	case ValueTypeRegex:
		return "re"
	default:
		return value
	}
}
