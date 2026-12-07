// Package pdfextract contains the pdf-extract node: it extracts raw XMP
// metadata streams, embedded image resources, or embedded file attachments
// from one PDF byte payload.
//
// Image and attachment extraction implement MessageExpander. All extraction
// is completed in Execute and held on the executor instance until Expand;
// the host must expand that instance before reusing or replacing it for
// another input message. Expansion is in-memory and deterministic.
package pdfextract

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"mime"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dracory/nodebase"
	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

//go:embed editor.html
var editorHTML string

const (
	pdfExtractNodeType     = "pdf-extract"
	pdfExtractNodeName     = "PDF Extract"
	pdfExtractNodeCategory = "Document"

	// DefaultMaxArtifactBytes bounds one extracted metadata stream, image,
	// or attachment. Extraction output is uncompressed and can be much
	// larger than the input PDF, so it has limits independent of maxBytes.
	DefaultMaxArtifactBytes = 25 << 20 // 25 MiB

	// DefaultMaxTotalBytes bounds the sum of all bytes retained for one
	// execution. The 100 MiB default permits several default-sized artifacts
	// while keeping hostile decompression amplification bounded.
	DefaultMaxTotalBytes = 100 << 20 // 100 MiB
)

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := &Config{
		Operation:        "metadata",
		Property:         "payload",
		MaxBytes:         pdfio.DefaultMaxBytes,
		MaxArtifactBytes: DefaultMaxArtifactBytes,
		MaxTotalBytes:    DefaultMaxTotalBytes,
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

// init registers the pdf-extract node.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        pdfExtractNodeType,
			Name:        pdfExtractNodeName,
			Description: "Extracts raw XMP metadata streams, embedded image resources, or embedded file attachments from PDF bytes",
			Icon:        "file-pdf",
			Category:    pdfExtractNodeCategory,
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
}

// schema is the JSON schema the editor serves for the pdf-extract node.
var schema = map[string]any{
	"type": "object",
	"description": "Extracts XMP metadata streams, embedded image resources, or embedded file attachments from PDF bytes. " +
		"Image extraction returns embedded image resources rather than rendered page regions; a reused image object may repeat once per selected page. " +
		"Metadata extraction returns raw unparsed XMP streams, not the pdf-info document-property summary. Text extraction is not offered because pdfcpu has no true text-extraction API. " +
		"Artifact expansion is in-memory. Missing input, non-binary input, oversized input, corrupt or inaccessible encrypted PDFs, invalid page selections, extraction failures, unsupported resources, and output-limit violations are node errors.",
	"properties": map[string]any{
		"operation": map[string]any{
			"type":        "string",
			"title":       "Operation",
			"enum":        []string{"metadata", "images", "attachments"},
			"default":     "metadata",
			"description": "metadata replaces payload with a raw XMP stream object; images or attachments expand one binary artifact per message.",
		},
		"property": map[string]any{
			"type":        "string",
			"title":       "Input Property",
			"default":     "payload",
			"description": "Message property containing PDF bytes (payload, payload.* or msg.*).",
		},
		"pageSelection": map[string]any{
			"type":        "string",
			"title":       "Page Selection",
			"default":     "",
			"description": "images operation only. Empty selects all pages. Non-empty syntax is a comma-separated positive 1-based selection: N, START-END, START-, even, or odd. Whitespace, zero, negative or reversed ranges, negation, l forms, out-of-range pages, and selections resolving to no pages are errors.",
		},
		"maxBytes": map[string]any{
			"type":        "integer",
			"title":       "Max Input Bytes",
			"default":     pdfio.DefaultMaxBytes,
			"minimum":     0,
			"description": "Maximum accepted input size in bytes. Zero selects the 25 MiB default; negative values are invalid.",
		},
		"maxArtifactBytes": map[string]any{
			"type":        "integer",
			"title":       "Max Bytes Per Artifact",
			"default":     DefaultMaxArtifactBytes,
			"minimum":     0,
			"description": "Maximum extracted bytes retained for one metadata stream, image, or attachment. Zero selects the 25 MiB default; negative values are invalid.",
		},
		"maxTotalBytes": map[string]any{
			"type":        "integer",
			"title":       "Max Total Extracted Bytes",
			"default":     DefaultMaxTotalBytes,
			"minimum":     0,
			"description": "Maximum sum of extracted bytes retained for one execution, including all metadata stream bytes for the metadata operation. Zero selects the 100 MiB default; negative values are invalid.",
		},
	},
}

