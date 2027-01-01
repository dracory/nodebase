package pdfhtml

// Pack-local unit tests for the pdf-html node — HTML rendering,
// metadata stamping, configurable input property, input limits, and
// the no-remote-fetch security boundary.

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/carlos7ags/folio/reader"
	"github.com/dracory/nodebase"
	"github.com/dracory/nodebase/fsout"
	"github.com/dracory/nodebase/internal/testhost"
	nodestore "github.com/dracory/nodestore"
)

func assertPDFTextContains(t *testing.T, pdf []byte, expected ...string) {
	t.Helper()
	parsed, err := reader.Parse(pdf)
	if err != nil {
		t.Fatalf("generated PDF does not parse: %v", err)
	}
	var all strings.Builder
	for i := range parsed.PageCount() {
		page, err := parsed.Page(i)
		if err != nil {
			t.Fatalf("Page(%d): %v", i, err)
		}
		text, err := page.ExtractText()
		if err != nil {
			t.Fatalf("ExtractText page %d: %v", i, err)
		}
		all.WriteString(text)
		all.WriteByte('\n')
	}
	normalized := strings.Join(strings.Fields(all.String()), " ")
	for _, want := range expected {
		if !strings.Contains(normalized, want) {
			t.Fatalf("extracted PDF text missing %q; got %q", want, normalized)
		}
	}
}

func newNode(cfg *Config) *Node {
	return NewNode(nodestore.NewNode("p1", "pdf-html").SetWorkflowID("wf"), cfg)
}

func execute(t *testing.T, n *Node, payload any) (nodestore.MessageInterface, error) {
	t.Helper()
	return n.Execute(context.Background(), nodestore.NewMessage().SetPayload(payload))
}

func TestHTMLToPDFAndFileMetadata(t *testing.T) {
	n := newNode(&Config{Property: "payload", Filename: "report"})
	input := `<html><head><style>
h1 { color: #204080 }
table { border-collapse: collapse }
td, th { border: 1px solid #999; padding: 4px }
</style></head><body><h1>Report</h1><p>Generated from HTML.</p>
<table><thead><tr><th>Name</th><th>Value</th></tr></thead><tbody><tr><td>A</td><td>1</td></tr></tbody></table>
</body></html>`

	out, err := execute(t, n, input)
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	pdf, ok := out.GetPayload().([]byte)
	if !ok {
		t.Fatalf("payload type = %T, want []byte", out.GetPayload())
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Fatal("output does not have a PDF header")
	}
	if !bytes.Contains(pdf, []byte("%%EOF")) {
		t.Fatal("output does not contain a PDF EOF marker")
	}
	if len(pdf) < 500 {
		t.Fatalf("PDF is trivially small: %d bytes", len(pdf))
	}
	assertPDFTextContains(t, pdf, "Report", "Generated from HTML.", "Name", "Value")

	metadata := out.GetMetadata()
	if metadata["filename"] != "report.pdf" {
		t.Fatalf("filename metadata wrong: %v", metadata)
	}
	file, ok := metadata["file"].(map[string]any)
	if !ok {
		t.Fatalf("file metadata missing or wrong type: %T", metadata["file"])
	}
	if file["suggestedName"] != "report.pdf" || file["contentType"] != "application/pdf" || file["size"].(int) != len(pdf) {
		t.Fatalf("file metadata wrong: %v", file)
	}
}

func TestCustomInputPropertyAndByteInput(t *testing.T) {
	n := newNode(&Config{Property: "payload.html", Filename: "nested.pdf"})
	out, err := execute(t, n, map[string]any{"html": []byte("<html><body><p>Nested input</p></body></html>")})
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if !bytes.HasPrefix(out.GetPayload().([]byte), []byte("%PDF-")) {
		t.Fatal("output is not a PDF")
	}
}

func TestOutputFeedsFsOutNode(t *testing.T) {
	n := newNode(&Config{Property: "payload", Filename: "report"})
	out, err := execute(t, n, "<html><body><p>write me</p></body></html>")
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	pdf := out.GetPayload().([]byte)

	dir := t.TempDir()
	writer := fsout.NewFsOutNode(
		nodestore.NewNode("out1", "fsOut").SetWorkflowID("wf"),
		&fsout.FsOutConfig{Location: dir, FilenameType: "msg", OverwriteFile: "true"},
		testhost.New(nodebase.FileAccessUnrestricted, ""),
	)
	writtenMsg, err := writer.Execute(context.Background(), out)
	if err != nil {
		t.Fatalf("fsOut write failed: %v", err)
	}
	path, ok := writtenMsg.GetMetadata()["filename"].(string)
	if !ok || path == "" {
		t.Fatalf("fsOut did not stamp a written path: %v", writtenMsg.GetMetadata())
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("written PDF unreadable: %v", err)
	}
	if !bytes.Equal(written, pdf) {
		t.Fatalf("written bytes differ: %d bytes written, %d rendered", len(written), len(pdf))
	}
}

