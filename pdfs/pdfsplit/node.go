// Package pdfsplit contains the pdf-split node: it expands one PDF byte
// payload into a sequence of messages whose payloads are independent valid
// PDF documents.
//
// The node has two modes. The default "pages" mode emits one single-page
// PDF for every input page. The "ranges" mode emits one PDF for every range
// group in the ranges configuration string. Range groups are separated by
// semicolons or newlines. Each group is a comma-separated page-selection
// expression using this positive, 1-based subset of pdfcpu page-selection
// syntax:
//
//   - "5" selects page 5
//   - "1-3" selects inclusive pages 1 through 3
//   - "4-" selects page 4 through the final input page
//   - "even" selects all even-numbered pages
//   - "odd" selects all odd-numbered pages
//
// Commas combine tokens in one output, for example "1-3,7,odd". Whitespace,
// empty groups, zero, negative numbers, reversed ranges, negation, and the
// pdfcpu "l" last-page forms are not accepted. Explicit page references
// outside the input document are errors rather than being clipped or
// skipped. A valid selection that resolves to no pages (for example "even"
// in a one-page document) is also an error.
//
// Like the existing filein/html/db expander nodes, extraction state is held
// on the executor instance between Execute and Expand. The host must expand
// that instance before reusing or replacing it for another input message.
package pdfsplit

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/dracory/nodebase"
	"github.com/dracory/nodebase/pdfs/pdfio"
	nodestore "github.com/dracory/nodestore"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

//go:embed editor.html
var editorHTML string

const (
	pdfSplitNodeType     = "pdf-split"
	pdfSplitNodeName     = "PDF Split"
	pdfSplitNodeCategory = "Document"
)

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: "pages"}
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	normalizeConfig(c)
	if err := validateConfig(c); err != nil {
		return nil, err
	}
	return NewNode(n, c), nil
}

// init registers the pdf-split node.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        pdfSplitNodeType,
			Name:        pdfSplitNodeName,
			Description: "Splits PDF bytes into one valid PDF per page or per configured page-selection group",
			Icon:        "file-pdf",
			Category:    pdfSplitNodeCategory,
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
}

// schema is the JSON schema the editor serves for the pdf-split node.
var schema = map[string]any{
	"type":        "object",
	"description": "Splits PDF bytes into a sequence of independent valid PDF byte payloads. Missing input, non-binary input, oversized input, corrupt PDFs, invalid ranges, out-of-range selections, and empty selections are node errors.",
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
			"minimum":     0,
			"description": "Maximum accepted input size in bytes. Zero selects the 25 MiB default; negative values are invalid.",
		},
		"mode": map[string]any{
			"type":        "string",
			"title":       "Split Mode",
			"enum":        []string{"pages", "ranges"},
			"default":     "pages",
			"description": "pages emits one single-page PDF for every input page; ranges emits one PDF for each group in ranges.",
		},
		"ranges": map[string]any{
			"type":        "string",
			"title":       "Page Ranges",
			"default":     "",
			"description": "ranges mode only. Separate output groups with semicolons or newlines. Each group is a comma-separated positive 1-based page selection: N, START-END, START-, even, or odd (for example \"1-3;5\" or \"even\nodd\"). Empty groups, whitespace inside expressions, zero, negative or reversed ranges, negation, l forms, out-of-range pages, and selections resolving to no pages are errors.",
		},
	},
}

// Config holds the pdf-split node configuration.
type Config struct {
	// Property is the message property containing PDF bytes.
	Property string `json:"property"`
	// MaxBytes bounds the accepted input size in bytes. Zero means the
	// shared pdfio default; negative values are invalid.
	MaxBytes int `json:"maxBytes"`
	// Mode selects "pages" (one output per input page) or "ranges" (one
	// output per configured ranges group).
	Mode string `json:"mode"`
	// Ranges contains semicolon- or newline-separated page-selection groups.
	Ranges string `json:"ranges"`
}

type selectionGroup struct {
	expression string
	pages      []int
}

type splitOutput struct {
	content   []byte
	selection selectionGroup
	index     int
	filename  string
}

// Node extracts PDF page selections in Execute and implements
// MessageExpander to emit each selection as a separate message.
type Node struct {
	*nodebase.BaseNode
	cfg             *Config
	outputs         []splitOutput
	sourcePageCount int
	groupID         string
}

