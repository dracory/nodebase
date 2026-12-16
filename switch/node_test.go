package switchnode

// Pack-local unit tests for the switch node — port routing modes and
// deploy-time validation.

import (
	"context"
	"testing"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

func newNode(cfg *SwitchConfig) *SwitchNode {
	return NewSwitchNode(nodestore.NewNode("s1", "switch"), cfg)
}

func msg(payload interface{}) nodestore.MessageInterface {
	return nodestore.NewMessage().SetPayload(payload)
}

func TestSwitchFirstMatch(t *testing.T) {
	n := newNode(&SwitchConfig{Rules: []nodebase.SwitchRule{
		{Property: "v", Op: "gt", Value: "5"},
		{Property: "v", Op: "gt", Value: "1"},
	}})
	out, err := n.Execute(context.Background(), msg(map[string]interface{}{"v": 9.0}))
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	ports := n.SelectPorts(out, out)
	if len(ports) != 1 || ports[0] != "output_1" {
		t.Fatalf("first mode should stop at first match: %v", ports)
	}
}

func TestSwitchAllMatches(t *testing.T) {
	n := newNode(&SwitchConfig{Mode: "all", Rules: []nodebase.SwitchRule{
		{Property: "v", Op: "gt", Value: "5"},
		{Property: "v", Op: "gt", Value: "1"},
		{Property: "v", Op: "eq", Value: "999"},
	}})
	ports := n.SelectPorts(msg(map[string]interface{}{"v": 9.0}), nil)
	if len(ports) != 2 || ports[0] != "output_1" || ports[1] != "output_2" {
		t.Fatalf("all mode wrong: %v", ports)
	}
}

func TestSwitchNoMatch(t *testing.T) {
	n := newNode(&SwitchConfig{Rules: []nodebase.SwitchRule{
		{Property: "v", Op: "eq", Value: "1"},
	}})
	if ports := n.SelectPorts(msg(map[string]interface{}{"v": 2.0}), nil); len(ports) != 0 {
		t.Fatalf("no match should yield empty ports: %v", ports)
	}
}

func TestSwitchOtherwise(t *testing.T) {
	n := newNode(&SwitchConfig{Otherwise: true, Rules: []nodebase.SwitchRule{
		{Property: "v", Op: "eq", Value: "1"},
		{Property: "v", Op: "eq", Value: "2"},
	}})
	ports := n.SelectPorts(msg(map[string]interface{}{"v": 99.0}), nil)
	if len(ports) != 1 || ports[0] != "output_3" {
		t.Fatalf("otherwise port wrong: %v", ports)
	}
}

// TestSwitchElse covers the rule-level "else" catch-all: the else
// port claims the message only when no ordinary rule matched.
func TestSwitchElse(t *testing.T) {
	n := newNode(&SwitchConfig{Rules: []nodebase.SwitchRule{
		{Property: "v", Op: "eq", Value: "1"},
		{Op: "else"},
	}})
	if ports := n.SelectPorts(msg(map[string]interface{}{"v": 1.0}), nil); len(ports) != 1 || ports[0] != "output_1" {
		t.Fatalf("matching rule should win over else: %v", ports)
	}
	if ports := n.SelectPorts(msg(map[string]interface{}{"v": 9.0}), nil); len(ports) != 1 || ports[0] != "output_2" {
		t.Fatalf("else should catch unmatched messages: %v", ports)
	}
	// "all" mode: else still yields only when nothing else matched.
	all := newNode(&SwitchConfig{Mode: "all", Rules: []nodebase.SwitchRule{
		{Op: "else"},
		{Property: "v", Op: "gt", Value: "5"},
	}})
	if ports := all.SelectPorts(msg(map[string]interface{}{"v": 9.0}), nil); len(ports) != 1 || ports[0] != "output_2" {
		t.Fatalf("all mode: else must not shadow a match: %v", ports)
	}
	if ports := all.SelectPorts(msg(map[string]interface{}{"v": 1.0}), nil); len(ports) != 1 || ports[0] != "output_1" {
		t.Fatalf("all mode: else should catch unmatched: %v", ports)
	}
}

// TestTranslateNRRulesBtwn checks a Node-RED "btwn" rule maps v2/vt2
// onto the native Value2/Value2Type pair.
func TestTranslateNRRulesBtwn(t *testing.T) {
	n := nodestore.NewNode("n1", "switch")
	n.SetData(map[string]interface{}{
		"property":     "payload",
		"propertyType": "msg",
		"rules": []interface{}{
			map[string]interface{}{"t": "btwn", "v": "1", "vt": "num", "v2": "9", "vt2": "num"},
			map[string]interface{}{"t": "else"},
		},
	})
	c := &SwitchConfig{}
	if err := translateNRRules(n, c); err != nil {
		t.Fatalf("translate failed: %v", err)
	}
	if !c.Otherwise {
		t.Fatal("else rule should set the otherwise port")
	}
	if len(c.Rules) != 1 {
		t.Fatalf("expected 1 translated rule, got %d", len(c.Rules))
	}
	r := c.Rules[0]
	if r.Op != "btwn" || r.Value != "1" || r.ValueType != nodebase.ValueTypeNumber || r.Value2 != "9" || r.Value2Type != nodebase.ValueTypeNumber {
		t.Fatalf("translated btwn rule wrong: %+v", r)
	}
}

func TestSwitchValidate(t *testing.T) {
	good := newNode(&SwitchConfig{Mode: "all", Rules: []nodebase.SwitchRule{
		{Property: "v", Op: "regex", Value: "^a+$"},
	}})
	if err := good.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	cases := []*SwitchConfig{
		{Mode: "bogus"},
		{Rules: []nodebase.SwitchRule{{Property: "v", Op: "bogus"}}},
		{Rules: []nodebase.SwitchRule{{Property: "v", Op: "regex", Value: "([bad"}}},
	}
	for i, cfg := range cases {
		if err := newNode(cfg).Validate(); err == nil {
			t.Fatalf("case %d: invalid config accepted", i)
		}
	}
}

// TestTranslateNRRulesJSONataExp checks a Node-RED "jsonata_exp" rule
// decodes into the native op carrying the raw expression, and that it
// routes on the expression's boolean result (=== true per Node-RED).
func TestTranslateNRRulesJSONataExp(t *testing.T) {
	n := nodestore.NewNode("n1", "switch")
	n.SetData(map[string]interface{}{
		"property":     "payload",
		"propertyType": "msg",
		"rules": []interface{}{
			map[string]interface{}{"t": "jsonata_exp", "v": "(payload % 2) = 0", "vt": "jsonata"},
			map[string]interface{}{"t": "jsonata_exp", "v": "(payload % 2) = 1", "vt": "jsonata"},
		},
	})
	c := &SwitchConfig{}
	if err := translateNRRules(n, c); err != nil {
		t.Fatalf("translate failed: %v", err)
	}
	if len(c.Rules) != 2 || c.Rules[0].Op != "jsonata_exp" || c.Rules[0].Value != "(payload % 2) = 0" {
		t.Fatalf("translated rules wrong: %+v", c.Rules)
	}
	node := NewSwitchNode(n, c)
	if ports := node.SelectPorts(msg(8.0), nil); len(ports) != 1 || ports[0] != "output_1" {
		t.Fatalf("even payload should route output_1: %v", ports)
	}
	if ports := node.SelectPorts(msg(7.0), nil); len(ports) != 1 || ports[0] != "output_2" {
		t.Fatalf("odd payload should route output_2: %v", ports)
	}
	// A non-boolean expression result never matches (=== true).
	c2 := &SwitchConfig{Rules: []nodebase.SwitchRule{
		{Op: "jsonata_exp", Value: `"truthy string"`, ValueType: "jsonata"},
	}}
	if ports := NewSwitchNode(n, c2).SelectPorts(msg(nil), nil); len(ports) != 0 {
		t.Fatalf("non-boolean result must not match: %v", ports)
	}
}

// TestTranslateNRRulesJSONataExpInvalid checks an uncompilable
// jsonata_exp expression still fails loud at deploy.
func TestTranslateNRRulesJSONataExpInvalid(t *testing.T) {
	n := nodestore.NewNode("n1", "switch")
	n.SetData(map[string]interface{}{
		"rules": []interface{}{
			map[string]interface{}{"t": "jsonata_exp", "v": "payload & (", "vt": "jsonata"},
		},
	})
	if err := translateNRRules(n, &SwitchConfig{}); err == nil {
		t.Fatal("invalid JSONata expression should fail translation")
	}
}

// TestSwitchJSONataValueType checks a vt:"jsonata" comparison value is
// evaluated against the message for ordinary ops — the match proves
// the expression ran (a literal "payload" string could never equal 6).
func TestSwitchJSONataValueType(t *testing.T) {
	node := newNode(&SwitchConfig{Rules: []nodebase.SwitchRule{
		{Property: "", Op: "eq", Value: "payload", ValueType: "jsonata"},
	}})
	if ports := node.SelectPorts(msg(6.0), nil); len(ports) != 1 || ports[0] != "output_1" {
		t.Fatalf("payload 6 should equal the evaluated expression: %v", ports)
	}
	node2 := newNode(&SwitchConfig{Rules: []nodebase.SwitchRule{
		{Property: "", Op: "eq", Value: "payload - 1", ValueType: "jsonata"},
	}})
	if ports := node2.SelectPorts(msg(6.0), nil); len(ports) != 0 {
		t.Fatalf("6 should not equal 6-1: %v", ports)
	}
}

// TestSwitchNodePropertyInheritance covers the Node-RED parity model:
// the dialog edits one node-level property, so a rule with an empty
// property inherits it (with its scope) at construction time.
func TestSwitchNodePropertyInheritance(t *testing.T) {
	n := newNode(&SwitchConfig{
		Property:     "uri[0]",
		PropertyType: "message",
		Rules: []nodebase.SwitchRule{
			{Op: "empty"},
			{Op: "else"},
		},
	})
	if n.config.Rules[0].Property != "uri[0]" {
		t.Fatalf("rule without property should inherit the node-level one, got %q", n.config.Rules[0].Property)
	}
	if n.config.Rules[0].PropertyType != "msg" {
		t.Fatalf("rule should inherit the node-level property scope canonicalized to msg, got %q", n.config.Rules[0].PropertyType)
	}
	// Routing proof: empty uri[0] routes to output_1, non-empty to output_2 (else).
	ports := n.SelectPorts(msg(map[string]interface{}{"uri": []interface{}{""}}), nil)
	if len(ports) != 1 || ports[0] != "output_1" {
		t.Fatalf("empty uri[0] should route to output_1: %v", ports)
	}
	ports = n.SelectPorts(msg(map[string]interface{}{"uri": []interface{}{"home"}}), nil)
	if len(ports) != 1 || ports[0] != "output_2" {
		t.Fatalf("non-empty uri[0] should route to the else port output_2: %v", ports)
	}
}

// TestSwitchNodePropertyInheritanceRespectsRuleProperty: a rule that
// carries its own property keeps it — imported Node-RED rules carry
// per-rule p/pt which must win over the node-level default.
func TestSwitchNodePropertyInheritanceRespectsRuleProperty(t *testing.T) {
	n := newNode(&SwitchConfig{
		Property: "uri[0]",
		Rules: []nodebase.SwitchRule{
			{Property: "v", Op: "eq", Value: "1"},
		},
	})
	if n.config.Rules[0].Property != "v" {
		t.Fatalf("rule property must not be overwritten: %q", n.config.Rules[0].Property)
	}
}

// TestSwitchSchemaNodeREDParity guards the schema shape the editor
// renders: node-level property typed-input first, operator rows with
// Node-RED labels and no per-row property, human mode labels, the
// repair flag exposed, and no standalone otherwise checkbox.
func TestSwitchSchemaNodeREDParity(t *testing.T) {
	props, ok := schema["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("schema has no properties map")
	}

	// No standalone otherwise key — Node-RED models the catch-all as a
	// rule row with the "otherwise" operator.
	if _, has := props["otherwise"]; has {
		t.Fatal("schema must not expose the legacy otherwise boolean; use the else operator row")
	}

	prop, ok := props["property"].(map[string]interface{})
	if !ok {
		t.Fatal("schema missing node-level property")
	}
	if prop["format"] != "typedinput" || prop["typeField"] != "propertyType" {
		t.Fatalf("property must be a typedinput writing propertyType, got %v/%v", prop["format"], prop["typeField"])
	}

	repair, ok := props["repair"].(map[string]interface{})
	if !ok {
		t.Fatal("schema missing the repair flag (recreate message sequences)")
	}
	if repair["type"] != "boolean" {
		t.Fatalf("repair must be a boolean checkbox, got %v", repair["type"])
	}

	// Operator rows: labels and order follow Node-RED; no per-row
	// property sub-field.
	rules := props["rules"].(map[string]interface{})
	items := rules["items"].(map[string]interface{})
	itemProps := items["properties"].(map[string]interface{})
	if _, has := itemProps["property"]; has {
		t.Fatal("rule rows must not repeat the property — it is node-level in Node-RED")
	}
	op := itemProps["op"].(map[string]interface{})
	opts, ok := op["options"].([]map[string]interface{})
	if !ok || len(opts) == 0 {
		t.Fatal("op must carry rich options with Node-RED labels")
	}
	labels := map[string]string{}
	for _, o := range opts {
		labels[o["value"].(string)] = o["title"].(string)
	}
	for value, want := range map[string]string{
		"eq": "==", "empty": "is empty", "nempty": "is not empty",
		"btwn": "between", "else": "otherwise", "regex": "matches regex",
	} {
		if labels[value] != want {
			t.Fatalf("op %q label = %q, want %q", value, labels[value], want)
		}
	}

	// "is empty"/"is not empty" are value-less operators.
	value := itemProps["value"].(map[string]interface{})
	hideWhen := value["hideWhen"].(map[string]interface{})
	in := hideWhen["in"].([]string)
	found := false
	for _, opv := range in {
		if opv == "empty" {
			found = true
		}
	}
	if !found {
		t.Fatalf("value must be hidden for the empty operator, hideWhen.in = %v", in)
	}

	// Mode carries Node-RED's human labels.
	mode := props["mode"].(map[string]interface{})
	mopts := mode["options"].([]map[string]interface{})
	mlabels := map[string]string{}
	for _, o := range mopts {
		mlabels[o["value"].(string)] = o["title"].(string)
	}
	if mlabels["first"] != "stopping after first match" || mlabels["all"] != "checking all rules" {
		t.Fatalf("mode labels wrong: %v", mlabels)
	}
}
