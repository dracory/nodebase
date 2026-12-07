package pdfwatermark

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/jung-kurt/gofpdf/v2"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

func newNode(cfg *Config) *Node {
	return NewNode(nodestore.NewNode("p1", Type).SetWorkflowID("wf"), cfg)
}

func execute(t *testing.T, n *Node, payload any) (nodestore.MessageInterface, error) {
	t.Helper()
	return n.Execute(context.Background(), nodestore.NewMessage().SetPayload(payload))
}

func validPDF(t *testing.T, pages int) []byte {
	t.Helper()
	doc := gofpdf.New("P", "mm", "A4", "")
	doc.SetFont("Helvetica", "", 12)
	doc.SetCreationDate(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	for i := 1; i <= pages; i++ {
		doc.AddPage()
		doc.Cell(0, 10, "watermark fixture")
	}
	var buf bytes.Buffer
	if err := doc.Output(&buf); err != nil {
		t.Fatalf("generate PDF fixture: %v", err)
	}
	return buf.Bytes()
}

func watermarkConfig(text string) *Config {
	return &Config{
		Operation:      operationWatermark,
		Property:       "payload",
		OutputProperty: "payload",
		Text:           text,
		Position:       "c",
		Opacity:        0.5,
		FontSize:       24,
		MaxBytes:       pdfio.DefaultMaxBytes,
	}
}

func outputBytes(t *testing.T, out nodestore.MessageInterface) []byte {
	t.Helper()
	raw, ok := out.GetPayload().([]byte)
	if !ok {
		t.Fatalf("payload type = %T, want []byte", out.GetPayload())
	}
	return raw
}

var doOperationPattern = regexp.MustCompile(`/([A-Za-z0-9]+)\s+Do`)

func pageTextContents(t *testing.T, raw []byte, pageCount int) map[int]string {
	t.Helper()
	ctx, err := api.ReadAndValidate(context.Background(), bytes.NewReader(raw), pdfio.Configuration())
	if err != nil {
		t.Fatalf("read watermarked PDF: %v", err)
	}
	pages := map[int]string{}
	for page := 1; page <= pageCount; page++ {
		pageDict, _, attrs, err := ctx.PageDict(context.Background(), page, false)
		if err != nil {
			t.Fatalf("page %d dict: %v", page, err)
		}
		pageContent, err := ctx.PageContent(pageDict, page)
		if err != nil {
			t.Fatalf("page %d content: %v", page, err)
		}
		invoked := map[string]bool{}
		for _, match := range doOperationPattern.FindAllSubmatch(pageContent, -1) {
			invoked[string(match[1])] = true
		}

		var text bytes.Buffer
		if len(invoked) > 0 && attrs.Resources != nil {
			if xobjectsObject := attrs.Resources["XObject"]; xobjectsObject != nil {
				xobjects, err := ctx.DereferenceDict(xobjectsObject)
				if err != nil {
					t.Fatalf("page %d xobjects: %v", page, err)
				}
				for name, object := range xobjects {
					if !invoked[name] {
						continue
					}
					dereferenced, err := ctx.Dereference(object)
					if err != nil {
						t.Fatalf("page %d xobject dereference: %v", page, err)
					}
					form, ok := dereferenced.(types.StreamDict)
					if !ok || form.Subtype() == nil || *form.Subtype() != "Form" {
						continue
					}
					if err := form.Decode(); err != nil {
						t.Fatalf("page %d form decode: %v", page, err)
					}
					text.Write(form.Content)
					text.WriteByte('\n')
				}
			}
		}
		pages[page] = text.String()
	}
	return pages
}

func contentHasText(content, text string) bool {
	if strings.Contains(content, text) {
		return true
	}
	encoded := hex.EncodeToString([]byte(text))
	return strings.Contains(content, encoded) || strings.Contains(content, strings.ToUpper(encoded))
}

func TestTextWatermarkAppearsOnlyOnSelectedPage(t *testing.T) {
	cfg := watermarkConfig("CONFIDENTIAL")
	cfg.Pages = "2"
	cfg.Position = "bc"
	cfg.Opacity = 0.8
	cfg.FontSize = 18
	out, err := execute(t, newNode(cfg), validPDF(t, 3))
	if err != nil {
		t.Fatalf("watermark failed: %v", err)
	}
	raw := outputBytes(t, out)
	if err := api.Validate(context.Background(), bytes.NewReader(raw), pdfio.Configuration(), nil); err != nil {
		t.Fatalf("watermarked output is not valid PDF: %v", err)
	}
	contents := pageTextContents(t, raw, 3)
	for page := 1; page <= 3; page++ {
		got := contentHasText(contents[page], "CONFIDENTIAL")
		want := page == 2
		if got != want {
			t.Fatalf("page %d contains watermark text = %v, want %v; content=%q", page, got, want, contents[page])
		}
	}
}

func TestWatermarkDefaultAppliesToAllPages(t *testing.T) {
	out, err := execute(t, newNode(watermarkConfig("ALLPAGES")), validPDF(t, 2))
	if err != nil {
		t.Fatalf("watermark failed: %v", err)
	}
	contents := pageTextContents(t, outputBytes(t, out), 2)
	for page := 1; page <= 2; page++ {
		if !contentHasText(contents[page], "ALLPAGES") {
			t.Fatalf("page %d does not contain default all-pages watermark; content=%q", page, contents[page])
		}
	}
}

func TestStampOperationAndMetadata(t *testing.T) {
	cfg := watermarkConfig("STAMPED")
	cfg.Operation = operationStamp
	cfg.Rotation = 45
	out, err := execute(t, newNode(cfg), validPDF(t, 1))
	if err != nil {
		t.Fatalf("stamp failed: %v", err)
	}
	raw := outputBytes(t, out)
	if !contentHasText(pageTextContents(t, raw, 1)[1], "STAMPED") {
		t.Fatal("stamped page does not contain configured text")
	}
	file, ok := out.GetMetadata()["file"].(map[string]any)
	if !ok || file["contentType"] != pdfio.PDFContentType || file["suggestedName"] != defaultFilename {
		t.Fatalf("file metadata wrong: %#v", out.GetMetadata()["file"])
	}
	pdfMetadata, ok := out.GetMetadata()["pdf"].(map[string]any)
	if !ok || pdfMetadata["operation"] != operationStamp || pdfMetadata["mode"] != "text" {
		t.Fatalf("pdf metadata wrong: %#v", out.GetMetadata()["pdf"])
	}
}

func TestCustomInputOutputProperties(t *testing.T) {
	raw := validPDF(t, 1)
	cfg := watermarkConfig("CUSTOM")
	cfg.Property = "payload.pdf"
	cfg.OutputProperty = "payload.watermarked"
	out, err := execute(t, newNode(cfg), map[string]any{"pdf": raw})
	if err != nil {
		t.Fatalf("custom properties watermark failed: %v", err)
	}
	payload, ok := out.GetPayload().(map[string]any)
	if !ok {
		t.Fatalf("payload type = %T, want map", out.GetPayload())
	}
	if !bytes.Equal(payload["pdf"].([]byte), raw) {
		t.Fatal("input property was mutated")
	}
	watermarked, ok := payload["watermarked"].([]byte)
	if !ok || len(watermarked) == 0 {
		t.Fatalf("watermarked output missing or wrong type: %#v", payload["watermarked"])
	}
}

func TestSchemaDoesNotExposeUnsupportedOptions(t *testing.T) {
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("schema properties missing")
	}
	for _, key := range []string{"image", "imageProperty", "pdf", "pdfProperty", "descriptor", "color", "fillColor", "strokeColor", "backgroundColor", "border", "margins", "renderMode", "url"} {
		if _, exists := properties[key]; exists {
			t.Fatalf("schema exposes unsupported option %q", key)
		}
	}
}

