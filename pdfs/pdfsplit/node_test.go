package pdfsplit

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dracory/nodebase"
	joinnode "github.com/dracory/nodebase/join"
	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/jung-kurt/gofpdf/v2"
	pdfreader "github.com/ledongthuc/pdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func newNode(cfg *Config) *Node {
	return NewNode(nodestore.NewNode("p1", "pdf-split").SetWorkflowID("wf"), cfg)
}

func executeAndExpand(t *testing.T, n *Node, msg nodestore.MessageInterface) []nodestore.MessageInterface {
	t.Helper()
	out, err := n.Execute(context.Background(), msg)
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if out.GetPayload() != nil {
		t.Fatalf("prototype payload = %T, want nil lightweight shell", out.GetPayload())
	}
	return n.Expand(out)
}

func multiPagePDF(t *testing.T, pages int) []byte {
	t.Helper()
	doc := gofpdf.New("P", "mm", "A4", "")
	doc.SetTitle("Split Fixture", true)
	doc.SetCreationDate(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	for page := 1; page <= pages; page++ {
		doc.AddPage()
		doc.SetFont("Helvetica", "", 18)
		doc.Cell(0, 10, fmt.Sprintf("SPLITMARKER%03d", page))
	}
	var buf bytes.Buffer
	if err := doc.Output(&buf); err != nil {
		t.Fatalf("generate PDF fixture: %v", err)
	}
	return buf.Bytes()
}

func marker(page int) string {
	return fmt.Sprintf("SPLITMARKER%03d", page)
}

func pdfPageCount(t *testing.T, raw []byte) int {
	t.Helper()
	count, err := api.PageCount(context.Background(), bytes.NewReader(raw), pdfio.Configuration())
	if err != nil {
		t.Fatalf("read output PDF page count: %v", err)
	}
	return count
}

func requireValidPDF(t *testing.T, raw []byte) {
	t.Helper()
	if err := api.Validate(context.Background(), bytes.NewReader(raw), pdfio.Configuration(), nil); err != nil {
		t.Fatalf("output is not a valid PDF: %v", err)
	}
}

func plainText(t *testing.T, raw []byte) string {
	t.Helper()
	r, err := pdfreader.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open output PDF for text extraction: %v", err)
	}
	plain, err := r.GetPlainText()
	if err != nil {
		t.Fatalf("extract output PDF text: %v", err)
	}
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(plain); err != nil {
		t.Fatalf("read output PDF text: %v", err)
	}
	return buf.String()
}

func payloadBytes(t *testing.T, msg nodestore.MessageInterface) []byte {
	t.Helper()
	raw, ok := msg.GetPayload().([]byte)
	if !ok {
		t.Fatalf("payload type = %T, want []byte", msg.GetPayload())
	}
	if len(raw) == 0 {
		t.Fatal("payload PDF is empty")
	}
	return raw
}

func partsMap(t *testing.T, msg nodestore.MessageInterface) map[string]any {
	t.Helper()
	parts, ok := msg.GetMetadata()["parts"].(map[string]any)
	if !ok {
		t.Fatalf("parts metadata type = %T, want map[string]any", msg.GetMetadata()["parts"])
	}
	return parts
}

func pdfSplitMap(t *testing.T, msg nodestore.MessageInterface) map[string]any {
	t.Helper()
	pdfSplit, ok := msg.GetMetadata()["pdfSplit"].(map[string]any)
	if !ok {
		t.Fatalf("pdfSplit metadata type = %T, want map[string]any", msg.GetMetadata()["pdfSplit"])
	}
	return pdfSplit
}

func requireMarkersInOrder(t *testing.T, raw []byte, pages ...int) {
	t.Helper()
	text := plainText(t, raw)
	offset := 0
	for _, page := range pages {
		idx := strings.Index(text[offset:], marker(page))
		if idx < 0 {
			t.Fatalf("output missing marker for page %d after offset %d; text=%q", page, offset, text)
		}
		offset += idx + len(marker(page))
	}
}