// Config holds the pdf-extract node configuration.
type Config struct {
	// Operation selects metadata, images, or attachments.
	Operation string `json:"operation"`
	// Property is the message property containing PDF bytes.
	Property string `json:"property"`
	// PageSelection is meaningful only for image extraction. Empty means all pages.
	PageSelection string `json:"pageSelection"`
	// MaxBytes bounds the accepted input size. Zero means 25 MiB.
	MaxBytes int `json:"maxBytes"`
	// MaxArtifactBytes bounds one extracted stream/artifact. Zero means 25 MiB.
	MaxArtifactBytes int `json:"maxArtifactBytes"`
	// MaxTotalBytes bounds all extracted bytes retained for one execution. Zero means 100 MiB.
	MaxTotalBytes int `json:"maxTotalBytes"`
}

type sourceSummary struct {
	ByteSize  int
	SHA256    string
	PageCount int
}

func (s sourceSummary) mapValue() map[string]any {
	return map[string]any{
		"byteSize":  s.ByteSize,
		"sha256":    s.SHA256,
		"pageCount": s.PageCount,
	}
}

type metadataEntry struct {
	objectNumber       int
	parentObjectNumber int
	parentType         string
	content            []byte
}

type imageArtifact struct {
	content       []byte
	filename      string
	contentType   string
	pageNumber    int
	objectNumber  int
	resourceName  string
	format        string
	thumbnail     bool
	imageMask     bool
	hasImageMask  bool
	hasSoftMask   bool
	interpolate   bool
	originalIndex int
}

type imageObjectKey struct {
	pageNumber   int
	objectNumber int
}

type attachmentArtifact struct {
	content       []byte
	filename      string
	contentType   string
	id            string
	fileName      string
	description   string
	modified      string
	originalIndex int
}

// Node extracts PDF resources in Execute and implements MessageExpander to
// emit image/attachment artifacts as separate binary messages.
type Node struct {
	*nodebase.BaseNode
	cfg            *Config
	images         []imageArtifact
	attachments    []attachmentArtifact
	source         sourceSummary
	groupID        string
	artifactConfig func(maxArtifactBytes, remainingTotalBytes int) *model.Configuration
}

// NewNode creates a new pdf-extract node.
func NewNode(node nodestore.NodeInterface, cfg *Config) *Node {
	normalized := &Config{
		Operation:        "metadata",
		Property:         "payload",
		MaxBytes:         pdfio.DefaultMaxBytes,
		MaxArtifactBytes: DefaultMaxArtifactBytes,
		MaxTotalBytes:    DefaultMaxTotalBytes,
	}
	if cfg != nil {
		*normalized = *cfg
	}
	normalizeConfig(normalized)
	return &Node{BaseNode: nodebase.NewBaseNode(node), cfg: normalized, artifactConfig: artifactConfiguration}
}

func normalizeConfig(c *Config) {
	c.Operation = strings.ToLower(strings.TrimSpace(c.Operation))
	c.Property = strings.TrimSpace(c.Property)
	if c.Operation == "" {
		c.Operation = "metadata"
	}
	if c.Property == "" {
		c.Property = "payload"
	}
	if c.MaxBytes == 0 {
		c.MaxBytes = pdfio.DefaultMaxBytes
	}
	if c.MaxArtifactBytes == 0 {
		c.MaxArtifactBytes = DefaultMaxArtifactBytes
	}
	if c.MaxTotalBytes == 0 {
		c.MaxTotalBytes = DefaultMaxTotalBytes
	}
}

func validateConfig(c *Config) error {
	if c == nil {
		return fmt.Errorf("pdf-extract: missing configuration")
	}
	switch c.Operation {
	case "metadata", "images", "attachments":
	default:
		return fmt.Errorf("pdf-extract: operation must be \"metadata\", \"images\", or \"attachments\"")
	}
	if strings.TrimSpace(c.Property) == "" {
		return fmt.Errorf("pdf-extract: input property is required")
	}
	if c.MaxBytes <= 0 {
		return fmt.Errorf("pdf-extract: maxBytes must be positive; use zero in node configuration for the 25 MiB default")
	}
	if c.MaxArtifactBytes <= 0 {
		return fmt.Errorf("pdf-extract: maxArtifactBytes must be positive; use zero in node configuration for the 25 MiB default")
	}
	if c.MaxTotalBytes <= 0 {
		return fmt.Errorf("pdf-extract: maxTotalBytes must be positive; use zero in node configuration for the 100 MiB default")
	}
	if c.PageSelection != "" {
		if c.Operation != "images" {
			return fmt.Errorf("pdf-extract: pageSelection is only valid for the images operation")
		}
		if err := validateSelectionSyntax(c.PageSelection); err != nil {
			return fmt.Errorf("pdf-extract: invalid pageSelection: %w", err)
		}
	}
	return nil
}

// Validate checks the node configuration.
func (n *Node) Validate() error {
	if err := n.BaseNode.Validate(); err != nil {
		return err
	}
	return validateConfig(n.cfg)
}