// NewNode creates a new pdf-split node.
func NewNode(node nodestore.NodeInterface, cfg *Config) *Node {
	normalized := &Config{Property: "payload", MaxBytes: pdfio.DefaultMaxBytes, Mode: "pages"}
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
		c.Mode = "pages"
	}
	if c.MaxBytes == 0 {
		c.MaxBytes = pdfio.DefaultMaxBytes
	}
}

func validateConfig(c *Config) error {
	if c == nil {
		return fmt.Errorf("pdf-split: missing configuration")
	}
	if strings.TrimSpace(c.Property) == "" {
		return fmt.Errorf("pdf-split: input property is required")
	}
	if c.MaxBytes <= 0 {
		return fmt.Errorf("pdf-split: maxBytes must be positive")
	}
	switch c.Mode {
	case "pages":
		return nil
	case "ranges":
		_, err := parseRangeGroups(c.Ranges)
		return err
	default:
		return fmt.Errorf("pdf-split: mode must be \"pages\" or \"ranges\"")
	}
}

// Validate checks the node configuration.
func (n *Node) Validate() error {
	if err := n.BaseNode.Validate(); err != nil {
		return err
	}
	return validateConfig(n.cfg)
}

// Execute reads the input PDF, extracts every configured output with
// pdfcpu, and stores the resulting byte slices for Expand. Extraction is
// completed here because the MessageExpander contract has no context or
// error return.
func (n *Node) Execute(ctx context.Context, in nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if err := validateConfig(n.cfg); err != nil {
		return nil, err
	}
	if in == nil {
		return nil, fmt.Errorf("pdf-split: input message is nil")
	}

	raw, err := pdfio.InputBytes(in, n.cfg.Property, n.cfg.MaxBytes)
	if err != nil {
		return nil, fmt.Errorf("pdf-split: %w", err)
	}

	conf := pdfio.Configuration()
	pageCount, err := api.PageCount(ctx, bytes.NewReader(raw), conf)
	if err != nil {
		return nil, fmt.Errorf("pdf-split: invalid or unreadable PDF while counting pages: %w", err)
	}
	if pageCount <= 0 {
		return nil, fmt.Errorf("pdf-split: input PDF has no pages")
	}

	var outputs []splitOutput
	if n.cfg.Mode == "pages" {
		outputs, err = extractSinglePages(ctx, raw, pageCount, conf)
	} else {
		outputs, err = n.extractRangeGroups(ctx, raw, pageCount, conf)
	}
	if err != nil {
		return nil, err
	}
	if len(outputs) == 0 {
		return nil, fmt.Errorf("pdf-split: page extraction produced no outputs")
	}
	assignOutputFilenames(outputs, n.cfg.Mode)

	n.outputs = outputs
	n.sourcePageCount = pageCount
	n.groupID = fmt.Sprintf("parts-%d", nodebase.NextGroupSeq())

	// Return a lightweight prototype. The input PDF payload can be large and
	// is replaced on every expanded clone, so copying it into the prototype
	// would be wasted work. Metadata is retained so Expand can preserve any
	// incoming parts frame exactly like the generic split node.
	metadata := nodebase.CloneMetadata(in)
	prototype := nodestore.NewMessage().SetMetadata(metadata).SetTimestamp(in.GetTimestamp())
	if in.GetError() != nil {
		prototype.SetError(*in.GetError())
	}
	return prototype, nil
}

func extractSinglePages(ctx context.Context, raw []byte, pageCount int, conf *model.Configuration) ([]splitOutput, error) {
	outputs := []splitOutput{}
	err := api.ExtractPages(ctx, bytes.NewReader(raw), nil, func(r io.Reader, page int) error {
		content, err := io.ReadAll(r)
		if err != nil {
			return fmt.Errorf("read extracted page: %w", err)
		}
		if len(content) == 0 {
			return fmt.Errorf("extracted page is empty")
		}
		outputs = append(outputs, splitOutput{
			content: content,
			selection: selectionGroup{
				expression: strconv.Itoa(page),
				pages:      []int{page},
			},
			index: len(outputs),
		})
		return nil
	}, conf)
	if err != nil {
		return nil, fmt.Errorf("pdf-split: extract pages: %w", err)
	}
	if len(outputs) != pageCount {
		return nil, fmt.Errorf("pdf-split: extracted %d pages, want all %d input pages", len(outputs), pageCount)
	}
	for i := range outputs {
		if err := verifyExtractedOutput(ctx, &outputs[i]); err != nil {
			return nil, err
		}
	}
	return outputs, nil
}

