package feedparse

import (
	"bytes"
	"encoding/xml"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/atom"
	ext "github.com/mmcdole/gofeed/extensions"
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
	mediaPrefixes := mediaRSSHTTPSPrefixes(data)
	metaType := parsed.FeedType
	if parsed.FeedType == "rss" {
		if root := xmlRootName(data); root != "" {
			metaType = root
		}
	}
	return mapFeed(parsed, metaType, mediaPrefixes), nil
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

func mapFeed(feed *gofeed.Feed, metaType string, mediaPrefixes []string) feedDocument {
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
		mergeMediaRSSNamespaceAliases(item.Extensions, mediaPrefixes)
		mapped := mapItem(item, feed.Link)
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

func mapItem(item *gofeed.Item, feedURL string) feedItem {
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
		Media:       mapMedia(item),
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

func mediaRSSHTTPSPrefixes(data []byte) []string {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var prefixes []string
	seen := map[string]bool{}
	for {
		token, err := decoder.Token()
		if err != nil {
			return prefixes
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		for _, attr := range start.Attr {
			if attr.Name.Space == "xmlns" && strings.TrimSpace(attr.Value) == "https://search.yahoo.com/mrss/" && !seen[attr.Name.Local] {
				seen[attr.Name.Local] = true
				prefixes = append(prefixes, attr.Name.Local)
			}
		}
	}
}

// mergeMediaRSSNamespaceAliases copies HTTPS Media RSS aliases into the
// canonical media key. Gofeed canonicalizes the HTTP namespace itself but
// preserves the document prefix for the HTTPS namespace accepted by the
// reference parser.
func mergeMediaRSSNamespaceAliases(extensions ext.Extensions, prefixes []string) {
	for _, prefix := range prefixes {
		if prefix == "media" {
			continue
		}
		aliased, ok := extensions[prefix]
		if !ok {
			continue
		}
		if _, ok := extensions["media"]; !ok {
			extensions["media"] = map[string][]ext.Extension{}
		}
		for name, elements := range aliased {
			extensions["media"][name] = append(extensions["media"][name], elements...)
		}
	}
}

func mapMedia(item *gofeed.Item) []feedMedia {
	out := make([]feedMedia, 0, len(item.Enclosures))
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

	// gofeed keeps Media RSS in generic extensions. The reference parser
	// combines direct media:content entries with entries inside media:group,
	// after ordinary enclosures and deduplicated by URL.
	out = append(out, mapMediaRSSExtensions(item.Extensions)...)
	return dedupeMedia(out)
}

func mapMediaRSSExtensions(extensions ext.Extensions) []feedMedia {
	media, ok := extensions["media"]
	if !ok {
		return nil
	}
	var out []feedMedia
	for _, content := range media["content"] {
		out = appendMediaContent(out, content, nil)
	}
	for _, group := range media["group"] {
		for _, content := range group.Children["content"] {
			out = appendMediaContent(out, content, group.Children)
		}
	}
	return out
}

func appendMediaContent(out []feedMedia, content ext.Extension, parentChildren map[string][]ext.Extension) []feedMedia {
	mediaURL := strings.TrimSpace(content.Attrs["url"])
	if mediaURL == "" {
		return out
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
	thumbnail := firstExtensionAttr(content.Children["thumbnail"], "url")
	if thumbnail == "" && parentChildren != nil {
		thumbnail = firstExtensionAttr(parentChildren["thumbnail"], "url")
	}
	if thumbnail != "" {
		media.Image = nullableString(thumbnail)
	} else if stringValue(media.Type) == "image" {
		media.Image = nullableString(mediaURL)
	}
	title := firstExtensionValue(content.Children["title"])
	if title == "" && parentChildren != nil {
		title = firstExtensionValue(parentChildren["title"])
	}
	if title == "" {
		title = firstExtensionValue(content.Children["description"])
	}
	if title == "" && parentChildren != nil {
		title = firstExtensionValue(parentChildren["description"])
	}
	media.Title = nullableString(title)
	return append(out, media)
}

func firstExtensionAttr(extensions []ext.Extension, attr string) string {
	for _, extension := range extensions {
		if value := strings.TrimSpace(extension.Attrs[attr]); value != "" {
			return value
		}
	}
	return ""
}

func firstExtensionValue(extensions []ext.Extension) string {
	for _, extension := range extensions {
		if value := strings.TrimSpace(extension.Value); value != "" {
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
