package pdfs

import (
	"testing"

	"github.com/dracory/nodebase"
)

// TestPDFTypesRegistered proves the PDF node folders are included in the
// pdfs blank-import aggregation, not merely self-registered when their own
// package tests run.
func TestPDFTypesRegistered(t *testing.T) {
	for _, typeID := range []string{"pdf", "pdf-html", "pdf-validate", "pdf-info", "pdf-merge", "pdf-split", "pdf-extract", "pdf-protect", "pdf-watermark"} {
		reg, ok := nodebase.RegisteredNode(typeID)
		if !ok {
			t.Fatalf("%s not registered through pdfs aggregation", typeID)
		}
		if reg.Factory == nil || reg.Descriptor.Schema == nil || reg.Descriptor.EditorHTML == "" {
			t.Fatalf("%s registration incomplete: %+v", typeID, reg)
		}
	}
}
