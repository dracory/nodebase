package pdfextract

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dracory/nodebase"
	joinnode "github.com/dracory/nodebase/join"
	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/jung-kurt/gofpdf/v2"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

func newNode(cfg *Config) *Node {
	return NewNode(nodestore.NewNode("p1", "pdf-extract").SetWorkflowID("wf"), cfg)
}

func executeAndExpand(t *testing.T, n *Node, msg nodestore.MessageInterface) []nodestore.MessageInterface {
	t.Helper()
	out, err := n.Execute(context.Background(), msg)
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	return n.Expand(out)
}

func testPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png fixture: %v", err)
	}
	return buf.Bytes()
}

func fixturePNGs(t *testing.T) (red, blue []byte) {
	t.Helper()
	return testPNG(t, color.RGBA{R: 255, A: 255}), testPNG(t, color.RGBA{B: 255, A: 255})
}

func imagePDF(t *testing.T) []byte {
	t.Helper()
	red, blue := fixturePNGs(t)
	doc := gofpdf.New("P", "mm", "A4", "")
	doc.SetCreationDate(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	doc.RegisterImageOptionsReader("red", gofpdf.ImageOptions{ImageType: "png"}, bytes.NewReader(red))
	doc.RegisterImageOptionsReader("blue", gofpdf.ImageOptions{ImageType: "png"}, bytes.NewReader(blue))
	doc.AddPage()
	doc.ImageOptions("red", 10, 10, 20, 20, false, gofpdf.ImageOptions{ImageType: "png"}, 0, "")
	doc.AddPage()
	doc.ImageOptions("blue", 10, 10, 20, 20, false, gofpdf.ImageOptions{ImageType: "png"}, 0, "")
	var buf bytes.Buffer
	if err := doc.Output(&buf); err != nil {
		t.Fatalf("generate image PDF fixture: %v", err)
	}
	return buf.Bytes()
}

func samePageImagePDF(t *testing.T) []byte {
	t.Helper()
	red, blue := fixturePNGs(t)
	doc := gofpdf.New("P", "mm", "A4", "")
	doc.SetCreationDate(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	doc.RegisterImageOptionsReader("red", gofpdf.ImageOptions{ImageType: "png"}, bytes.NewReader(red))
	doc.RegisterImageOptionsReader("blue", gofpdf.ImageOptions{ImageType: "png"}, bytes.NewReader(blue))
	doc.AddPage()
	doc.ImageOptions("blue", 10, 10, 20, 20, false, gofpdf.ImageOptions{ImageType: "png"}, 0, "")
	doc.ImageOptions("red", 40, 10, 20, 20, false, gofpdf.ImageOptions{ImageType: "png"}, 0, "")
	var buf bytes.Buffer
	if err := doc.Output(&buf); err != nil {
		t.Fatalf("generate same-page image PDF fixture: %v", err)
	}
	return buf.Bytes()
}

func plainPDF(t *testing.T) []byte {
	t.Helper()
	doc := gofpdf.New("P", "mm", "A4", "")
	doc.SetCreationDate(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	doc.AddPage()
	doc.SetFont("Helvetica", "", 12)
	doc.Cell(0, 10, "plain fixture")
	var buf bytes.Buffer
	if err := doc.Output(&buf); err != nil {
		t.Fatalf("generate plain PDF fixture: %v", err)
	}
	return buf.Bytes()
}

func compressedCommentPDF(t *testing.T, decodedSize int) []byte {
	t.Helper()
	pattern := []byte("% structural padding comment\n")
	decoded := bytes.Repeat(pattern, decodedSize/len(pattern)+1)[:decodedSize]
	decoded[decodedSize-1] = '\n'
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(decoded); err != nil {
		t.Fatalf("compress large content fixture: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("finish compressed content fixture: %v", err)
	}

	objects := map[int][]byte{
		1: []byte("<< /Type /Catalog /Pages 2 0 R >>"),
		2: []byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
		3: []byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] /Contents 4 0 R >>"),
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, 5)
	for objectNumber := 1; objectNumber <= 4; objectNumber++ {
		offsets[objectNumber] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", objectNumber)
		if objectNumber == 4 {
			fmt.Fprintf(&out, "<< /Length %d /Filter /FlateDecode >>\nstream\n", compressed.Len())
			out.Write(compressed.Bytes())
			out.WriteString("\nendstream")
		} else {
			out.Write(objects[objectNumber])
		}
		out.WriteString("\nendobj\n")
	}
	xrefOffset := out.Len()
	out.WriteString("xref\n0 5\n")
	out.WriteString("0000000000 65535 f \n")
	for objectNumber := 1; objectNumber <= 4; objectNumber++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[objectNumber])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)
	return out.Bytes()
}

func addMetadataStream(t *testing.T, ctx *model.Context, content string) *types.IndirectRef {
	t.Helper()
	sd := &types.StreamDict{Dict: types.NewDict(), Content: []byte(content)}
	sd.InsertName("Type", "Metadata")
	sd.InsertName("Subtype", "XML")
	if err := sd.Encode(); err != nil {
		t.Fatalf("encode metadata stream: %v", err)
	}
	ir, err := ctx.IndRefForNewObject(*sd)
	if err != nil {
		t.Fatalf("insert metadata stream: %v", err)
	}
	return ir
}

func xmpPDF(t *testing.T) (raw []byte, pageXMP, catalogXMP string) {
	t.Helper()
	pageXMP = "<xmp>page-metadata</xmp>"
	catalogXMP = "<xmp><rdf>catalog-metadata</rdf></xmp>"
	ctx, err := api.ReadAndValidate(context.Background(), bytes.NewReader(imagePDF(t)), pdfio.Configuration())
	if err != nil {
		t.Fatalf("read base PDF for XMP fixture: %v", err)
	}

	// Insert the page metadata object first and catalog metadata second. The
	// object numbers therefore differ deterministically and extraction order
	// can be asserted exactly.
	pageRef := addMetadataStream(t, ctx, pageXMP)
	pageDict, _, _, err := ctx.PageDict(context.Background(), 1, false)
	if err != nil {
		t.Fatalf("resolve first page dict: %v", err)
	}
	pageDict["Metadata"] = *pageRef

	catalogRef := addMetadataStream(t, ctx, catalogXMP)
	catalog, err := ctx.Catalog()
	if err != nil {
		t.Fatalf("resolve catalog: %v", err)
	}
	catalog["Metadata"] = *catalogRef

	var out bytes.Buffer
	if err := api.Write(context.Background(), ctx, &out, pdfio.Configuration()); err != nil {
		t.Fatalf("write XMP fixture: %v", err)
	}
	return out.Bytes(), pageXMP, catalogXMP
}

func attachmentPDF(t *testing.T) (raw []byte, alphaBytes, zetaBytes []byte, modified time.Time) {
	t.Helper()
	alphaBytes = []byte{0, 1, 2, 3, 254, 255}
	zetaBytes = []byte("zeta attachment bytes")
	modified = time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	dir := t.TempDir()
	alphaPath := filepath.Join(dir, "alpha.bin")
	zetaPath := filepath.Join(dir, "zeta.txt")
	if err := os.WriteFile(alphaPath, alphaBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zetaPath, zetaBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{alphaPath, zetaPath} {
		if err := os.Chtimes(p, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	err := api.AddAttachments(context.Background(), bytes.NewReader(plainPDF(t)), &out, []string{
		zetaPath + ",Zed description",
		alphaPath,
	}, false, pdfio.Configuration())
	if err != nil {
		t.Fatalf("add attachment fixtures: %v", err)
	}
	return out.Bytes(), alphaBytes, zetaBytes, modified
}

func payloadBytes(t *testing.T, msg nodestore.MessageInterface) []byte {
	t.Helper()
	raw, ok := msg.GetPayload().([]byte)
	if !ok {
		t.Fatalf("payload type = %T, want []byte", msg.GetPayload())
	}
	return raw
}

func metadataMap(t *testing.T, msg nodestore.MessageInterface, key string) map[string]any {
	t.Helper()
	value, ok := msg.GetMetadata()[key].(map[string]any)
	if !ok {
		t.Fatalf("metadata[%q] type = %T, want map[string]any", key, msg.GetMetadata()[key])
	}
	return value
}

func requireSource(t *testing.T, value any, raw []byte, pageCount int) {
	t.Helper()
	source, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("source type = %T, want map[string]any", value)
	}
	if len(source) != 3 {
		t.Fatalf("source keys = %v, want exactly byteSize/sha256/pageCount", source)
	}
	digest := sha256.Sum256(raw)
	for key, want := range map[string]any{
		"byteSize":  len(raw),
		"sha256":    hex.EncodeToString(digest[:]),
		"pageCount": pageCount,
	} {
		if source[key] != want {
			t.Fatalf("source[%q] = %v, want %v; source=%v", key, source[key], want, source)
		}
	}
}

func TestRegisteredSchemaExposesExactOperationsAndDocumentCategory(t *testing.T) {
	if pdfExtractNodeType != "pdf-extract" || pdfExtractNodeCategory != "Document" {
		t.Fatalf("node identity wrong: type=%q category=%q", pdfExtractNodeType, pdfExtractNodeCategory)
	}
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties type = %T", schema["properties"])
	}
	operation, ok := properties["operation"].(map[string]any)
	if !ok {
		t.Fatalf("schema operation type = %T", properties["operation"])
	}
	enum, ok := operation["enum"].([]string)
	if !ok {
		t.Fatalf("operation enum type = %T", operation["enum"])
	}
	want := []string{"metadata", "images", "attachments"}
	if len(enum) != len(want) {
		t.Fatalf("operation enum = %v, want %v", enum, want)
	}
	for i := range want {
		if enum[i] != want[i] {
			t.Fatalf("operation enum = %v, want %v", enum, want)
		}
	}
	if editorHTML == "" || !strings.Contains(editorHTML, "data-node-type") || !strings.Contains(editorHTML, "pdf-extract") {
		t.Fatalf("editor HTML missing pdf-extract node type: %q", editorHTML)
	}
}

func TestExtractionConfigurationsSeparateStructuralAndArtifactBudgets(t *testing.T) {
	structural := structuralConfiguration(1000)
	if structural.UnsupportedResourcePolicy != model.UnsupportedResourceFail {
		t.Fatalf("structural unsupported resource policy = %v, want fail", structural.UnsupportedResourcePolicy)
	}
	defaults := model.DefaultResourceLimits()
	if structural.Limits.MaxInputBytes != 1000 || structural.Limits.MaxDecodeBytes != defaults.MaxDecodeBytes || structural.Limits.MaxImageBytes != defaults.MaxImageBytes {
		t.Fatalf("structural resource limits wrong: %+v", structural.Limits)
	}

	artifact := artifactConfiguration(200, 300)
	if artifact.UnsupportedResourcePolicy != model.UnsupportedResourceFail {
		t.Fatalf("artifact unsupported resource policy = %v, want fail", artifact.UnsupportedResourcePolicy)
	}
	if artifact.Limits.MaxDecodeBytes != 200 || artifact.Limits.MaxImageBytes != 200 {
		t.Fatalf("artifact resource limits wrong: %+v", artifact.Limits)
	}

	artifact = artifactConfiguration(200, 50)
	if artifact.Limits.MaxDecodeBytes != 50 || artifact.Limits.MaxImageBytes != 50 {
		t.Fatalf("remaining total budget did not tighten decode/image limits: %+v", artifact.Limits)
	}

	artifact = artifactConfiguration(200, 0)
	if artifact.Limits.MaxDecodeBytes != 1 || artifact.Limits.MaxImageBytes != 1 {
		t.Fatalf("exhausted total budget should clamp to one rather than disable limits: %+v", artifact.Limits)
	}
}

func TestExecuteUsesTightArtifactConfiguration(t *testing.T) {
	raw := imagePDF(t)
	n := newNode(&Config{Operation: "images", MaxBytes: len(raw) + 1, MaxArtifactBytes: 1 << 20, MaxTotalBytes: 2 << 20})
	type configCall struct {
		maxArtifact  int
		remainingAll int
	}
	calls := []configCall{}
	n.artifactConfig = func(maxArtifactBytes, remainingTotalBytes int) *model.Configuration {
		calls = append(calls, configCall{maxArtifact: maxArtifactBytes, remainingAll: remainingTotalBytes})
		return artifactConfiguration(maxArtifactBytes, remainingTotalBytes)
	}
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(raw))
	if len(outs) != 2 {
		t.Fatalf("image output count = %d, want 2", len(outs))
	}
	if len(calls) != 1 {
		t.Fatalf("artifact configuration calls = %d, want 1: %+v", len(calls), calls)
	}
	want := configCall{maxArtifact: 1 << 20, remainingAll: 2 << 20}
	if calls[0] != want {
		t.Fatalf("artifact configuration call = %+v, want %+v", calls[0], want)
	}
}

func TestAttachmentExtractionTightensRemainingTotalBudgetPerCall(t *testing.T) {
	raw, alphaBytes, _, _ := attachmentPDF(t)
	n := newNode(&Config{Operation: "attachments", MaxBytes: len(raw) + 1, MaxArtifactBytes: 1000, MaxTotalBytes: 10000})
	remainingByCall := []int{}
	n.artifactConfig = func(maxArtifactBytes, remainingTotalBytes int) *model.Configuration {
		remainingByCall = append(remainingByCall, remainingTotalBytes)
		return artifactConfiguration(maxArtifactBytes, remainingTotalBytes)
	}
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(raw))
	if len(outs) != 2 {
		t.Fatalf("attachment output count = %d, want 2", len(outs))
	}
	if len(remainingByCall) != 2 {
		t.Fatalf("artifact configuration calls = %v, want two per-attachment calls", remainingByCall)
	}
	if remainingByCall[0] != 10000 || remainingByCall[1] != 10000-len(alphaBytes) {
		t.Fatalf("remaining total budgets = %v, want [10000 %d]", remainingByCall, 10000-len(alphaBytes))
	}
}

