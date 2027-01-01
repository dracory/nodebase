package feedparse

import (
	"bytes"
	"encoding/xml"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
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
	parsed, err := gofeed.NewParser().Parse(bytes.NewReader(data))
	if err != nil || parsed == nil || parsed.FeedType == "json" {
		return feedDocument{}, errNotAFeed
	}
	metaType := parsed.FeedType
	if parsed.FeedType == "rss" {
		if root := xmlRootName(data); root != "" {
			metaType = root
		}
	}
	return mapFeed(parsed, metaType), nil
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

func mapFeed(feed *gofeed.Feed, metaType string) feedDocument {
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
	for _, item := range feed.Items {
		if item == nil {
			continue
		}
		mapped := mapItem(item)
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

func mapItem(item *gofeed.Item) feedItem {
	updated := item.UpdatedParsed
	if updated == nil {
		updated = item.PublishedParsed
	}
	return feedItem{
		ID:          nullableString(item.GUID),
		Title:       nullableString(item.Title),
		Description: nullableString(item.Description),
		URL:         nullableString(item.Link),
		Published:   isoDate(item.PublishedParsed),
		Updated:     isoDate(updated),
		Content:     nullableString(item.Content),
		Image:       mapImage(item.Image),
		Media:       mapMedia(item.Enclosures),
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

func mapMedia(enclosures []*gofeed.Enclosure) []feedMedia {
	out := make([]feedMedia, 0, len(enclosures))
	for _, enclosure := range enclosures {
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
	return out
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
