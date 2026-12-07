// Package pdfprotect contains the pdf-protect node: it encrypts and
// decrypts PDF bytes in memory through pdfcpu. Password fields are
// credential-backed and are never copied into output payloads, metadata,
// or error messages.
package pdfprotect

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
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

//go:embed editor.html
var editorHTML string

const (
	// Type is the registered node type.
	Type = "pdf-protect"

	operationEncrypt = "encrypt"
	operationDecrypt = "decrypt"

	defaultProtectedFilename = "protected.pdf"
	defaultDecryptedFilename = "decrypted.pdf"
)

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := &Config{
		Operation:      operationEncrypt,
		Property:       "payload",
		OutputProperty: "payload",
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

// init registers the pdf-protect node with the pdfs pack and marks its
// password fields as credentials so editors mask them and exports strip them.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        Type,
			Name:        "PDF Protect",
			Description: "Encrypts or decrypts PDF bytes with credential-backed passwords",
			Icon:        "file-pdf",
			Category:    "Document",
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
	nodebase.RegisterCredentialKeys(Type, []string{"userPassword", "ownerPassword"})
}

// schema is the JSON schema the editor serves for the pdf-protect node.
var schema = map[string]any{
	"type":        "object",
	"description": "Encrypts or decrypts PDF bytes in memory using AES-256 and grants all PDF permissions on encrypted output. Passwords are credential-backed, never emitted in output metadata, and never included in errors. Encryption uses the user password as the owner password when no separate owner password is configured.",
	"properties": map[string]any{
		"operation": map[string]any{
			"type":        "string",
			"title":       "Operation",
			"default":     operationEncrypt,
			"enum":        []string{operationEncrypt, operationDecrypt},
			"description": "encrypt protects an unencrypted PDF; decrypt removes protection with a correct user or owner password.",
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
			"description": "Message property receiving the transformed PDF bytes (payload, payload.* or msg.*).",
		},
		"userPassword": map[string]any{
			"type":        "string",
			"title":       "User Password",
			"format":      "credential",
			"description": "Document-open password. Required for encrypt. For decrypt, either user or owner password is required.",
		},
		"ownerPassword": map[string]any{
			"type":        "string",
			"title":       "Owner Password",
			"format":      "credential",
			"description": "Optional permissions/master password. If omitted during encryption, the user password is used as owner password.",
		},
		"maxBytes": map[string]any{
			"type":        "integer",
			"title":       "Max Input Bytes",
			"default":     pdfio.DefaultMaxBytes,
			"minimum":     1,
			"description": "Maximum accepted input size in bytes. Defaults to 25 MiB.",
		},
	},
	"required": []string{"operation", "property", "outputProperty"},
}

// Config holds the pdf-protect node configuration.
type Config struct {
	Operation      string `json:"operation"`
	Property       string `json:"property"`
	OutputProperty string `json:"outputProperty"`
	UserPassword   string `json:"userPassword"`
	OwnerPassword  string `json:"ownerPassword"`
	MaxBytes       int    `json:"maxBytes"`
}

// Node encrypts or decrypts PDF byte input. Output bytes are written to the
// configured output property; standard file metadata and a small secret-free
// msg.pdf summary are stamped on the message.
type Node struct {
	*nodebase.BaseNode
	cfg *Config
}

