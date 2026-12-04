package builtin

import (
	"testing"

	"github.com/dracory/nodebase"
)

// TestPortedTypesRegistered asserts the types ported from the
// retired flowdashboard/nodepacks packs (cutover P3) resolve from the
// registry with a factory, palette metadata, schema and editor HTML —
// everything the nodeadmin palette serves. pdf/docToText live in the
// opt-in pdfs/docs packs and are covered by their own pack tests.
// TestAITypesRegistered asserts the ai-* nodes resolve from the
// registry with a factory, palette metadata, schema and editor HTML.
func TestAITypesRegistered(t *testing.T) {
	for _, typeID := range []string{
		"ai-provider", "ai-request", "ai-agent", "ai-tool",
		"ai-tool-return", "ai-memory", "ai-approval",
	} {
		reg, ok := nodebase.RegisteredNode(typeID)
		if !ok {
			t.Fatalf("type %q not registered", typeID)
		}
		if reg.Factory == nil {
			t.Fatalf("type %q has no factory", typeID)
		}
		if reg.Descriptor.Schema == nil {
			t.Fatalf("type %q has no schema", typeID)
		}
		if reg.Descriptor.EditorHTML == "" {
			t.Fatalf("type %q has no editor HTML", typeID)
		}
	}
}

func TestPortedTypesRegistered(t *testing.T) {
	for _, typeID := range []string{
		"uiText", "uiGauge", "uiChart", "uiNotification",
		"uiButton", "uiTextInput", "uiForm",
		"compress", "hash", "notify", "wait",
	} {
		reg, ok := nodebase.RegisteredNode(typeID)
		if !ok {
			t.Fatalf("%s not registered", typeID)
		}
		if reg.Factory == nil {
			t.Fatalf("%s registered without a factory", typeID)
		}
		d := reg.Descriptor
		if d.Name == "" || d.Icon == "" || d.Category == "" {
			t.Fatalf("%s descriptor incomplete: %+v", typeID, d)
		}
		if d.Schema == nil {
			t.Fatalf("%s registered without a schema", typeID)
		}
		if d.EditorHTML == "" {
			t.Fatalf("%s registered without editor HTML", typeID)
		}
	}
}

// TestUUIDTypeRegistered proves the uuid folder is included in the builtin
// blank-import aggregation, not merely self-registered when its own package
// tests run.
func TestUUIDTypeRegistered(t *testing.T) {
	reg, ok := nodebase.RegisteredNode("uuid")
	if !ok {
		t.Fatal("uuid not registered through builtin aggregation")
	}
	if reg.Factory == nil || reg.Descriptor.Schema == nil || reg.Descriptor.EditorHTML == "" {
		t.Fatalf("uuid registration incomplete: %+v", reg)
	}
}

// TestScheduleTypeRegistered proves the schedule folder is included in the
// builtin blank-import aggregation and exposes the metadata the palette and
// schema-driven editor consume through the normal public registry path.
func TestScheduleTypeRegistered(t *testing.T) {
	reg, ok := nodebase.RegisteredNode("schedule")
	if !ok {
		t.Fatal("schedule not registered through builtin aggregation")
	}
	d := reg.Descriptor
	if reg.Factory == nil || d.Type != "schedule" || d.Name != "Schedule" || d.Category != "Triggers" {
		t.Fatalf("schedule registration incomplete: %+v", reg)
	}
	if d.Schema == nil || d.EditorHTML == "" {
		t.Fatalf("schedule schema/editor metadata incomplete: %+v", d)
	}
}