func extractionBaseConfiguration() *model.Configuration {
	conf := pdfio.Configuration()
	conf.UnsupportedResourcePolicy = model.UnsupportedResourceFail
	return conf
}

// structuralConfiguration is used while reading, validating, and optimizing
// the PDF object graph. Its decode and image limits deliberately remain
// pdfcpu's finite defaults rather than the artifact-output budget: ordinary
// page content and object streams are not extracted artifacts.
func structuralConfiguration(maxInputBytes int) *model.Configuration {
	conf := extractionBaseConfiguration()
	conf.Limits.MaxInputBytes = positiveInt64Limit(maxInputBytes)
	defaults := model.DefaultResourceLimits()
	conf.Limits.MaxDecodeBytes = defaults.MaxDecodeBytes
	conf.Limits.MaxImageBytes = defaults.MaxImageBytes
	return conf
}

// artifactConfiguration is installed on an already validated context shortly
// before decoding actual metadata, image, or attachment artifacts.
func artifactConfiguration(maxArtifactBytes, remainingTotalBytes int) *model.Configuration {
	conf := extractionBaseConfiguration()
	decodeLimit := maxArtifactBytes
	if remainingTotalBytes < decodeLimit {
		decodeLimit = remainingTotalBytes
	}
	if decodeLimit < 1 {
		// Zero would select pdfcpu's much larger default and negative would
		// disable enforcement. A one-byte budget still permits a zero-byte
		// attachment while rejecting positive decoded content as early as
		// pdfcpu's public API allows.
		decodeLimit = 1
	}
	conf.Limits.MaxDecodeBytes = positiveInt64Limit(decodeLimit)
	conf.Limits.MaxImageBytes = positiveInt64Limit(decodeLimit)
	return conf
}

func positiveInt64Limit(limit int) int64 {
	if limit <= 0 {
		return 0
	}
	if uint64(limit) > uint64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(limit)
}

func (n *Node) newArtifactConfiguration(remainingTotalBytes int) *model.Configuration {
	factory := n.artifactConfig
	if factory == nil {
		factory = artifactConfiguration
	}
	return factory(n.cfg.MaxArtifactBytes, remainingTotalBytes)
}

func useArtifactConfiguration(pdfCtx *model.Context, conf *model.Configuration) {
	if pdfCtx == nil {
		return
	}
	if pdfCtx.Configuration != nil {
		conf.Cmd = pdfCtx.Cmd
	}
	pdfCtx.Configuration = conf
	if pdfCtx.XRefTable != nil {
		pdfCtx.XRefTable.Conf = conf
	}
}

func extractionCommandMode(operation string) model.CommandMode {
	switch operation {
	case "images":
		return model.EXTRACTIMAGES
	case "attachments":
		return model.EXTRACTATTACHMENTS
	default:
		return model.EXTRACTMETADATA
	}
}

func readStructuralContext(ctx context.Context, raw []byte, operation string, maxInputBytes int) (*model.Context, error) {
	conf := structuralConfiguration(maxInputBytes)
	conf.Cmd = extractionCommandMode(operation)
	return api.ReadValidateAndOptimize(ctx, bytes.NewReader(raw), conf, nil)
}

func isPDFCPUResourceLimitError(err error) bool {
	text := err.Error()
	return strings.Contains(text, "filter decode limit exceeded") || strings.Contains(text, "exceeds limit")
}

func extractionFailure(operation string, cfg *Config, err error) error {
	if isPDFCPUResourceLimitError(err) {
		return fmt.Errorf("pdf-extract: %s extraction reached a pdfcpu resource limit while enforcing maxArtifactBytes %d and maxTotalBytes %d: %w", operation, cfg.MaxArtifactBytes, cfg.MaxTotalBytes, err)
	}
	return fmt.Errorf("pdf-extract: %s extraction failed: %w", operation, err)
}

