package feedparse

import (
	"bytes"
	"encoding/xml"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/atom"
	"golang.org/x/net/html/charset"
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
	parsed, err := parser.Parse(bytes.NewReader(data))
	if err != nil || parsed == nil || parsed.FeedType == "json" {
		return feedDocument{}, errNotAFeed
	}
	mediaItems := mediaRSSItems(data)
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
	authors := mapAuthors(feed.Authors)
	categories := mapCategories(feed.Categories)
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
	if feed.Generator != "" {
		doc.Generator = &feedGenerator{Label: nullableString(feed.Generator)}
	}
	var atomEntries []*atom.Entry
	if original, ok := feed.OriginalFeed().(*atom.Feed); ok && original != nil {
		atomEntries = original.Entries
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
		if feed.FeedType == "atom" && itemIndex < len(atomEntries) {
			mapped.Published = isoDate(atomEntries[itemIndex].PublishedParsed)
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
		}
		if mapped.Name != nil || mapped.Email != nil {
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

func cloneCategories(in []feedCategory) []feedCategory {
	out := make([]feedCategory, len(in))
	copy(out, in)
	return out
}

// xmlMediaElement is the small namespace-aware tree used only for Media RSS.
// Gofeed intentionally canonicalizes or drops namespace URI information in its
// generic extension map; keeping the URI here lets both accepted Media RSS
// namespace spellings work with default namespaces and rebound prefixes.
type xmlMediaElement struct {
	name     xml.Name
	attrs    map[string]string
	xmlBase  string
	text     strings.Builder
	parent   *xmlMediaElement
	children []*xmlMediaElement
}

func parseXMLMediaTree(data []byte) *xmlMediaElement {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = charset.NewReaderLabel
	var root, current *xmlMediaElement
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return root
		}
		if err != nil {
			return nil
		}
		switch token := token.(type) {
		case xml.StartElement:
			element := &xmlMediaElement{
				name:   token.Name,
				attrs:  map[string]string{},
				parent: current,
			}
			for _, attr := range token.Attr {
				if attr.Name.Space == "xmlns" || (attr.Name.Space == "" && attr.Name.Local == "xmlns") {
					continue
				}
				if attr.Name.Space == "http://www.w3.org/XML/1998/namespace" && attr.Name.Local == "base" {
					element.xmlBase = attr.Value
					continue
				}
				element.attrs[attr.Name.Local] = attr.Value
			}
			if current != nil {
				current.children = append(current.children, element)
			} else if root == nil {
				root = element
			}
			current = element
		case xml.CharData:
			if current != nil {
				_, _ = current.text.Write([]byte(token))
			}
		case xml.EndElement:
			if current != nil {
				current = current.parent
			}
		}
	}
}

func isMediaRSSElement(element *xmlMediaElement) bool {
	return element != nil &&
		(element.name.Space == "http://search.yahoo.com/mrss/" || element.name.Space == "https://search.yahoo.com/mrss/")
}

func isFeedItemElement(element *xmlMediaElement) bool {
	return element != nil && (element.name.Local == "item" || element.name.Local == "entry")
}

func feedItemElements(root *xmlMediaElement) []*xmlMediaElement {
	var out []*xmlMediaElement
	var walk func(*xmlMediaElement)
	walk = func(element *xmlMediaElement) {
		if element == nil {
			return
		}
		if isFeedItemElement(element) {
			out = append(out, element)
			return
		}
		for _, child := range element.children {
			walk(child)
		}
	}
	walk(root)
	return out
}

// mediaRSSItems extracts direct media:content children and direct
// media:group/media:content children for each RSS item or Atom entry in
// document order. This mirrors the reference parser while preserving the
// resolved namespace URI that gofeed's extension map cannot represent.
func mediaRSSItems(data []byte) [][]feedMedia {
	root := parseXMLMediaTree(data)
	if root == nil {
		return nil
	}
	items := feedItemElements(root)
	out := make([][]feedMedia, len(items))
	for i, item := range items {
		var media []feedMedia
		for _, child := range item.children {
			if isMediaRSSElement(child) && child.name.Local == "content" {
				if entry, ok := mediaRSSContent(child, nil); ok {
					media = append(media, entry)
				}
			}
		}
		for _, group := range item.children {
			if !isMediaRSSElement(group) || group.name.Local != "group" {
				continue
			}
			for _, content := range group.children {
				if isMediaRSSElement(content) && content.name.Local == "content" {
					if entry, ok := mediaRSSContent(content, group); ok {
						media = append(media, entry)
					}
				}
			}
		}
		out[i] = media
	}
	return out
}

func xmlMediaBase(element *xmlMediaElement) string {
	if element == nil {
		return ""
	}
	parentBase := xmlMediaBase(element.parent)
	if element.xmlBase == "" {
		return parentBase
	}
	if parentBase == "" {
		return element.xmlBase
	}
	parsed, err := url.Parse(element.xmlBase)
	if err != nil {
		return element.xmlBase
	}
	if parsed.IsAbs() {
		return parsed.String()
	}
	base, err := url.Parse(parentBase)
	if err != nil || !base.IsAbs() {
		return element.xmlBase
	}
	return base.ResolveReference(parsed).String()
}

func resolveXMLMediaURL(raw string, element *xmlMediaElement) string {
	if raw == "" {
		return ""
	}
	baseText := xmlMediaBase(element)
	if baseText == "" {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.IsAbs() {
		return raw
	}
	base, err := url.Parse(baseText)
	if err != nil || !base.IsAbs() {
		return raw
	}
	return base.ResolveReference(parsed).String()
}

func mediaRSSContent(content, group *xmlMediaElement) (feedMedia, bool) {
	mediaURL := resolveXMLMediaURL(strings.TrimSpace(content.attrs["url"]), content)
	if mediaURL == "" {
		return feedMedia{}, false
	}
	media := feedMedia{URL: mediaURL}
	if rawLength := firstNonEmpty(content.attrs["length"], content.attrs["filesize"], content.attrs["fileSize"]); rawLength != "" {
		if length, err := strconv.ParseInt(rawLength, 10, 64); err == nil {
			media.Length = &length
		}
	}
	mimeType := strings.ToLower(strings.TrimSpace(content.attrs["type"]))
	media.MimeType = nullableString(mimeType)
	medium := strings.ToLower(strings.TrimSpace(content.attrs["medium"]))
	if medium != "" {
		media.Type = nullableString(medium)
	} else if mimeType != "" {
		typePart, _, _ := strings.Cut(mimeType, "/")
		media.Type = nullableString(typePart)
	}

	thumbnail := resolveXMLMediaURL(mediaRSSChildAttr(content, "thumbnail", "url"), content)
	if thumbnail == "" && group != nil {
		thumbnail = resolveXMLMediaURL(mediaRSSChildAttr(group, "thumbnail", "url"), group)
	}
	if thumbnail != "" {
		media.Image = nullableString(thumbnail)
	} else if stringValue(media.Type) == "image" {
		media.Image = nullableString(mediaURL)
	}

	title := mediaRSSChildValue(content, "title")
	if title == "" && group != nil {
		title = mediaRSSChildValue(group, "title")
	}
	if title == "" {
		title = mediaRSSChildValue(content, "description")
	}
	if title == "" && group != nil {
		title = mediaRSSChildValue(group, "description")
	}
	media.Title = nullableString(title)
	return media, true
}

func mediaRSSChild(element *xmlMediaElement, name string) *xmlMediaElement {
	for _, child := range element.children {
		if isMediaRSSElement(child) && child.name.Local == name {
			return child
		}
	}
	return nil
}

func mediaRSSChildAttr(element *xmlMediaElement, name, attr string) string {
	child := mediaRSSChild(element, name)
	if child == nil {
		return ""
	}
	return strings.TrimSpace(child.attrs[attr])
}

func mediaRSSChildValue(element *xmlMediaElement, name string) string {
	child := mediaRSSChild(element, name)
	if child == nil {
		return ""
	}
	return strings.TrimSpace(child.text.String())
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