func TestMetadataOperationWithZeroEntriesSucceeds(t *testing.T) {
	raw := plainPDF(t)
	out, err := newNode(&Config{Operation: "metadata"}).Execute(context.Background(), nodestore.NewMessage().SetPayload(raw))
	if err != nil {
		t.Fatalf("zero-entry metadata execute failed: %v", err)
	}
	payload, ok := out.GetPayload().(map[string]any)
	if !ok {
		t.Fatalf("payload type = %T, want map[string]any", out.GetPayload())
	}
	if payload["operation"] != "metadata" || payload["entryCount"] != 0 {
		t.Fatalf("zero-entry metadata summary wrong: %v", payload)
	}
	entries, ok := payload["entries"].([]map[string]any)
	if !ok {
		t.Fatalf("entries type = %T, want []map[string]any", payload["entries"])
	}
	if len(entries) != 0 {
		t.Fatalf("entries length = %d, want zero: %v", len(entries), entries)
	}
	requireSource(t, payload["source"], raw, 1)
}

func TestMetadataOperationShapeContentOrderingAndExpandPassthrough(t *testing.T) {
	raw, pageXMP, catalogXMP := xmpPDF(t)
	n := newNode(&Config{Operation: "metadata"})
	out, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(raw))
	if err != nil {
		t.Fatalf("metadata execute failed: %v", err)
	}
	payload, ok := out.GetPayload().(map[string]any)
	if !ok {
		t.Fatalf("payload type = %T, want map[string]any", out.GetPayload())
	}
	if payload["operation"] != "metadata" || payload["entryCount"] != 2 {
		t.Fatalf("metadata payload summary wrong: %v", payload)
	}
	requireSource(t, payload["source"], raw, 2)

	entries, ok := payload["entries"].([]map[string]any)
	if !ok {
		t.Fatalf("entries type = %T, want []map[string]any", payload["entries"])
	}
	if len(entries) != 2 {
		t.Fatalf("entry count = %d, want 2", len(entries))
	}
	if entries[0]["objectNumber"].(int) >= entries[1]["objectNumber"].(int) {
		t.Fatalf("entries are not sorted by object number: %v then %v", entries[0]["objectNumber"], entries[1]["objectNumber"])
	}
	for i, want := range []struct {
		parentType string
		content    string
	}{
		{parentType: "Page", content: pageXMP},
		{parentType: "Catalog", content: catalogXMP},
	} {
		entry := entries[i]
		if entry["index"] != i || entry["parentType"] != want.parentType || entry["content"] != want.content {
			t.Fatalf("entry %d wrong: %v", i, entry)
		}
		if entry["byteSize"] != len(want.content) || entry["contentType"] != "application/xml" {
			t.Fatalf("entry %d size/type wrong: %v", i, entry)
		}
		if entry["objectNumber"].(int) <= 0 || entry["parentObjectNumber"].(int) <= 0 {
			t.Fatalf("entry %d object numbers wrong: %v", i, entry)
		}
	}

	expanded := n.Expand(out)
	if len(expanded) != 1 || expanded[0] != out {
		t.Fatalf("metadata Expand = %#v, want single unexpanded output", expanded)
	}
}

