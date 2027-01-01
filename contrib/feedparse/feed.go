package feedparse

import (
	"bytes"
	"encoding/xml"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/atom"
	ext "github.com/mmcdole/gofeed/extensions"
	"github.com/mmcdole/gofeed/rss"
	xpp "github.com/mmcdole/goxpp/v2"
	"golang.org/x/net/html/charset"
	textencoding "golang.org/x/text/encoding"
	textunicode "golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// feedDocument mirrors the JSON shape produced by the contrib's
// @rowanmanning/feed-parser: nulls are significant because the original
// JSON.stringify includes unset fields as null.
type feedDocument struct {
	Meta        feedMeta       `json:"meta"`
	Language    *string        `json:"language"`
	Title       *string        `json:"title"`
	Description *string        `json:"description"`
	Copyright   *string        `json:"copyright"`
	URL         *string        `json:"url"`
	Self        *string        `json:"self"`
	Published   *string        `json:"published"`
	Updated     *string        `json:"updated"`
	Generator   *feedGenerator `json:"generator"`
	Image       *feedImage     `json:"image"`
	Authors     []feedAuthor   `json:"authors"`
	Categories  []feedCategory `json:"categories"`
	Items       []feedItem     `json:"items"`
}

type feedMeta struct {
	Type    *string `json:"type"`
	Version *string `json:"version"`
}

type feedGenerator struct {
	Label   *string `json:"label"`
	Version *string `json:"version"`
	URL     *string `json:"url"`
}

type feedImage struct {
	Title *string `json:"title"`
	URL   *string `json:"url"`
}

type feedAuthor struct {
	Name  *string `json:"name"`
	Email *string `json:"email"`
	URL   *string `json:"url"`
}

type feedCategory struct {
	Label *string `json:"label"`
	Term  *string `json:"term"`
	URL   *string `json:"url"`
}

type feedMedia struct {
	URL      string  `json:"url"`
	Image    *string `json:"image"`
	Title    *string `json:"title"`
	Length   *int64  `json:"length"`
	Type     *string `json:"type"`
	MimeType *string `json:"mimeType"`
}

// feedItem is the normalized article shape the contrib's
// @rowanmanning/feed-parser produces for each entry.
type feedItem struct {
	ID          *string        `json:"id"`
	Title       *string        `json:"title"`
	Description *string        `json:"description"`
	URL         *string        `json:"url"`
	Published   *string        `json:"published"`
	Updated     *string        `json:"updated"`
	Content     *string        `json:"content"`
	Image       *feedImage     `json:"image"`
	Media       []feedMedia    `json:"media"`
	Authors     []feedAuthor   `json:"authors"`
	Categories  []feedCategory `json:"categories"`
}

// parseFeed parses RSS and Atom documents into the normalized whole-feed
// object emitted by node-red-node-feedparser when sendarray is enabled.
// gofeed supplies the battle-tested RSS/Atom parsing; this function maps its
// universal feed into the Node-RED contrib wire shape.
func parseFeed(data []byte) (feedDocument, error) {
	parser := gofeed.NewParser()
	// The universal atom translator falls back published=updated, while the
	// reference parser keeps published null. Retain the source entries so the
	// mapper can distinguish a real publication date from that fallback.
	parser.KeepOriginalFeed = true
	input := canonicalMediaRSSInput(data)
	parsed, err := parser.Parse(bytes.NewReader(input))
	if err != nil || parsed == nil || parsed.FeedType == "json" {
		return feedDocument{}, errNotAFeed
	}
	mediaItems := mediaRSSItems(parsed, input)
	metaType := parsed.FeedType
	if parsed.FeedType == "rss" {
		if root := xmlRootName(data); root != "" {
			metaType = root
		}
	}
	return mapFeed(parsed, metaType, mediaItems), nil
}

func xmlRootName(data []byte) string {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if err != nil {
			return ""
		}
		if start, ok := token.(xml.StartElement); ok {
			return strings.ToLower(start.Name.Local)
		}
	}
}

