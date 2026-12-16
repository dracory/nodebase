// Package switchnode contains the switch node implementation.
package switchnode

import (
	"context"
	_ "embed"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

//go:embed editor.html
var editorHTML string

// switchValueTypes is the switch-node subset of the shared Node-RED
// typed-input vocabulary exposed for comparison values in the schema.
var switchValueTypes = []string{
	nodebase.ValueTypeString,
	nodebase.ValueTypeNumber,
	nodebase.ValueTypeBoolean,
	nodebase.ValueTypeJSON,
	nodebase.ValueTypeMessage,
	nodebase.ValueTypeEnvironment,
	nodebase.ValueTypeFlow,
	nodebase.ValueTypeGlobal,
}

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := new(SwitchConfig)
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	// Imported Node-RED flows carry rules in upstream shape
	// ({t:"eq",p:"payload",pt:"msg",v:"1",vt:"num"}) — translate
	// the ops we support; anything else fails loud at deploy.
	if err := translateNRRules(n, c); err != nil {
		return nil, err
	}
	return NewSwitchNode(n, c, e), nil
}

// nrRuleOps maps Node-RED rule type codes onto native ops. "else",
// "true"/"false" and "jsonata_exp" get bespoke translation below.
var nrRuleOps = map[string]string{
	"eq": "eq", "neq": "neq", "lt": "lt", "lte": "lte",
	"gt": "gt", "gte": "gte", "cont": "contains",
	"regex": "regex", "empty": "empty", "nempty": "nempty",
	"istype": "istype", "null": "null", "nnull": "nnull",
	"btwn": "btwn", "hask": "hask",
	"head": "head", "tail": "tail", "index": "index",
}

