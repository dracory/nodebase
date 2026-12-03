package template

// Pack-local unit tests for the template node — gotemplate json/text
// output, mustache rendering, and the error paths.

import (
	"context"
	"reflect"
	"testing"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

func newNode(cfg *TemplateConfig) *TemplateNode {
	return NewTemplateNode(nodestore.NewNode("t1", "template"), cfg, nil)
}

func TestTemplateJSON(t *testing.T) {
	n := newNode(&TemplateConfig{Syntax: "gotemplate", Template: `{"echo": "{{.name}}"}`, Format: "json"})
	msg := nodestore.NewMessage().SetPayload(map[string]any{"name": "bob"})
	if _, err := n.Execute(context.Background(), msg); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	m, ok := msg.GetPayload().(map[string]any)
	if !ok || m["echo"] != "bob" {
		t.Fatalf("rendered payload wrong: %v", msg.GetPayload())
	}
}

func TestTemplateText(t *testing.T) {
	n := newNode(&TemplateConfig{Syntax: "gotemplate", Template: `hi {{.name}}`, Format: "text"})
	msg := nodestore.NewMessage().SetPayload(map[string]any{"name": "bob"})
	if _, err := n.Execute(context.Background(), msg); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if got := msg.GetPayload(); got != "hi bob" {
		t.Fatalf("text output wrong: %v", got)
	}
}

func TestTemplateMustache(t *testing.T) {
	n := newNode(&TemplateConfig{Syntax: "mustache", Template: `payload={{payload}}`})
	msg := nodestore.NewMessage().SetPayload("foo")
	msg.GetMetadata()["topic"] = "bar"
	if _, err := n.Execute(context.Background(), msg); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if got := msg.GetPayload(); got != "payload=foo" {
		t.Fatalf("mustache output wrong: %v", got)
	}
}

func TestTemplateErrors(t *testing.T) {
	// parse error
	n := newNode(&TemplateConfig{Syntax: "gotemplate", Template: `{{.oops`})
	if _, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(map[string]any{})); err == nil {
		t.Fatal("expected template parse error")
	}
	// render error: missing key on map with missingkey=error? default is <no value> — use a function call on nil
	n2 := newNode(&TemplateConfig{Syntax: "gotemplate", Template: `{{call .name}}`})
	if _, err := n2.Execute(context.Background(), nodestore.NewMessage().SetPayload(map[string]any{"name": "x"})); err == nil {
		t.Fatal("expected template execute error")
	}
	// json output invalid
	n3 := newNode(&TemplateConfig{Syntax: "gotemplate", Template: `not json`, Format: "json"})
	if _, err := n3.Execute(context.Background(), nodestore.NewMessage().SetPayload(map[string]any{})); err == nil {
		t.Fatal("expected invalid-JSON error")
	}
	// mustache parse error (unclosed tag)
	n4 := newNode(&TemplateConfig{Syntax: "mustache", Template: `payload={{payload`})
	if _, err := n4.Execute(context.Background(), nodestore.NewMessage().SetPayload("foo")); err == nil {
		t.Fatal("expected mustache parse error")
	}
}

func TestTemplateSchemaCodeEditor(t *testing.T) {
	props := schema["properties"].(map[string]any)
	templateProp := props["template"].(map[string]any)
	if templateProp["format"] != "code" {
		t.Fatalf("template property should use the code editor, got %#v", templateProp["format"])
	}
	if templateProp["codeModeField"] != "editorFormat" {
		t.Fatalf("template code editor should be controlled by editorFormat, got %#v", templateProp["codeModeField"])
	}
	required, _ := schema["required"].([]string)
	for _, key := range required {
		if key == "template" {
			t.Fatal("template must stay optional so an empty template can use the runtime message override")
		}
	}

	fieldType := props["fieldType"].(map[string]any)
	fieldTypeEnum, _ := fieldType["enum"].([]string)
	if len(fieldTypeEnum) == 0 || fieldTypeEnum[0] != "msg" {
		t.Fatalf("fieldType property scope enum should start with msg, got %#v", fieldTypeEnum)
	}
	for _, scope := range fieldTypeEnum {
		if scope == "message" {
			t.Fatalf("fieldType property scopes must not use typed-input message: %#v", fieldTypeEnum)
		}
	}

	editorFormat := props["editorFormat"].(map[string]any)
	if editorFormat["default"] != "handlebars" {
		t.Fatalf("highlighting default should be handlebars/mustache, got %#v", editorFormat["default"])
	}
	if editorFormat["fallbackKey"] != "format" {
		t.Fatalf("highlighting should adopt the Node-RED format interop value, got %#v", editorFormat["fallbackKey"])
	}

	syntaxProp := props["syntax"].(map[string]any)
	syntaxMap, _ := syntaxProp["fallbackValueMap"].(map[string]any)
	if syntaxProp["fallbackKey"] != "format" || syntaxMap["json"] != "gotemplate" || syntaxMap["text"] != "gotemplate" {
		t.Fatalf("legacy format values should migrate syntax explicitly, got key %#v map %#v", syntaxProp["fallbackKey"], syntaxMap)
	}
	outputProp := props["output"].(map[string]any)
	outputMap, _ := outputProp["fallbackValueMap"].(map[string]any)
	if outputProp["fallbackKey"] != "format" || outputMap["json"] != "json" || outputMap["text"] != "str" {
		t.Fatalf("legacy format values should migrate output explicitly, got key %#v map %#v", outputProp["fallbackKey"], outputMap)
	}

	options, ok := editorFormat["options"].([]map[string]any)
	if !ok {
		t.Fatalf("highlighting options missing or wrong shape: %#v", editorFormat["options"])
	}
	got := make([]string, 0, len(options))
	for _, option := range options {
		value, _ := option["value"].(string)
		got = append(got, value)
	}
	want := []string{"handlebars", "html", "json", "javascript", "css", "markdown", "php", "python", "sql", "yaml", "text"}
	if len(got) != len(want) {
		t.Fatalf("highlighting option count = %d, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("highlighting options = %v, want %v", got, want)
		}
	}
}