func mapFeed(feed *gofeed.Feed, metaType string, mediaItems [][]feedMedia) feedDocument {
	var atomFeed *atom.Feed
	if original, ok := feed.OriginalFeed().(*atom.Feed); ok && original != nil {
		atomFeed = original
	}
	authors := mapAuthors(feed.Authors)
	categories := mapCategories(feed.Categories)
	if atomFeed != nil {
		authors = mapAtomAuthors(atomFeed.Authors)
		categories = mapAtomCategories(atomFeed.Categories)
	}
	doc := feedDocument{
		Meta: feedMeta{
			Type:    nullableString(metaType),
			Version: normalizedVersion(feed.FeedType, feed.FeedVersion),
		},
		Language:    nullableString(feed.Language),
		Title:       nullableString(feed.Title),
		Description: nullableString(feed.Description),
		Copyright:   nullableString(feed.Copyright),
		URL:         nullableString(feed.Link),
		Self:        nullableString(feed.FeedLink),
		Published:   isoDate(feed.PublishedParsed),
		Updated:     isoDate(feed.UpdatedParsed),
		Image:       mapImage(feed.Image),
		Authors:     authors,
		Categories:  categories,
		Items:       make([]feedItem, 0, len(feed.Items)),
	}
	if atomFeed != nil && atomFeed.Generator != nil {
		doc.Generator = &feedGenerator{
			Label:   nullableString(atomFeed.Generator.Value),
			Version: nullableString(atomFeed.Generator.Version),
			URL:     nullableString(atomFeed.Generator.URI),
		}
	} else if feed.Generator != "" {
		doc.Generator = &feedGenerator{Label: nullableString(feed.Generator)}
	}
	var atomEntries []*atom.Entry
	if atomFeed != nil {
		atomEntries = atomFeed.Entries
	}
	for itemIndex, item := range feed.Items {
		if item == nil {
			continue
		}
		var media []feedMedia
		if itemIndex < len(mediaItems) {
			media = mediaItems[itemIndex]
		}
		mapped := mapItem(item, feed.Link, media)
		if feed.FeedType == "atom" && itemIndex < len(atomEntries) && atomEntries[itemIndex] != nil {
			entry := atomEntries[itemIndex]
			mapped.Published = isoDate(entry.PublishedParsed)
			if directAuthors := mapAtomAuthors(entry.Authors); len(directAuthors) > 0 {
				mapped.Authors = directAuthors
			}
			mapped.Categories = mapAtomCategories(entry.Categories)
		}
		// The contrib parser inherits feed authors/categories onto items that
		// do not declare their own.
		if len(mapped.Authors) == 0 {
			mapped.Authors = cloneAuthors(authors)
		}
		if len(mapped.Categories) == 0 {
			mapped.Categories = cloneCategories(categories)
		}
		doc.Items = append(doc.Items, mapped)
	}
	return doc
}

func mapItem(item *gofeed.Item, feedURL string, media []feedMedia) feedItem {
	updated := item.UpdatedParsed
	if updated == nil {
		updated = item.PublishedParsed
	}
	return feedItem{
		ID:          nullableString(item.GUID),
		Title:       nullableString(item.Title),
		Description: nullableString(item.Description),
		URL:         resolveAgainstFeedURL(item.Link, feedURL),
		Published:   isoDate(item.PublishedParsed),
		Updated:     isoDate(updated),
		Content:     nullableString(item.Content),
		Image:       mapImage(item.Image),
		Media:       mapMedia(item, media),
		Authors:     mapAuthors(item.Authors),
		Categories:  mapCategories(item.Categories),
	}
}

func nullableString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func isoDate(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.UTC().Format("2006-01-02T15:04:05.000Z")
	return &formatted
}

func normalizedVersion(feedType, version string) *string {
	version = strings.TrimSpace(version)
	switch feedType {
	case "rss":
		if version == "0.9" || version == "1.0" || version == "2.0" || strings.HasPrefix(version, "0.9") {
			if strings.HasPrefix(version, "0.9") {
				version = "0.9"
			}
			return nullableString(version)
		}
	case "atom":
		if version == "0.3" || version == "1.0" {
			return nullableString(version)
		}
	}
	return nil
}

func mapImage(image *gofeed.Image) *feedImage {
	if image == nil || image.URL == "" {
		return nil
	}
	return &feedImage{
		Title: nullableString(image.Title),
		URL:   nullableString(image.URL),
	}
}

