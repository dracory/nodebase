package pdfmerge

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/jung-kurt/gofpdf/v2"
	pdfreader "github.com/ledongthuc/pdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func newNode(cfg *Config) *Node {
	return NewNode(nodestore.NewNode("p1", "pdf-merge").SetWorkflowID("wf"), cfg)
}

func execute(t *testing.T, n *Node, payload any) (nodestore.MessageInterface, error) {
	t.Helper()
	return n.Execute(context.Background(), nodestore.NewMessage().SetPayload(payload))
}

// markerPDF generates a deterministic one-page PDF containing a unique text marker.
func markerPDF(t *testing.T, marker string) []byte {
	t.Helper()
	doc := gofpdf.New("P", "mm", "A4", "")
	doc.AddPage()
	doc.SetFont("Helvetica", "", 24)
	doc.SetTitle("Merge Fixture", true)
	doc.SetCreationDate(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	doc.Cell(0, 10, marker)
	var buf bytes.Buffer
	if err := doc.Output(&buf); err != nil {
		t.Fatalf("generate PDF fixture: %v", err)
	}
	return buf.Bytes()
}

func plainText(t *testing.T, raw []byte) string {
	t.Helper()
	r, err := pdfreader.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open merged PDF for text extraction: %v", err)
	}
	plain, err := r.GetPlainText()
	if err != nil {
		t.Fatalf("extract merged PDF text: %v", err)
	}
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(plain); err != nil {
		t.Fatalf("read merged PDF text: %v", err)
	}
	return buf.String()
}

func mergedPayload(t *testing.T, out nodestore.MessageInterface) []byte {
	t.Helper()
	merged, ok := out.GetPayload().([]byte)
	if !ok {
		t.Fatalf("payload type = %T, want []byte", out.GetPayload())
	}
	if len(merged) == 0 {
		t.Fatal("merged payload is empty")
	}
	return merged
}

func TestMergePreservesInputOrder(t *testing.T) {
	alpha := markerPDF(t, "MARKERALPHA")
	bravo := markerPDF(t, "MARKERBRAVO")
	charlie := markerPDF(t, "MARKERCHARLIE")

	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	out, err := execute(t, n, []any{alpha, bravo, charlie})
	if err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	text := plainText(t, mergedPayload(t, out))
	for _, marker := range []string{"MARKERALPHA", "MARKERBRAVO", "MARKERCHARLIE"} {
		if !strings.Contains(text, marker) {
			t.Fatalf("merged output missing marker %q; text=%q", marker, text)
		}
	}
	ia, ib, ic := strings.Index(text, "MARKERALPHA"), strings.Index(text, "MARKERBRAVO"), strings.Index(text, "MARKERCHARLIE")
	if !(ia < ib && ib < ic) {
		t.Fatalf("marker order broken: alpha=%d bravo=%d charlie=%d; text=%q", ia, ib, ic, text)
	}
}

func TestMergeReverseOrder(t *testing.T) {
	alpha := markerPDF(t, "MARKERALPHA")
	bravo := markerPDF(t, "MARKERBRAVO")
	charlie := markerPDF(t, "MARKERCHARLIE")

	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	out, err := execute(t, n, []any{charlie, alpha, bravo})
	if err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	text := plainText(t, mergedPayload(t, out))
	ic, ia, ib := strings.Index(text, "MARKERCHARLIE"), strings.Index(text, "MARKERALPHA"), strings.Index(text, "MARKERBRAVO")
	if ic < 0 || ia < 0 || ib < 0 {
		t.Fatalf("missing markers in merged output; text=%q", text)
	}
	if !(ic < ia && ia < ib) {
		t.Fatalf("marker order broken for reversed input: charlie=%d alpha=%d bravo=%d", ic, ia, ib)
	}
}

func TestMergeByteSliceInputForm(t *testing.T) {
	alpha := markerPDF(t, "MARKERALPHA")
	bravo := markerPDF(t, "MARKERBRAVO")

	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	out, err := execute(t, n, [][]byte{alpha, bravo})
	if err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	text := plainText(t, mergedPayload(t, out))
	ia, ib := strings.Index(text, "MARKERALPHA"), strings.Index(text, "MARKERBRAVO")
	if ia < 0 || ib < 0 || ia >= ib {
		t.Fatalf("[][]byte input order broken: alpha=%d bravo=%d; text=%q", ia, ib, text)
	}
}

func TestMergeStringItemsInputForm(t *testing.T) {
	alpha := markerPDF(t, "MARKERALPHA")
	bravo := markerPDF(t, "MARKERBRAVO")

	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	out, err := execute(t, n, []any{string(alpha), string(bravo)})
	if err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	text := plainText(t, mergedPayload(t, out))
	if !strings.Contains(text, "MARKERALPHA") || !strings.Contains(text, "MARKERBRAVO") {
		t.Fatalf("string item input missing markers; text=%q", text)
	}
}

func TestMergePageCountAndMetadata(t *testing.T) {
	alpha := markerPDF(t, "MARKERALPHA")
	bravo := markerPDF(t, "MARKERBRAVO")
	charlie := markerPDF(t, "MARKERCHARLIE")

	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	out, err := execute(t, n, []any{alpha, bravo, charlie})
	if err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	merged := mergedPayload(t, out)

	metadata := out.GetMetadata()
	if metadata == nil {
		t.Fatal("metadata missing")
	}
	if metadata["filename"] != "merged.pdf" {
		t.Fatalf("filename = %v, want merged.pdf", metadata["filename"])
	}
	file, ok := metadata["file"].(map[string]any)
	if !ok {
		t.Fatalf("file metadata type = %T, want map[string]any", metadata["file"])
	}
	if file["suggestedName"] != "merged.pdf" {
		t.Fatalf("suggestedName = %v, want merged.pdf", file["suggestedName"])
	}
	if file["contentType"] != "application/pdf" {
		t.Fatalf("contentType = %v, want application/pdf", file["contentType"])
	}
	if file["size"] != len(merged) {
		t.Fatalf("size = %v, want %d", file["size"], len(merged))
	}

	summary, ok := metadata["pdf"].(map[string]any)
	if !ok {
		t.Fatalf("pdf summary type = %T, want map[string]any", metadata["pdf"])
	}
	if summary["inputCount"] != 3 {
		t.Fatalf("inputCount = %v, want 3", summary["inputCount"])
	}
	if summary["pageCount"] != 3 {
		t.Fatalf("pageCount = %v, want 3", summary["pageCount"])
	}
}