// Execute reads the input PDF, performs the complete configured extraction,
// and stores binary artifacts for Expand. Since Expand has neither context
// nor error return, every extraction error, cancellation, unsupported
// resource, and limit violation is raised here before any output sequence.
func (n *Node) Execute(ctx context.Context, in nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	// Execute owns this instance until the host has expanded it, but clear
	// state before validation/input handling as a defense-in-depth measure so
	// a failed execution can never retain artifacts from an earlier use.
	n.images = nil
	n.attachments = nil
	n.source = sourceSummary{}
	n.groupID = ""
	if err := validateConfig(n.cfg); err != nil {
		return nil, err
	}
	if in == nil {
		return nil, fmt.Errorf("pdf-extract: input message is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("pdf-extract: %w", err)
	}

	raw, err := pdfio.InputBytes(in, n.cfg.Property, n.cfg.MaxBytes)
	if err != nil {
		return nil, fmt.Errorf("pdf-extract: %w", err)
	}
	pdfCtx, err := readStructuralContext(ctx, raw, n.cfg.Operation, n.cfg.MaxBytes)
	if err != nil {
		if isPDFCPUResourceLimitError(err) {
			return nil, fmt.Errorf("pdf-extract: invalid or unreadable PDF: structural resource limit during validation/optimization: %w", err)
		}
		return nil, fmt.Errorf("pdf-extract: invalid or unreadable PDF during validation: %w", err)
	}
	pageCount := pdfCtx.PageCount
	if pageCount <= 0 {
		return nil, fmt.Errorf("pdf-extract: input PDF has no pages")
	}

	digest := sha256.Sum256(raw)
	n.source = sourceSummary{ByteSize: len(raw), SHA256: hex.EncodeToString(digest[:]), PageCount: pageCount}
	switch n.cfg.Operation {
	case "metadata":
		return n.executeMetadata(ctx, in, pdfCtx)
	case "images":
		if err := n.executeImages(ctx, pdfCtx, pageCount); err != nil {
			return nil, err
		}
	case "attachments":
		if err := n.executeAttachments(ctx, pdfCtx); err != nil {
			return nil, err
		}
	}

	n.groupID = fmt.Sprintf("parts-%d", nodebase.NextGroupSeq())
	metadata := nodebase.CloneMetadata(in)
	prototype := nodestore.NewMessage().SetMetadata(metadata).SetTimestamp(in.GetTimestamp())
	if in.GetError() != nil {
		prototype.SetError(*in.GetError())
	}
	return prototype, nil
}

func (n *Node) executeMetadata(ctx context.Context, in nodestore.MessageInterface, pdfCtx *model.Context) (nodestore.MessageInterface, error) {
	useArtifactConfiguration(pdfCtx, n.newArtifactConfiguration(n.cfg.MaxTotalBytes))
	metadataItems, err := pdfcpu.ExtractMetadata(ctx, pdfCtx)
	if err != nil {
		return nil, extractionFailure("metadata", n.cfg, err)
	}

	budget := byteBudget{artifactLimit: n.cfg.MaxArtifactBytes, totalLimit: n.cfg.MaxTotalBytes}
	entries := []metadataEntry{}
	for _, md := range metadataItems {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("pdf-extract: metadata extraction failed: %w", err)
		}
		content, err := readArtifactBytes(md.Reader, n.cfg.MaxArtifactBytes, fmt.Sprintf("metadata stream object %d", md.ObjNr))
		if err != nil {
			return nil, fmt.Errorf("pdf-extract: metadata extraction failed: %w", err)
		}
		if err := budget.consume(len(content), fmt.Sprintf("metadata stream object %d", md.ObjNr)); err != nil {
			return nil, fmt.Errorf("pdf-extract: metadata extraction failed: %w", err)
		}
		entries = append(entries, metadataEntry{
			objectNumber:       md.ObjNr,
			parentObjectNumber: md.ParentObjNr,
			parentType:         md.ParentType,
			content:            content,
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].objectNumber != entries[j].objectNumber {
			return entries[i].objectNumber < entries[j].objectNumber
		}
		if entries[i].parentObjectNumber != entries[j].parentObjectNumber {
			return entries[i].parentObjectNumber < entries[j].parentObjectNumber
		}
		return entries[i].parentType < entries[j].parentType
	})

	outEntries := make([]map[string]any, 0, len(entries))
	for i, entry := range entries {
		outEntries = append(outEntries, map[string]any{
			"index":              i,
			"objectNumber":       entry.objectNumber,
			"parentObjectNumber": entry.parentObjectNumber,
			"parentType":         entry.parentType,
			"byteSize":           len(entry.content),
			"contentType":        "application/xml",
			"content":            string(entry.content),
		})
	}
	in.SetPayload(map[string]any{
		"operation":  "metadata",
		"source":     n.source.mapValue(),
		"entryCount": len(outEntries),
		"entries":    outEntries,
	})
	return in, nil
}

