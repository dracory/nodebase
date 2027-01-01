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

func TestExecuteCryptoJSCompatibilityAlgorithms(t *testing.T) {
	// Vectors generated with crypto-js@3.1.9-1, the dependency declared by
	// node-red-contrib-crypto-js-dynamic. SHA3 is intentionally CryptoJS's
	// legacy Keccak-512 output, not FIPS SHA3-512.
	vectors := map[string]string{
		"RIPEMD160": "8eb208f7e05d987a9b044a8e98c6b087f15a0bfc",
		"SHA3":      "18587dc2ea106b9a1563e32b3312421ca164c7f1f07bc922a9c83d77cea3a1e5d0c69910739025372dc14ac9642629379540c17e2a65b19d77aa511a9d00bb96",
		"SHA224":    "23097d223405d8228642a477bda255b32aadbce4bda0b3f7e36c9da7",
	}
	for algorithm, want := range vectors {
		t.Run(algorithm, func(t *testing.T) {
			node := NewNode(nodestore.NewNode("n-"+algorithm, "digest"), &Config{Algorithm: algorithm})
			if err := node.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			out, err := node.Execute(context.Background(), nodestore.NewMessage().SetPayload("abc"))
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if got := out.GetPayload(); got != want {
				t.Fatalf("payload = %v, want %s", got, want)
			}
		})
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
