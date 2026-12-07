// Package pdfvalidate contains the pdf-validate node: it checks whether a
// PDF byte payload is structurally valid under pdfcpu's strict or relaxed
// validation mode and reports a machine-readable result object instead of
// failing the flow for corrupt input.
package pdfvalidate

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"github.com/dracory/nodebase"
	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

//go:embed editor.html
var editorHTML string

const (
	pdfValidateNodeType     = "pdf-validate"
	pdfValidateNodeName     = "PDF Validate"
	pdfValidateNodeCategory = "Document"
)

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: "strict"}
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	normalizeConfig(c)
	if err := validateConfig(c); err != nil {
		return nil, err
	}
	return NewNode(n, c), nil
}

// init registers the pdf-validate node with the pdfs pack.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        pdfValidateNodeType,
			Name:        pdfValidateNodeName,
			Description: "Validates PDF bytes and reports valid/errors/warnings without failing on corrupt PDFs",
			Icon:        "file-pdf",
			Category:    pdfValidateNodeCategory,
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
}

// schema is the JSON schema the editor serves for the pdf-validate node.
var schema = map[string]any{
	"type":        "object",
	"description": "Validates a PDF input property. Corrupt or nonconforming PDFs produce a payload result with valid=false; missing input, non-binary input, oversized input, or library misuse remain node errors.",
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
		"mode": map[string]any{
			"type":        "string",
			"title":       "Validation Mode",
			"enum":        []string{"strict", "relaxed"},
			"default":     "strict",
			"description": "pdfcpu validation strictness: strict enforces spec compliance; relaxed tolerates common real-world divergences.",
		},
	},
}

// Config holds the pdf-validate node configuration.
type Config struct {
	// Property is the message property containing PDF bytes.
	Property string `json:"property"`
	// MaxBytes bounds the accepted input size in bytes.
	MaxBytes int `json:"maxBytes"`
	// Mode is the pdfcpu validation mode: strict or relaxed.
	Mode string `json:"mode"`
}

// Node validates PDF bytes and writes a result object to msg.payload.
type Node struct {
	*nodebase.BaseNode
	cfg *Config
}

// NewNode creates a new pdf-validate node.
func NewNode(node nodestore.NodeInterface, cfg *Config) *Node {
	normalized := &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: "strict"}
	if cfg != nil {
		*normalized = *cfg
	}
	normalizeConfig(normalized)
	return &Node{BaseNode: nodebase.NewBaseNode(node), cfg: normalized}
}

func normalizeConfig(c *Config) {
	c.Property = strings.TrimSpace(c.Property)
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	if c.Property == "" {
		c.Property = "payload"
	}
	if c.Mode == "" {
		c.Mode = "strict"
	}
	if c.MaxBytes <= 0 {
		c.MaxBytes = pdfio.DefaultMaxBytes
	}
}

func validateConfig(c *Config) error {
	if c == nil {
		return fmt.Errorf("pdf-validate: missing configuration")
	}
	if strings.TrimSpace(c.Property) == "" {
		return fmt.Errorf("pdf-validate: input property is required")
	}
	if _, err := pdfio.ValidationMode(c.Mode); err != nil {
		return fmt.Errorf("pdf-validate: %w", err)
	}
	if c.MaxBytes <= 0 {
		return fmt.Errorf("pdf-validate: maxBytes must be positive")
	}
	return nil
}

// Execute validates the configured PDF input property and replaces
// msg.payload with {valid, mode, errors, warnings, pdfVersion, pageCount}.
func (n *Node) Execute(ctx context.Context, in nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if err := validateConfig(n.cfg); err != nil {
		return nil, err
	}
	raw, err := pdfio.InputBytes(in, n.cfg.Property, n.cfg.MaxBytes)
	if err != nil {
		return nil, fmt.Errorf("pdf-validate: %w", err)
	}
	mode, err := pdfio.ValidationMode(n.cfg.Mode)
	if err != nil {
		return nil, fmt.Errorf("pdf-validate: %w", err)
	}

	conf := pdfio.Configuration()
	conf.ValidationMode = mode
	mctx, readErr := api.ReadContext(ctx, bytes.NewReader(raw), conf)

	result := map[string]any{
		"valid":      false,
		"mode":       n.cfg.Mode,
		"errors":     []string{},
		"warnings":   []string{},
		"pdfVersion": "",
		"pageCount":  0,
	}
	if readErr != nil {
		if isContextError(readErr) {
			return nil, fmt.Errorf("pdf-validate: %w", readErr)
		}
		result["errors"] = []string{readErr.Error()}
		in.SetPayload(result)
		return in, nil
	}

	report, validateErr := api.ValidateContextWithReport(ctx, mctx)
	if mctx != nil && mctx.XRefTable != nil {
		result["pdfVersion"] = mctx.XRefTable.VersionString()
		result["pageCount"] = mctx.XRefTable.PageCount
	}
	result["warnings"] = noticeStrings(report.Notices())
	if validateErr != nil {
		if isContextError(validateErr) {
			return nil, fmt.Errorf("pdf-validate: %w", validateErr)
		}
		result["errors"] = []string{validateErr.Error()}
	} else {
		result["valid"] = true
	}

	in.SetPayload(result)
	return in, nil
}

func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func noticeStrings(notices []model.ValidationNotice) []string {
	out := make([]string, 0, len(notices))
	for _, notice := range notices {
		parts := make([]string, 0, 5)
		if notice.Phase != "" {
			parts = append(parts, string(notice.Phase))
		}
		if notice.Disposition != "" {
			parts = append(parts, string(notice.Disposition))
		}
		if notice.ObjectNumber > 0 {
			parts = append(parts, fmt.Sprintf("object %d", notice.ObjectNumber))
		}
		if notice.PageNumber > 0 {
			parts = append(parts, fmt.Sprintf("page %d", notice.PageNumber))
		}
		message := notice.Message
		if notice.Cause != nil {
			if message == "" {
				message = notice.Cause.Error()
			} else {
				message += ": " + notice.Cause.Error()
			}
		}
		if message != "" {
			parts = append(parts, message)
		}
		if len(parts) == 0 {
			out = append(out, "validation notice")
		} else {
			out = append(out, strings.Join(parts, " "))
		}
	}
	return out
}