func TestImagesExactBytesOrderingPartsAndMetadata(t *testing.T) {
	raw := imagePDF(t)
	red, blue := fixturePNGs(t)
	n := newNode(&Config{Operation: "images"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(raw))
	if len(outs) != 2 {
		t.Fatalf("image output count = %d, want 2", len(outs))
	}
	expectedPayloads := [][]byte{red, blue}
	var groupID string
	for i, out := range outs {
		if !bytes.Equal(payloadBytes(t, out), expectedPayloads[i]) {
			t.Fatalf("image %d payload bytes differ: got %x want %x", i, payloadBytes(t, out), expectedPayloads[i])
		}
		parts := metadataMap(t, out, "parts")
		if parts["type"] != "array" || parts["index"] != i || parts["count"] != 2 {
			t.Fatalf("image %d parts frame wrong: %v", i, parts)
		}
		id, ok := parts["id"].(string)
		if !ok || id == "" {
			t.Fatalf("image %d parts id = %#v, want non-empty string", i, parts["id"])
		}
		if i == 0 {
			groupID = id
		} else if id != groupID {
			t.Fatalf("image %d group id = %q, want shared %q", i, id, groupID)
		}

		extract := metadataMap(t, out, "pdfExtract")
		page := i + 1
		for key, want := range map[string]any{
			"operation":     "images",
			"artifactIndex": i,
			"byteSize":      len(expectedPayloads[i]),
			"contentType":   "image/png",
			"pageNumber":    page,
			"format":        "png",
			"thumbnail":     false,
			"imageMask":     false,
			"hasImageMask":  false,
			"hasSoftMask":   false,
			"interpolate":   false,
		} {
			if extract[key] != want {
				t.Fatalf("image %d pdfExtract[%q] = %v, want %v; metadata=%v", i, key, extract[key], want, extract)
			}
		}
		if extract["objectNumber"].(int) <= 0 || extract["resourceName"].(string) == "" {
			t.Fatalf("image %d object/resource metadata wrong: %v", i, extract)
		}
		requireSource(t, extract["source"], raw, 2)
		filename := extract["filename"].(string)
		wantPrefix := fmt.Sprintf("image-page-%04d-object-", page)
		if !strings.HasPrefix(filename, wantPrefix) || !strings.HasSuffix(filename, ".png") {
			t.Fatalf("image %d filename %q lacks prefix %q or .png suffix", i, filename, wantPrefix)
		}
		if out.GetMetadata()["filename"] != filename {
			t.Fatalf("image %d top-level filename = %v, want %q", i, out.GetMetadata()["filename"], filename)
		}
		file := metadataMap(t, out, "file")
		if file["suggestedName"] != filename || file["contentType"] != "image/png" || file["size"] != len(expectedPayloads[i]) {
			t.Fatalf("image %d file metadata wrong: %v", i, file)
		}
	}
}

// pdfExtractJoinFakeHost implements the nodebase.NodeHost state hook needed
// by the real join node. It is intentionally local to this integration test
// so the test exercises the production join implementation rather than a mock
// of the split/join-compatible parts contract.
type pdfExtractJoinFakeHost struct {
	states map[string]interface{}
}

func newPDFExtractJoinFakeHost() *pdfExtractJoinFakeHost {
	return &pdfExtractJoinFakeHost{states: map[string]interface{}{}}
}

func (h *pdfExtractJoinFakeHost) Emit(wf, nodeID string, p nodestore.MessageInterface, ports []string) error {
	return nil
}
func (h *pdfExtractJoinFakeHost) EmitEvent(wf, nodeID, name, level, message string) {}
func (h *pdfExtractJoinFakeHost) InjectMessage(wf, from string, p nodestore.MessageInterface) (string, chan nodestore.MessageInterface, error) {
	return "", nil, nil
}
func (h *pdfExtractJoinFakeHost) ResolveResponse(id string, p nodestore.MessageInterface) error {
	return nil
}
func (h *pdfExtractJoinFakeHost) DiscardPending(id string) {}
func (h *pdfExtractJoinFakeHost) LookupNode(wf, nodeID string) (nodestore.NodeInterface, bool) {
	return nil, false
}
func (h *pdfExtractJoinFakeHost) RunningFlow(wf string) (nodestore.WorkflowInterface, bool) {
	return nil, false
}
func (h *pdfExtractJoinFakeHost) RunContext(wf string) context.Context { return context.Background() }
func (h *pdfExtractJoinFakeHost) GetOrCreateNodeState(wf, nodeID string, f func() interface{}) interface{} {
	key := wf + "/" + nodeID
	if state, ok := h.states[key]; ok {
		return state
	}
	state := f()
	h.states[key] = state
	return state
}
func (h *pdfExtractJoinFakeHost) ExecuteDownstream(ctx context.Context, wf, from string, w nodestore.WorkflowInterface, p nodestore.MessageInterface, ports []string) {
}
func (h *pdfExtractJoinFakeHost) NodeEnv(wf, nodeID, name string) (interface{}, bool) {
	return nil, false
}
func (h *pdfExtractJoinFakeHost) ResolvedContextStore() nodebase.ContextStore { return nil }
func (h *pdfExtractJoinFakeHost) LoadTLSConfig(wf, ref string) (*tls.Config, error) {
	return nil, nil
}
func (h *pdfExtractJoinFakeHost) FileRootPath() string                  { return "" }
func (h *pdfExtractJoinFakeHost) ExecAllowed() bool                     { return false }
func (h *pdfExtractJoinFakeHost) SharedHTTPRouter() nodebase.HTTPRouter { return nil }
func (h *pdfExtractJoinFakeHost) HTTPAuthFunc() func(r *http.Request) (string, bool) {
	return nil
}
func (h *pdfExtractJoinFakeHost) QueueService() nodebase.QueueService { return nil }

func TestImageArtifactsJoinAsOrderedArrayOutOfOrder(t *testing.T) {
	raw := imagePDF(t)
	red, blue := fixturePNGs(t)
	outs := executeAndExpand(t, newNode(&Config{Operation: "images"}), nodestore.NewMessage().SetPayload(raw))
	if len(outs) != 2 {
		t.Fatalf("image output count = %d, want 2", len(outs))
	}

	host := newPDFExtractJoinFakeHost()
	join := joinnode.NewJoinNode(nodestore.NewNode("j1", "join").SetWorkflowID("wf"), &joinnode.JoinConfig{}, host)

	// Arrive out of order: the production join node must order by parts.index,
	// not by artifact arrival order.
	var joined nodestore.MessageInterface
	for _, part := range []nodestore.MessageInterface{outs[1], outs[0]} {
		out, err := join.Execute(context.Background(), part)
		if err != nil {
			t.Fatalf("join execute failed: %v", err)
		}
		if out != nil {
			joined = out
		}
	}
	if joined == nil {
		t.Fatal("join did not complete the pdf-extract image sequence")
	}

	arr, ok := joined.GetPayload().([]interface{})
	if !ok || len(arr) != 2 {
		t.Fatalf("joined payload type/length = %T/%v, want []interface{} with 2 images", joined.GetPayload(), joined.GetPayload())
	}
	for i, want := range [][]byte{red, blue} {
		got, ok := arr[i].([]byte)
		if !ok {
			t.Fatalf("joined item %d type = %T, want []byte", i, arr[i])
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("joined item %d bytes = %x, want exact artifact bytes %x", i, got, want)
		}
	}
	if _, exists := joined.GetMetadata()["parts"]; exists {
		t.Fatalf("completed join should pop the pdf-extract parts frame: %v", joined.GetMetadata()["parts"])
	}
}

func TestSamePageImagesAreOrderedByObjectNumber(t *testing.T) {
	outs := executeAndExpand(t, newNode(&Config{Operation: "images"}), nodestore.NewMessage().SetPayload(samePageImagePDF(t)))
	if len(outs) != 2 {
		t.Fatalf("same-page image output count = %d, want 2", len(outs))
	}
	first := metadataMap(t, outs[0], "pdfExtract")
	second := metadataMap(t, outs[1], "pdfExtract")
	if first["pageNumber"] != 1 || second["pageNumber"] != 1 {
		t.Fatalf("same-page page metadata wrong: %v / %v", first, second)
	}
	firstObject, firstOK := first["objectNumber"].(int)
	secondObject, secondOK := second["objectNumber"].(int)
	if !firstOK || !secondOK || firstObject >= secondObject {
		t.Fatalf("same-page images are not ordered by ascending object number: %v then %v", first["objectNumber"], second["objectNumber"])
	}
}

func TestSortImageArtifactsUsesObjectNumberTieBreak(t *testing.T) {
	images := []imageArtifact{
		{pageNumber: 1, objectNumber: 9, originalIndex: 0},
		{pageNumber: 2, objectNumber: 1, originalIndex: 1},
		{pageNumber: 1, objectNumber: 3, originalIndex: 2},
		{pageNumber: 1, objectNumber: 3, originalIndex: 3},
	}
	sortImageArtifacts(images)
	got := [][3]int{}
	for _, img := range images {
		got = append(got, [3]int{img.pageNumber, img.objectNumber, img.originalIndex})
	}
	want := [][3]int{{1, 3, 2}, {1, 3, 3}, {1, 9, 0}, {2, 1, 1}}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sorted image %d = %v, want %v (all=%v)", i, got[i], want[i], got)
		}
	}
}

