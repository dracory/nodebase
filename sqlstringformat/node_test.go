package sqlstringformat

import (
	"context"
	"testing"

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