func (n *Node) executeImages(ctx context.Context, pdfCtx *model.Context, pageCount int) error {
	selectedPages, err := n.imagePageSelection(pageCount)
	if err != nil {
		return err
	}
	pageNumbers := sortedPageNumbers(selectedPages)

	stubByObject := map[imageObjectKey]model.Image{}
	for _, pageNumber := range pageNumbers {
		pageImages, err := pdfcpu.ExtractPageImages(ctx, pdfCtx, pageNumber, true)
		if err != nil {
			return extractionFailure("image", n.cfg, err)
		}
		for objectNumber, stub := range pageImages {
			stubByObject[imageObjectKey{pageNumber: stub.PageNr, objectNumber: objectNumber}] = stub
		}
	}

	useArtifactConfiguration(pdfCtx, n.newArtifactConfiguration(n.cfg.MaxTotalBytes))
	budget := byteBudget{artifactLimit: n.cfg.MaxArtifactBytes, totalLimit: n.cfg.MaxTotalBytes}
	images := []imageArtifact{}
	for _, pageNumber := range pageNumbers {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("pdf-extract: image extraction failed: %w", err)
		}
		pageImages, err := pdfcpu.ExtractPageImages(ctx, pdfCtx, pageNumber, false)
		if err != nil {
			return extractionFailure("image", n.cfg, err)
		}
		for _, objectNumber := range sortedImageObjectNumbers(pageImages) {
			img := pageImages[objectNumber]
			content, err := readArtifactBytes(img.Reader, n.cfg.MaxArtifactBytes, fmt.Sprintf("image object %d on page %d", img.ObjNr, img.PageNr))
			if err != nil {
				return fmt.Errorf("pdf-extract: image extraction failed: %w", err)
			}
			if err := budget.consume(len(content), fmt.Sprintf("image object %d on page %d", img.ObjNr, img.PageNr)); err != nil {
				return fmt.Errorf("pdf-extract: image extraction failed: %w", err)
			}
			format := strings.ToLower(strings.TrimSpace(img.FileType))
			resourceName := img.Name
			imageMask := img.IsImgMask
			hasImageMask := img.HasImgMask
			hasSoftMask := img.HasSMask
			interpolate := img.Interpol
			if stub, ok := stubByObject[imageObjectKey{pageNumber: img.PageNr, objectNumber: img.ObjNr}]; ok {
				// Full extraction intentionally focuses on rendered image bytes and
				// does not preserve most dictionary flags. Stub extraction uses the
				// same pdfcpu object identity and supplies those flags without
				// trusting unreliable dimensions.
				if resourceName == "" {
					resourceName = stub.Name
				}
				imageMask = stub.IsImgMask
				hasImageMask = stub.HasImgMask
				hasSoftMask = stub.HasSMask
				interpolate = stub.Interpol
			}
			images = append(images, imageArtifact{
				content:       content,
				contentType:   imageContentType(format),
				pageNumber:    img.PageNr,
				objectNumber:  img.ObjNr,
				resourceName:  resourceName,
				format:        format,
				thumbnail:     img.Thumb,
				imageMask:     imageMask,
				hasImageMask:  hasImageMask,
				hasSoftMask:   hasSoftMask,
				interpolate:   interpolate,
				originalIndex: len(images),
			})
		}
	}
	sortImageArtifacts(images)
	assignImageFilenames(images)
	n.images = images
	return nil
}

func sortedPageNumbers(pages types.IntSet) []int {
	out := make([]int, 0, len(pages))
	for pageNumber, selected := range pages {
		if selected {
			out = append(out, pageNumber)
		}
	}
	sort.Ints(out)
	return out
}

func sortedImageObjectNumbers(images map[int]model.Image) []int {
	out := make([]int, 0, len(images))
	for objectNumber := range images {
		out = append(out, objectNumber)
	}
	sort.Ints(out)
	return out
}

func sortImageArtifacts(images []imageArtifact) {
	sort.SliceStable(images, func(i, j int) bool {
		if images[i].pageNumber != images[j].pageNumber {
			return images[i].pageNumber < images[j].pageNumber
		}
		if images[i].objectNumber != images[j].objectNumber {
			return images[i].objectNumber < images[j].objectNumber
		}
		return images[i].originalIndex < images[j].originalIndex
	})
}

func (n *Node) imagePageSelection(pageCount int) (types.IntSet, error) {
	var tokens []string
	if n.cfg.PageSelection != "" {
		if err := validateSelectionBounds(n.cfg.PageSelection, pageCount); err != nil {
			return nil, fmt.Errorf("pdf-extract: invalid pageSelection: %w", err)
		}
		tokens = strings.Split(n.cfg.PageSelection, ",")
	}
	pages, err := api.PagesForSelection(pageCount, tokens, true)
	if err != nil {
		return nil, fmt.Errorf("pdf-extract: invalid pageSelection %q: %w", n.cfg.PageSelection, err)
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("pdf-extract: pageSelection %q resolves to no pages", n.cfg.PageSelection)
	}
	return pages, nil
}

