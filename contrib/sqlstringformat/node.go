package sqlstringformat

import (
	"context"
	_ "embed"
	"strings"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

//go:embed editor.html
var editorHTML string

// init registers the sqlstring-format node — the Go port of
// node-red-contrib-sqlstring used by the legacy Kuikie flows.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        "sqlstring-format",
			Name:        "SQL String Format",
			Description: "Formats a SQL query string with values taken from message properties (port of node-red-contrib-sqlstring)",
			Icon:        "database",
			Category:    "function",
			Set:         "contrib",
			Schema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query": map[string]interface{}{
						"type":        "string",
						"format":      "code",
						"codeMode":    "sql",
						"title":       "Query",
						"description": "SQL query with ? placeholders",
					},
					"vars": map[string]interface{}{
						"type":        "string",
						"title":       "Vars",
						"description": "Comma-separated msg property paths supplying the placeholder values",
					},
					"outField": map[string]interface{}{
						"type":        "string",
						"title":       "Result to",
						"description": "Message property that receives the formatted query (default topic)",
						"default":     "topic",
					},
				},
			},
			EditorHTML: editorHTML,
		},
		Factory: factory,
	})
}

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := new(Config)
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	return NewNode(n, c), nil
}

// Config mirrors the contrib node's configuration keys.
type Config struct {
	Query    string `json:"query"`
	Vars     string `json:"vars"`
	OutField string `json:"outField"`
}

// Node formats the configured query with values resolved from the
// incoming message and stores the result on the configured field.
type Node struct {
	*nodebase.BaseNode
	config *Config
}

// NewNode creates the executor.
func NewNode(node nodestore.NodeInterface, config *Config) *Node {
	return &Node{BaseNode: nodebase.NewBaseNode(node), config: config}
}

// Validate requires a query; vars and outField have contrib defaults.
func (n *Node) Validate() error {
	if n.config.Query == "" {
		return errMissingQuery
	}
	return nil
}

var errMissingQuery = &configError{"sqlstring-format: query is required"}

type configError struct{ msg string }

func (e *configError) Error() string { return e.msg }

// Execute resolves each configured msg property path, formats the
// query, and writes the result to msg.<outField>.
func (n *Node) Execute(ctx context.Context, input nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if input == nil {
		return nil, errNilMessage
	}
	view := messageView(input)
	values := make([]any, 0, 8)
	for _, v := range splitVars(n.config.Vars) {
		values = append(values, resolvePath(view, v))
	}
	outField := n.config.OutField
	if outField == "" {
		outField = "topic"
	}
	result := formatQuery(n.config.Query, values)
	if outField == "payload" {
		return input.SetPayload(result), nil
	}
	meta := input.GetMetadata()
	if meta == nil {
		meta = map[string]any{}
		input.SetMetadata(meta)
	}
	meta[outField] = result
	return input, nil
}

var errNilMessage = &configError{"sqlstring-format: nil input message"}

// messageView builds the eval("msg.") view: metadata keys plus the
// payload under "payload" — the same shape function nodes see.
func messageView(msg nodestore.MessageInterface) map[string]any {
	view := map[string]any{}
	for k, v := range msg.GetMetadata() {
		view[k] = v
	}
	view["payload"] = msg.GetPayload()
	return view
}

// splitVars mirrors config.vars.split(",").map(trim).filter(non-empty).
func splitVars(vars string) []string {
	var out []string
	for _, v := range strings.Split(vars, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// resolvePath walks a dotted msg property path ("payload.foo.bar");
// missing segments resolve to nil like JS undefined → SQL NULL.
func resolvePath(view map[string]any, path string) any {
	cur := any(view)
	for _, seg := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = m[seg]
		if !ok {
			return nil
		}
	}
	return cur
}