func TestMergeCorruptInputRejected(t *testing.T) {
	valid := markerPDF(t, "MARKERALPHA")
	corrupt := append([]byte("%PDF-1.4\n"), []byte(strings.Repeat("garbage ", 200))...)

	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	_, err := execute(t, n, []any{valid, corrupt})
	if err == nil {
		t.Fatal("corrupt input should produce a node error")
	}
	if !strings.Contains(err.Error(), "pdf-merge") {
		t.Fatalf("error = %v, want pdf-merge prefix", err)
	}
	if !strings.Contains(err.Error(), "payload[1]") {
		t.Fatalf("error = %v, want failing input index payload[1]", err)
	}
}

func encryptedPDF(t *testing.T, raw []byte) []byte {
	t.Helper()
	conf := model.NewAESConfiguration("user-secret", "owner-secret", 256)
	conf.Offline = true
	conf.CheckFileNameExt = false
	var buf bytes.Buffer
	if err := api.Encrypt(context.Background(), bytes.NewReader(raw), &buf, conf); err != nil {
		t.Fatalf("encrypt PDF fixture: %v", err)
	}
	if buf.Len() == 0 {
		t.Fatal("encrypted PDF fixture is empty")
	}
	return buf.Bytes()
}

func TestMergeEncryptedInaccessibleInputRejectedWithIndex(t *testing.T) {
	valid := markerPDF(t, "MARKERALPHA")
	encrypted := encryptedPDF(t, markerPDF(t, "MARKERBRAVO"))

	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	_, err := execute(t, n, []any{valid, encrypted})
	if err == nil {
		t.Fatal("encrypted input should produce a node error")
	}
	if !strings.Contains(err.Error(), "payload[1]") {
		t.Fatalf("error = %v, want failing input index payload[1]", err)
	}
}

func TestMergeContextCancellationPropagates(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	valid := markerPDF(t, "MARKERALPHA")
	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	_, err := n.Execute(ctx, nodestore.NewMessage().SetPayload([]any{valid}))
	if err == nil {
		t.Fatal("cancelled context should produce a node error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v (%T), want errors.Is context.Canceled", err, err)
	}
}

func TestMergeInputErrors(t *testing.T) {
	valid := markerPDF(t, "MARKERALPHA")
	cases := []struct {
		name    string
		cfg     *Config
		payload any
		want    string
	}{
		{
			name:    "missing property",
			cfg:     &Config{Property: "payload.pdfs", MaxBytes: pdfio.DefaultMaxBytes},
			payload: map[string]any{"other": valid},
			want:    `input property "payload.pdfs" not found`,
		},
		{
			name:    "non array scalar",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes},
			payload: valid,
			want:    "must be an ordered array",
		},
		{
			name:    "non array map",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes},
			payload: map[string]any{"a": valid},
			want:    "must be an ordered array",
		},
		{
			name:    "empty array",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes},
			payload: []any{},
			want:    "empty array",
		},
		{
			name:    "non pdf item",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes},
			payload: []any{valid, []byte("definitely not a pdf")},
			want:    "is not a PDF",
		},
		{
			name:    "empty item",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes},
			payload: []any{valid, []byte{}},
			want:    "is empty",
		},
		{
			name:    "wrong item type",
			cfg:     &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes},
			payload: []any{valid, 42},
			want:    "must contain PDF bytes",
		},
		{
			name:    "oversized item",
			cfg:     &Config{Property: "payload", MaxBytes: len(valid) - 1},
			payload: []any{valid},
			want:    "too large",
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

func TestMergeItemErrorIdentifiesIndex(t *testing.T) {
	valid := markerPDF(t, "MARKERALPHA")
	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	_, err := execute(t, n, []any{valid, []byte("not a pdf")})
	if err == nil || !strings.Contains(err.Error(), "payload[1]") {
		t.Fatalf("error = %v, want item index reference payload[1]", err)
	}
}

func TestMergeRejectsInvalidConfig(t *testing.T) {
	valid := markerPDF(t, "MARKERALPHA")
	n := newNode(&Config{Property: "payload", MaxBytes: -10})
	if _, err := execute(t, n, []any{valid}); err == nil || !strings.Contains(err.Error(), "maxBytes must be positive") {
		t.Fatalf("invalid config error = %v, want maxBytes rejection", err)
	}
}

func TestMergeSingleInput(t *testing.T) {
	valid := markerPDF(t, "MARKERALPHA")
	n := newNode(&Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes})
	out, err := execute(t, n, []any{valid})
	if err != nil {
		t.Fatalf("single-input merge failed: %v", err)
	}
	summary, ok := out.GetMetadata()["pdf"].(map[string]any)
	if !ok {
		t.Fatalf("pdf summary type = %T, want map[string]any", out.GetMetadata()["pdf"])
	}
	if summary["inputCount"] != 1 || summary["pageCount"] != 1 {
		t.Fatalf("summary = %v, want inputCount=1 pageCount=1", summary)
	}
}
