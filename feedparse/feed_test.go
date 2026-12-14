package feedparse

import (
	"testing"

	nodestore "github.com/dracory/nodestore"
)

const rssFixture = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/">
  <channel>
    <title>DZone</title>
    <item>
      <title>First Post</title>
      <link>https://dzone.com/articles/first</link>
      <guid>urn:uuid:1111</guid>
      <description><![CDATA[<p>Hello</p>]]></description>
      <content:encoded><![CDATA[<p>Hello full</p>]]></content:encoded>
      <pubDate>Mon, 02 Jan 2006 15:04:05 -0700</pubDate>
    </item>
    <item>
      <title>Second Post</title>
      <link>https://dzone.com/articles/second</link>
      <guid>urn:uuid:2222</guid>
      <description>Second summary</description>
    </item>
  </channel>
</rss>`

const atomFixture = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Example Feed</title>
  <entry>
    <title>Atom Entry</title>
    <id>tag:example,2026:1</id>
    <link rel="alternate" href="https://example.com/entry"/>
    <summary>Atom summary</summary>
    <published>2026-01-02T15:04:05Z</published>
  </entry>
</feed>`

func TestParseFeedRSS(t *testing.T) {
	items, err := parseFeed([]byte(rssFixture))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	first := items[0]
	if first.Title != "First Post" || first.URL != "https://dzone.com/articles/first" {
		t.Fatalf("first = %+v", first)
	}
	if first.ID != "urn:uuid:1111" {
		t.Fatalf("id = %q", first.ID)
	}
	// content:encoded wins over description, matching feed-parser.
	if first.Description != "<p>Hello full</p>" {
		t.Fatalf("description = %q", first.Description)
	}
	if ms := publishedMillis(first.Published); ms == 0 {
		t.Fatal("published did not parse")
	}
	// Second item has no pubDate → 0 millis, dedupe still keyed on id.
	if items[1].ID != "urn:uuid:2222" || items[1].Published != "" {
		t.Fatalf("second = %+v", items[1])
	}
}

func TestParseFeedAtom(t *testing.T) {
	items, err := parseFeed([]byte(atomFixture))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	it := items[0]
	if it.Title != "Atom Entry" || it.URL != "https://example.com/entry" {
		t.Fatalf("item = %+v", it)
	}
	if it.Description != "Atom summary" {
		t.Fatalf("description = %q", it.Description)
	}
}

func TestParseFeedRejectsNonFeed(t *testing.T) {
	if _, err := parseFeed([]byte(`{"not":"a feed"}`)); err == nil {
		t.Fatal("expected error for non-feed document")
	}
	if _, err := parseFeed([]byte(`<html><body>hi</body></html>`)); err == nil {
		t.Fatal("expected error for html document")
	}
}

func TestPublishedMillisFormats(t *testing.T) {
	cases := map[string]int64{
		"Mon, 02 Jan 2006 15:04:05 -0700": 1136239445000,
		"2006-01-02T15:04:05Z":            1136214245000,
		"":                                0,
		"not a date":                      0,
	}
	for in, want := range cases {
		if got := publishedMillis(in); got != want {
			t.Errorf("publishedMillis(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestNodeExecutePassthrough(t *testing.T) {
	n := NewNode(nodestore.NewNode("n1", "feedparse"), &Config{URL: "https://example.com/feed"}, nil)
	msg := nodestore.NewMessage().SetPayload("ping")
	out, err := n.Execute(t.Context(), msg)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != msg {
		t.Fatal("Execute should return the input message")
	}
}