func TestImagePageSelectionValidAndSorted(t *testing.T) {
	raw := imagePDF(t)
	red, blue := fixturePNGs(t)

	n := newNode(&Config{Operation: "images", PageSelection: "2"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(raw))
	if len(outs) != 1 || !bytes.Equal(payloadBytes(t, outs[0]), blue) {
		t.Fatalf("selection 2 outputs = %d payloads, want one blue image", len(outs))
	}
	if metadataMap(t, outs[0], "pdfExtract")["pageNumber"] != 2 {
		t.Fatalf("selection 2 page metadata wrong: %v", metadataMap(t, outs[0], "pdfExtract"))
	}

	n = newNode(&Config{Operation: "images", PageSelection: "2,1"})
	outs = executeAndExpand(t, n, nodestore.NewMessage().SetPayload(raw))
	if len(outs) != 2 {
		t.Fatalf("selection 2,1 output count = %d, want 2", len(outs))
	}
	if !bytes.Equal(payloadBytes(t, outs[0]), red) || !bytes.Equal(payloadBytes(t, outs[1]), blue) {
		t.Fatal("selection 2,1 outputs are not sorted by ascending page number")
	}
}

func TestImagePageSelectionPositiveForms(t *testing.T) {
	raw := imagePDF(t)
	red, blue := fixturePNGs(t)
	for _, tc := range []struct {
		selection string
		payloads  [][]byte
		pages     []int
	}{
		{selection: "1-2", payloads: [][]byte{red, blue}, pages: []int{1, 2}},
		{selection: "1-", payloads: [][]byte{red, blue}, pages: []int{1, 2}},
		{selection: "even", payloads: [][]byte{blue}, pages: []int{2}},
		{selection: "odd", payloads: [][]byte{red}, pages: []int{1}},
	} {
		t.Run(tc.selection, func(t *testing.T) {
			outs := executeAndExpand(t, newNode(&Config{Operation: "images", PageSelection: tc.selection}), nodestore.NewMessage().SetPayload(raw))
			if len(outs) != len(tc.payloads) {
				t.Fatalf("output count = %d, want %d", len(outs), len(tc.payloads))
			}
			for i, out := range outs {
				if !bytes.Equal(payloadBytes(t, out), tc.payloads[i]) {
					t.Fatalf("output %d payload wrong for selection %q", i, tc.selection)
				}
				if metadataMap(t, out, "pdfExtract")["pageNumber"] != tc.pages[i] {
					t.Fatalf("output %d page metadata wrong for selection %q: %v", i, tc.selection, metadataMap(t, out, "pdfExtract"))
				}
			}
		})
	}
}

func TestImagePageSelectionErrors(t *testing.T) {
	raw := imagePDF(t)
	for _, selection := range []string{" 1", "1 ", "1, 2", "0", "-1", "2-1", "!1", "l", "1l", "1,,2", "x", "3", "2-3", "3-"} {
		t.Run(fmt.Sprintf("%q", selection), func(t *testing.T) {
			n := newNode(&Config{Operation: "images", PageSelection: selection})
			_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(raw))
			if err == nil || !strings.Contains(err.Error(), "pdf-extract:") {
				t.Fatalf("error = %v, want pdf-extract selection rejection", err)
			}
		})
	}

	n := newNode(&Config{Operation: "images", PageSelection: "even"})
	_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(plainPDF(t)))
	if err == nil || !strings.Contains(err.Error(), "resolves to no pages") {
		t.Fatalf("error = %v, want no-pages selection rejection", err)
	}
}