func TestTemplateFormatBoundary(t *testing.T) {
	// Legacy pre-mustache configurations used format json/text together
	// with Go text/template bodies and no syntax key. That runtime meaning
	// must survive the editor-highlighting feature.
	legacy := newNode(&TemplateConfig{Template: `hi {{.name}}`, Format: "text"})
	legacyMsg := nodestore.NewMessage().SetPayload(map[string]any{"name": "bob"})
	if _, err := legacy.Execute(context.Background(), legacyMsg); err != nil {
		t.Fatalf("legacy execute failed: %v", err)
	}
	if got := legacyMsg.GetPayload(); got != "hi bob" {
		t.Fatalf("legacy format text should keep Go template rendering, got %v", got)
	}

	// Node-RED uses format=handlebars as an editor highlighting preference.
	// Without an explicit legacy syntax it must not be mistaken for the old
	// output-oriented format alias.
	nr := newNode(&TemplateConfig{Template: `payload={{payload}}`, Format: "handlebars"})
	nrMsg := nodestore.NewMessage().SetPayload("foo")
	if _, err := nr.Execute(context.Background(), nrMsg); err != nil {
		t.Fatalf("mustache execute failed: %v", err)
	}
	if got := nrMsg.GetPayload(); got != "payload=foo" {
		t.Fatalf("Node-RED format handlebars should keep mustache rendering, got %v", got)
	}
}

func TestTemplateLegacyEditorMigrationPreservesExecution(t *testing.T) {
	cases := []struct {
		name     string
		format   string
		output   string
		template string
	}{
		{name: "json", format: "json", output: "json", template: `{"echo":"{{.name}}"}`},
		{name: "text", format: "text", output: "str", template: `hi {{.name}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			legacy := newNode(&TemplateConfig{Template: tc.template, Format: tc.format})
			migrated := newNode(&TemplateConfig{Template: tc.template, Format: tc.format, Syntax: "gotemplate", Output: tc.output})
			legacyMsg := nodestore.NewMessage().SetPayload(map[string]any{"name": "bob"})
			migratedMsg := nodestore.NewMessage().SetPayload(map[string]any{"name": "bob"})
			if _, err := legacy.Execute(context.Background(), legacyMsg); err != nil {
				t.Fatalf("legacy execute failed: %v", err)
			}
			if _, err := migrated.Execute(context.Background(), migratedMsg); err != nil {
				t.Fatalf("migrated execute failed: %v", err)
			}
			if !reflect.DeepEqual(legacyMsg.GetPayload(), migratedMsg.GetPayload()) {
				t.Fatalf("migrated payload = %#v, legacy payload = %#v", migratedMsg.GetPayload(), legacyMsg.GetPayload())
			}
		})
	}
}

func TestTemplateEditorFormatDoesNotChangeExecution(t *testing.T) {
	reg, ok := nodebase.RegisteredNode("template")
	if !ok {
		t.Fatal("template type not registered")
	}
	for _, editorFormat := range []string{"handlebars", "html", "json", "javascript", "css", "markdown", "php", "python", "sql", "yaml", "text"} {
		executor, err := reg.Factory(nodestore.NewNode("t-"+editorFormat, "template").SetData(map[string]any{
			"template":     "first {{payload}}\nsecond line",
			"syntax":       "mustache",
			"editorFormat": editorFormat,
		}), nil)
		if err != nil {
			t.Fatalf("factory with editorFormat %q failed: %v", editorFormat, err)
		}
		msg := nodestore.NewMessage().SetPayload("café")
		if _, err := executor.Execute(context.Background(), msg); err != nil {
			t.Fatalf("execute with editorFormat %q failed: %v", editorFormat, err)
		}
		if got := msg.GetPayload(); got != "first café\nsecond line" {
			t.Fatalf("editorFormat %q changed execution output: %v", editorFormat, got)
		}
	}
}