func TestPageModeEmitsOneValidPDFPerPageInOrder(t *testing.T) {
	const pageCount = 4
	n := newNode(&Config{Mode: "pages"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(multiPagePDF(t, pageCount)))
	if len(outs) != pageCount {
		t.Fatalf("output count = %d, want %d", len(outs), pageCount)
	}

	var groupID string
	for i, out := range outs {
		raw := payloadBytes(t, out)
		requireValidPDF(t, raw)
		if got := pdfPageCount(t, raw); got != 1 {
			t.Fatalf("output %d page count = %d, want 1", i, got)
		}
		requireMarkersInOrder(t, raw, i+1)

		parts := partsMap(t, out)
		if parts["type"] != "array" || parts["index"] != i || parts["count"] != pageCount {
			t.Fatalf("output %d parts frame wrong: %v", i, parts)
		}
		if i == 0 {
			var ok bool
			groupID, ok = parts["id"].(string)
			if !ok || !strings.HasPrefix(groupID, "parts-") {
				t.Fatalf("parts id missing or wrong: %v", parts)
			}
		} else if parts["id"] != groupID {
			t.Fatalf("output %d group id = %v, want shared %q", i, parts["id"], groupID)
		}

		page := i + 1
		pdfSplit := pdfSplitMap(t, out)
		for key, want := range map[string]any{
			"mode":            "pages",
			"pageRange":       fmt.Sprintf("%d", page),
			"startPage":       page,
			"endPage":         page,
			"pageCount":       1,
			"sourcePageCount": pageCount,
			"outputIndex":     i,
		} {
			if pdfSplit[key] != want {
				t.Fatalf("output %d pdfSplit[%q] = %v, want %v; metadata=%v", i, key, pdfSplit[key], want, pdfSplit)
			}
		}

		wantName := fmt.Sprintf("split-page-%04d.pdf", page)
		if out.GetMetadata()["filename"] != wantName {
			t.Fatalf("output %d filename = %v, want %q", i, out.GetMetadata()["filename"], wantName)
		}
	}
}

func TestRangesModeProducesConfiguredOutputs(t *testing.T) {
	n := newNode(&Config{Mode: "ranges", Ranges: "1-3;5\n2,4"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(multiPagePDF(t, 5)))
	if len(outs) != 3 {
		t.Fatalf("output count = %d, want 3", len(outs))
	}

	expected := []struct {
		expression string
		pages      []int
		filename   string
	}{
		{expression: "1-3", pages: []int{1, 2, 3}, filename: "split-pages-0001-0003.pdf"},
		{expression: "5", pages: []int{5}, filename: "split-page-0005.pdf"},
		{expression: "2,4", pages: []int{2, 4}, filename: "split-output-0003-pages-2-4.pdf"},
	}
	for i, want := range expected {
		raw := payloadBytes(t, outs[i])
		requireValidPDF(t, raw)
		if got := pdfPageCount(t, raw); got != len(want.pages) {
			t.Fatalf("output %d page count = %d, want %d", i, got, len(want.pages))
		}
		requireMarkersInOrder(t, raw, want.pages...)

		parts := partsMap(t, outs[i])
		if parts["type"] != "array" || parts["index"] != i || parts["count"] != len(expected) {
			t.Fatalf("output %d parts frame wrong: %v", i, parts)
		}
		pdfSplit := pdfSplitMap(t, outs[i])
		if pdfSplit["mode"] != "ranges" || pdfSplit["pageRange"] != want.expression || pdfSplit["pageCount"] != len(want.pages) || pdfSplit["sourcePageCount"] != 5 || pdfSplit["outputIndex"] != i {
			t.Fatalf("output %d pdfSplit metadata wrong: %v", i, pdfSplit)
		}
		if pdfSplit["startPage"] != want.pages[0] || pdfSplit["endPage"] != want.pages[len(want.pages)-1] {
			t.Fatalf("output %d start/end metadata wrong: %v", i, pdfSplit)
		}
		if outs[i].GetMetadata()["filename"] != want.filename {
			t.Fatalf("output %d filename = %v, want %q", i, outs[i].GetMetadata()["filename"], want.filename)
		}
	}
}

func TestEvenOddAndOpenEndedRanges(t *testing.T) {
	n := newNode(&Config{Mode: "ranges", Ranges: "even;odd;3-"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(multiPagePDF(t, 5)))
	if len(outs) != 3 {
		t.Fatalf("output count = %d, want 3", len(outs))
	}
	requireMarkersInOrder(t, payloadBytes(t, outs[0]), 2, 4)
	requireMarkersInOrder(t, payloadBytes(t, outs[1]), 1, 3, 5)
	requireMarkersInOrder(t, payloadBytes(t, outs[2]), 3, 4, 5)
}

func TestCommaSelectionPreservesCustomOrderAndDuplicates(t *testing.T) {
	n := newNode(&Config{Mode: "ranges", Ranges: "4,2,4"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(multiPagePDF(t, 5)))
	if len(outs) != 1 {
		t.Fatalf("output count = %d, want 1", len(outs))
	}
	raw := payloadBytes(t, outs[0])
	if got := pdfPageCount(t, raw); got != 3 {
		t.Fatalf("custom sequence page count = %d, want 3", got)
	}
	requireMarkersInOrder(t, raw, 4, 2, 4)
}

func TestNestedPartsMetadataIsPreserved(t *testing.T) {
	outer := map[string]any{"id": "outer-group", "type": "string", "index": 1, "count": 2, "custom": "unchanged"}
	msg := nodestore.NewMessage().SetPayload(multiPagePDF(t, 2))
	msg.SetMetadata(map[string]any{"parts": outer, "keep": "yes"})

	n := newNode(&Config{Mode: "pages"})
	outs := executeAndExpand(t, n, msg)
	if len(outs) != 2 {
		t.Fatalf("output count = %d, want 2", len(outs))
	}
	for i, out := range outs {
		parts := partsMap(t, out)
		nested, ok := parts["parts"].(map[string]any)
		if !ok {
			t.Fatalf("output %d nested parts type = %T", i, parts["parts"])
		}
		if nested["id"] != "outer-group" || nested["index"] != 1 || nested["custom"] != "unchanged" {
			t.Fatalf("output %d nested parts wrong: %v", i, nested)
		}
		if out.GetMetadata()["keep"] != "yes" {
			t.Fatalf("output %d did not preserve unrelated metadata: %v", i, out.GetMetadata())
		}
	}
}

func TestCustomInputPropertyOutputsPDFPayload(t *testing.T) {
	raw := multiPagePDF(t, 2)
	n := newNode(&Config{Property: "payload.pdf", Mode: "pages"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(map[string]any{"pdf": raw}))
	if len(outs) != 2 {
		t.Fatalf("output count = %d, want 2", len(outs))
	}
	requireValidPDF(t, payloadBytes(t, outs[0]))
}

func TestInvalidRangeSyntaxIsRejected(t *testing.T) {
	badRanges := []string{
		"",
		"   ",
		";",
		"1;",
		";1",
		"1;;2",
		"1,,2",
		"x",
		"0",
		"-1",
		"1-0",
		"3-2",
		"1-2-3",
		"1, 2",
		"!2",
		"l",
	}
	for _, ranges := range badRanges {
		t.Run(fmt.Sprintf("%q", ranges), func(t *testing.T) {
			n := newNode(&Config{Mode: "ranges", Ranges: ranges})
			_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(multiPagePDF(t, 3)))
			if err == nil || !strings.Contains(err.Error(), "pdf-split:") {
				t.Fatalf("error = %v, want pdf-split syntax rejection", err)
			}
		})
	}
}

func TestFactoryValidatesConfiguration(t *testing.T) {
	bad := nodestore.NewNode("bad", "pdf-split").SetData(map[string]any{
		"mode":   "ranges",
		"ranges": "2-1",
	})
	if _, err := factory(bad, nil); err == nil || !strings.Contains(err.Error(), "ranges") {
		t.Fatalf("factory error = %v, want invalid range rejection", err)
	}

	good := nodestore.NewNode("good", "pdf-split").SetData(map[string]any{
		"mode":   "ranges",
		"ranges": "1-2;3",
	})
	if _, err := factory(good, nil); err != nil {
		t.Fatalf("factory rejected valid ranges config: %v", err)
	}
}

func TestOutOfRangeRangesAreInputErrors(t *testing.T) {
	for _, spec := range []string{"3", "2-3", "3-"} {
		t.Run(spec, func(t *testing.T) {
			n := newNode(&Config{Mode: "ranges", Ranges: spec})
			_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(multiPagePDF(t, 2)))
			if err == nil || !strings.Contains(err.Error(), "out of range") {
				t.Fatalf("error = %v, want out-of-range rejection", err)
			}
		})
	}
}

func TestEmptyResolvedSelectionIsRejected(t *testing.T) {
	n := newNode(&Config{Mode: "ranges", Ranges: "even"})
	_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(multiPagePDF(t, 1)))
	if err == nil || !strings.Contains(err.Error(), "resolves to no pages") {
		t.Fatalf("error = %v, want empty-selection rejection", err)
	}
}

func TestInputErrors(t *testing.T) {
	valid := multiPagePDF(t, 2)
	corrupt := append([]byte("%PDF-1.4\n"), []byte(strings.Repeat("garbage ", 200))...)
	cases := []struct {
		name    string
		cfg     *Config
		payload any
		want    string
	}{
		{name: "missing property", cfg: &Config{Property: "payload.pdf"}, payload: map[string]any{"other": valid}, want: `input property "payload.pdf" not found`},
		{name: "empty input", cfg: &Config{Property: "payload"}, payload: []byte{}, want: "is empty"},
		{name: "wrong type", cfg: &Config{Property: "payload"}, payload: 123, want: "must contain PDF bytes"},
		{name: "not pdf", cfg: &Config{Property: "payload"}, payload: "not a pdf", want: "is not a PDF"},
		{name: "oversized", cfg: &Config{Property: "payload", MaxBytes: 16}, payload: valid, want: "too large"},
		{name: "corrupt pdf", cfg: &Config{Property: "payload"}, payload: corrupt, want: "invalid or unreadable PDF"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := newNode(tc.cfg)
			_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(tc.payload))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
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

func TestEncryptedInaccessibleInputRejected(t *testing.T) {
	raw := encryptedPDF(t, multiPagePDF(t, 2))
	n := newNode(&Config{Mode: "pages"})
	_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(raw))
	if err == nil || !strings.Contains(err.Error(), "pdf-split:") {
		t.Fatalf("error = %v, want pdf-split rejection for inaccessible encrypted input", err)
	}
}

func TestConfigurationErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  *Config
		want string
	}{
		{name: "invalid mode", cfg: &Config{Mode: "chunks"}, want: "mode must be"},
		{name: "negative maxBytes", cfg: &Config{MaxBytes: -1}, want: "maxBytes must be positive"},
		{name: "empty ranges", cfg: &Config{Mode: "ranges"}, want: "at least one page-selection group"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newNode(tc.cfg)
			_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(multiPagePDF(t, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}

	zeroDefault := newNode(&Config{MaxBytes: 0})
	if zeroDefault.cfg.MaxBytes != pdfio.DefaultMaxBytes {
		t.Fatalf("zero maxBytes normalized to %d, want default %d", zeroDefault.cfg.MaxBytes, pdfio.DefaultMaxBytes)
	}
}

func TestFileMetadataStamping(t *testing.T) {
	msg := nodestore.NewMessage().SetPayload(multiPagePDF(t, 3))
	n := newNode(&Config{Mode: "ranges", Ranges: "2-3"})
	outs := executeAndExpand(t, n, msg)
	if len(outs) != 1 {
		t.Fatalf("output count = %d, want 1", len(outs))
	}

	out := outs[0]
	content := payloadBytes(t, out)
	if out.GetMetadata()["filename"] != "split-pages-0002-0003.pdf" {
		t.Fatalf("filename = %v, want split-pages-0002-0003.pdf", out.GetMetadata()["filename"])
	}
	file, ok := out.GetMetadata()["file"].(map[string]any)
	if !ok {
		t.Fatalf("file metadata type = %T", out.GetMetadata()["file"])
	}
	if file["suggestedName"] != "split-pages-0002-0003.pdf" || file["contentType"] != pdfio.PDFContentType || file["size"] != len(content) {
		t.Fatalf("file metadata wrong: %v", file)
	}
}

func TestDuplicateRangeFilenamesAreUnique(t *testing.T) {
	n := newNode(&Config{Mode: "ranges", Ranges: "1;1"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(multiPagePDF(t, 2)))
	if len(outs) != 2 {
		t.Fatalf("output count = %d, want 2", len(outs))
	}
	first := outs[0].GetMetadata()["filename"]
	second := outs[1].GetMetadata()["filename"]
	if first == "" || second == "" || first == second {
		t.Fatalf("duplicate range filenames are not unique: %q and %q", first, second)
	}
}

func TestContextCancellationPropagates(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := newNode(&Config{Mode: "pages"})
	_, err := n.Execute(ctx, nodestore.NewMessage().SetPayload(multiPagePDF(t, 2)))
	if err == nil {
		t.Fatal("cancelled context should produce a node error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v (%T), want errors.Is context.Canceled", err, err)
	}
}

// splitJoinFakeHost implements the nodebase.NodeHost state hook needed by
// the real join node. It is intentionally local to this integration test so
// the test exercises the production join implementation rather than a mock
// of the parts contract.
type splitJoinFakeHost struct {
	states map[string]interface{}
}

func newSplitJoinFakeHost() *splitJoinFakeHost {
	return &splitJoinFakeHost{states: map[string]interface{}{}}
}

func (h *splitJoinFakeHost) Emit(wf, nodeID string, p nodestore.MessageInterface, ports []string) error {
	return nil
}
func (h *splitJoinFakeHost) EmitEvent(wf, nodeID, name, level, message string) {}
func (h *splitJoinFakeHost) InjectMessage(wf, from string, p nodestore.MessageInterface) (string, chan nodestore.MessageInterface, error) {
	return "", nil, nil
}
func (h *splitJoinFakeHost) ResolveResponse(id string, p nodestore.MessageInterface) error {
	return nil
}
func (h *splitJoinFakeHost) DiscardPending(id string) {}
func (h *splitJoinFakeHost) LookupNode(wf, nodeID string) (nodestore.NodeInterface, bool) {
	return nil, false
}
func (h *splitJoinFakeHost) RunningFlow(wf string) (nodestore.WorkflowInterface, bool) {
	return nil, false
}
func (h *splitJoinFakeHost) RunContext(wf string) context.Context { return context.Background() }
func (h *splitJoinFakeHost) GetOrCreateNodeState(wf, nodeID string, f func() interface{}) interface{} {
	key := wf + "/" + nodeID
	if state, ok := h.states[key]; ok {
		return state
	}
	state := f()
	h.states[key] = state
	return state
}
func (h *splitJoinFakeHost) ExecuteDownstream(ctx context.Context, wf, from string, w nodestore.WorkflowInterface, p nodestore.MessageInterface, ports []string) {
}
func (h *splitJoinFakeHost) NodeEnv(wf, nodeID, name string) (interface{}, bool) {
	return nil, false
}
func (h *splitJoinFakeHost) ResolvedContextStore() nodebase.ContextStore { return nil }
func (h *splitJoinFakeHost) LoadTLSConfig(wf, ref string) (*tls.Config, error) {
	return nil, nil
}
func (h *splitJoinFakeHost) FileRootPath() string                  { return "" }
func (h *splitJoinFakeHost) ExecAllowed() bool                     { return false }
func (h *splitJoinFakeHost) SharedHTTPRouter() nodebase.HTTPRouter { return nil }
func (h *splitJoinFakeHost) HTTPAuthFunc() func(r *http.Request) (string, bool) {
	return nil
}
func (h *splitJoinFakeHost) QueueService() nodebase.QueueService { return nil }

func TestSplitOutputsJoinAsOrderedArrayForMerge(t *testing.T) {
	n := newNode(&Config{Mode: "pages"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(multiPagePDF(t, 3)))
	if len(outs) != 3 {
		t.Fatalf("output count = %d, want 3", len(outs))
	}

	host := newSplitJoinFakeHost()
	join := joinnode.NewJoinNode(nodestore.NewNode("j1", "join").SetWorkflowID("wf"), &joinnode.JoinConfig{}, host)

	// Arrive out of order: join must order by parts.index, not arrival order.
	var joined nodestore.MessageInterface
	for _, part := range []nodestore.MessageInterface{outs[2], outs[0], outs[1]} {
		out, err := join.Execute(context.Background(), part)
		if err != nil {
			t.Fatalf("join execute failed: %v", err)
		}
		if out != nil {
			joined = out
		}
	}
	if joined == nil {
		t.Fatal("join did not complete the pdf-split sequence")
	}
	arr, ok := joined.GetPayload().([]interface{})
	if !ok || len(arr) != 3 {
		t.Fatalf("joined payload type/length = %T/%v, want []interface{} with 3 PDFs", joined.GetPayload(), joined.GetPayload())
	}
	for i, item := range arr {
		raw, ok := item.([]byte)
		if !ok {
			t.Fatalf("joined item %d type = %T, want []byte", i, item)
		}
		requireMarkersInOrder(t, raw, i+1)
	}
	if _, exists := joined.GetMetadata()["parts"]; exists {
		t.Fatalf("completed join should pop the pdf-split parts frame: %v", joined.GetMetadata()["parts"])
	}
}

func TestRegistration(t *testing.T) {
	reg, ok := nodebase.RegisteredNode("pdf-split")
	if !ok {
		t.Fatal("pdf-split is not registered")
	}
	if reg.Descriptor.Type != "pdf-split" || reg.Descriptor.Category != "Document" {
		t.Fatalf("registration descriptor wrong: %+v", reg.Descriptor)
	}
	if reg.Descriptor.Schema == nil || reg.Descriptor.EditorHTML == "" {
		t.Fatal("registration should include schema and embedded editor HTML")
	}
}