func mapAuthors(authors []*gofeed.Person) []feedAuthor {
	out := make([]feedAuthor, 0, len(authors))
	for _, author := range authors {
		if author == nil {
			continue
		}
		mapped := feedAuthor{
			Name:  nullableString(author.Name),
			Email: nullableString(author.Email),
			URL:   nullableString(author.URL),
		}
		if mapped.Name != nil || mapped.Email != nil || mapped.URL != nil {
			out = append(out, mapped)
		}
	}
	return out
}

func mapAtomAuthors(authors []*atom.Person) []feedAuthor {
	out := make([]feedAuthor, 0, len(authors))
	for _, author := range authors {
		if author == nil {
			continue
		}
		mapped := feedAuthor{
			Name:  nullableString(author.Name),
			Email: nullableString(author.Email),
			URL:   nullableString(author.URI),
		}
		if mapped.Name != nil || mapped.Email != nil || mapped.URL != nil {
			out = append(out, mapped)
		}
	}
	return out
}

func cloneAuthors(in []feedAuthor) []feedAuthor {
	out := make([]feedAuthor, len(in))
	copy(out, in)
	return out
}

func mapCategories(categories []string) []feedCategory {
	out := make([]feedCategory, 0, len(categories))
	for _, category := range categories {
		term := nullableString(category)
		if term == nil {
			continue
		}
		out = append(out, feedCategory{Label: term, Term: term})
	}
	return out
}

func mapAtomCategories(categories []*atom.Category) []feedCategory {
	out := make([]feedCategory, 0, len(categories))
	for _, category := range categories {
		if category == nil {
			continue
		}
		term := nullableString(category.Term)
		if term == nil {
			continue
		}
		label := nullableString(category.Label)
		if label == nil {
			label = term
		}
		out = append(out, feedCategory{
			Label: label,
			Term:  term,
			URL:   nullableString(category.Scheme),
		})
	}
	return out
}

func cloneCategories(in []feedCategory) []feedCategory {
	out := make([]feedCategory, len(in))
	copy(out, in)
	return out
}

var mediaRSSHTTPSNamespaceAttrs = []*regexp.Regexp{
	regexp.MustCompile(`xmlns(?::[\p{L}_][\p{L}\p{N}_.-]*)?\s*=\s*"https://search\.yahoo\.com/mrss/?"`),
	regexp.MustCompile(`xmlns(?::[\p{L}_][\p{L}\p{N}_.-]*)?\s*=\s*'https://search\.yahoo\.com/mrss/?'`),
}

// canonicalMediaRSSInput maps the accepted HTTPS Media RSS namespace alias
// onto the canonical HTTP spelling before gofeed parses the document. Gofeed
// canonicalizes the latter by resolved namespace URI, which makes extraction
// independent of the feed's chosen prefix. Only xmlns attribute values are
// rewritten; the same URL in a link, identifier, or text remains unchanged.
func canonicalMediaRSSInput(data []byte) []byte {
	var out bytes.Buffer
	for i := 0; i < len(data); {
		if data[i] != '<' || i+1 >= len(data) {
			out.WriteByte(data[i])
			i++
			continue
		}
		end := i + 1
		startTag := true
		switch {
		case bytes.HasPrefix(data[i:], []byte("<!--")):
			startTag = false
			end = bytes.Index(data[i+4:], []byte("-->"))
			if end < 0 {
				return data
			}
			end += i + 7
		case bytes.HasPrefix(data[i:], []byte("<![CDATA[")):
			startTag = false
			end = bytes.Index(data[i+9:], []byte("]]>"))
			if end < 0 {
				return data
			}
			end += i + 12
		case bytes.HasPrefix(data[i:], []byte("<?")):
			startTag = false
			end = bytes.Index(data[i+2:], []byte("?>"))
			if end < 0 {
				return data
			}
			end += i + 4
		case bytes.HasPrefix(data[i:], []byte("</")):
			startTag = false
			end = bytes.IndexByte(data[i:], '>')
			if end < 0 {
				return data
			}
			end += i + 1
		case bytes.HasPrefix(data[i:], []byte("<!")):
			startTag = false
			end = bytes.IndexByte(data[i:], '>')
			if end < 0 {
				return data
			}
			end += i + 1
		default:
			quote := byte(0)
			for j := i + 1; j < len(data); j++ {
				c := data[j]
				if quote != 0 {
					if c == quote {
						quote = 0
					}
					continue
				}
				if c == '"' || c == '\'' {
					quote = c
					continue
				}
				if c == '>' {
					end = j + 1
					break
				}
			}
			if end <= i+1 {
				return data
			}
		}
		segment := data[i:end]
		if startTag {
			segment = rewriteMediaRSSNamespaceAttrs(segment)
		}
		out.Write(segment)
		i = end
	}
	return out.Bytes()
}