func TestPageSelectionRejectedForNonImageOperations(t *testing.T) {
	for _, operation := range []string{"metadata", "attachments"} {
		n := newNode(&Config{Operation: operation, PageSelection: "1"})
		_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(plainPDF(t)))
		if err == nil || !strings.Contains(err.Error(), "only valid for the images operation") {
			t.Fatalf("%s error = %v, want pageSelection operation rejection", operation, err)
		}
	}
}

func TestAttachmentsExactBytesOrderingAndMetadata(t *testing.T) {
	raw, alphaBytes, zetaBytes, modified := attachmentPDF(t)
	n := newNode(&Config{Operation: "attachments"})
	outs := executeAndExpand(t, n, nodestore.NewMessage().SetPayload(raw))
	if len(outs) != 2 {
		t.Fatalf("attachment output count = %d, want 2", len(outs))
	}

	if !bytes.Equal(payloadBytes(t, outs[0]), alphaBytes) {
		t.Fatalf("alpha bytes = %x, want %x", payloadBytes(t, outs[0]), alphaBytes)
	}
	if !bytes.Equal(payloadBytes(t, outs[1]), zetaBytes) {
		t.Fatalf("zeta bytes = %q, want %q", payloadBytes(t, outs[1]), zetaBytes)
	}

	alpha := metadataMap(t, outs[0], "pdfExtract")
	for key, want := range map[string]any{
		"operation":     "attachments",
		"artifactIndex": 0,
		"byteSize":      len(alphaBytes),
		"filename":      "alpha.bin",
		"contentType":   "application/octet-stream",
		"id":            "alpha.bin",
		"fileName":      "alpha.bin",
	} {
		if alpha[key] != want {
			t.Fatalf("alpha pdfExtract[%q] = %v, want %v; metadata=%v", key, alpha[key], want, alpha)
		}
	}
	if _, hasDescription := alpha["description"]; hasDescription {
		t.Fatalf("alpha unexpectedly has description: %v", alpha)
	}
	requireSource(t, alpha["source"], raw, 1)

	zeta := metadataMap(t, outs[1], "pdfExtract")
	for key, want := range map[string]any{
		"artifactIndex": 1,
		"byteSize":      len(zetaBytes),
		"filename":      "zeta.txt",
		"contentType":   "text/plain; charset=utf-8",
		"id":            "zeta.txt",
		"fileName":      "zeta.txt",
		"description":   "Zed description",
	} {
		if zeta[key] != want {
			t.Fatalf("zeta pdfExtract[%q] = %v, want %v; metadata=%v", key, zeta[key], want, zeta)
		}
	}
	if zeta["modified"] != modified.UTC().Format("2006-01-02T15:04:05Z07:00") {
		t.Fatalf("zeta modified = %v, want fixture time %v", zeta["modified"], modified)
	}

	sharedPartsID := ""
	for i, out := range outs {
		parts := metadataMap(t, out, "parts")
		if parts["type"] != "array" || parts["index"] != i || parts["count"] != 2 {
			t.Fatalf("attachment %d parts frame wrong: %v", i, parts)
		}
		id, ok := parts["id"].(string)
		if !ok || id == "" {
			t.Fatalf("attachment %d parts id = %#v, want non-empty string", i, parts["id"])
		}
		if i == 0 {
			sharedPartsID = id
		} else if id != sharedPartsID {
			t.Fatalf("attachment %d parts id = %q, want shared %q", i, id, sharedPartsID)
		}
		file := metadataMap(t, out, "file")
		filename := metadataMap(t, out, "pdfExtract")["filename"]
		if file["suggestedName"] != filename || file["size"] != len(payloadBytes(t, out)) {
			t.Fatalf("attachment %d file metadata wrong: %v", i, file)
		}
	}
}

