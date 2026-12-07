package pdfprotect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dracory/nodebase"
	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/jung-kurt/gofpdf/v2"
	"github.com/pdfcpu/pdfcpu/pkg/api"
)

func newNode(cfg *Config) *Node {
	return NewNode(nodestore.NewNode("p1", Type).SetWorkflowID("wf"), cfg)
}

func execute(t *testing.T, n *Node, payload any) (nodestore.MessageInterface, error) {
	t.Helper()
	return n.Execute(context.Background(), nodestore.NewMessage().SetPayload(payload))
}

func validPDF(t *testing.T) []byte {
	t.Helper()
	doc := gofpdf.New("P", "mm", "A4", "")
	doc.AddPage()
	doc.SetFont("Helvetica", "", 12)
	doc.SetCreationDate(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	doc.Cell(0, 10, "protect me")
	var buf bytes.Buffer
	if err := doc.Output(&buf); err != nil {
		t.Fatalf("generate PDF fixture: %v", err)
	}
	return buf.Bytes()
}

func encryptConfig(user, owner string) *Config {
	return &Config{
		Operation:      operationEncrypt,
		Property:       "payload",
		OutputProperty: "payload",
		UserPassword:   user,
		OwnerPassword:  owner,
		MaxBytes:       pdfio.DefaultMaxBytes,
	}
}

func decryptConfig(user, owner string) *Config {
	return &Config{
		Operation:      operationDecrypt,
		Property:       "payload",
		OutputProperty: "payload",
		UserPassword:   user,
		OwnerPassword:  owner,
		MaxBytes:       pdfio.DefaultMaxBytes,
	}
}

func encryptPDF(t *testing.T, raw []byte, user, owner string) []byte {
	t.Helper()
	out, err := execute(t, newNode(encryptConfig(user, owner)), raw)
	if err != nil {
		t.Fatalf("encrypt failed: %v", err)
	}
	encrypted, ok := out.GetPayload().([]byte)
	if !ok {
		t.Fatalf("encrypted payload type = %T, want []byte", out.GetPayload())
	}
	return encrypted
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	raw := validPDF(t)
	userPassword := "user-secret-test"
	ownerPassword := "owner-secret-test"
	encrypted := encryptPDF(t, raw, userPassword, ownerPassword)
	if bytes.Equal(encrypted, raw) {
		t.Fatal("encrypted output equals input")
	}
	if !bytes.Contains(encrypted, []byte("/Encrypt")) {
		t.Fatal("encrypted output does not contain an encryption dictionary reference")
	}
	if bytes.Contains(encrypted, []byte(userPassword)) || bytes.Contains(encrypted, []byte(ownerPassword)) {
		t.Fatal("encrypted output contains a configured password")
	}

	out, err := execute(t, newNode(decryptConfig(userPassword, "")), encrypted)
	if err != nil {
		t.Fatalf("decrypt with user password failed: %v", err)
	}
	decrypted, ok := out.GetPayload().([]byte)
	if !ok {
		t.Fatalf("decrypted payload type = %T, want []byte", out.GetPayload())
	}
	if err := api.Validate(context.Background(), bytes.NewReader(decrypted), pdfio.Configuration(), nil); err != nil {
		t.Fatalf("decrypted output is not a valid PDF: %v", err)
	}
	metadataText := fmt.Sprintf("%v", out.GetMetadata())
	if strings.Contains(metadataText, userPassword) || strings.Contains(metadataText, ownerPassword) {
		t.Fatalf("metadata leaks a password: %v", out.GetMetadata())
	}
	pdfMetadata, ok := out.GetMetadata()["pdf"].(map[string]any)
	if !ok || pdfMetadata["operation"] != operationDecrypt || pdfMetadata["encrypted"] != false {
		t.Fatalf("pdf metadata wrong: %#v", out.GetMetadata()["pdf"])
	}
}

func TestDecryptWithOwnerPassword(t *testing.T) {
	encrypted := encryptPDF(t, validPDF(t), "user-roundtrip-secret", "owner-roundtrip-secret")
	out, err := execute(t, newNode(decryptConfig("", "owner-roundtrip-secret")), encrypted)
	if err != nil {
		t.Fatalf("decrypt with owner password failed: %v", err)
	}
	if _, ok := out.GetPayload().([]byte); !ok {
		t.Fatalf("payload type = %T, want []byte", out.GetPayload())
	}
}

func TestCustomInputOutputProperties(t *testing.T) {
	raw := validPDF(t)
	cfg := encryptConfig("custom-property-secret", "")
	cfg.Property = "payload.pdf"
	cfg.OutputProperty = "payload.protected"
	out, err := execute(t, newNode(cfg), map[string]any{"pdf": raw})
	if err != nil {
		t.Fatalf("encrypt custom properties failed: %v", err)
	}
	payload, ok := out.GetPayload().(map[string]any)
	if !ok {
		t.Fatalf("payload type = %T, want map", out.GetPayload())
	}
	if !bytes.Equal(payload["pdf"].([]byte), raw) {
		t.Fatal("input property was mutated")
	}
	protected, ok := payload["protected"].([]byte)
	if !ok || len(protected) == 0 {
		t.Fatalf("protected output missing or wrong type: %#v", payload["protected"])
	}
}

func TestProtectErrorClassificationAndSecretSafety(t *testing.T) {
	raw := validPDF(t)
	correct := "correct-secret-value"
	wrong := "wrong-secret-value"
	encrypted := encryptPDF(t, raw, correct, "")

	_, err := execute(t, newNode(decryptConfig(wrong, "")), encrypted)
	if err == nil || !strings.Contains(err.Error(), "incorrect password") {
		t.Fatalf("wrong-password error = %v, want deterministic incorrect-password error", err)
	}
	if strings.Contains(err.Error(), correct) || strings.Contains(err.Error(), wrong) {
		t.Fatalf("wrong-password error leaks a secret: %v", err)
	}

	_, err = execute(t, newNode(encryptConfig("another-secret", "")), encrypted)
	if err == nil || !strings.Contains(err.Error(), "already encrypted") {
		t.Fatalf("encrypt encrypted error = %v, want already-encrypted classification", err)
	}

	_, err = execute(t, newNode(decryptConfig(correct, "")), raw)
	if err == nil || !strings.Contains(err.Error(), "not encrypted") {
		t.Fatalf("decrypt plain error = %v, want not-encrypted classification", err)
	}
}

func TestCredentialRegistrationAndSentinelHandling(t *testing.T) {
	for _, key := range []string{"userPassword", "ownerPassword"} {
		if !nodebase.IsCredentialKey(Type, key) {
			t.Fatalf("%s is not registered as a credential key for %s", key, Type)
		}
	}
	cfg := encryptConfig(nodebase.CredentialSentinel, nodebase.CredentialSentinel)
	_, err := execute(t, newNode(cfg), validPDF(t))
	if err == nil || !strings.Contains(err.Error(), "userPassword is required") {
		t.Fatalf("sentinel handling error = %v, want missing-password validation", err)
	}
	if strings.Contains(err.Error(), nodebase.CredentialSentinel) {
		t.Fatalf("error leaks credential sentinel: %v", err)
	}
}

func TestProtectInvalidConfig(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"bad operation", func(c *Config) { c.Operation = "bogus" }, "operation must be"},
		{"missing encrypt password", func(c *Config) { c.UserPassword = "" }, "userPassword is required"},
		{"missing decrypt password", func(c *Config) { c.Operation = operationDecrypt; c.UserPassword = ""; c.OwnerPassword = "" }, "userPassword or ownerPassword is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := encryptConfig("config-test-secret", "")
			tc.mut(cfg)
			if _, err := execute(t, newNode(cfg), validPDF(t)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestProtectInputErrorsAndCancellation(t *testing.T) {
	cfg := encryptConfig("input-test-secret", "")
	if _, err := execute(t, newNode(cfg), "not a pdf"); err == nil || !strings.Contains(err.Error(), "is not a PDF") {
		t.Fatalf("non-PDF error = %v, want is-not-a-PDF", err)
	}
	corrupt := append([]byte("%PDF-1.4\n"), []byte(strings.Repeat("garbage ", 200))...)
	if _, err := execute(t, newNode(cfg), corrupt); err == nil || !strings.Contains(err.Error(), "invalid or unsupported PDF") {
		t.Fatalf("corrupt PDF error = %v, want invalid-or-unsupported classification", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := newNode(cfg)
	if _, err := n.Execute(ctx, nodestore.NewMessage().SetPayload(validPDF(t))); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled error = %v, want context.Canceled", err)
	}
}