func rewriteMediaRSSNamespaceAttrs(tag []byte) []byte {
	out := tag
	for _, pattern := range mediaRSSHTTPSNamespaceAttrs {
		out = pattern.ReplaceAllFunc(out, func(match []byte) []byte {
			return bytes.Replace(match, []byte("https://"), []byte("http://"), 1)
		})
	}
	return out
}

// mediaRSSItems extracts Media RSS extensions from the same format-specific
// source item records gofeed translates into feed.Items. Using those records
// keeps media aligned with articles even when unrelated foreign extension
// elements happen to be named item or entry, and lets gofeed handle charset,
// entity, placement, ordering, and XML Base semantics.
func mediaRSSItems(feed *gofeed.Feed, input []byte) [][]feedMedia {
	scanned, complete := scanMediaRSSNamespaces(input, feed.FeedType)
	if !complete {
		scanned = nil
	}
	itemScan := func(index int) *mediaScanItem {
		if index < len(scanned) {
			return &scanned[index]
		}
		return nil
	}
	switch original := feed.OriginalFeed().(type) {
	case *rss.Feed:
		out := make([][]feedMedia, len(original.Items))
		for i, item := range original.Items {
			if item != nil {
				out[i] = mediaRSSExtensions(item.Extensions, itemScan(i))
			}
		}
		return out
	case *atom.Feed:
		out := make([][]feedMedia, len(original.Entries))
		for i, entry := range original.Entries {
			if entry != nil {
				out[i] = mediaRSSExtensions(entry.Extensions, itemScan(i))
			}
		}
		return out
	default:
		return nil
	}
}

type mediaScanItem struct {
	directContentValid []bool
	groups             []mediaScanGroup
	rootLevel          bool
}

type mediaScanGroup struct {
	valid         bool
	contentsValid []bool
}

var xmlDeclEncodingPattern = regexp.MustCompile(`^\s*<\?xml\s+[^>]*encoding\s*=\s*["']([^"']+)`)

// normalizeXMLInput mirrors gofeed's input preparation closely enough for the
// namespace verification pass: decode the stream to UTF-8 and remove XML 1.0
// illegal characters before encoding/xml sees it. The input is already fully
// buffered, so sanitizing can be done in one pass without streaming state.
func normalizeXMLInput(input []byte) []byte {
	enc, skipBOM := sniffXMLInputEncoding(input)
	raw := input[skipBOM:]
	if enc != nil {
		if decoded, err := io.ReadAll(transform.NewReader(bytes.NewReader(raw), enc.NewDecoder())); err == nil {
			raw = decoded
		}
	}
	return sanitizeXMLUTF8Input(raw)
}