// translateNRRules rewrites c.Rules in place when they arrived in the
// upstream Node-RED serialization ({t,p,pt,v,vt} keys rather than
// {property,op,value}). An "else" rule sets the otherwise port. Rules
// referencing flow/global context or unsupported types error out.
func translateNRRules(n nodestore.NodeInterface, c *SwitchConfig) error {
	raw, ok := n.GetData()["rules"].([]interface{})
	if !ok {
		return nil
	}
	// Node-level property/propertyType are the defaults for rules that
	// do not carry their own p/pt — upstream serializes the property
	// type selector once on the node ("msg"/"flow"/"global"/"jsonata").
	nodeProp, _ := n.GetData()["property"].(string)
	propType, _ := n.GetData()["propertyType"].(string)
	propType = nodebase.NormalizePropertyScope(propType)
	translated := make([]nodebase.SwitchRule, 0, len(raw))
	for i, r := range raw {
		m, ok := r.(map[string]interface{})
		if !ok {
			continue
		}
		if _, hasOp := m["op"]; hasOp {
			continue // already native shape
		}
		t, _ := m["t"].(string)
		if t == "" {
			continue
		}
		if t == "else" {
			c.Otherwise = true
			continue
		}
		p, _ := m["p"].(string)
		if p == "" {
			p = nodeProp
		}
		if t == "true" || t == "false" {
			propType := propType
			if pt, _ := m["pt"].(string); pt != "" {
				propType = nodebase.NormalizePropertyScope(pt)
			}
			switch {
			case propType == nodebase.PropertyScopeFlow || propType == nodebase.PropertyScopeGlobal:
				translated = append(translated, nodebase.SwitchRule{Property: p, PropertyType: propType, Op: "eq", Value: t, ValueType: nodebase.ValueTypeBoolean})
			case propType == nodebase.ValueTypeJSONata:
				if err := nodebase.CompileJSONata(p); err != nil {
					return fmt.Errorf("switch: rule %d jsonata property %q does not compile: %w", i, p, err)
				}
				translated = append(translated, nodebase.SwitchRule{Property: p, PropertyType: nodebase.ValueTypeJSONata, Op: "eq", Value: t, ValueType: nodebase.ValueTypeBoolean})
			default:
				translated = append(translated, nodebase.SwitchRule{Property: nrSwitchPath(p), Op: "eq", Value: t, ValueType: nodebase.ValueTypeBoolean})
			}
			continue
		}
		if t == "jsonata_exp" {
			// The rule value is a JSONata expression evaluated against
			// the message — it matches iff the result is exactly true
			// (Node-RED's jsonata_exp operator).
			v, _ := m["v"].(string)
			if err := nodebase.CompileJSONata(v); err != nil {
				return fmt.Errorf("switch: rule %d jsonata expression %q does not compile: %w", i, v, err)
			}
			translated = append(translated, nodebase.SwitchRule{Op: "jsonata_exp", Value: v, ValueType: nodebase.ValueTypeJSONata})
			continue
		}
		op, supported := nrRuleOps[t]
		if !supported {
			return fmt.Errorf("switch: rule %d uses Node-RED type %q which has no equivalent op", i, t)
		}
		// The property defaults to the node-level "property" when the
		// rule does not carry its own — upstream serializes context
		// reads as node-level propertyType:"flow"/"global".
		pt, _ := m["pt"].(string)
		pt = nodebase.NormalizePropertyScope(pt)
		if pt == "" {
			pt = propType
		}
		if pt == "" {
			pt = nodebase.PropertyScopeMessage
		}
		var propType2 string
		switch pt {
		case nodebase.PropertyScopeMessage:
			p = nrSwitchPath(p)
		case nodebase.PropertyScopeFlow, nodebase.PropertyScopeGlobal:
			propType2 = pt // Property stays the raw context key
		case nodebase.ValueTypeJSONata:
			if err := nodebase.CompileJSONata(p); err != nil {
				return fmt.Errorf("switch: rule %d jsonata property %q does not compile: %w", i, p, err)
			}
			propType2 = nodebase.ValueTypeJSONata // Property stays the raw expression
		default:
			return fmt.Errorf("switch: rule %d reads %s context — not supported", i, pt)
		}
		v, _ := m["v"].(string)
		vt, _ := m["vt"].(string)
		vt = nodebase.NormalizeValueType(vt)
		if op == "istype" {
			// istype serializes the expected type name into both v
			// and vt ("string", "number", …) — vt is not a typedInput
			// selector here, so it is not validated against the value
			// type whitelist.
			vt = ""
		}
		switch vt {
		case "", nodebase.ValueTypeString, nodebase.ValueTypeNumber, nodebase.ValueTypeBoolean, nodebase.ValueTypeJSON, nodebase.ValueTypeMessage, nodebase.ValueTypeEnvironment, nodebase.ValueTypeFlow, nodebase.ValueTypeGlobal, nodebase.ValueTypeJSONata:
		default:
			return fmt.Errorf("switch: rule %d uses Node-RED value type %q — not supported", i, vt)
		}
		// Range ops carry a second typed value (upstream v2/vt2).
		v2, _ := m["v2"].(string)
		vt2, _ := m["vt2"].(string)
		vt2 = nodebase.NormalizeValueType(vt2)
		switch vt2 {
		case "", nodebase.ValueTypeString, nodebase.ValueTypeNumber, nodebase.ValueTypeBoolean, nodebase.ValueTypeJSON, nodebase.ValueTypeMessage, nodebase.ValueTypeEnvironment, nodebase.ValueTypeFlow, nodebase.ValueTypeGlobal, nodebase.ValueTypeJSONata:
		default:
			return fmt.Errorf("switch: rule %d uses Node-RED value2 type %q — not supported", i, vt2)
		}
		translated = append(translated, nodebase.SwitchRule{
			Property: p, PropertyType: propType2, Op: op,
			Value: v, ValueType: vt, Value2: v2, Value2Type: vt2,
		})
	}
	if len(translated) > 0 {
		c.Rules = translated
	}
	return nil
}

// nrSwitchPath maps a Node-RED rule property path: msg.payload maps to
// the payload itself (""), msg.payload.x strips the prefix, anything
// else (msg.topic, …) resolves via the metadata fallback in
// EvalSwitchRule.
func nrSwitchPath(p string) string {
	if p == "payload" {
		return ""
	}
	return strings.TrimPrefix(p, "payload.")
}

// init registers the switch node with the core set.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        "switch",
			Name:        "Switch",
			Description: "Routes the message to one of several outputs based on rules",
			Icon:        "code-branch",
			Category:    "Flow Control",
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
}

