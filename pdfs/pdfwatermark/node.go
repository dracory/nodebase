// Package pdfwatermark contains the pdf-watermark node: it applies a
// text watermark or stamp to selected pages of PDF bytes in memory through
// pdfcpu. Version 1 intentionally exposes only pdfcpu-supported text options.
package pdfwatermark

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/dracory/nodebase"
	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
)

//go:embed editor.html
var editorHTML string

const (
	// Type is the registered node type.
	Type = "pdf-watermark"

	operationWatermark = "watermark"
	operationStamp     = "stamp"

	defaultFilename = "watermarked.pdf"
	maxTextBytes    = 4096
)

var positions = map[string]bool{
	"tl": true, "tc": true, "tr": true,
	"l": true, "c": true, "r": true,
	"bl": true, "bc": true, "br": true,
}

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := &Config{
		Operation:      operationWatermark,
		Property:       "payload",
		OutputProperty: "payload",
		Position:       "c",
		Opacity:        0.5,
		FontSize:       24,
		MaxBytes:       pdfio.DefaultMaxBytes,
	}
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	normalizeConfig(c)
	if err := validateConfig(c); err != nil {
		return nil, err
	}
	return NewNode(n, c), nil
}

// init registers the pdf-watermark node with the pdfs pack.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        Type,
			Name:        "PDF Watermark",
			Description: "Applies a text watermark or stamp to selected PDF pages",
			Icon:        "file-pdf",
			Category:    "Document",
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
}

// schema is the JSON schema the editor serves for the pdf-watermark node.
// Only options implemented and tested by this node are exposed.
var schema = map[string]any{
	"type":        "object",
	"description": "Applies a Helvetica text watermark or stamp to selected PDF pages in memory. Version 1 supports text only; image, PDF, color, border, margin, alignment, and raw pdfcpu descriptor options are intentionally not exposed.",
	"properties": map[string]any{
		"operation": map[string]any{
			"type":        "string",
			"title":       "Operation",
			"default":     operationWatermark,
			"enum":        []string{operationWatermark, operationStamp},
			"description": "watermark places text behind page content; stamp places text on top of page content.",
		},
		"property": map[string]any{
			"type":        "string",
			"title":       "Input Property",
			"default":     "payload",
			"description": "Message property containing PDF bytes (payload, payload.* or msg.*).",
		},
		"outputProperty": map[string]any{
			"type":        "string",
			"title":       "Output Property",
			"default":     "payload",
			"description": "Message property receiving the watermarked PDF bytes (payload, payload.* or msg.*).",
		},
		"text": map[string]any{
			"type":        "string",
			"title":       "Text",
			"description": "Text to draw. Newlines are supported; maximum 4096 bytes.",
		},
		"pages": map[string]any{
			"type":        "string",
			"title":       "Pages",
			"default":     "",
			"description": "Optional pdfcpu page selection such as 1, 1-3, odd, even, or 1-,!4. Empty selects all pages.",
		},
		"position": map[string]any{
			"type":        "string",
			"title":       "Position",
			"default":     "c",
			"enum":        []string{"tl", "tc", "tr", "l", "c", "r", "bl", "bc", "br"},
			"description": "Anchor position on the page.",
		},
		"rotation": map[string]any{
			"type":        "number",
			"title":       "Rotation",
			"default":     0,
			"minimum":     -180,
			"maximum":     180,
			"description": "Clockwise rotation in degrees.",
		},
		"opacity": map[string]any{
			"type":             "number",
			"title":            "Opacity",
			"default":          0.5,
			"exclusiveMinimum": 0,
			"maximum":          1,
			"description":      "Text opacity from greater than 0 through 1.",
		},
		"fontSize": map[string]any{
			"type":        "integer",
			"title":       "Font Size",
			"default":     24,
			"minimum":     1,
			"maximum":     200,
			"description": "Helvetica font size in points.",
		},
		"maxBytes": map[string]any{
			"type":        "integer",
			"title":       "Max Input Bytes",
			"default":     pdfio.DefaultMaxBytes,
			"minimum":     1,
			"description": "Maximum accepted input size in bytes. Defaults to 25 MiB.",
		},
	},
	"required": []string{"operation", "property", "outputProperty", "text"},
}

// Config holds the pdf-watermark node configuration.
type Config struct {
	Operation      string  `json:"operation"`
	Property       string  `json:"property"`
	OutputProperty string  `json:"outputProperty"`
	Text           string  `json:"text"`
	Pages          string  `json:"pages"`
	Position       string  `json:"position"`
	Rotation       float64 `json:"rotation"`
	Opacity        float64 `json:"opacity"`
	FontSize       int     `json:"fontSize"`
	MaxBytes       int     `json:"maxBytes"`
}

// Node applies a text watermark or stamp. Output bytes are written to the
// configured output property; standard file metadata and a small msg.pdf
// summary are stamped on the message.
type Node struct {
	*nodebase.BaseNode
	cfg *Config
}

// NewNode creates a new pdf-watermark node.
func NewNode(node nodestore.NodeInterface, cfg *Config) *Node {
	normalized := &Config{
		Operation:      operationWatermark,
		Property:       "payload",
		OutputProperty: "payload",
		Position:       "c",
		Opacity:        0.5,
		FontSize:       24,
		MaxBytes:       pdfio.DefaultMaxBytes,
	}
	if cfg != nil {
		*normalized = *cfg
	}
	normalizeConfig(normalized)
	return &Node{BaseNode: nodebase.NewBaseNode(node), cfg: normalized}
}

