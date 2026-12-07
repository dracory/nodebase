// Package pdfio contains the shared PDF helpers used by the opt-in pdfs
// pack: configurable message-property lookup, byte coercion, size and
// magic-byte guards, pdfcpu configuration defaults, and common PDF file
// metadata stamping.
package pdfio

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/dracory/nodebase"
	"github.com/dracory/nodestore"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

const (
	// DefaultMaxBytes bounds a single PDF input payload. The input is
	// already resident in memory; this limit keeps accidental or hostile
	// oversized payloads out of pdfcpu's parser.
	DefaultMaxBytes = 25 << 20 // 25 MiB

	// PDFContentType is the MIME type stamped on PDF byte outputs.
	PDFContentType = "application/pdf"

	pdfHeader       = "%PDF-"
	headerScanBytes = 1024
)

// InputBytes resolves property on input, coerces the value to PDF bytes,
// and enforces the empty/size/magic-byte guards shared by pdfs nodes.
func InputBytes(input nodestore.MessageInterface, property string, maxBytes int) ([]byte, error) {
	property = strings.TrimSpace(property)
	if property == "" {
		property = "payload"
	}
	value, ok := nodebase.LookupMessageProperty(input, property)
	if !ok {
		return nil, fmt.Errorf("input property %q not found", property)
	}
	return Bytes(value, property, maxBytes)
}

// Bytes coerces value to PDF bytes and applies the shared guards.
func Bytes(value any, property string, maxBytes int) ([]byte, error) {
	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return nil, fmt.Errorf("input property %q must contain PDF bytes, got %T", property, value)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("input property %q is empty", property)
	}
	if len(raw) > maxBytes {
		return nil, fmt.Errorf("input property %q too large: %d bytes exceeds %d byte limit", property, len(raw), maxBytes)
	}
	if !hasPDFHeader(raw) {
		return nil, fmt.Errorf("input property %q is not a PDF", property)
	}
	return raw, nil
}

// StampPDFFile stamps the standard file metadata used by PDF byte outputs:
// msg.filename plus msg.file {suggestedName, contentType, size}. Nodes that
// replace msg.payload with PDF bytes call this so fsOut-style consumers can
// write the payload without a separate filename mapping.
func StampPDFFile(in nodestore.MessageInterface, suggestedName string, content []byte) {
	metadata := in.GetMetadata()
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadata["file"] = map[string]any{
		"suggestedName": suggestedName,
		"contentType":   PDFContentType,
		"size":          len(content),
	}
	metadata["filename"] = suggestedName
	in.SetMetadata(metadata)
}

// Configuration returns a stateless offline pdfcpu configuration with file-name
// extension checks disabled for in-memory byte input. It does not read or
// initialize host user configuration state.
func Configuration() *model.Configuration {
	conf := model.NewStatelessConfiguration()
	conf.Offline = true
	conf.CheckFileNameExt = false
	return conf
}

// ValidationMode maps the node-facing strict/relaxed mode to pdfcpu's
// validation mode constants.
func ValidationMode(mode string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "strict":
		return model.ValidationStrict, nil
	case "relaxed":
		return model.ValidationRelaxed, nil
	default:
		return 0, fmt.Errorf("validation mode must be \"strict\" or \"relaxed\"")
	}
}

func hasPDFHeader(raw []byte) bool {
	limit := len(raw)
	if limit > headerScanBytes {
		limit = headerScanBytes
	}
	return bytes.Contains(raw[:limit], []byte(pdfHeader))
}