// NewNode creates a new pdf-protect node.
func NewNode(node nodestore.NodeInterface, cfg *Config) *Node {
	normalized := &Config{
		Operation:      operationEncrypt,
		Property:       "payload",
		OutputProperty: "payload",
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
	if c.Operation == "" {
		c.Operation = operationEncrypt
	}
	if c.Property == "" {
		c.Property = "payload"
	}
	if c.OutputProperty == "" {
		c.OutputProperty = "payload"
	}
	if c.MaxBytes <= 0 {
		c.MaxBytes = pdfio.DefaultMaxBytes
	}
	if nodebase.IsCredentialSentinel(c.UserPassword) {
		c.UserPassword = ""
	}
	if nodebase.IsCredentialSentinel(c.OwnerPassword) {
		c.OwnerPassword = ""
	}
}

func validateConfig(c *Config) error {
	if c == nil {
		return fmt.Errorf("pdf-protect: missing configuration")
	}
	if c.Operation != operationEncrypt && c.Operation != operationDecrypt {
		return fmt.Errorf("pdf-protect: operation must be %q or %q", operationEncrypt, operationDecrypt)
	}
	if strings.TrimSpace(c.Property) == "" {
		return fmt.Errorf("pdf-protect: input property is required")
	}
	if strings.TrimSpace(c.OutputProperty) == "" {
		return fmt.Errorf("pdf-protect: output property is required")
	}
	if c.MaxBytes <= 0 {
		return fmt.Errorf("pdf-protect: maxBytes must be positive")
	}
	if c.Operation == operationEncrypt && c.UserPassword == "" {
		return fmt.Errorf("pdf-protect: userPassword is required for encrypt")
	}
	if c.Operation == operationDecrypt && c.UserPassword == "" && c.OwnerPassword == "" {
		return fmt.Errorf("pdf-protect: userPassword or ownerPassword is required for decrypt")
	}
	return nil
}

// Execute transforms the configured PDF input property and writes PDF bytes
// to the configured output property.
func (n *Node) Execute(ctx context.Context, in nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if err := validateConfig(n.cfg); err != nil {
		return nil, err
	}
	raw, err := pdfio.InputBytes(in, n.cfg.Property, n.cfg.MaxBytes)
	if err != nil {
		return nil, fmt.Errorf("pdf-protect: %w", err)
	}

	conf := pdfio.Configuration()
	conf.EncryptUsingAES = true
	conf.EncryptKeyLength = 256
	conf.UserPW = n.cfg.UserPassword
	conf.OwnerPW = n.cfg.OwnerPassword
	if n.cfg.Operation == operationEncrypt && conf.OwnerPW == "" {
		conf.OwnerPW = conf.UserPW
	}
	conf.Permissions = model.PermissionsAll

	var buf bytes.Buffer
	if n.cfg.Operation == operationEncrypt {
		err = api.Encrypt(ctx, bytes.NewReader(raw), &buf, conf)
	} else {
		err = api.Decrypt(ctx, bytes.NewReader(raw), &buf, conf)
	}
	if err != nil {
		return nil, protectError(n.cfg.Operation, err)
	}
	out := buf.Bytes()
	if len(out) == 0 {
		return nil, fmt.Errorf("pdf-protect: %s produced empty output", n.cfg.Operation)
	}
	if err := nodebase.SetMessageProperty(in, n.cfg.OutputProperty, out); err != nil {
		return nil, fmt.Errorf("pdf-protect: write output property: %w", err)
	}

	filename := defaultProtectedFilename
	if n.cfg.Operation == operationDecrypt {
		filename = defaultDecryptedFilename
	}
	pdfio.StampPDFFile(in, filename, out)

	metadata := in.GetMetadata()
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadata["pdf"] = map[string]any{
		"operation":   n.cfg.Operation,
		"encrypted":   n.cfg.Operation == operationEncrypt,
		"inputBytes":  len(raw),
		"outputBytes": len(out),
	}
	in.SetMetadata(metadata)
	return in, nil
}

// protectError returns deterministic secret-free errors for the security-sensitive
// crypto operation. Password and encryption-state failures are classified through
// pdfcpu sentinels; unrelated parser details are deliberately not echoed because
// this node handles credentials.
func protectError(operation string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, pdfcpu.ErrWrongPassword) {
		return fmt.Errorf("pdf-protect: decrypt failed: incorrect password")
	}
	if errors.Is(err, pdfcpu.ErrEncrypted) {
		return fmt.Errorf("pdf-protect: encrypt failed: input PDF is already encrypted")
	}
	if errors.Is(err, pdfcpu.ErrNotEncrypted) {
		return fmt.Errorf("pdf-protect: decrypt failed: input PDF is not encrypted")
	}
	return fmt.Errorf("pdf-protect: %s failed: invalid or unsupported PDF", operation)
}
