package sqlstringformat

import (
	"context"
	"testing"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

func TestExecuteSetsOutField(t *testing.T) {
	n := nodestore.NewNode("n1", "sqlstring-format").SetData(map[string]any{
		"query":    "SELECT * FROM snv_apps_app WHERE alias=? LIMIT 1",
		"vars":     "alias",
		"outField": "topic",
	})
	node := NewNode(n, &Config{Query: "SELECT * FROM snv_apps_app WHERE alias=? LIMIT 1", Vars: "alias", OutField: "topic"})

	msg := nodestore.NewMessage().SetMetadata(map[string]any{"alias": "kuikie"})
	out, err := node.Execute(context.Background(), msg)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := out.GetMetadata()["topic"]; got != "SELECT * FROM snv_apps_app WHERE alias='kuikie' LIMIT 1" {
		t.Fatalf("topic = %v", got)
	}
}

func TestExecuteMultiVarsAndPayloadPath(t *testing.T) {
	node := NewNode(nodestore.NewNode("n2", "sqlstring-format"), &Config{
		Query:    "SELECT * FROM t LIMIT ?, ?",
		Vars:     "offset, per_page",
		OutField: "topic",
	})
	msg := nodestore.NewMessage().
		SetPayload(map[string]any{"unused": true}).
		SetMetadata(map[string]any{"offset": float64(10), "per_page": float64(20)})
	out, err := node.Execute(context.Background(), msg)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := out.GetMetadata()["topic"]; got != "SELECT * FROM t LIMIT 10, 20" {
		t.Fatalf("topic = %v", got)
	}
}

func TestExecuteMissingVarIsNull(t *testing.T) {
	node := NewNode(nodestore.NewNode("n3", "sqlstring-format"), &Config{
		Query:    "SELECT * FROM t WHERE a=?",
		Vars:     "does.not.exist",
		OutField: "topic",
	})
	out, err := node.Execute(context.Background(), nodestore.NewMessage())
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := out.GetMetadata()["topic"]; got != "SELECT * FROM t WHERE a=NULL" {
		t.Fatalf("topic = %v", got)
	}
}

func TestExecuteDefaultOutField(t *testing.T) {
	node := NewNode(nodestore.NewNode("n4", "sqlstring-format"), &Config{Query: "SELECT 1"})
	out, err := node.Execute(context.Background(), nodestore.NewMessage())
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := out.GetMetadata()["topic"]; got != "SELECT 1" {
		t.Fatalf("topic = %v", got)
	}
}

func TestSchemaQueryUsesSQLCodeEditor(t *testing.T) {
	schema, ok := nodebase.NodeSchemaFor("sqlstring-format")
	if !ok {
		t.Fatal("sqlstring-format schema not registered")
	}
	props, ok := schema["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("schema properties missing or wrong shape: %#v", schema["properties"])
	}
	query, ok := props["query"].(map[string]interface{})
	if !ok {
		t.Fatalf("query property missing or wrong shape: %#v", props["query"])
	}
	if query["format"] != "code" {
		t.Fatalf("query should use the code editor, got %#v", query["format"])
	}
	if query["codeMode"] != "sql" {
		t.Fatalf("query code editor should use SQL highlighting, got %#v", query["codeMode"])
	}
}

func TestResolvePathIndexesArrays(t *testing.T) {
	view := map[string]any{"payload": []map[string]any{{"id": 42}}}
	if got := resolvePath(view, "payload[0].id"); got != 42 {
		t.Fatalf("indexed path resolved to %#v", got)
	}
	if got := resolvePath(view, "payload[1].id"); got != nil {
		t.Fatalf("out-of-range index resolved to %#v", got)
	}
}

func TestResolvePathIndexesRepeatedHTTPStringFields(t *testing.T) {
	view := map[string]any{"payload": map[string]any{"tag": []string{"go", "rss"}}}
	if got := resolvePath(view, "payload.tag[0]"); got != "go" {
		t.Fatalf("repeated field resolved to %#v", got)
	}
	if got := resolvePath(view, "payload.tag[2]"); got != nil {
		t.Fatalf("out-of-range repeated field resolved to %#v", got)
	}
}