func (n *Node) extractRangeGroups(ctx context.Context, raw []byte, pageCount int, conf *model.Configuration) ([]splitOutput, error) {
	expressions, err := parseRangeGroups(n.cfg.Ranges)
	if err != nil {
		return nil, err
	}

	outputs := make([]splitOutput, 0, len(expressions))
	for i, expression := range expressions {
		if err := validateSelectionBounds(expression, pageCount); err != nil {
			return nil, fmt.Errorf("pdf-split: ranges group %d %q: %w", i+1, expression, err)
		}

		tokens := strings.Split(expression, ",")
		pages, err := api.PagesForPageCollection(pageCount, tokens)
		if err != nil {
			if err.Error() == "no page selected" {
				return nil, fmt.Errorf("pdf-split: ranges group %d %q resolves to no pages", i+1, expression)
			}
			return nil, fmt.Errorf("pdf-split: ranges group %d %q is invalid: %w", i+1, expression, err)
		}
		if len(pages) == 0 {
			return nil, fmt.Errorf("pdf-split: ranges group %d %q resolves to no pages", i+1, expression)
		}

		var out bytes.Buffer
		if err := api.Collect(ctx, bytes.NewReader(raw), &out, tokens, conf); err != nil {
			return nil, fmt.Errorf("pdf-split: extract ranges group %d %q: %w", i+1, expression, err)
		}
		content := out.Bytes()
		if len(content) == 0 {
			return nil, fmt.Errorf("pdf-split: extract ranges group %d %q produced an empty PDF", i+1, expression)
		}

		output := splitOutput{
			content: content,
			selection: selectionGroup{
				expression: expression,
				pages:      append([]int(nil), pages...),
			},
			index: i,
		}
		if err := verifyExtractedOutput(ctx, &output); err != nil {
			return nil, err
		}
		outputs = append(outputs, output)
	}
	return outputs, nil
}

func verifyExtractedOutput(ctx context.Context, output *splitOutput) error {
	count, err := api.PageCount(ctx, bytes.NewReader(output.content), pdfio.Configuration())
	if err != nil {
		return fmt.Errorf("pdf-split: extracted selection %q is not a readable PDF: %w", output.selection.expression, err)
	}
	if count != len(output.selection.pages) {
		return fmt.Errorf("pdf-split: extracted selection %q has %d pages, want %d", output.selection.expression, count, len(output.selection.pages))
	}
	return nil
}

// parseRangeGroups splits the ranges setting on semicolons and newlines and
// validates the syntax of every non-empty group. Delimiter-only whitespace is
// not silently ignored: leading, trailing, or consecutive delimiters create
// empty groups and are configuration errors.
func parseRangeGroups(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("pdf-split: ranges must contain at least one page-selection group in ranges mode")
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	normalized = strings.ReplaceAll(normalized, ";", "\n")
	pieces := strings.Split(normalized, "\n")

	groups := make([]string, 0, len(pieces))
	for i, piece := range pieces {
		group := strings.TrimSpace(piece)
		if group == "" {
			return nil, fmt.Errorf("pdf-split: ranges group %d is empty", i+1)
		}
		if strings.IndexFunc(group, unicode.IsSpace) >= 0 {
			return nil, fmt.Errorf("pdf-split: ranges group %d %q must not contain whitespace", i+1, group)
		}
		if err := validateSelectionSyntax(group); err != nil {
			return nil, fmt.Errorf("pdf-split: ranges group %d %q: %w", i+1, group, err)
		}
		groups = append(groups, group)
	}
	return groups, nil
}