// schema is the JSON schema the editor serves for the switch node.
// The layout mirrors Node-RED's switch edit dialog: one node-level
// property typed-input on top, then the ordered rule rows (operator +
// comparison values only — every rule evaluates the same property),
// then the evaluation mode and the sequence-repair flag. The legacy
// "otherwise" boolean stays in the runtime config for backward
// compatibility but is no longer in the form: Node-RED models the
// catch-all as a rule row with the "otherwise" operator (op "else").
var schema = map[string]interface{}{
	"type": "object",
	"properties": map[string]interface{}{
		"property": map[string]interface{}{
			"type":            "string",
			"title":           "Property",
			"format":          "typedinput",
			"typeField":       "propertyType",
			"typedInputTypes": []string{"message", "flow", "global", "jsonata"},
			"default":         "payload",
			"defaultType":     "message",
			"order":           1,
			"description":     "The value every rule evaluates — a dotted path into the message (msg.), flow or global context, or a JSONata expression",
		},
		"rules": map[string]interface{}{
			"type":          "array",
			"title":         "Rules",
			"description":   "Ordered list of rules; rule i routes to output_{i+1}. Rules without their own property evaluate the node-level property above.",
			"order":         2,
			"rowIndexBadge": true,
			"items": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"op": map[string]interface{}{
						"type":    "string",
						"default": "eq",
						// Node-RED operator order and labels.
						"options": []map[string]interface{}{
							{"value": "eq", "title": "=="},
							{"value": "neq", "title": "!="},
							{"value": "lt", "title": "<"},
							{"value": "lte", "title": "<="},
							{"value": "gt", "title": ">"},
							{"value": "gte", "title": ">="},
							{"value": "btwn", "title": "between"},
							{"value": "contains", "title": "contains"},
							{"value": "regex", "title": "matches regex"},
							{"value": "true", "title": "is true"},
							{"value": "false", "title": "is false"},
							{"value": "null", "title": "is null"},
							{"value": "nnull", "title": "is not null"},
							{"value": "empty", "title": "is empty"},
							{"value": "nempty", "title": "is not empty"},
							{"value": "istype", "title": "is of type"},
							{"value": "hask", "title": "has key"},
							{"value": "head", "title": "head"},
							{"value": "tail", "title": "tail"},
							{"value": "index", "title": "index within"},
							{"value": "jsonata_exp", "title": "JSONata expression"},
							{"value": "else", "title": "otherwise"},
						},
					},
					"value": map[string]interface{}{
						"type":            "string",
						"title":           "Value",
						"format":          "typedinput",
						"typeField":       "valueType",
						"typedInputTypes": switchValueTypes,
						// Value-less ops take no comparison value.
						"hideWhen": map[string]interface{}{
							"key": "op",
							"in":  []string{"true", "false", "null", "nnull", "empty", "nempty", "else"},
						},
					},
					"value2": map[string]interface{}{
						"type":            "string",
						"title":           "And",
						"format":          "typedinput",
						"typeField":       "value2Type",
						"typedInputTypes": switchValueTypes,
						// Second range bound — only the range ops use it.
						"showWhen": map[string]interface{}{
							"key": "op",
							"in":  []string{"btwn", "index"},
						},
					},
				},
			},
		},
		"mode": map[string]interface{}{
			"type":  "string",
			"title": "Mode",
			"options": []map[string]interface{}{
				{"value": "all", "title": "checking all rules"},
				{"value": "first", "title": "stopping after first match"},
			},
			"default":     "first",
			"order":       3,
			"description": "checking all rules: route to every matching output; stopping after first match: route to the first matching output only",
		},
		"repair": map[string]interface{}{
			"type":        "boolean",
			"title":       "recreate message sequences",
			"default":     false,
			"order":       4,
			"description": "Buffer a split message sequence until complete, then re-emit each output's subset with repaired parts indexes",
		},
	},
}

// SwitchConfig holds configuration for the switch node
type SwitchConfig struct {
	Rules []nodebase.SwitchRule `json:"rules"`
	// Property is the node-level subject every rule evaluates (Node-RED
	// parity: the dialog edits one property, not one per rule). Rules
	// with an empty property inherit it in NewSwitchNode.
	Property     string `json:"property"`
	PropertyType string `json:"propertyType"`
	Mode         string `json:"mode"` // first | all (default "first")
	// Otherwise adds a dedicated port after the last rule output; a
	// message matching no rule is routed there (Node-RED "otherwise").
	Otherwise bool `json:"otherwise"`
	// CheckAll is Node-RED's serialized evaluate-all flag ("true"/
	// "false") — used when Mode is unset
	CheckAll string `json:"checkall"`
	// Repair is Node-RED's sequence-repair flag: a parts sequence is
	// buffered until complete, then each output's surviving subset is
	// re-emitted with parts.index/count rewritten
	Repair bool `json:"repair"`
}

// SwitchNode routes the message to one of several output ports based on
// rules evaluated against the payload — the Node-RED switch equivalent.
// The node itself is a pass-through; routing happens via SelectPorts.
type SwitchNode struct {
	*nodebase.BaseNode
	config     *SwitchConfig
	host       nodebase.NodeHost
	workflowID string
}

