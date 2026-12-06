// Package pdfinfo contains the pdf-info node: it extracts a
// machine-readable summary of a PDF byte payload through pdfcpu.
package pdfinfo

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/dracory/nodebase"
	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/pdfcpu/pdfcpu/pkg/api"
)

//go:embed editor.html
var editorHTML string

const (
	pdfInfoNodeType     = "pdf-info"
	pdfInfoNodeName     = "PDF Info"
	pdfInfoNodeCategory = "Document"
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

// init registers the pdf-info node with the pdfs pack.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        pdfInfoNodeType,
			Name:        pdfInfoNodeName,
			Description: "Extracts PDF metadata and structure summary (page count, version, encryption, attachments, forms, signatures)",
			Icon:        "file-pdf",
			Category:    pdfInfoNodeCategory,
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
}

// schema is the JSON schema the editor serves for the pdf-info node.
var schema = map[string]any{
	"type":        "object",
	"description": "Reads a PDF input property and replaces msg.payload with a document summary object. Missing input, non-binary input, oversized input, or unreadable PDFs are node errors.",
	"properties": map[string]any{
		"property": map[string]any{
			"type":        "string",
			"title":       "Input Property",
			"default":     "payload",
			"description": "Message property containing PDF bytes (payload, payload.* or msg.*).",
		},
		"maxBytes": map[string]any{
			"type":        "integer",
			"title":       "Max Input Bytes",
			"default":     pdfio.DefaultMaxBytes,
			"minimum":     1,
			"description": "Maximum accepted input size in bytes. Defaults to 25 MiB.",
		},
	},
}

// Config holds the pdf-info node configuration.
type Config struct {
	// Property is the message property containing PDF bytes.
	Property string `json:"property"`
	// MaxBytes bounds the accepted input size in bytes.
	MaxBytes int `json:"maxBytes"`
}

// Node extracts PDF information and writes a summary object to msg.payload.
type Node struct {
	*nodebase.BaseNode
	cfg *Config
}

// NewNode creates a new pdf-info node.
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
	if c.MaxBytes <= 0 {
		c.MaxBytes = pdfio.DefaultMaxBytes
	}
}

func validateConfig(c *Config) error {
	if c == nil {
		return fmt.Errorf("pdf-info: missing configuration")
	}
	if strings.TrimSpace(c.Property) == "" {
		return fmt.Errorf("pdf-info: input property is required")
	}
	if c.MaxBytes <= 0 {
		return fmt.Errorf("pdf-info: maxBytes must be positive")
	}
	return nil
}

// Execute extracts PDF information and replaces msg.payload with the summary.
func (n *Node) Execute(ctx context.Context, in nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if err := validateConfig(n.cfg); err != nil {
		return nil, err
	}
	raw, err := pdfio.InputBytes(in, n.cfg.Property, n.cfg.MaxBytes)
	if err != nil {
		return nil, fmt.Errorf("pdf-info: %w", err)
	}

	info, err := api.PDFInfo(ctx, bytes.NewReader(raw), "", nil, false, pdfio.Configuration())
	if err != nil {
		return nil, fmt.Errorf("pdf-info: %w", err)
	}

	attachments := make([]map[string]any, 0, len(info.Attachments))
	for _, attachment := range info.Attachments {
		entry := map[string]any{
			"id":          attachment.ID,
			"fileName":    attachment.FileName,
			"description": attachment.Desc,
		}
		if attachment.ModTime != nil {
			entry["modified"] = attachment.ModTime.Format("2006-01-02T15:04:05Z07:00")
		}
		attachments = append(attachments, entry)
	}

	in.SetPayload(map[string]any{
		"version":            info.Version,
		"pageCount":          info.PageCount,
		"title":              info.Title,
		"author":             info.Author,
		"subject":            info.Subject,
		"producer":           info.Producer,
		"creator":            info.Creator,
		"creationDate":       info.CreationDate,
		"modificationDate":   info.ModificationDate,
		"keywords":           info.Keywords,
		"properties":         info.Properties,
		"pageMode":           info.PageMode,
		"pageLayout":         info.PageLayout,
		"dimensions":         info.Dimensions,
		"unit":               info.UnitString,
		"tagged":             info.Tagged,
		"hybrid":             info.Hybrid,
		"linearized":         info.Linearized,
		"usingXRefStreams":   info.UsingXRefStreams,
		"usingObjectStreams": info.UsingObjectStreams,
		"watermarked":        info.Watermarked,
		"thumbnails":         info.Thumbnails,
		"form":               info.Form,
		"signatures":         info.Signatures,
		"appendOnly":         info.AppendOnly,
		"bookmarks":          info.Outlines,
		"names":              info.Names,
		"encrypted":          info.Encrypted,
		"permissions":        info.Permissions,
		"attachments":        attachments,
	})
	return in, nil
}