func sniffXMLInputEncoding(input []byte) (textencoding.Encoding, int) {
	switch {
	case bytes.HasPrefix(input, []byte{0xef, 0xbb, 0xbf}):
		return nil, 3
	case bytes.HasPrefix(input, []byte{0xfe, 0xff}):
		return textunicode.UTF16(textunicode.BigEndian, textunicode.IgnoreBOM), 2
	case bytes.HasPrefix(input, []byte{0xff, 0xfe}):
		return textunicode.UTF16(textunicode.LittleEndian, textunicode.IgnoreBOM), 2
	}
	if len(input) >= 4 {
		if input[0] == 0 && (input[1] == '<' || isXMLSpaceByte(input[1])) && input[2] == 0 && isXMLASCIIByte(input[3]) {
			return textunicode.UTF16(textunicode.BigEndian, textunicode.IgnoreBOM), 0
		}
		if (input[0] == '<' || isXMLSpaceByte(input[0])) && input[1] == 0 && isXMLASCIIByte(input[2]) && input[3] == 0 {
			return textunicode.UTF16(textunicode.LittleEndian, textunicode.IgnoreBOM), 0
		}
	}
	if match := xmlDeclEncodingPattern.FindSubmatch(input); len(match) == 2 {
		label := strings.ToLower(strings.TrimSpace(string(match[1])))
		if strings.HasPrefix(label, "utf-16") || strings.HasPrefix(label, "utf-32") || label == "utf16" || label == "utf32" || label == "ucs-2" || label == "ucs-4" {
			return nil, 0
		}
		if enc, name := charset.Lookup(label); enc != nil && name != "replacement" && name != "utf-8" && name != "utf-16be" && name != "utf-16le" {
			return enc, 0
		}
	}
	return nil, 0
}

func isXMLSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func isXMLASCIIByte(b byte) bool {
	return (b >= 0x20 && b <= 0x7e) || isXMLSpaceByte(b)
}

func sanitizeXMLUTF8Input(input []byte) []byte {
	out := make([]byte, 0, len(input))
	for i := 0; i < len(input); {
		b := input[i]
		if (b >= 0x20 && b < utf8.RuneSelf) || b == '\t' || b == '\n' || b == '\r' {
			out = append(out, b)
			i++
			continue
		}
		if b < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRune(input[i:])
		if r == utf8.RuneError && size == 1 {
			out = utf8.AppendRune(out, utf8.RuneError)
			i++
			continue
		}
		if r == 0xfffe || r == 0xffff {
			i += size
			continue
		}
		out = append(out, input[i:i+size]...)
		i += size
	}
	return out
}

type mediaScanFrame struct {
	name       string
	space      string
	itemIndex  int
	groupIndex int
}

func scanMediaRSSNamespaces(input []byte, feedType string) ([]mediaScanItem, bool) {
	decoder := xml.NewDecoder(bytes.NewReader(normalizeXMLInput(input)))
	decoder.Strict = false
	decoder.Entity = xml.HTMLEntity
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) {
		return input, nil
	}
	parser := xpp.New(decoder)
	var out []mediaScanItem
	var stack []mediaScanFrame
	for {
		event, err := parser.Next()
		if err != nil {
			return nil, false
		}
		if event == xpp.EndDocument {
			if feedType == "rss" {
				// gofeed appends items directly below the RSS root after the
				// channel items even when the XML places the root item first.
				ordered := make([]mediaScanItem, 0, len(out))
				for _, item := range out {
					if !item.rootLevel {
						ordered = append(ordered, item)
					}
				}
				for _, item := range out {
					if item.rootLevel {
						ordered = append(ordered, item)
					}
				}
				out = ordered
			}
			return out, true
		}
		switch event {
		case xpp.EndTag:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		case xpp.StartTag:
			// handled below
		default:
			continue
		}

		name := parser.Name()
		space := strings.TrimSpace(parser.Space())
		frame := mediaScanFrame{name: name, space: space, itemIndex: -1, groupIndex: -1}
		var parent, root mediaScanFrame
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
			root = stack[0]
		}
		if isFeedItemStart(feedType, name, space, parent, root) {
			frame.itemIndex = len(out)
			out = append(out, mediaScanItem{rootLevel: isRSSRootLevelItem(feedType, name, space, parent, root)})
			stack = append(stack, frame)
			continue
		}
		if len(stack) > 0 && parent.groupIndex >= 0 && name == "content" {
			// gofeed records every immediate child named content in a media
			// group by local name, even when that child is in a foreign
			// namespace. Record the same population here and mark only the
			// canonical Media RSS namespace valid.
			current := &out[parent.itemIndex]
			group := &current.groups[parent.groupIndex]
			group.contentsValid = append(group.contentsValid, group.valid && isMediaRSSNamespace(space))
		} else if len(stack) > 0 && parent.itemIndex >= 0 && parent.groupIndex < 0 {
			current := &out[parent.itemIndex]
			key := mediaExtensionKey(space, parser)
			switch name {
			case "content":
				if key == "media" {
					current.directContentValid = append(current.directContentValid, isMediaRSSNamespace(space))
				}
			case "group":
				if key == "media" {
					current.groups = append(current.groups, mediaScanGroup{valid: isMediaRSSNamespace(space)})
					frame.itemIndex = parent.itemIndex
					frame.groupIndex = len(current.groups) - 1
				}
			}
		}
		stack = append(stack, frame)
	}
}