func hostileAttachmentPDF(t *testing.T) (raw []byte, slashName, backslashName string) {
	t.Helper()
	slashName = "../evil.txt"
	backslashName = ".." + string(rune(92)) + "evil.txt"
	modified := time.Date(2021, 3, 4, 5, 6, 7, 0, time.UTC)
	ctx, err := api.ReadAndValidate(context.Background(), bytes.NewReader(plainPDF(t)), pdfio.Configuration())
	if err != nil {
		t.Fatalf("read base PDF for hostile attachment fixture: %v", err)
	}
	for i, name := range []string{slashName, backslashName} {
		attachment := model.Attachment{
			Reader:  bytes.NewReader([]byte(fmt.Sprintf("hostile-%d", i+1))),
			ID:      name,
			Desc:    "hostile fixture",
			ModTime: &modified,
		}
		if err := ctx.AddAttachment(context.Background(), attachment, false); err != nil {
			t.Fatalf("add hostile attachment fixture %q: %v", name, err)
		}
	}
	var out bytes.Buffer
	if err := api.Write(context.Background(), ctx, &out, pdfio.Configuration()); err != nil {
		t.Fatalf("write hostile attachment fixture: %v", err)
	}
	return out.Bytes(), slashName, backslashName
}

func TestHostileAttachmentFilenamesAreSanitizedAndCollisionResolved(t *testing.T) {
	raw, slashName, backslashName := hostileAttachmentPDF(t)
	outs := executeAndExpand(t, newNode(&Config{Operation: "attachments"}), nodestore.NewMessage().SetPayload(raw))
	if len(outs) != 2 {
		t.Fatalf("hostile attachment output count = %d, want 2", len(outs))
	}

	first := metadataMap(t, outs[0], "pdfExtract")
	second := metadataMap(t, outs[1], "pdfExtract")
	if first["fileName"] != slashName || first["filename"] != "evil.txt" {
		t.Fatalf("first hostile attachment metadata wrong: %v", first)
	}
	if second["fileName"] != backslashName || second["filename"] != "evil-0002.txt" {
		t.Fatalf("second hostile attachment metadata wrong: %v", second)
	}
	if string(payloadBytes(t, outs[0])) != "hostile-1" || string(payloadBytes(t, outs[1])) != "hostile-2" {
		t.Fatalf("hostile attachment payloads wrong: %q / %q", payloadBytes(t, outs[0]), payloadBytes(t, outs[1]))
	}
	if first["contentType"] != "text/plain; charset=utf-8" || second["contentType"] != "text/plain; charset=utf-8" {
		t.Fatalf("hostile attachment content types wrong: %v / %v", first["contentType"], second["contentType"])
	}
}