func TestWatermarkInvalidConfig(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"bad operation", func(c *Config) { c.Operation = "bogus" }, "operation must be"},
		{"missing text", func(c *Config) { c.Text = " " }, "text is required"},
		{"bad pages", func(c *Config) { c.Pages = "bogus" }, "invalid page selection"},
		{"bad position", func(c *Config) { c.Position = "middle" }, "position must be"},
		{"bad rotation", func(c *Config) { c.Rotation = 181 }, "rotation must be"},
		{"NaN rotation", func(c *Config) { c.Rotation = math.NaN() }, "rotation must be"},
		{"infinite rotation", func(c *Config) { c.Rotation = math.Inf(1) }, "rotation must be"},
		{"bad opacity", func(c *Config) { c.Opacity = 1.1 }, "opacity must be"},
		{"NaN opacity", func(c *Config) { c.Opacity = math.NaN() }, "opacity must be"},
		{"infinite opacity", func(c *Config) { c.Opacity = math.Inf(-1) }, "opacity must be"},
		{"zero opacity", func(c *Config) { c.Opacity = 0 }, "opacity must be"},
		{"bad font size", func(c *Config) { c.FontSize = 201 }, "fontSize must be"},
		{"zero font size", func(c *Config) { c.FontSize = 0 }, "fontSize must be"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := watermarkConfig("TEST")
			tc.mut(cfg)
			if _, err := execute(t, newNode(cfg), validPDF(t, 1)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestWatermarkInputErrorsAndCancellation(t *testing.T) {
	if _, err := execute(t, newNode(watermarkConfig("TEST")), "not a pdf"); err == nil || !strings.Contains(err.Error(), "is not a PDF") {
		t.Fatalf("non-PDF error = %v, want is-not-a-PDF", err)
	}
	corrupt := append([]byte("%PDF-1.4\n"), []byte(strings.Repeat("garbage ", 200))...)
	if _, err := execute(t, newNode(watermarkConfig("TEST")), corrupt); err == nil || !strings.Contains(err.Error(), "apply failed") {
		t.Fatalf("corrupt PDF error = %v, want apply-failed error", err)
	}

	conf := pdfio.Configuration()
	conf.EncryptUsingAES = true
	conf.EncryptKeyLength = 256
	conf.UserPW = "fixture-open-password"
	conf.OwnerPW = "fixture-open-password"
	var encrypted bytes.Buffer
	if err := api.Encrypt(context.Background(), bytes.NewReader(validPDF(t, 1)), &encrypted, conf); err != nil {
		t.Fatalf("create encrypted fixture: %v", err)
	}
	if _, err := execute(t, newNode(watermarkConfig("TEST")), encrypted.Bytes()); err == nil || !strings.Contains(err.Error(), "encrypted") {
		t.Fatalf("encrypted input error = %v, want encrypted-inaccessible error", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := newNode(watermarkConfig("TEST"))
	if _, err := n.Execute(ctx, nodestore.NewMessage().SetPayload(validPDF(t, 1))); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled error = %v, want context.Canceled", err)
	}
}
