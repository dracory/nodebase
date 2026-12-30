package nodebase

import (
	"strings"

	nodestore "github.com/dracory/nodestore"
)

// This file holds the request-scoped durability contract shared by
// request-style trigger nodes (httpTrigger today; websocketin,
// submitin, uiform later) and the runner that executes their
// traversals.
//
// Model (decision 01a2bf90-e7ed-732b-8ca3-8aa23c7c8af0, task
// ephemeral_traversals): durability remains the DEFAULT for every
// flow. A traversal is "ephemeral" only when it was seeded by a
// request-scoped trigger — the HTTP client is gone on failure, so
// durable queue rows buy nothing for the response path. Within an
// ephemeral traversal, nodes whose work has real-world side effects
// still persist their inbox hop (mixed webhook flows: the response
// branch stays fast, the business-work branch survives a crash).
//
// Resolution order per node instance:
//
//	durability: "ephemeral"  -> never persist (operator's choice, wins outright)
//	durability: "durable"    -> always persist
//	durability: "inherit"/unset -> ephemeral traversal ? TypeDurableDefault(type) : true
//
// The per-type default list below covers terminal fire-and-forget
// writes to external systems plus the staging/run-timer nodes whose
// durability is structural. Request/response-oriented nodes
// (httpRequest, tcpRequest) and pure compute/routing nodes inherit —
// defaulting them durable would re-inflate latency on every
// API-proxy response path.

// EphemeralTraversalMetaKey is the message-metadata key marking a
// payload as belonging to a request-scoped (ephemeral) traversal. The
// runner latches the scope once per traversal and re-stamps it onto
// every offered clone, so the marker survives fan-out; nodes that
// rebuild messages may drop it — the runner's traversal-context scope
// covers same-traversal propagation regardless.
const EphemeralTraversalMetaKey = "ephemeralTraversal"

// NodeDurabilityConfigKey is the node.GetData() key carrying the
// per-instance tri-state durability override shown in the editor.
const NodeDurabilityConfigKey = "durability"

// Durability override values for NodeDurabilityConfigKey.
const (
	// DurabilityModeInherit follows the node type default and the
	// traversal policy — the default for every node.
	DurabilityModeInherit = "inherit"
	// DurabilityModeDurable forces this node's inbox hop to persist.
	DurabilityModeDurable = "durable"
	// DurabilityModeEphemeral forces this node's inbox hop to stay
	// memory-only even inside a durable traversal.
	DurabilityModeEphemeral = "ephemeral"
)

// durableByDefaultTypes lists node types whose inbox hop defaults to
// durable inside an ephemeral traversal. Rule: terminal fire-and-forget
// writes to external systems and structural staging/timer nodes.
// Request/response-oriented nodes (httpRequest, tcpRequest) and pure
// compute/routing nodes are deliberately absent — they inherit.
var durableByDefaultTypes = map[string]bool{
	// Staging / run-timer: their durability is structural, not policy.
	"queue":      true,
	"checkpoint": true,
	"delay":      true,
	"wait":       true,
	// Terminal external writes.
	"db":           true,
	"exec":         true,
	"file":         true,
	"fsOut":        true,
	"mailOut":      true,
	"mqttOut":      true,
	"notify":       true,
	"tcpOut":       true,
	"udpOut":       true,
	"websocketOut": true,
}

// TypeDurableDefault reports whether nodeType's inherit-mode default
// is durable inside an ephemeral traversal.
func TypeDurableDefault(nodeType string) bool {
	return durableByDefaultTypes[nodeType]
}

// NodeDurabilityOverride reads the per-instance tri-state setting from
// node.GetData()["durability"]. Unknown/empty values resolve to inherit.
func NodeDurabilityOverride(node nodestore.NodeInterface) string {
	if node == nil {
		return DurabilityModeInherit
	}
	v, _ := node.GetData()[NodeDurabilityConfigKey].(string)
	switch strings.ToLower(strings.TrimSpace(v)) {
	case DurabilityModeDurable:
		return DurabilityModeDurable
	case DurabilityModeEphemeral:
		return DurabilityModeEphemeral
	default:
		return DurabilityModeInherit
	}
}