func TestFilenameSanitizationAndCollisionResolution(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{raw: "../evil.txt", want: "evil.txt"},
		{raw: "C:\\tmp\\evil.bin", want: "evil.bin"},
		{raw: "/", want: "attachment-0001"},
		{raw: "..", want: "attachment-0001"},
		{raw: "CON.txt", want: "_CON.txt"},
		{raw: "NUL.tar.gz", want: "_NUL.tar.gz"},
		{raw: " spaced .txt ", want: "spaced_.txt"},
	}
	for _, tc := range cases {
		if got := safeAttachmentFilename(tc.raw, 0); got != tc.want {
			t.Fatalf("safeAttachmentFilename(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	attachments := []attachmentArtifact{
		{fileName: "same.txt"},
		{fileName: "same.txt"},
		{fileName: "same-0002.txt"},
		{fileName: "same.txt"},
	}
	assignAttachmentFilenames(attachments)
	got := []string{attachments[0].filename, attachments[1].filename, attachments[2].filename, attachments[3].filename}
	want := []string{"same.txt", "same-0002.txt", "same-0002-0002.txt", "same-0003.txt"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("unique filename %d = %q, want %q (all=%v)", i, got[i], want[i], got)
		}
	}
}

func TestLargeStructuralContentDoesNotConsumeArtifactBudget(t *testing.T) {
	raw := compressedCommentPDF(t, 30<<20)
	if len(raw) >= 1<<20 {
		t.Fatalf("compressed large-content fixture is %d bytes, want compact input below 1 MiB", len(raw))
	}
	probeConf := structuralConfiguration(len(raw) + 1)
	probeConf.Cmd = model.EXTRACTIMAGES
	probeConf.Limits.MaxDecodeBytes = 1 << 20
	if _, err := api.ReadValidateAndOptimize(context.Background(), bytes.NewReader(raw), probeConf, nil); err == nil {
		t.Fatal("control probe unexpectedly succeeded; fixture does not prove structural decoding independence")
	}
	for _, operation := range []string{"metadata", "images", "attachments"} {
		t.Run(operation, func(t *testing.T) {
			n := newNode(&Config{Operation: operation})
			out, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(raw))
			if err != nil {
				t.Fatalf("%s extraction with 30 MiB structural content failed: %v", operation, err)
			}
			if operation == "metadata" {
				payload, ok := out.GetPayload().(map[string]any)
				if !ok {
					t.Fatalf("metadata payload type = %T, want map[string]any", out.GetPayload())
				}
				if payload["entryCount"] != 0 {
					t.Fatalf("metadata entryCount = %v, want zero", payload["entryCount"])
				}
				return
			}
			if got := n.Expand(out); len(got) != 0 {
				t.Fatalf("%s zero-artifact Expand emitted %d messages, want zero", operation, len(got))
			}
		})
	}
}

func TestZeroArtifactExtractionSucceedsAndExpandEmitsNothing(t *testing.T) {
	for _, operation := range []string{"images", "attachments"} {
		n := newNode(&Config{Operation: operation})
		out, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(plainPDF(t)))
		if err != nil {
			t.Fatalf("%s empty extraction failed: %v", operation, err)
		}
		if got := n.Expand(out); len(got) != 0 {
			t.Fatalf("%s zero-artifact Expand emitted %d messages, want zero", operation, len(got))
		}
	}
}

func TestFailedExecuteClearsPriorArtifactState(t *testing.T) {
	n := newNode(&Config{Operation: "images"})
	out, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(imagePDF(t)))
	if err != nil {
		t.Fatalf("initial image execute failed: %v", err)
	}
	if n.artifactCount() == 0 {
		t.Fatal("initial image execute did not retain artifacts")
	}
	if expanded := n.Expand(out); len(expanded) != 2 {
		t.Fatalf("initial expansion count = %d, want 2", len(expanded))
	}
	if _, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload([]byte("not a pdf"))); err == nil {
		t.Fatal("second execute should reject non-PDF input")
	}
	if n.artifactCount() != 0 {
		t.Fatalf("failed execute retained %d stale artifacts", n.artifactCount())
	}
}