func (n *Node) executeAttachments(ctx context.Context, pdfCtx *model.Context) error {
	stubs, err := pdfCtx.ListAttachments(ctx)
	if err != nil {
		return extractionFailure("attachment", n.cfg, err)
	}
	if len(stubs) == 0 {
		n.attachments = nil
		return nil
	}

	budget := byteBudget{artifactLimit: n.cfg.MaxArtifactBytes, totalLimit: n.cfg.MaxTotalBytes}
	attachments := make([]attachmentArtifact, 0, len(stubs))
	for i, stub := range stubs {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("pdf-extract: attachment extraction failed: %w", err)
		}
		// Extract one listed name-tree id at a time so each decode can use the
		// remaining total budget without reparsing the PDF.
		useArtifactConfiguration(pdfCtx, n.newArtifactConfiguration(budget.remaining()))
		extracted, err := pdfCtx.ExtractAttachments(ctx, []string{stub.ID})
		if err != nil {
			return extractionFailure("attachment", n.cfg, err)
		}
		if len(extracted) != 1 {
			return fmt.Errorf("pdf-extract: attachment extraction produced %d artifacts for listed attachment %q", len(extracted), stub.ID)
		}
		attachment := extracted[0]
		content, err := readArtifactBytes(attachment.Reader, n.cfg.MaxArtifactBytes, fmt.Sprintf("attachment %q", attachment.FileName))
		if err != nil {
			return fmt.Errorf("pdf-extract: attachment extraction failed: %w", err)
		}
		if err := budget.consume(len(content), fmt.Sprintf("attachment %q", attachment.FileName)); err != nil {
			return fmt.Errorf("pdf-extract: attachment extraction failed: %w", err)
		}
		modified := ""
		if attachment.ModTime != nil {
			modified = attachment.ModTime.UTC().Format("2006-01-02T15:04:05Z07:00")
		}
		attachments = append(attachments, attachmentArtifact{
			content:       content,
			contentType:   attachmentContentType(attachment.FileName),
			id:            attachment.ID,
			fileName:      attachment.FileName,
			description:   attachment.Desc,
			modified:      modified,
			originalIndex: i,
		})
	}
	sort.SliceStable(attachments, func(i, j int) bool {
		if attachments[i].id != attachments[j].id {
			return attachments[i].id < attachments[j].id
		}
		if attachments[i].fileName != attachments[j].fileName {
			return attachments[i].fileName < attachments[j].fileName
		}
		return attachments[i].originalIndex < attachments[j].originalIndex
	})
	assignAttachmentFilenames(attachments)
	n.attachments = attachments
	return nil
}

type byteBudget struct {
	artifactLimit int
	totalLimit    int
	total         int
}

func (b *byteBudget) remaining() int {
	return b.totalLimit - b.total
}

func (b *byteBudget) consume(size int, label string) error {
	if size > b.artifactLimit {
		return fmt.Errorf("%s is %d bytes and exceeds maxArtifactBytes limit %d", label, size, b.artifactLimit)
	}
	if size > b.totalLimit-b.total {
		return fmt.Errorf("%s of %d bytes exceeds maxTotalBytes limit %d (already retained %d bytes)", label, size, b.totalLimit, b.total)
	}
	b.total += size
	return nil
}

func readArtifactBytes(r io.Reader, limit int, label string) ([]byte, error) {
	if r == nil {
		return nil, fmt.Errorf("%s has no data reader", label)
	}
	var content []byte
	var err error
	if limit == math.MaxInt {
		content, err = io.ReadAll(r)
	} else {
		content, err = io.ReadAll(io.LimitReader(r, int64(limit)+1))
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", label, err)
	}
	if len(content) > limit {
		return nil, fmt.Errorf("%s is larger than maxArtifactBytes limit %d", label, limit)
	}
	return content, nil
}

// Expand emits one cloned message per extracted artifact. Metadata mode is a
// single-message operation and therefore passes its output through, matching
// the filein/html convention for non-sequence formats. Successful artifact
// extraction with zero artifacts emits no messages downstream.
func (n *Node) Expand(output nodestore.MessageInterface) []nodestore.MessageInterface {
	if output == nil {
		return nil
	}
	if n.cfg.Operation == "metadata" {
		return []nodestore.MessageInterface{output}
	}

	count := n.artifactCount()
	if count == 0 {
		return nil
	}
	out := make([]nodestore.MessageInterface, 0, count)
	for i := 0; i < count; i++ {
		p := nodebase.ClonePayload(output)
		if p == nil {
			continue
		}
		if p.GetMetadata() == nil {
			p.SetMetadata(map[string]any{})
		}

		var artifact artifactView
		if n.cfg.Operation == "images" {
			artifact = n.imageView(i)
		} else {
			artifact = n.attachmentView(i)
		}
		p.SetPayload(artifact.content)
		stampArtifactFile(p, artifact.filename, artifact.contentType, len(artifact.content))

		parts := map[string]any{
			"id":    n.groupID,
			"type":  "array",
			"index": i,
			"count": count,
		}
		if prev, ok := p.GetMetadata()["parts"]; ok {
			parts["parts"] = prev
		}
		p.GetMetadata()["parts"] = parts
		p.GetMetadata()["pdfExtract"] = artifact.metadata(i)
		out = append(out, p)
	}
	return out
}

