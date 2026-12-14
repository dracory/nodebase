package feedparse

import (
	"encoding/xml"
	"strings"
	"time"
)

// feedItem is the normalized article shape the contrib's
// @rowanmanning/feed-parser produces for each entry.
type feedItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Published   string `json:"published"`
}

// parseFeed parses RSS 2.0 and Atom documents into normalized items.
// It covers the subset Kuikie's feeds (DZone RSS and similar) use:
// channel/item and feed/entry with title/link/description-or-content
// and pubDate/published timestamps.
func parseFeed(data []byte) ([]feedItem, error) {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "<?xml") || strings.Contains(trimmed, "<rss") || strings.Contains(trimmed, "<feed") {
		// fall through to XML decode
	}
	var rss rssDoc
	if err := xml.Unmarshal(data, &rss); err == nil && len(rss.Channel.Items) > 0 {
		return rssItems(rss), nil
	}
	var atom atomDoc
	if err := xml.Unmarshal(data, &atom); err == nil && len(atom.Entries) > 0 {
		return atomItems(atom), nil
	}
	return nil, errNotAFeed
}

type rssDoc struct {
	Channel struct {
		Items []struct {
			GUID        string `xml:"guid"`
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
			Encoded     string `xml:"encoded"`
			PubDate     string `xml:"pubDate"`
			DCDate      string `xml:"http://purl.org/dc/elements/1.1/ date"`
		} `xml:"item"`
	} `xml:"channel"`
}

func rssItems(d rssDoc) []feedItem {
	out := make([]feedItem, 0, len(d.Channel.Items))
	for _, it := range d.Channel.Items {
		desc := it.Encoded
		if desc == "" {
			desc = it.Description
		}
		published := it.PubDate
		if published == "" {
			published = it.DCDate
		}
		id := it.GUID
		if id == "" {
			id = it.Link
		}
		out = append(out, feedItem{
			ID:          id,
			Title:       strings.TrimSpace(it.Title),
			Description: desc,
			URL:         strings.TrimSpace(it.Link),
			Published:   published,
		})
	}
	return out
}

type atomDoc struct {
	XMLName xml.Name `xml:"feed"`
	Entries []struct {
		ID        string `xml:"id"`
		Title     string `xml:"title"`
		Summary   string `xml:"summary"`
		Content   string `xml:"content"`
		Published string `xml:"published"`
		Updated   string `xml:"updated"`
		Links     []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

func atomItems(d atomDoc) []feedItem {
	out := make([]feedItem, 0, len(d.Entries))
	for _, e := range d.Entries {
		link := ""
		for _, l := range e.Links {
			if l.Rel == "" || l.Rel == "alternate" {
				link = l.Href
				break
			}
		}
		if link == "" && len(e.Links) > 0 {
			link = e.Links[0].Href
		}
		desc := e.Summary
		if desc == "" {
			desc = e.Content
		}
		published := e.Published
		if published == "" {
			published = e.Updated
		}
		out = append(out, feedItem{
			ID:          e.ID,
			Title:       strings.TrimSpace(e.Title),
			Description: desc,
			URL:         link,
			Published:   published,
		})
	}
	return out
}

// publishedMillis mirrors new Date(published).getTime(): parses the
// common RSS/Atom date formats; unparseable → 0.
func publishedMillis(published string) int64 {
	if published == "" {
		return 0
	}
	for _, layout := range []string{
		time.RFC1123Z, time.RFC1123, time.RFC3339,
		"Mon, 02 Jan 2006 15:04:05 -0700",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, published); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

type feedError string

func (e feedError) Error() string { return string(e) }

const errNotAFeed feedError = "feedparse: document is not a recognizable RSS/Atom feed"
