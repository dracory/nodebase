package nodebase

import (
	"testing"

	nodestore "github.com/dracory/nodestore"
)

func durabilityNode(nodeType string, data map[string]interface{}) nodestore.NodeInterface {
	return nodestore.NewNode("n1", nodeType).SetData(data)
}

// TestNodeInboxDurableResolution covers the tri-state override in both
// directions: explicit user settings always win over traversal policy
// and type defaults.
func TestNodeInboxDurableResolution(t *testing.T) {
	cases := []struct {
		name      string
		nodeType  string
		data      map[string]interface{}
		ephemeral bool
		want      bool
	}{
		{"inherit type, durable traversal", "junction", nil, false, true},
		{"inherit type, ephemeral traversal", "junction", nil, true, false},
		{"durable-default type, durable traversal", "db", nil, false, true},
		{"durable-default type, ephemeral traversal", "db", nil, true, true},
		{"inherit type forced durable in ephemeral", "junction", map[string]interface{}{"durability": "durable"}, true, true},
		{"durable-default type forced ephemeral in durable", "db", map[string]interface{}{"durability": "ephemeral"}, false, false},
		{"durable-default type forced ephemeral in ephemeral", "db", map[string]interface{}{"durability": "ephemeral"}, true, false},
		{"inherit type forced durable in durable", "junction", map[string]interface{}{"durability": "durable"}, false, true},
		{"explicit inherit behaves as unset", "db", map[string]interface{}{"durability": "inherit"}, true, true},
		{"unknown value falls back to inherit", "db", map[string]interface{}{"durability": "bogus"}, true, true},
		{"response-oriented type inherits ephemeral", "httpRequest", nil, true, false},
		{"response-oriented type inherits durable", "httpRequest", nil, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NodeInboxDurable(durabilityNode(tc.nodeType, tc.data), tc.ephemeral); got != tc.want {
				t.Fatalf("NodeInboxDurable(%s, ephemeral=%v) = %v, want %v", tc.nodeType, tc.ephemeral, got, tc.want)
			}
		})
	}
}

// TestNodeForcesEphemeralOnDurableType drives the deploy-warning
// condition: only an explicit ephemeral override on a durable-default
// type qualifies.
func TestNodeForcesEphemeralOnDurableType(t *testing.T) {
	if !NodeForcesEphemeralOnDurableType(durabilityNode("db", map[string]interface{}{"durability": "ephemeral"})) {
		t.Fatal("explicit ephemeral on durable-default type must warn")
	}
	if NodeForcesEphemeralOnDurableType(durabilityNode("db", nil)) {
		t.Fatal("inherit on durable-default type must not warn")
	}
	if NodeForcesEphemeralOnDurableType(durabilityNode("junction", map[string]interface{}{"durability": "ephemeral"})) {
		t.Fatal("ephemeral on inherit type must not warn")
	}
	if NodeForcesEphemeralOnDurableType(durabilityNode("db", map[string]interface{}{"durability": "durable"})) {
		t.Fatal("durable override must not warn")
	}
}

// TestPayloadEphemeralTraversalRoundTrip verifies the metadata hint
// contract triggers stamp and read.
func TestPayloadEphemeralTraversalRoundTrip(t *testing.T) {
	p := nodestore.NewMessage()
	if PayloadEphemeralTraversal(p) {
		t.Fatal("fresh message must not carry the hint")
	}
	StampEphemeralTraversal(p)
	if !PayloadEphemeralTraversal(p) {
		t.Fatal("stamped message must carry the hint")
	}
	// The hint survives the deep metadata copy the engine applies to
	// every offered clone.
	clone := ClonePayload(p)
	if !PayloadEphemeralTraversal(clone) {
		t.Fatal("hint must survive ClonePayload")
	}
}

// TestWithDurabilitySchema verifies the shared editor-schema injection:
// the property is added without mutating the registered schema, an
// existing declaration is respected, and nil stays nil.
func TestWithDurabilitySchema(t *testing.T) {
	base := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"existing": map[string]interface{}{"type": "string"},
		},
	}
	merged := WithDurabilitySchema(base)
	props, _ := merged["properties"].(map[string]interface{})
	if _, ok := props[NodeDurabilityConfigKey]; !ok {
		t.Fatal("durability property must be injected")
	}
	if _, ok := props["existing"]; !ok {
		t.Fatal("existing properties must be preserved")
	}
	// The registered schema map must not be mutated.
	origProps, _ := base["properties"].(map[string]interface{})
	if _, ok := origProps[NodeDurabilityConfigKey]; ok {
		t.Fatal("WithDurabilitySchema must not mutate the input schema")
	}

	// A schema that already declares the key is returned untouched.
	custom := map[string]interface{}{
		"properties": map[string]interface{}{
			NodeDurabilityConfigKey: map[string]interface{}{"type": "string", "title": "Custom"},
		},
	}
	if got := WithDurabilitySchema(custom); got["properties"].(map[string]interface{})[NodeDurabilityConfigKey].(map[string]interface{})["title"] != "Custom" {
		t.Fatal("existing durability declaration must be respected")
	}
	if WithDurabilitySchema(nil) != nil {
		t.Fatal("nil schema must stay nil")
	}
}
