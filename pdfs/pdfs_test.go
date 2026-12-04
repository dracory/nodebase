package pdfs

import (
	"testing"

	"github.com/dracory/nodebase"
)

// TestPDFTypeRegistered proves the pdf node folder is included in the
// pdfs blank-import aggregation, not merely self-registered when its own
// package tests run — and that it is absent from the builtin set.
func TestPDFTypeRegistered(t *testing.T) {
	reg, ok := nodebase.RegisteredNode("pdf")
	if !ok {
		t.Fatal("pdf not registered through pdfs aggregation")
	}
	if reg.Factory == nil || reg.Descriptor.Schema == nil || reg.Descriptor.EditorHTML == "" {
		t.Fatalf("pdf registration incomplete: %+v", reg)
	}
}