// NodeForcesEphemeralOnDurableType reports the deploy-validation
// condition: the operator explicitly forced ephemeral on a node type
// whose inherit default is durable — crash can silently lose work.
func NodeForcesEphemeralOnDurableType(node nodestore.NodeInterface) bool {
	return NodeDurabilityOverride(node) == DurabilityModeEphemeral &&
		TypeDurableDefault(node.GetType())
}

// NodeInboxDurable resolves whether the inbox hop INTO node must be
// persisted for the current traversal. traversalEphemeral is the
// latched request-scoped scope of the traversal the offer belongs to.
func NodeInboxDurable(node nodestore.NodeInterface, traversalEphemeral bool) bool {
	switch NodeDurabilityOverride(node) {
	case DurabilityModeEphemeral:
		return false
	case DurabilityModeDurable:
		return true
	}
	if traversalEphemeral {
		return TypeDurableDefault(node.GetType())
	}
	return true
}

// PayloadEphemeralTraversal reports whether the message carries the
// request-scoped traversal hint.
func PayloadEphemeralTraversal(p nodestore.MessageInterface) bool {
	if p == nil || p.GetMetadata() == nil {
		return false
	}
	v, _ := p.GetMetadata()[EphemeralTraversalMetaKey].(bool)
	return v
}

// StampEphemeralTraversal marks a payload as request-scoped so every
// downstream traversal seeded from it latches the ephemeral scope.
func StampEphemeralTraversal(p nodestore.MessageInterface) {
	if p == nil {
		return
	}
	if p.GetMetadata() == nil {
		p.SetMetadata(map[string]interface{}{})
	}
	p.GetMetadata()[EphemeralTraversalMetaKey] = true
}

// DurabilitySchemaProperty is the editor-schema fragment for the
// per-instance tri-state durability override. Injected into every node
// type's served schema by WithDurabilitySchema so the properties modal
// renders it through the generic schema-driven form.
func DurabilitySchemaProperty() map[string]interface{} {
	return map[string]interface{}{
		"type":    "string",
		"title":   "Durability",
		"enum":    []string{DurabilityModeInherit, DurabilityModeDurable, DurabilityModeEphemeral},
		"default": DurabilityModeInherit,
		"options": []map[string]interface{}{
			{"value": DurabilityModeInherit, "title": "Inherit",
				"description": "Follow the node type default and the flow's traversal policy"},
			{"value": DurabilityModeDurable, "title": "Durable",
				"description": "Always persist this node's inbox hop — survives restarts, adds latency"},
			{"value": DurabilityModeEphemeral, "title": "Ephemeral",
				"description": "Never persist — fastest, but a crash can lose in-flight work reaching this node"},
		},
		"description": "Whether messages arriving at this node are persisted. Inherit follows the node type default; Durable and Ephemeral override it in both directions.",
	}
}

// WithDurabilitySchema returns a copy of schema with the shared
// durability property merged into its "properties" map, unless the
// schema already declares one. The input map is not mutated: registered
// schemas are shared across requests.
func WithDurabilitySchema(schema map[string]interface{}) map[string]interface{} {
	if schema == nil {
		return nil
	}
	props, _ := schema["properties"].(map[string]interface{})
	if _, exists := props[NodeDurabilityConfigKey]; exists {
		return schema
	}
	out := make(map[string]interface{}, len(schema)+1)
	for k, v := range schema {
		out[k] = v
	}
	newProps := make(map[string]interface{}, len(props)+1)
	for k, v := range props {
		newProps[k] = v
	}
	newProps[NodeDurabilityConfigKey] = DurabilitySchemaProperty()
	out["properties"] = newProps
	return out
}