// validateSelectionSyntax validates the documented positive subset of
// pdfcpu's page-selection language. Unlike pdfcpu itself, this node rejects
// unsupported forms instead of allowing overflow or negation semantics to
// surprise flow authors.
func validateSelectionSyntax(expression string) error {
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

// validateSelectionBounds rejects every explicit reference beyond the input
// page count before pdfcpu sees the selection. pdfcpu intentionally clips
// overflowing selections in several places; this node treats them as flow
// configuration/data errors so no requested page is silently skipped.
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

func assignOutputFilenames(outputs []splitOutput, mode string) {
	bases := make([]string, len(outputs))
	baseCounts := map[string]int{}
	for i, output := range outputs {
		bases[i] = outputBaseFilename(output, mode, i)
		baseCounts[bases[i]]++
	}

	occurrences := map[string]int{}
	for i, base := range bases {
		name := base
		if baseCounts[base] > 1 {
			occurrences[base]++
			stem := strings.TrimSuffix(base, ".pdf")
			name = fmt.Sprintf("%s-output-%04d.pdf", stem, occurrences[base])
		}
		outputs[i].filename = name
	}
}

func outputBaseFilename(output splitOutput, mode string, index int) string {
	pages := output.selection.pages
	if len(pages) == 1 {
		return fmt.Sprintf("split-page-%04d.pdf", pages[0])
	}
	if len(pages) > 1 && contiguousPages(pages) {
		return fmt.Sprintf("split-pages-%04d-%04d.pdf", pages[0], pages[len(pages)-1])
	}
	if mode == "pages" {
		return fmt.Sprintf("split-page-%04d.pdf", index+1)
	}
	selection := filenameSafeSelection(output.selection.expression)
	return fmt.Sprintf("split-output-%04d-pages-%s.pdf", index+1, selection)
}

// filenameSafeSelection turns a custom selection expression into a compact,
// deterministic filename fragment. The validated expression language uses
// only ASCII digits, letters, commas, and hyphens.
func filenameSafeSelection(expression string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range expression {
		valid := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if valid {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	part := strings.Trim(b.String(), "-")
	if part == "" {
		part = "selection"
	}
	if len(part) > 80 {
		part = strings.Trim(part[:80], "-")
	}
	return part
}

func contiguousPages(pages []int) bool {
	for i := 1; i < len(pages); i++ {
		if pages[i] != pages[i-1]+1 {
			return false
		}
	}
	return len(pages) > 0
}

// Expand emits one cloned message per extracted PDF. Each clone carries the
// standard split/join parts frame plus PDF-specific page metadata; an
// incoming parts frame is preserved under parts.parts, matching split.
func (n *Node) Expand(output nodestore.MessageInterface) []nodestore.MessageInterface {
	if output == nil || len(n.outputs) == 0 {
		return nil
	}
	count := len(n.outputs)
	out := make([]nodestore.MessageInterface, 0, count)
	for _, part := range n.outputs {
		p := nodebase.ClonePayload(output)
		if p == nil {
			continue
		}
		if p.GetMetadata() == nil {
			p.SetMetadata(map[string]any{})
		}
		p.SetPayload(part.content)
		pdfio.StampPDFFile(p, part.filename, part.content)

		pdfMetadata := n.pdfMetadata(part)
		parts := map[string]any{
			"id":    n.groupID,
			"type":  "array",
			"index": part.index,
			"count": count,
		}
		if prev, ok := p.GetMetadata()["parts"]; ok {
			parts["parts"] = prev
		}
		p.GetMetadata()["parts"] = parts
		p.GetMetadata()["pdfSplit"] = pdfMetadata
		out = append(out, p)
	}
	return out
}

func (n *Node) pdfMetadata(part splitOutput) map[string]any {
	pages := append([]int(nil), part.selection.pages...)
	metadata := map[string]any{
		"mode":            n.cfg.Mode,
		"pageRange":       part.selection.expression,
		"pages":           pages,
		"pageCount":       len(part.selection.pages),
		"sourcePageCount": n.sourcePageCount,
		"outputIndex":     part.index,
	}
	if len(part.selection.pages) > 0 {
		// For a custom comma sequence these are the first and last pages in
		// output order, not necessarily the numeric minimum and maximum.
		metadata["startPage"] = part.selection.pages[0]
		metadata["endPage"] = part.selection.pages[len(part.selection.pages)-1]
	}
	return metadata
}