func (n *Node) artifactCount() int {
	if n.cfg.Operation == "images" {
		return len(n.images)
	}
	if n.cfg.Operation == "attachments" {
		return len(n.attachments)
	}
	return 0
}

type artifactView struct {
	content     []byte
	filename    string
	contentType string
	metadata    func(index int) map[string]any
}

func (n *Node) baseArtifactMetadata(operation string, index int, content []byte, filename, contentType string) map[string]any {
	return map[string]any{
		"operation":     operation,
		"artifactIndex": index,
		"byteSize":      len(content),
		"filename":      filename,
		"contentType":   contentType,
		"source":        n.source.mapValue(),
	}
}

func (n *Node) imageView(index int) artifactView {
	img := n.images[index]
	view := artifactView{content: img.content, filename: img.filename, contentType: img.contentType}
	view.metadata = func(i int) map[string]any {
		metadata := n.baseArtifactMetadata("images", i, img.content, img.filename, img.contentType)
		metadata["pageNumber"] = img.pageNumber
		metadata["objectNumber"] = img.objectNumber
		metadata["resourceName"] = img.resourceName
		metadata["format"] = img.format
		metadata["thumbnail"] = img.thumbnail
		metadata["imageMask"] = img.imageMask
		metadata["hasImageMask"] = img.hasImageMask
		metadata["hasSoftMask"] = img.hasSoftMask
		metadata["interpolate"] = img.interpolate
		return metadata
	}
	return view
}

func (n *Node) attachmentView(index int) artifactView {
	attachment := n.attachments[index]
	view := artifactView{content: attachment.content, filename: attachment.filename, contentType: attachment.contentType}
	view.metadata = func(i int) map[string]any {
		metadata := n.baseArtifactMetadata("attachments", i, attachment.content, attachment.filename, attachment.contentType)
		metadata["id"] = attachment.id
		if attachment.fileName != "" {
			metadata["fileName"] = attachment.fileName
		}
		if attachment.description != "" {
			metadata["description"] = attachment.description
		}
		if attachment.modified != "" {
			metadata["modified"] = attachment.modified
		}
		return metadata
	}
	return view
}

func stampArtifactFile(msg nodestore.MessageInterface, filename, contentType string, size int) {
	metadata := msg.GetMetadata()
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadata["file"] = map[string]any{
		"suggestedName": filename,
		"contentType":   contentType,
		"size":          size,
	}
	metadata["filename"] = filename
	msg.SetMetadata(metadata)
}

func imageContentType(format string) string {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		return "application/octet-stream"
	}
	if contentType := mime.TypeByExtension("." + format); contentType != "" {
		return contentType
	}
	return "application/octet-stream"
}

func attachmentContentType(filename string) string {
	ext := strings.ToLower(path.Ext(strings.ReplaceAll(filename, "\\", "/")))
	if ext != "" {
		if contentType := mime.TypeByExtension(ext); contentType != "" {
			return contentType
		}
	}
	return "application/octet-stream"
}

func assignImageFilenames(images []imageArtifact) {
	bases := make([]string, len(images))
	for i, img := range images {
		resource := sanitizeFilenameComponent(img.resourceName, "resource")
		if img.thumbnail {
			resource = "thumb"
		}
		format := sanitizeFilenameComponent(img.format, "img")
		bases[i] = fmt.Sprintf("image-page-%04d-object-%04d-%s.%s", img.pageNumber, img.objectNumber, resource, format)
	}
	unique := uniqueFilenames(bases)
	for i := range images {
		images[i].filename = unique[i]
	}
}

func assignAttachmentFilenames(attachments []attachmentArtifact) {
	bases := make([]string, len(attachments))
	for i, attachment := range attachments {
		bases[i] = safeAttachmentFilename(attachment.fileName, i)
	}
	unique := uniqueFilenames(bases)
	for i := range attachments {
		attachments[i].filename = unique[i]
	}
}

// safeAttachmentFilename reduces hostile, untrusted attachment names to a
// conservative ASCII basename without path separators, control characters,
// leading/trailing dots or spaces, or Windows device names. Empty results
// receive a deterministic attachment-NNNN fallback (one-based in the name).
func safeAttachmentFilename(raw string, artifactIndex int) string {
	fallback := fmt.Sprintf("attachment-%04d", artifactIndex+1)
	normalized := strings.ReplaceAll(raw, "\\", "/")
	base := strings.TrimSpace(path.Base(normalized))
	if base == "." || base == ".." || base == "/" {
		return fallback
	}
	clean := sanitizeFilenameComponent(base, "")
	clean = strings.Trim(clean, " .")
	if clean == "" {
		return fallback
	}
	if windowsReservedName(clean) {
		clean = "_" + clean
	}
	return truncateFilename(clean, 120)
}

