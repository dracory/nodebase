package nodebase

// Node-RED typed-input/value-type wire values shared by node schemas,
// import translators, and runtime coercion. The values are wire
// compatibility tokens, so "str" and "num" must remain abbreviated
// exactly as Node-RED serializes them; the Go identifiers use the
// full words for readability. Node-specific extensions (for example
// inject's timestamp or random payload types) belong in their node
// packages rather than in this shared vocabulary.
const (
	ValueTypeString      = "str"
	ValueTypeNumber      = "num"
	ValueTypeBoolean     = "bool"
	ValueTypeJSON        = "json"
	ValueTypeMessage     = "msg"
	ValueTypeEnvironment = "env"
	ValueTypeFlow        = ContextScopeFlow
	ValueTypeGlobal      = ContextScopeGlobal
	ValueTypeJSONata     = "jsonata"
	ValueTypeDate        = "date"
	ValueTypeBinary      = "bin"
	ValueTypePayload     = "payload"
	ValueTypeRegex       = "re"
)
