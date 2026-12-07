// Package pdfmerge contains the pdf-merge node: it concatenates an ordered
// array of PDF byte items into a single PDF document, preserving input
// order exactly, and stamps standard PDF file metadata on the output.
package pdfmerge

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/dracory/nodebase"
	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/pdfcpu/pdfcpu/pkg/api"
)

//go:embed editor.html
var editorHTML string

const (
	pdfMergeNodeType     = "pdf-merge"
	pdfMergeNodeName     = "PDF Merge"
	pdfMergeNodeCategory = "Document"

	// defaultFilename is the deterministic suggested output file name.
	defaultFilename = "merged.pdf"
)

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes}
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	normalizeConfig(c)
	if err := validateConfig(c); err != nil {
		return nil, err
	}
	return NewNode(n, c), nil
}

// init registers the pdf-merge node with the pdfs pack.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        pdfMergeNodeType,
			Name:        pdfMergeNodeName,
			Description: "Merges an ordered array of PDF byte items into a single PDF, preserving input order",
			Icon:        "file-pdf",
			Category:    pdfMergeNodeCategory,
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
}

// schema is the JSON schema the editor serves for the pdf-merge node.
var schema = map[string]any{
	"type":        "object",
	"description": "Reads an ordered array of PDF byte items from the input property and replaces msg.payload with the merged PDF bytes. Missing input, non-array input, empty arrays, corrupt or non-PDF items, oversized items, and invalid configuration are node errors.",
	"properties": map[string]any{
		"property": map[string]any{
			"type":        "string",
			"title":       "Input Property",
			"default":     "payload",
			"description": "Message property containing an ordered array of PDF binary items (payload, payload.* or msg.*).",
		},
		"maxBytes": map[string]any{
			"type":        "integer",
			"title":       "Max Input Bytes Per Item",
			"default":     pdfio.DefaultMaxBytes,
			"minimum":     0,
			"description": "Maximum accepted size in bytes per input item. Zero selects the 25 MiB default; negative values are invalid.",
		},
	},
}

// Config holds the pdf-merge node configuration.
type Config struct {
	// Property is the message property containing the ordered array of PDF items.
	Property string `json:"property"`
	// MaxBytes bounds the accepted input size in bytes per item. Zero means
	// the shared pdfio default; negative values are invalid.
	MaxBytes int `json:"maxBytes"`
}

// Node merges ordered PDF byte items and writes the merged PDF to msg.payload.
type Node struct {
	*nodebase.BaseNode
	cfg *Config
}

// NewNode creates a new pdf-merge node.
func NewNode(node nodestore.NodeInterface, cfg *Config) *Node {
	normalized := &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes}
	if cfg != nil {
		*normalized = *cfg
	}
	normalizeConfig(normalized)
	return &Node{BaseNode: nodebase.NewBaseNode(node), cfg: normalized}
}

func normalizeConfig(c *Config) {
	c.Property = strings.TrimSpace(c.Property)
	if c.Property == "" {
		c.Property = "payload"
	}
	if c.MaxBytes == 0 {
		c.MaxBytes = pdfio.DefaultMaxBytes
	}
}

func validateConfig(c *Config) error {
	if c == nil {
		return fmt.Errorf("pdf-merge: missing configuration")
	}
	if strings.TrimSpace(c.Property) == "" {
		return fmt.Errorf("pdf-merge: input property is required")
	}
	if c.MaxBytes <= 0 {
		return fmt.Errorf("pdf-merge: maxBytes must be positive")
	}
	return nil
}

// Execute merges the configured ordered PDF array input and replaces
// msg.payload with the merged PDF bytes.
func (n *Node) Execute(ctx context.Context, in nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if err := validateConfig(n.cfg); err != nil {
		return nil, err
	}

	value, ok := nodebase.LookupMessageProperty(in, n.cfg.Property)
	if !ok {
		return nil, fmt.Errorf("pdf-merge: input property %q not found", n.cfg.Property)
	}

	rawItems, err := arrayItems(value, n.cfg.Property)
	if err != nil {
		return nil, fmt.Errorf("pdf-merge: %w", err)
	}

	items := make([][]byte, 0, len(rawItems))
	for i, item := range rawItems {
		raw, err := pdfio.Bytes(item, fmt.Sprintf("%s[%d]", n.cfg.Property, i), n.cfg.MaxBytes)
		if err != nil {
			return nil, fmt.Errorf("pdf-merge: %w", err)
		}
		items = append(items, raw)
	}

	readers := make([]io.ReadSeeker, 0, len(items))
	for _, raw := range items {
		readers = append(readers, bytes.NewReader(raw))
	}

	var buf bytes.Buffer
	if err := api.MergeRaw(ctx, readers, &buf, false, pdfio.Configuration()); err != nil {
		return nil, mergeError(err, n.cfg.Property)
	}
	merged := buf.Bytes()
	if len(merged) == 0 {
		return nil, fmt.Errorf("pdf-merge: merge produced empty output")
	}

	in.SetPayload(merged)
	pdfio.StampPDFFile(in, defaultFilename, merged)

	summary := map[string]any{
		"inputCount": len(items),
	}
	if pageCount, err := api.PageCount(ctx, bytes.NewReader(merged), pdfio.Configuration()); err == nil {
		summary["pageCount"] = pageCount
	}
	metadata := in.GetMetadata()
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadata["pdf"] = summary
	in.SetMetadata(metadata)

	return in, nil
}

var mergeSourcePattern = regexp.MustCompile(`merge source ([0-9]+):`)

// mergeError preserves pdfcpu's wrapped failure while translating its
// zero-based merge-source label into the node's message-property index.
func mergeError(err error, property string) error {
	matches := mergeSourcePattern.FindStringSubmatch(err.Error())
	if len(matches) == 2 {
		if index, convErr := strconv.Atoi(matches[1]); convErr == nil {
			return fmt.Errorf("pdf-merge: input %s[%d] merge failed: %w", property, index, err)
		}
	}
	return fmt.Errorf("pdf-merge: merge failed: %w", err)
}

// arrayItems normalizes the supported ordered-array input forms
// ([]any of []byte/string, [][]byte, []string) to a uniform item slice.
func arrayItems(value any, property string) ([]any, error) {
	var items []any
	switch v := value.(type) {
	case []any:
		items = v
	case [][]byte:
		items = make([]any, 0, len(v))
		for _, raw := range v {
			items = append(items, raw)
		}
	case []string:
		items = make([]any, 0, len(v))
		for _, s := range v {
			items = append(items, s)
		}
	default:
		return nil, fmt.Errorf("input property %q must be an ordered array of PDF byte items, got %T", property, value)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("input property %q is an empty array: at least one PDF item is required", property)
	}
	return items, nil
}