func normalizeConfig(c *Config) {
	c.Operation = strings.ToLower(strings.TrimSpace(c.Operation))
	c.Property = strings.TrimSpace(c.Property)
	c.OutputProperty = strings.TrimSpace(c.OutputProperty)
	c.Pages = strings.TrimSpace(c.Pages)
	c.Position = strings.ToLower(strings.TrimSpace(c.Position))
	if c.Operation == "" {
		c.Operation = operationWatermark
	}
	if c.Property == "" {
		c.Property = "payload"
	}
	if c.OutputProperty == "" {
		c.OutputProperty = "payload"
	}
	if c.Position == "" {
		c.Position = "c"
	}
}

func validateConfig(c *Config) error {
	if c == nil {
		return fmt.Errorf("pdf-watermark: missing configuration")
	}
	if c.Operation != operationWatermark && c.Operation != operationStamp {
		return fmt.Errorf("pdf-watermark: operation must be %q or %q", operationWatermark, operationStamp)
	}
	if strings.TrimSpace(c.Property) == "" {
		return fmt.Errorf("pdf-watermark: input property is required")
	}
	if strings.TrimSpace(c.OutputProperty) == "" {
		return fmt.Errorf("pdf-watermark: output property is required")
	}
	if strings.TrimSpace(c.Text) == "" {
		return fmt.Errorf("pdf-watermark: text is required")
	}
	if len([]byte(c.Text)) > maxTextBytes {
		return fmt.Errorf("pdf-watermark: text too large: maximum is %d bytes", maxTextBytes)
	}
	if !positions[c.Position] {
		return fmt.Errorf("pdf-watermark: position must be one of tl, tc, tr, l, c, r, bl, bc, br")
	}
	if math.IsNaN(c.Rotation) || math.IsInf(c.Rotation, 0) || c.Rotation < -180 || c.Rotation > 180 {
		return fmt.Errorf("pdf-watermark: rotation must be a finite value between -180 and 180 degrees")
	}
	if math.IsNaN(c.Opacity) || math.IsInf(c.Opacity, 0) || c.Opacity <= 0 || c.Opacity > 1 {
		return fmt.Errorf("pdf-watermark: opacity must be a finite value greater than 0 and at most 1")
	}
	if c.FontSize < 1 || c.FontSize > 200 {
		return fmt.Errorf("pdf-watermark: fontSize must be between 1 and 200")
	}
	if c.MaxBytes <= 0 {
		return fmt.Errorf("pdf-watermark: maxBytes must be positive")
	}
	if _, err := api.ParsePageSelection(c.Pages); err != nil {
		return fmt.Errorf("pdf-watermark: invalid page selection")
	}
	return nil
}

// Execute applies the configured text watermark or stamp to the selected pages.
func (n *Node) Execute(ctx context.Context, in nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if err := validateConfig(n.cfg); err != nil {
		return nil, err
	}
	raw, err := pdfio.InputBytes(in, n.cfg.Property, n.cfg.MaxBytes)
	if err != nil {
		return nil, fmt.Errorf("pdf-watermark: %w", err)
	}

	selectedPages, err := api.ParsePageSelection(n.cfg.Pages)
	if err != nil {
		return nil, fmt.Errorf("pdf-watermark: invalid page selection")
	}
	conf := pdfio.Configuration()
	desc := watermarkDescriptor(n.cfg)
	onTop := n.cfg.Operation == operationStamp
	wm, err := api.TextWatermark(ctx, n.cfg.Text, desc, onTop, false, conf.Unit, conf)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("pdf-watermark: invalid watermark configuration: %w", err)
	}

	var buf bytes.Buffer
	if err := api.AddWatermarks(ctx, bytes.NewReader(raw), &buf, selectedPages, wm, conf); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		if errors.Is(err, pdfcpu.ErrEncrypted) || errors.Is(err, pdfcpu.ErrWrongPassword) {
			return nil, fmt.Errorf("pdf-watermark: input PDF is encrypted and inaccessible without credentials")
		}
		return nil, fmt.Errorf("pdf-watermark: apply failed: %w", err)
	}
	out := buf.Bytes()
	if len(out) == 0 {
		return nil, fmt.Errorf("pdf-watermark: watermarking produced empty output")
	}
	if err := nodebase.SetMessageProperty(in, n.cfg.OutputProperty, out); err != nil {
		return nil, fmt.Errorf("pdf-watermark: write output property: %w", err)
	}
	pdfio.StampPDFFile(in, defaultFilename, out)

	metadata := in.GetMetadata()
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadata["pdf"] = map[string]any{
		"operation":   n.cfg.Operation,
		"mode":        "text",
		"pages":       n.cfg.Pages,
		"position":    n.cfg.Position,
		"rotation":    n.cfg.Rotation,
		"opacity":     n.cfg.Opacity,
		"fontSize":    n.cfg.FontSize,
		"inputBytes":  len(raw),
		"outputBytes": len(out),
	}
	in.SetMetadata(metadata)
	return in, nil
}

// watermarkDescriptor builds a descriptor only from validated enum and numeric
// fields. Text is passed separately to pdfcpu, so watermark text cannot inject
// descriptor keys or expose unsupported options.
func watermarkDescriptor(c *Config) string {
	rotation := strconv.FormatFloat(c.Rotation, 'f', -1, 64)
	opacity := strconv.FormatFloat(c.Opacity, 'f', -1, 64)
	return "position:" + c.Position +
		", rotation:" + rotation +
		", opacity:" + opacity +
		", points:" + strconv.Itoa(c.FontSize) +
		", scalefactor:1 abs"
}
