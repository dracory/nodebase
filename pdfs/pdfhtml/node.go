// Package pdfhtml contains the pdf-html node: it renders HTML and CSS
// from a message property to a PDF document fully in-process through
// github.com/carlos7ags/folio. The node is in the opt-in pdfs pack so
// consumers only pay Folio's dependency weight when they import the pack.
package pdfhtml

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/carlos7ags/folio/document"
	foliohtml "github.com/carlos7ags/folio/html"
	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

//go:embed editor.html
var editorHTML string

const (
	// maxHTMLBytes bounds the HTML source before conversion. The input is
	// already in memory, but conversion expands it into a layout tree; this
	// bound keeps oversized or accidental binary input out of that path.
	maxHTMLBytes = 2 << 20 // 2 MiB

	// Conversion-time resource guards for untrusted HTML.
	maxHTMLElements     = 10000
	maxHTMLDepth        = 200
	maxTotalAssetBytes  = 32 << 20 // 32 MiB
	defaultPDFFileName  = "document.pdf"
	pdfFileExtension    = ".pdf"
	pdfHTMLNodeType     = "pdf-html"
	pdfHTMLNodeName     = "PDF HTML"
	pdfHTMLNodeCategory = "Document"
)

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := &Config{Property: "payload", Filename: defaultPDFFileName}
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	normalizeConfig(c)
	if err := validateConfig(c); err != nil {
		return nil, err
	}
	return NewNode(n, c), nil
}

// init registers the pdf-html node with the pdfs pack.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        pdfHTMLNodeType,
			Name:        pdfHTMLNodeName,
			Description: "Renders HTML/CSS to a PDF document in-process",
			Icon:        "file-pdf",
			Category:    pdfHTMLNodeCategory,
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
}

// schema is the JSON schema the editor serves for the pdf-html node.
var schema = map[string]any{
	"type":        "object",
	"description": "Renders HTML/CSS to PDF. Compose template or change nodes before this node for templating; pdf-html intentionally does not implement a templating language. Document-referenced remote and local assets are not fetched — embed assets as data URIs.",
	"properties": map[string]any{
		"property": map[string]any{
			"type":        "string",
			"title":       "Input Property",
			"default":     "payload",
			"description": "Message property containing HTML text (payload, payload.* or msg.*). Output PDF bytes always replace msg.payload. Input is limited to 2 MiB.",
		},
		"filename": map[string]any{
			"type":        "string",
			"title":       "Filename",
			"default":     defaultPDFFileName,
			"description": "Suggested file name stamped into msg.filename / msg.file.suggestedName",
		},
	},
}

// Config holds the pdf-html node configuration.
type Config struct {
	// Property is the message property containing HTML text. It defaults
	// to payload and supports the shared whole-property lookup convention.
	Property string `json:"property"`
	// Filename is the suggested output filename stamped into file metadata.
	Filename string `json:"filename"`
}

// Node renders HTML input to PDF bytes. Output: msg.Payload = PDF bytes;
// Metadata["file"] carries {suggestedName, contentType:"application/pdf",
// size} and Metadata["filename"] the suggested name so a file node with
// filenameType "msg" writes it directly.
type Node struct {
	*nodebase.BaseNode
	cfg *Config
}

// NewNode creates a new pdf-html node.
func NewNode(node nodestore.NodeInterface, cfg *Config) *Node {
	normalized := &Config{Property: "payload", Filename: defaultPDFFileName}
	if cfg != nil {
		*normalized = *cfg
	}
	normalizeConfig(normalized)
	return &Node{BaseNode: nodebase.NewBaseNode(node), cfg: normalized}
}

func normalizeConfig(c *Config) {
	c.Property = strings.TrimSpace(c.Property)
	c.Filename = strings.TrimSpace(c.Filename)
	if c.Property == "" {
		c.Property = "payload"
	}
	if c.Filename == "" {
		c.Filename = defaultPDFFileName
	}
	if !strings.HasSuffix(strings.ToLower(c.Filename), pdfFileExtension) {
		c.Filename += pdfFileExtension
	}
}

func validateConfig(c *Config) error {
	if c == nil {
		return fmt.Errorf("pdf-html: missing configuration")
	}
	if strings.TrimSpace(c.Property) == "" {
		return fmt.Errorf("pdf-html: input property is required")
	}
	if strings.TrimSpace(c.Filename) == "" {
		return fmt.Errorf("pdf-html: filename is required")
	}
	return nil
}

// Execute renders the configured HTML input property and stamps file metadata.
func (n *Node) Execute(ctx context.Context, in nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if err := validateConfig(n.cfg); err != nil {
		return nil, err
	}
	value, ok := nodebase.LookupMessageProperty(in, n.cfg.Property)
	if !ok {
		return nil, fmt.Errorf("pdf-html: input property %q not found", n.cfg.Property)
	}
	source, err := htmlBytes(value)
	if err != nil {
		return nil, fmt.Errorf("pdf-html: input property %q: %w", n.cfg.Property, err)
	}
	if len(source) == 0 || len(bytes.TrimSpace(source)) == 0 {
		return nil, fmt.Errorf("pdf-html: input property %q is empty", n.cfg.Property)
	}

	pdf, err := renderPDF(ctx, source)
	if err != nil {
		return nil, err
	}
	in.SetPayload(pdf)
	metadata := in.GetMetadata()
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadata["file"] = map[string]any{
		"suggestedName": n.cfg.Filename,
		"contentType":   "application/pdf",
		"size":          len(pdf),
	}
	metadata["filename"] = n.cfg.Filename
	in.SetMetadata(metadata)
	return in, nil
}

func htmlBytes(value any) ([]byte, error) {
	switch v := value.(type) {
	case string:
		if len(v) > maxHTMLBytes {
			return nil, fmt.Errorf("input too large: %d bytes exceeds %d byte limit", len(v), maxHTMLBytes)
		}
		return []byte(v), nil
	case []byte:
		if len(v) > maxHTMLBytes {
			return nil, fmt.Errorf("input too large: %d bytes exceeds %d byte limit", len(v), maxHTMLBytes)
		}
		return v, nil
	default:
		return nil, fmt.Errorf("must contain HTML text or bytes, got %T", value)
	}
}

func renderPDF(ctx context.Context, source []byte) ([]byte, error) {
	doc := document.NewDocument(document.PageSizeA4)
	opts := &foliohtml.Options{
		StrictAssets:       true,
		MaxElements:        maxHTMLElements,
		MaxDepth:           maxHTMLDepth,
		MaxTotalAssetBytes: maxTotalAssetBytes,
	}
	if err := doc.AddHTMLWithContext(ctx, string(source), opts); err != nil {
		return nil, fmt.Errorf("pdf-html render failed: %w", err)
	}
	var buf bytes.Buffer
	if _, err := doc.WriteToWithContext(ctx, &buf, document.WriteOptions{}); err != nil {
		return nil, fmt.Errorf("pdf-html write failed: %w", err)
	}
	if buf.Len() == 0 {
		return nil, fmt.Errorf("pdf-html render produced no output")
	}
	return buf.Bytes(), nil
}
