package pdfio

import (
	"strings"
	"testing"

	nodestore "github.com/dracory/nodestore"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestBytesAcceptsPDFPayloads(t *testing.T) {
	raw := []byte("%PDF-1.7\nbody")
	for _, value := range []any{raw, string(raw)} {
		got, err := Bytes(value, "payload", DefaultMaxBytes)
		if err != nil {
			t.Fatalf("Bytes(%T) failed: %v", value, err)
		}
		if string(got) != string(raw) {
			t.Fatalf("Bytes(%T) = %q, want %q", value, got, raw)
		}
	}
}

func TestBytesRejectsBadInput(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{name: "wrong type", value: 42, want: "must contain PDF bytes"},
		{name: "empty", value: []byte{}, want: "is empty"},
		{name: "too large", value: append([]byte("%PDF-"), repeatBytes(32)...), want: "too large"},
		{name: "not pdf", value: []byte("hello world"), want: "is not a PDF"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			maxBytes := DefaultMaxBytes
			if tc.name == "too large" {
				maxBytes = 8
			}
			if _, err := Bytes(tc.value, "payload", maxBytes); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Bytes error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func repeatBytes(n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = 'x'
	}
	return out
}

func TestValidationMode(t *testing.T) {
	strict, err := ValidationMode("STRICT")
	if err != nil || strict != model.ValidationStrict {
		t.Fatalf("strict mode = %d, %v", strict, err)
	}
	relaxed, err := ValidationMode(" relaxed ")
	if err != nil || relaxed != model.ValidationRelaxed {
		t.Fatalf("relaxed mode = %d, %v", relaxed, err)
	}
	if _, err := ValidationMode("bogus"); err == nil {
		t.Fatal("bogus mode should fail")
	}
}

func TestConfigurationIsStatelessOffline(t *testing.T) {
	conf := Configuration()
	if conf == nil || !conf.Offline || conf.CheckFileNameExt {
		t.Fatalf("configuration wrong: %+v", conf)
	}
	if dir, available := conf.TrustedCertificateStore(); available || dir != "" {
		t.Fatalf("configuration uses host certificate resources %q (available %v), want stateless", dir, available)
	}
}

func TestStampPDFFile(t *testing.T) {
	msg := nodestore.NewMessage()
	content := []byte("%PDF-1.7\nbody")
	StampPDFFile(msg, "out.pdf", content)

	metadata := msg.GetMetadata()
	if metadata["filename"] != "out.pdf" {
		t.Fatalf("filename metadata = %v", metadata["filename"])
	}
	file, ok := metadata["file"].(map[string]any)
	if !ok {
		t.Fatalf("file metadata type = %T", metadata["file"])
	}
	if file["suggestedName"] != "out.pdf" || file["contentType"] != PDFContentType || file["size"].(int) != len(content) {
		t.Fatalf("file metadata = %v", file)
	}
}
