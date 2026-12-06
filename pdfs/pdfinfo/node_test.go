package pdfinfo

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
	return NewNode(nodestore.NewNode("p1", "pdf-info").SetWorkflowID("wf"), cfg)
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
	doc.SetTitle("Info Fixture", true)
	doc.SetAuthor("PDF Info Author", true)
	doc.SetSubject("Info Subject", true)
	doc.SetCreator("pdfinfo test", true)
	doc.SetKeywords("alpha beta", true)
	doc.Cell(0, 10, "info me")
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

func TestPDFInfoExtractsSummary(t *testing.T) {
	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	out, err := execute(t, n, validPDF(t))
	if err != nil {
		t.Fatalf("info failed: %v", err)
	}
	info := resultMap(t, out)
	if info["version"] == "" {
		t.Fatalf("version empty: %v", info)
	}
	if info["pageCount"] != 1 {
		t.Fatalf("pageCount = %v, want 1", info["pageCount"])
	}
	for field, want := range map[string]string{
		"title":   "Info Fixture",
		"author":  "PDF Info Author",
		"subject": "Info Subject",
		"creator": "pdfinfo test",
	} {
		if info[field] != want {
			t.Fatalf("%s = %v, want %q; info=%v", field, info[field], want, info)
		}
	}
	if info["encrypted"] != false {
		t.Fatalf("encrypted = %v, want false", info["encrypted"])
	}
	if keywords, ok := info["keywords"].([]string); !ok || len(keywords) == 0 {
		t.Fatalf("keywords = %#v, want non-empty []string", info["keywords"])
	} else {
		joined := strings.Join(keywords, " ")
		if !strings.Contains(joined, "alpha") || !strings.Contains(joined, "beta") {
			t.Fatalf("keywords = %v, want alpha and beta", keywords)
		}
	}
	attachments, ok := info["attachments"].([]map[string]any)
	if !ok {
		t.Fatalf("attachments type = %T, want []map[string]any", info["attachments"])
	}
	if len(attachments) != 0 {
		t.Fatalf("attachments = %v, want none", attachments)
	}
}

func TestPDFInfoCustomProperty(t *testing.T) {
	n := newNode(&Config{Property: "payload.pdf", MaxBytes: pdfio.DefaultMaxBytes})
	out, err := execute(t, n, map[string]any{"pdf": validPDF(t)})
	if err != nil {
		t.Fatalf("info failed: %v", err)
	}
	if resultMap(t, out)["pageCount"] != 1 {
		t.Fatalf("pageCount wrong: %v", resultMap(t, out))
	}
}

func TestPDFInfoInputErrors(t *testing.T) {
	valid := validPDF(t)
	cases := []struct {
		name    string
		cfg     *Config
		payload any
		want    string
	}{
		{
			name:    "missing property",
			cfg:     &Config{Property: "payload.pdf", MaxBytes: pdfio.DefaultMaxBytes},
			payload: map[string]any{"other": valid},
			want:    `input property "payload.pdf" not found`,
		},
		{
			name:    "non pdf",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes},
			payload: "not a pdf",
			want:    "is not a PDF",
		},
		{
			name:    "oversized",
			cfg:     &Config{Property: "payload", MaxBytes: 16},
			payload: valid,
			want:    "too large",
		},
		{
			name:    "empty",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes},
			payload: []byte{},
			want:    "is empty",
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

func TestPDFInfoRejectsUnreadablePDF(t *testing.T) {
	corrupt := append([]byte("%PDF-1.4\n"), []byte(strings.Repeat("garbage ", 200))...)
	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	if _, err := execute(t, n, corrupt); err == nil {
		t.Fatal("unreadable PDF should fail")
	}
}
