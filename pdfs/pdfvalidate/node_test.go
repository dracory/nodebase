package pdfvalidate

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/jung-kurt/gofpdf/v2"
)

func newNode(cfg *Config) *Node {
	return NewNode(nodestore.NewNode("p1", "pdf-validate").SetWorkflowID("wf"), cfg)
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
	doc.SetTitle("Validate Fixture", true)
	doc.Cell(0, 10, "validate me")
	var buf bytes.Buffer
	if err := doc.Output(&buf); err != nil {
		t.Fatalf("generate PDF fixture: %v", err)
	}
	return buf.Bytes()
}

func resultMap(t *testing.T, out nodestore.MessageInterface) map[string]any {
	t.Helper()
	result, ok := out.GetPayload().(map[string]any)
	if !ok {
		t.Fatalf("payload type = %T, want map[string]any", out.GetPayload())
	}
	return result
}

func stringList(t *testing.T, value any) []string {
	t.Helper()
	list, ok := value.([]string)
	if !ok {
		t.Fatalf("string list type = %T, want []string", value)
	}
	return list
}

func TestValidateValidPDF(t *testing.T) {
	for _, mode := range []string{"strict", "relaxed"} {
		t.Run(mode, func(t *testing.T) {
			n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: mode})
			out, err := execute(t, n, validPDF(t))
			if err != nil {
				t.Fatalf("validate failed: %v", err)
			}
			result := resultMap(t, out)
			if result["valid"] != true {
				t.Fatalf("valid = %v, want true; result=%v", result["valid"], result)
			}
			if result["mode"] != mode {
				t.Fatalf("mode = %v, want %q", result["mode"], mode)
			}
			if result["pdfVersion"] == "" {
				t.Fatalf("pdfVersion empty: %v", result)
			}
			if result["pageCount"] != 1 {
				t.Fatalf("pageCount = %v, want 1", result["pageCount"])
			}
			if errors := stringList(t, result["errors"]); len(errors) != 0 {
				t.Fatalf("errors = %v, want none", errors)
			}
			_ = stringList(t, result["warnings"])
		})
	}
}

func TestValidateCorruptPDFReportsInvalid(t *testing.T) {
	corrupt := append([]byte("%PDF-1.4\n"), []byte(strings.Repeat("garbage ", 200))...)
	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: "relaxed"})
	out, err := execute(t, n, corrupt)
	if err != nil {
		t.Fatalf("corrupt PDF should produce a result, got node error: %v", err)
	}
	result := resultMap(t, out)
	if result["valid"] != false {
		t.Fatalf("valid = %v, want false; result=%v", result["valid"], result)
	}
	if errors := stringList(t, result["errors"]); len(errors) == 0 {
		t.Fatalf("errors empty for corrupt PDF: %v", result)
	}
}

func TestValidateInputErrors(t *testing.T) {
	valid := validPDF(t)
	cases := []struct {
		name    string
		cfg     *Config
		payload any
		want    string
	}{
		{
			name:    "missing property",
			cfg:     &Config{Property: "payload.pdf", MaxBytes: pdfio.DefaultMaxBytes, Mode: "relaxed"},
			payload: map[string]any{"other": valid},
			want:    `input property "payload.pdf" not found`,
		},
		{
			name:    "non pdf",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: "relaxed"},
			payload: "not a pdf",
			want:    "is not a PDF",
		},
		{
			name:    "oversized",
			cfg:     &Config{Property: "payload", MaxBytes: 16, Mode: "relaxed"},
			payload: valid,
			want:    "too large",
		},
		{
			name:    "empty",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: "relaxed"},
			payload: []byte{},
			want:    "is empty",
		},
		{
			name:    "wrong type",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: "relaxed"},
			payload: 123,
			want:    "must contain PDF bytes",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := execute(t, newNode(tc.cfg), tc.payload)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestValidateRejectsInvalidMode(t *testing.T) {
	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: "bogus"})
	if _, err := execute(t, n, validPDF(t)); err == nil || !strings.Contains(err.Error(), "validation mode") {
		t.Fatalf("invalid mode error = %v, want validation-mode rejection", err)
	}
}