// NewSwitchNode creates a new switch node. host is optional — without
// it, rules reading flow/global context or env vars simply miss.
func NewSwitchNode(node nodestore.NodeInterface, config *SwitchConfig, host ...nodebase.NodeHost) *SwitchNode {
	for i := range config.Rules {
		// Node-RED parity: rules evaluate the node-level property.
		// A rule with an empty property inherits it (with its scope);
		// rules that carry their own keep them untouched.
		if config.Rules[i].Property == "" && config.Property != "" {
			config.Rules[i].Property = config.Property
			if config.Rules[i].PropertyType == "" {
				config.Rules[i].PropertyType = config.PropertyType
			}
		}
		config.Rules[i].PropertyType = nodebase.NormalizePropertyScope(config.Rules[i].PropertyType)
		config.Rules[i].ValueType = nodebase.NormalizeValueType(config.Rules[i].ValueType)
		config.Rules[i].Value2Type = nodebase.NormalizeValueType(config.Rules[i].Value2Type)
	}
	s := &SwitchNode{
		BaseNode:   nodebase.NewBaseNode(node),
		config:     config,
		workflowID: node.GetWorkflowID(),
	}
	if len(host) > 0 {
		s.host = host[0]
	}
	return s
}

// Execute passes the input through unchanged — routing is done by the
// host via SelectPorts. With repair enabled and a parts sequence, the
// message is buffered until the sequence completes, then each output's
// subset is re-emitted with repaired parts and this message dropped.
func (n *SwitchNode) Execute(ctx context.Context, input nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if !n.config.Repair {
		return input, nil
	}
	parts, ok := input.GetMetadata()["parts"].(map[string]interface{})
	if !ok || parts["id"] == nil {
		return input, nil // not a sequence — repair does nothing
	}
	id, _ := parts["id"].(string)
	count := 0
	if c, err := nodebase.ToFloat(parts["count"]); err == nil {
		count = int(c)
	}
	if count <= 0 {
		return input, nil
	}

	state := n.repairState()
	state.mu.Lock()
	group := append(state.groups[id], queuedMsg{msg: input, ports: n.matchPorts(input), index: partsIndex(parts)})
	if len(group) < count {
		state.groups[id] = group
		state.mu.Unlock()
		return nil, nil // keep buffering — drop this message
	}
	delete(state.groups, id)
	state.mu.Unlock()

	n.emitRepaired(group)
	return nil, nil
}

// queuedMsg is one buffered sequence member plus its matched ports and
// original parts.index.
type queuedMsg struct {
	msg   nodestore.MessageInterface
	ports []string
	index int
}

// repairGroups is the per-node buffered repair state.
type repairGroups struct {
	mu     sync.Mutex
	groups map[string][]queuedMsg
}

// partsIndex reads parts.index from a parts map (0 if absent).
func partsIndex(parts map[string]interface{}) int {
	if f, err := nodebase.ToFloat(parts["index"]); err == nil {
		return int(f)
	}
	return 0
}

// emitRepaired replays each output's surviving subsequence through the
// matching port's edges in parts order, rewriting parts.index/count so
// a downstream join sees a complete sequence (Node-RED repair).
func (n *SwitchNode) emitRepaired(group []queuedMsg) {
	sort.SliceStable(group, func(i, j int) bool { return group[i].index < group[j].index })
	workflow, _ := nodebase.ExecutionWorkflow(n.host, n.workflowID)
	ctx := n.host.RunContext(n.workflowID)
	if workflow == nil {
		return
	}
	go func() {
		portCount := len(n.config.Rules)
		if n.config.Otherwise {
			portCount++
		}
		for port := 1; port <= portCount; port++ {
			key := fmt.Sprintf("output_%d", port)
			var subset []nodestore.MessageInterface
			for _, q := range group {
				for _, p := range q.ports {
					if p == key {
						subset = append(subset, q.msg)
						break
					}
				}
			}
			for i, msg := range subset {
				em := nodebase.ClonePayload(msg)
				if em == nil {
					continue
				}
				if em.GetMetadata() == nil {
					em.SetMetadata(map[string]interface{}{})
				}
				srcParts, _ := em.GetMetadata()["parts"].(map[string]interface{})
				parts := make(map[string]interface{}, len(srcParts)+2)
				for k, v := range srcParts {
					parts[k] = v
				}
				em.GetMetadata()["parts"] = parts
				parts["index"] = i
				parts["count"] = len(subset)
				n.host.ExecuteDownstream(ctx, n.workflowID, n.GetID(), workflow, em, []string{key})
			}
		}
	}()
}

