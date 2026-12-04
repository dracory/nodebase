package docs

import (
	"testing"

	"github.com/dracory/nodebase"
)

// TestDocToTextTypeRegistered proves the doctotext node folder is
// included in the docs blank-import aggregation, not merely
// self-registered when its own package tests run.
func TestDocToTextTypeRegistered(t *testing.T) {
	reg, ok := nodebase.RegisteredNode("docToText")
	if !ok {
		t.Fatal("docToText not registered through docs aggregation")
	}
	if reg.Factory == nil || reg.Descriptor.Schema == nil || reg.Descriptor.EditorHTML == "" {
		t.Fatalf("docToText registration incomplete: %+v", reg)
	}
}