func sanitizeFilenameComponent(raw, fallback string) string {
	var b strings.Builder
	for _, r := range raw {
		if r > unicode.MaxASCII {
			b.WriteByte('_')
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	clean := b.String()
	if clean == "" {
		return fallback
	}
	return clean
}

func windowsReservedName(name string) bool {
	// Windows device-name semantics use the first filename component: both
	// NUL and NUL.tar.gz resolve to the reserved NUL device name.
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

func truncateFilename(name string, maxRunes int) string {
	if utf8.RuneCountInString(name) <= maxRunes {
		return name
	}
	runes := []rune(name)
	ext := []rune(path.Ext(name))
	keepExt := len(ext) > 1 && len(ext) < maxRunes/3
	if keepExt && len(runes) > len(ext) {
		stem := runes[:len(runes)-len(ext)]
		stemLength := maxRunes - len(ext)
		return string(stem[:stemLength]) + string(ext)
	}
	return string(runes[:maxRunes])
}

func uniqueFilenames(bases []string) []string {
	used := map[string]bool{}
	out := make([]string, len(bases))
	for i, base := range bases {
		candidate := base
		for suffix := 2; used[candidate]; suffix++ {
			candidate = filenameWithNumericSuffix(base, suffix)
		}
		used[candidate] = true
		out[i] = candidate
	}
	return out
}

func filenameWithNumericSuffix(filename string, number int) string {
	ext := path.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	return fmt.Sprintf("%s-%04d%s", stem, number, ext)
}

// validateSelectionSyntax validates the positive subset of pdfcpu's
// page-selection language also exposed by pdf-split. Unlike pdfcpu itself,
// unsupported forms are rejected rather than being interpreted with negation,
// overflow, or last-page semantics.
func validateSelectionSyntax(expression string) error {
	if strings.IndexFunc(expression, unicode.IsSpace) >= 0 {
		return fmt.Errorf("must not contain whitespace")
	}
	tokens := strings.Split(expression, ",")
	for i, token := range tokens {
		if token == "" {
			return fmt.Errorf("comma selection token %d is empty", i+1)
		}
		if token == "even" || token == "odd" {
			continue
		}
		if err := validatePositivePageToken(token); err != nil {
			return fmt.Errorf("comma selection token %d %q: %w", i+1, token, err)
		}
	}
	return nil
}

func validatePositivePageToken(token string) error {
	if isPositiveInteger(token) {
		return nil
	}
	if strings.HasPrefix(token, "-") {
		return fmt.Errorf("negative page numbers are not supported")
	}
	if strings.HasSuffix(token, "-") {
		start := strings.TrimSuffix(token, "-")
		if isPositiveInteger(start) {
			return nil
		}
		return fmt.Errorf("open-ended range must have the form START- with START a positive page number")
	}
	pieces := strings.Split(token, "-")
	if len(pieces) == 2 && isPositiveInteger(pieces[0]) && isPositiveInteger(pieces[1]) {
		start, _ := strconv.Atoi(pieces[0])
		end, _ := strconv.Atoi(pieces[1])
		if end < start {
			return fmt.Errorf("range ends before it starts")
		}
		return nil
	}
	return fmt.Errorf("use N, START-END, START-, even, or odd; negation and l forms are not supported")
}

func isPositiveInteger(text string) bool {
	if text == "" {
		return false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	value, err := strconv.Atoi(text)
	return err == nil && value > 0
}

func validateSelectionBounds(expression string, pageCount int) error {
	for _, token := range strings.Split(expression, ",") {
		if token == "even" || token == "odd" {
			continue
		}
		for _, page := range explicitTokenPages(token) {
			if page > pageCount {
				return fmt.Errorf("page %d is out of range for an input PDF with %d pages", page, pageCount)
			}
		}
	}
	return nil
}

func explicitTokenPages(token string) []int {
	if isPositiveInteger(token) {
		page, _ := strconv.Atoi(token)
		return []int{page}
	}
	if strings.HasSuffix(token, "-") {
		page, _ := strconv.Atoi(strings.TrimSuffix(token, "-"))
		return []int{page}
	}
	pieces := strings.Split(token, "-")
	if len(pieces) == 2 {
		start, _ := strconv.Atoi(pieces[0])
		end, _ := strconv.Atoi(pieces[1])
		return []int{start, end}
	}
	return nil
}