func isFeedItemStart(feedType, name, space string, parent, root mediaScanFrame) bool {
	if parent.name == "" {
		return false
	}
	switch feedType {
	case "atom":
		return name == "entry" && isAtomNamespace(space) && parent.name == "feed" && isAtomNamespace(parent.space)
	case "rss":
		if name != "item" || !isRSSItemNamespace(space) {
			return false
		}
		if parent.name == "channel" && strings.EqualFold(root.name, "rss") {
			return true
		}
		return parent.name == root.name && (strings.EqualFold(root.name, "rdf") || strings.EqualFold(root.name, "rss"))
	}
	return false
}

func isRSSRootLevelItem(feedType, name, space string, parent, root mediaScanFrame) bool {
	return feedType == "rss" && name == "item" && isRSSItemNamespace(space) && parent.name == root.name && strings.EqualFold(root.name, "rss")
}

func isAtomNamespace(space string) bool {
	return space == "http://www.w3.org/2005/Atom" || space == "http://purl.org/atom/ns#"
}

func isRSSItemNamespace(space string) bool {
	switch space {
	case "", "http://purl.org/rss/1.0/", "http://channel.netscape.com/rdf/simple/0.9/", "http://my.netscape.com/rdf/simple/0.9/":
		return true
	}
	return false
}

func mediaExtensionKey(space string, parser *xpp.Parser) string {
	space = strings.TrimSpace(space)
	if isMediaRSSNamespace(space) {
		return "media"
	}
	if prefix, ok := parser.PrefixForURI(space); ok && prefix != "" {
		return prefix
	}
	return space
}

func isMediaRSSNamespace(space string) bool {
	switch strings.TrimSpace(space) {
	case "http://search.yahoo.com/mrss", "http://search.yahoo.com/mrss/", "https://search.yahoo.com/mrss", "https://search.yahoo.com/mrss/":
		return true
	}
	return false
}

func mediaRSSExtensions(extensions ext.Extensions, scan *mediaScanItem) []feedMedia {
	mediaExtensions := extensions["media"]
	if len(mediaExtensions) == 0 {
		return nil
	}
	var media []feedMedia
	directContents := mediaExtensions["content"]
	if scan != nil && len(scan.directContentValid) == len(directContents) {
		filtered := make([]ext.Extension, 0, len(directContents))
		for i, content := range directContents {
			if scan.directContentValid[i] {
				filtered = append(filtered, content)
			}
		}
		directContents = filtered
	} else if scan != nil {
		directContents = nil
	}
	for _, content := range directContents {
		if entry, ok := mediaRSSContent(content, nil); ok {
			media = append(media, entry)
		}
	}
	for groupIndex, group := range mediaExtensions["group"] {
		groupContents := group.Children["content"]
		if scan != nil {
			if groupIndex >= len(scan.groups) || len(scan.groups[groupIndex].contentsValid) != len(groupContents) || !scan.groups[groupIndex].valid {
				continue
			}
			filtered := make([]ext.Extension, 0, len(groupContents))
			for i, content := range groupContents {
				if scan.groups[groupIndex].contentsValid[i] {
					filtered = append(filtered, content)
				}
			}
			groupContents = filtered
		}
		for _, content := range groupContents {
			if entry, ok := mediaRSSContent(content, &group); ok {
				media = append(media, entry)
			}
		}
	}
	return media
}