func TestInputErrors(t *testing.T) {
	valid := plainPDF(t)
	corrupt := append([]byte("%PDF-1.4\n"), []byte(strings.Repeat("garbage ", 200))...)
	cases := []struct {
		name    string
		cfg     *Config
		payload any
		want    string
	}{
		{name: "missing property", cfg: &Config{Property: "payload.pdf"}, payload: map[string]any{"other": valid}, want: "input property \"payload.pdf\" not found"},
		{name: "empty input", cfg: &Config{Property: "payload"}, payload: []byte{}, want: "is empty"},
		{name: "wrong type", cfg: &Config{Property: "payload"}, payload: 123, want: "must contain PDF bytes"},
		{name: "not pdf", cfg: &Config{Property: "payload"}, payload: "not a pdf", want: "is not a PDF"},
		{name: "oversized", cfg: &Config{Property: "payload", MaxBytes: 16}, payload: valid, want: "too large"},
		{name: "corrupt pdf", cfg: &Config{Property: "payload"}, payload: corrupt, want: "invalid or unreadable PDF"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newNode(tc.cfg).Execute(context.Background(), nodestore.NewMessage().SetPayload(tc.payload))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestCustomInputProperty(t *testing.T) {
	n := newNode(&Config{Operation: "images", Property: "payload.document"})
	msg := nodestore.NewMessage().SetPayload(map[string]any{"document": imagePDF(t)})
	outs := executeAndExpand(t, n, msg)
	if len(outs) != 2 {
		t.Fatalf("custom property output count = %d, want 2", len(outs))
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
	return buf.Bytes()
}

func TestEncryptedInaccessibleInputRejected(t *testing.T) {
	raw := encryptedPDF(t, plainPDF(t))
	_, err := newNode(&Config{Operation: "images"}).Execute(context.Background(), nodestore.NewMessage().SetPayload(raw))
	if err == nil || !strings.Contains(err.Error(), "pdf-extract:") {
		t.Fatalf("error = %v, want encrypted input rejection", err)
	}
}

func TestCancellationIsNodeError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newNode(&Config{Operation: "images"}).Execute(ctx, nodestore.NewMessage().SetPayload(imagePDF(t)))
	if err == nil {
		t.Fatal("cancelled context should produce a node error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v (%T), want errors.Is context.Canceled", err, err)
	}
}

func TestExtractedByteLimits(t *testing.T) {
	raw := imagePDF(t)
	attachmentRaw, _, _, _ := attachmentPDF(t)
	for _, tc := range []struct {
		name  string
		cfg   *Config
		input []byte
		want  string
	}{
		{name: "image artifact limit", cfg: &Config{Operation: "images", MaxArtifactBytes: 10, MaxTotalBytes: 1000}, input: raw, want: "maxArtifactBytes"},
		{name: "image total limit", cfg: &Config{Operation: "images", MaxArtifactBytes: 100, MaxTotalBytes: 100}, input: raw, want: "maxTotalBytes"},
		{name: "attachment artifact limit", cfg: &Config{Operation: "attachments", MaxArtifactBytes: 2, MaxTotalBytes: 1000}, input: attachmentRaw, want: "maxArtifactBytes"},
		{name: "attachment total limit", cfg: &Config{Operation: "attachments", MaxArtifactBytes: 100, MaxTotalBytes: 10}, input: attachmentRaw, want: "maxTotalBytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newNode(tc.cfg)
			_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload(tc.input))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
			if n.artifactCount() != 0 {
				t.Fatalf("partial artifacts were retained after extraction error: %d", n.artifactCount())
			}
		})
	}

	xmpRaw, _, _ := xmpPDF(t)
	for _, tc := range []struct {
		name string
		cfg  *Config
		want string
	}{
		{name: "metadata artifact limit", cfg: &Config{Operation: "metadata", MaxArtifactBytes: 10, MaxTotalBytes: 1000}, want: "maxArtifactBytes"},
		{name: "metadata total limit", cfg: &Config{Operation: "metadata", MaxArtifactBytes: 1000, MaxTotalBytes: 10}, want: "maxTotalBytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newNode(tc.cfg).Execute(context.Background(), nodestore.NewMessage().SetPayload(xmpRaw))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestConfigurationErrorsAndDefaults(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  *Config
		want string
	}{
		{name: "invalid operation", cfg: &Config{Operation: "text"}, want: "operation must be"},
		{name: "negative input limit", cfg: &Config{MaxBytes: -1}, want: "maxBytes must be positive"},
		{name: "negative artifact limit", cfg: &Config{MaxArtifactBytes: -1}, want: "maxArtifactBytes must be positive"},
		{name: "negative total limit", cfg: &Config{MaxTotalBytes: -1}, want: "maxTotalBytes must be positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newNode(tc.cfg).Execute(context.Background(), nodestore.NewMessage().SetPayload(plainPDF(t)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}

	n := newNode(&Config{})
	if n.cfg.Operation != "metadata" || n.cfg.Property != "payload" || n.cfg.MaxBytes != pdfio.DefaultMaxBytes || n.cfg.MaxArtifactBytes != DefaultMaxArtifactBytes || n.cfg.MaxTotalBytes != DefaultMaxTotalBytes {
		t.Fatalf("zero config normalized incorrectly: %+v", n.cfg)
	}
}

func TestFactoryValidatesAndDecodesConfiguration(t *testing.T) {
	bad := nodestore.NewNode("bad", "pdf-extract").SetData(map[string]any{
		"operation":     "attachments",
		"pageSelection": "1",
	})
	if _, err := factory(bad, nil); err == nil || !strings.Contains(err.Error(), "pageSelection") {
		t.Fatalf("factory error = %v, want pageSelection rejection", err)
	}

	good := nodestore.NewNode("good", "pdf-extract").SetData(map[string]any{
		"operation":        "images",
		"property":         "payload.document",
		"pageSelection":    "1-2",
		"maxBytes":         "1000",
		"maxArtifactBytes": "2000",
		"maxTotalBytes":    "3000",
	})
	executor, err := factory(good, nil)
	if err != nil {
		t.Fatalf("factory rejected valid config: %v", err)
	}
	n, ok := executor.(*Node)
	if !ok {
		t.Fatalf("factory executor type = %T, want *Node", executor)
	}
	if n.cfg.MaxBytes != 1000 || n.cfg.MaxArtifactBytes != 2000 || n.cfg.MaxTotalBytes != 3000 {
		t.Fatalf("factory numeric config decode wrong: %+v", n.cfg)
	}
}

func TestNestedPartsMetadataIsPreserved(t *testing.T) {
	outer := map[string]any{"id": "outer-group", "type": "string", "index": 1, "count": 2, "custom": "unchanged"}
	msg := nodestore.NewMessage().SetPayload(imagePDF(t))
	msg.SetMetadata(map[string]any{"parts": outer, "keep": "yes"})
	outs := executeAndExpand(t, newNode(&Config{Operation: "images", PageSelection: "1"}), msg)
	if len(outs) != 1 {
		t.Fatalf("output count = %d, want 1", len(outs))
	}
	parts := metadataMap(t, outs[0], "parts")
	nested, ok := parts["parts"].(map[string]any)
	if !ok {
		t.Fatalf("nested parts type = %T", parts["parts"])
	}
	if nested["id"] != "outer-group" || nested["index"] != 1 || nested["custom"] != "unchanged" {
		t.Fatalf("nested parts wrong: %v", nested)
	}
	if outs[0].GetMetadata()["keep"] != "yes" {
		t.Fatalf("unrelated metadata not preserved: %v", outs[0].GetMetadata())
	}
}
