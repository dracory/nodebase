package digest

import (
	"context"
	"testing"

	nodestore "github.com/dracory/nodestore"
)

func TestExecuteMD5(t *testing.T) {
	node := NewNode(nodestore.NewNode("n1", "digest"), &Config{Algorithm: "MD5"})
	out, err := node.Execute(context.Background(),
		nodestore.NewMessage().SetPayload("hello"))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	// CryptoJS MD5("hello").toString() — lowercase hex.
	want := "5d41402abc4b2a76b9719d911017c592"
	if got := out.GetPayload(); got != want {
		t.Fatalf("payload = %v, want %s", got, want)
	}
}

func TestExecuteSHA1(t *testing.T) {
	node := NewNode(nodestore.NewNode("n2", "digest"), &Config{Algorithm: "SHA1"})
	out, err := node.Execute(context.Background(),
		nodestore.NewMessage().SetPayload("hello"))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	want := "aaf4c61ddcc5e8a2dabede0f3b482cd9aea9434d"
	if got := out.GetPayload(); got != want {
		t.Fatalf("payload = %v, want %s", got, want)
	}
}

func TestExecuteSHA256(t *testing.T) {
	node := NewNode(nodestore.NewNode("n3", "digest"), &Config{Algorithm: "SHA256"})
	out, err := node.Execute(context.Background(),
		nodestore.NewMessage().SetPayload("hello"))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	want := "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if got := out.GetPayload(); got != want {
		t.Fatalf("payload = %v, want %s", got, want)
	}
}

func TestExecuteEmptyPayloadPassthrough(t *testing.T) {
	node := NewNode(nodestore.NewNode("n4", "digest"), &Config{Algorithm: "MD5"})
	msg := nodestore.NewMessage()
	out, err := node.Execute(context.Background(), msg)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out.GetPayload() != nil {
		t.Fatalf("payload = %v, want nil", out.GetPayload())
	}
}

func TestValidateRejectsUnknownAlgorithm(t *testing.T) {
	node := NewNode(nodestore.NewNode("n5", "digest"), &Config{Algorithm: "ROT13"})
	if err := node.Validate(); err == nil {
		t.Fatal("expected validation error")
	}
}