func mediaRSSContent(content ext.Extension, group *ext.Extension) (feedMedia, bool) {
	mediaURL := strings.TrimSpace(content.Attrs["url"])
	if mediaURL == "" {
		return feedMedia{}, false
	}
	media := feedMedia{URL: mediaURL}
	if rawLength := firstNonEmpty(content.Attrs["length"], content.Attrs["filesize"], content.Attrs["fileSize"]); rawLength != "" {
		if length, err := strconv.ParseInt(rawLength, 10, 64); err == nil {
			media.Length = &length
		}
	}
	mimeType := strings.ToLower(strings.TrimSpace(content.Attrs["type"]))
	media.MimeType = nullableString(mimeType)
	medium := strings.ToLower(strings.TrimSpace(content.Attrs["medium"]))
	if medium != "" {
		media.Type = nullableString(medium)
	} else if mimeType != "" {
		typePart, _, _ := strings.Cut(mimeType, "/")
		media.Type = nullableString(typePart)
	}

	thumbnail := mediaRSSChildrenAttr(content.Children["thumbnail"], "url")
	if thumbnail == "" && group != nil {
		thumbnail = mediaRSSChildrenAttr(group.Children["thumbnail"], "url")
	}
	if thumbnail != "" {
		media.Image = nullableString(thumbnail)
	} else if stringValue(media.Type) == "image" {
		media.Image = nullableString(mediaURL)
	}

	title := mediaRSSChildrenValue(content.Children["title"])
	if title == "" && group != nil {
		title = mediaRSSChildrenValue(group.Children["title"])
	}
	if title == "" {
		title = mediaRSSChildrenValue(content.Children["description"])
	}
	if title == "" && group != nil {
		title = mediaRSSChildrenValue(group.Children["description"])
	}
	media.Title = nullableString(title)
	return media, true
}

func mediaRSSChildrenAttr(children []ext.Extension, attr string) string {
	for _, child := range children {
		if value := strings.TrimSpace(child.Attrs[attr]); value != "" {
			return value
		}
	}
	return ""
}

func mediaRSSChildrenValue(children []ext.Extension) string {
	for _, child := range children {
		if value := strings.TrimSpace(child.Value); value != "" {
			return value
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func mapMedia(item *gofeed.Item, mediaRSS []feedMedia) []feedMedia {
	out := make([]feedMedia, 0, len(item.Enclosures)+len(mediaRSS))
	for _, enclosure := range item.Enclosures {
		if enclosure == nil || enclosure.URL == "" {
			continue
		}
		media := feedMedia{URL: enclosure.URL, MimeType: nullableString(strings.ToLower(enclosure.Type))}
		if enclosure.Length != "" {
			if length, err := strconv.ParseInt(enclosure.Length, 10, 64); err == nil {
				media.Length = &length
			}
		}
		if media.MimeType != nil {
			mediaType, _, _ := strings.Cut(*media.MimeType, "/")
			media.Type = nullableString(mediaType)
			if mediaType == "image" {
				media.Image = nullableString(enclosure.URL)
			}
		}
		out = append(out, media)
	}

	// The reference parser combines direct media:content entries with entries
	// inside media:group, after ordinary enclosures and deduplicated by URL.
	out = append(out, mediaRSS...)
	return dedupeMedia(out)
}

func dedupeMedia(in []feedMedia) []feedMedia {
	seen := map[string]bool{}
	out := make([]feedMedia, 0, len(in))
	for _, media := range in {
		if seen[media.URL] {
			continue
		}
		seen[media.URL] = true
		out = append(out, media)
	}
	return out
}

func resolveAgainstFeedURL(raw, feedURL string) *string {
	value := nullableString(raw)
	if value == nil || feedURL == "" {
		return value
	}
	parsed, err := url.Parse(*value)
	if err != nil || parsed.IsAbs() {
		return value
	}
	base, err := url.Parse(feedURL)
	if err != nil || !base.IsAbs() {
		return value
	}
	resolved := base.ResolveReference(parsed).String()
	return &resolved
}

// publishedMillis mirrors new Date(published).getTime(): parses the
// normalized ISO timestamp; unparseable → 0.
func publishedMillis(published string) int64 {
	if published == "" {
		return 0
	}
	if t, err := time.Parse("2006-01-02T15:04:05.000Z", published); err == nil {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339, published); err == nil {
		return t.UnixMilli()
	}
	return 0
}

type feedError string

func (e feedError) Error() string { return string(e) }

const errNotAFeed feedError = "feedparse: document is not a recognizable RSS/Atom feed"