func TestMissingEmptyAndOversizedInput(t *testing.T) {
	n := newNode(&Config{Property: "payload", Filename: "out.pdf"})
	if _, err := execute(t, n, ""); err == nil {
		t.Fatal("empty HTML should fail")
	}
	if _, err := execute(t, n, map[string]any{"other": "<p>wrong place</p>"}); err == nil {
		t.Fatal("missing input property should fail")
	}

	oversized := "<html><body><p>" + strings.Repeat("x", maxHTMLBytes) + "</p></body></html>"
	if len(oversized) <= maxHTMLBytes {
		t.Fatalf("test input did not exceed limit: %d <= %d", len(oversized), maxHTMLBytes)
	}
	if _, err := execute(t, n, oversized); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized input error = %v, want too-large rejection", err)
	}
}

func TestMalformedHTMLTolerated(t *testing.T) {
	n := newNode(&Config{Property: "payload", Filename: "malformed.pdf"})
	out, err := execute(t, n, `<html><body><h1>broken<tr><td>cell`)
	if err != nil {
		t.Fatalf("malformed HTML should be tolerated by the HTML parser: %v", err)
	}
	if !bytes.HasPrefix(out.GetPayload().([]byte), []byte("%PDF-")) {
		t.Fatal("output is not a PDF")
	}
}

func TestConversionElementAndDepthLimits(t *testing.T) {
	n := newNode(&Config{Property: "payload", Filename: "limited.pdf"})

	tooDeep := strings.Repeat("<div>", maxHTMLDepth+10) + "x" + strings.Repeat("</div>", maxHTMLDepth+10)
	if _, err := execute(t, n, tooDeep); err == nil || !strings.Contains(err.Error(), "nesting depth exceeded") {
		t.Fatalf("over-deep HTML error = %v, want depth-limit rejection", err)
	}

	tooMany := "<html><body>" + strings.Repeat("<p>x</p>", maxHTMLElements+1) + "</body></html>"
	if _, err := execute(t, n, tooMany); err == nil || !strings.Contains(err.Error(), "element count exceeded") {
		t.Fatalf("over-large element count error = %v, want element-limit rejection", err)
	}
}

func TestDataURIImageRenders(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 200, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode test PNG: %v", err)
	}
	input := `<html><body><p>image below</p><img alt="pixel" src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngBuf.Bytes()) + `"></body></html>`

	n := newNode(&Config{Property: "payload", Filename: "image.pdf"})
	out, err := execute(t, n, input)
	if err != nil {
		t.Fatalf("data-URI image render failed: %v", err)
	}
	if !bytes.HasPrefix(out.GetPayload().([]byte), []byte("%PDF-")) {
		t.Fatal("output is not a PDF")
	}
}

func TestRemoteImageIsNotFetched(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "image/png")
	}))
	defer server.Close()

	n := newNode(&Config{Property: "payload", Filename: "remote.pdf"})
	input := `<html><body><p>remote asset</p><img src="` + server.URL + `/image.png" alt="remote"></body></html>`
	_, err := execute(t, n, input)
	if err == nil {
		t.Fatal("remote asset should fail closed when strict assets are enabled")
	}
	if hits != 0 {
		t.Fatalf("remote server received %d requests; want zero", hits)
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	n := newNode(&Config{Property: "payload", Filename: "same.pdf"})
	input := "<html><body><p>deterministic output</p></body></html>"
	first, err := execute(t, n, input)
	if err != nil {
		t.Fatalf("first render failed: %v", err)
	}
	second, err := execute(t, n, input)
	if err != nil {
		t.Fatalf("second render failed: %v", err)
	}
	if !bytes.Equal(first.GetPayload().([]byte), second.GetPayload().([]byte)) {
		t.Fatal("identical HTML produced different PDF bytes")
	}
}