// repairState returns (creating if needed) the per-node repair buffer.
func (n *SwitchNode) repairState() *repairGroups {
	return n.host.GetOrCreateNodeState(n.workflowID, n.GetID(), func() interface{} {
		return &repairGroups{groups: map[string][]queuedMsg{}}
	}).(*repairGroups)
}

// switchOperators is the accepted op set (mirrors the schema enum).
var switchOperators = map[string]bool{
	"eq": true, "neq": true, "gt": true, "lt": true,
	"lte": true, "gte": true, "contains": true, "empty": true,
	"nempty": true, "regex": true, "istype": true,
	"true": true, "false": true, "null": true, "nnull": true,
	"else": true, "btwn": true, "hask": true,
	"head": true, "tail": true, "index": true,
	"jsonata_exp": true,
}

// Validate rejects bad rule configuration at deploy time (project
// policy: unsupported features fail loudly, not silently at message
// time).
func (n *SwitchNode) Validate() error {
	if err := n.BaseNode.Validate(); err != nil {
		return err
	}
	if n.config.Mode != "" && n.config.Mode != "first" && n.config.Mode != "all" {
		return fmt.Errorf("switch: invalid mode %q", n.config.Mode)
	}
	for i, rule := range n.config.Rules {
		if !switchOperators[rule.Op] {
			return fmt.Errorf("switch: rule %d has unknown op %q", i, rule.Op)
		}
		if rule.PropertyType == nodebase.ValueTypeJSONata {
			if err := nodebase.CompileJSONata(rule.Property); err != nil {
				return fmt.Errorf("switch: rule %d jsonata property %q does not compile: %w", i, rule.Property, err)
			}
		}
		if rule.Op == "jsonata_exp" {
			if err := nodebase.CompileJSONata(rule.Value); err != nil {
				return fmt.Errorf("switch: rule %d jsonata expression %q does not compile: %w", i, rule.Value, err)
			}
		}
		if rule.Op == "regex" {
			p := strings.TrimPrefix(strings.TrimSuffix(rule.Value, "/"), "/")
			if _, err := regexp.Compile(p); err != nil {
				return fmt.Errorf("switch: rule %d has invalid regex %q: %w", i, rule.Value, err)
			}
		}
	}
	return nil
}

// SelectPorts evaluates the configured rules in order against the input
// payload and returns the matching output port keys. "first" mode stops
// at the first match; "all" returns every matching port. No match returns
// an empty slice — the message dies at this node.
func (n *SwitchNode) SelectPorts(input, output nodestore.MessageInterface) []string {
	return n.matchPorts(input)
}

// matchPorts evaluates the configured rules in order against the input
// payload and returns the matching output port keys.
func (n *SwitchNode) matchPorts(input nodestore.MessageInterface) []string {
	var ports []string
	var elsePorts []string
	rc := &nodebase.RuleContext{Host: n.host, WorkflowID: n.workflowID, NodeID: n.ID()}
	for i, rule := range n.config.Rules {
		// An "else" rule is a catch-all: it only claims the message
		// when no ordinary rule matched, so it is set aside here and
		// applied after the loop.
		if rule.Op == "else" {
			elsePorts = append(elsePorts, fmt.Sprintf("output_%d", i+1))
			continue
		}
		if nodebase.EvalSwitchRuleCtx(rule, input, rc) {
			ports = append(ports, fmt.Sprintf("output_%d", i+1))
			if n.mode() == "first" {
				break
			}
		}
	}
	if ports == nil && elsePorts != nil {
		return elsePorts
	}
	if ports == nil {
		// No rule matched: the optional "otherwise" port sits right
		// after the last rule output (Node-RED otherwise handling).
		if n.config.Otherwise {
			return []string{fmt.Sprintf("output_%d", len(n.config.Rules)+1)}
		}
		return []string{}
	}
	return ports
}

// mode returns the configured evaluation mode, defaulting to "first".
// Node-RED's serialized "checkall" maps here: "true" → all, "false" →
// first (used when the native mode field is unset).
func (n *SwitchNode) mode() string {
	if n.config.Mode == "all" || n.config.Mode == "first" {
		return n.config.Mode
	}
	if n.config.CheckAll == "true" {
		return "all"
	}
	return "first"
}
