package feedparse

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

const rssFixture = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:atom="http://www.w3.org/2005/Atom">
  <channel>
    <title>DZone</title>
    <link>https://dzone.com/</link>
    <atom:link rel="self" href="https://dzone.com/feed.xml"/>
    <description>DZone articles</description>
    <language>en-us</language>
    <copyright>Example copyright</copyright>
    <pubDate>Mon, 02 Jan 2006 15:04:05 -0700</pubDate>
    <lastBuildDate>Mon, 02 Jan 2006 16:04:05 -0700</lastBuildDate>
    <generator>Fixture Generator</generator>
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
<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="en">
  <title>Example Feed</title>
  <subtitle>Atom examples</subtitle>
  <link rel="alternate" href="https://example.com/"/>
  <link rel="self" href="https://example.com/feed.atom"/>
  <updated>2026-01-02T16:04:05Z</updated>
  <entry>
    <title>Atom Entry</title>
    <id>tag:example,2026:1</id>
    <link rel="alternate" href="https://example.com/entry"/>
    <summary>Atom summary</summary>
    <content>Atom full content</content>
    <published>2026-01-02T15:04:05Z</published>
  </entry>
</feed>`

func TestParseFeedRSSWholeDocument(t *testing.T) {
	feed, err := parseFeed([]byte(rssFixture))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if stringValue(feed.Meta.Type) != "rss" || stringValue(feed.Meta.Version) != "2.0" {
		t.Fatalf("meta = %+v", feed.Meta)
	}
	if stringValue(feed.Title) != "DZone" || stringValue(feed.Language) != "en-us" {
		t.Fatalf("feed identity = %+v", feed)
	}
	if stringValue(feed.URL) != "https://dzone.com/" || stringValue(feed.Self) != "https://dzone.com/feed.xml" {
		t.Fatalf("feed links url=%v self=%v", feed.URL, feed.Self)
	}
	if stringValue(feed.Description) != "DZone articles" || stringValue(feed.Copyright) != "Example copyright" {
		t.Fatalf("feed metadata = %+v", feed)
	}
	if feed.Generator == nil || stringValue(feed.Generator.Label) != "Fixture Generator" {
		t.Fatalf("generator = %+v", feed.Generator)
	}
	if len(feed.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(feed.Items))
	}

	first := feed.Items[0]
	if stringValue(first.Title) != "First Post" || stringValue(first.URL) != "https://dzone.com/articles/first" {
		t.Fatalf("first = %+v", first)
	}
	if stringValue(first.ID) != "urn:uuid:1111" {
		t.Fatalf("id = %q", stringValue(first.ID))
	}
	// description and content stay distinct, matching feed-parser.
	if stringValue(first.Description) != "<p>Hello</p>" || stringValue(first.Content) != "<p>Hello full</p>" {
		t.Fatalf("description/content = %q / %q", stringValue(first.Description), stringValue(first.Content))
	}
	if stringValue(first.Published) != "2006-01-02T22:04:05.000Z" {
		t.Fatalf("published = %q", stringValue(first.Published))
	}
	if ms := publishedMillis(stringValue(first.Published)); ms == 0 {
		t.Fatal("published did not parse")
	}
	// Second item has no pubDate → 0 millis, dedupe still keyed on id.
	if stringValue(feed.Items[1].ID) != "urn:uuid:2222" || feed.Items[1].Published != nil {
		t.Fatalf("second = %+v", feed.Items[1])
	}
}

func TestParseFeedRSSMatchesRowanManningJSONShape(t *testing.T) {
	// Reference generated with @rowanmanning/feed-parser v2.1.5, the exact
	// parser used by node-red-node-feedparser, against rssFixture.
	const reference = `{
		"meta":{"type":"rss","version":"2.0"},
		"language":"en-us",
		"title":"DZone",
		"description":"DZone articles",
		"copyright":"Example copyright",
		"url":"https://dzone.com/",
		"self":"https://dzone.com/feed.xml",
		"published":"2006-01-02T22:04:05.000Z",
		"updated":"2006-01-02T23:04:05.000Z",
		"generator":{"label":"Fixture Generator","version":null,"url":null},
		"image":null,
		"authors":[],
		"categories":[],
		"items":[
			{"id":"urn:uuid:1111","title":"First Post","description":"<p>Hello</p>","url":"https://dzone.com/articles/first","published":"2006-01-02T22:04:05.000Z","updated":"2006-01-02T22:04:05.000Z","content":"<p>Hello full</p>","image":null,"media":[],"authors":[],"categories":[]},
			{"id":"urn:uuid:2222","title":"Second Post","description":"Second summary","url":"https://dzone.com/articles/second","published":null,"updated":null,"content":null,"image":null,"media":[],"authors":[],"categories":[]}
		]
	}`

	feed, err := parseFeed([]byte(rssFixture))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	actualJSON, err := json.Marshal(feed)
	if err != nil {
		t.Fatalf("marshal feed: %v", err)
	}
	var actual, expected any
	if err := json.Unmarshal(actualJSON, &actual); err != nil {
		t.Fatalf("unmarshal actual: %v", err)
	}
	if err := json.Unmarshal([]byte(reference), &expected); err != nil {
		t.Fatalf("unmarshal reference: %v", err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("feed JSON mismatch\nactual:   %s\nexpected: %s", actualJSON, reference)
	}
}

func TestParseFeedAtomWholeDocument(t *testing.T) {
	feed, err := parseFeed([]byte(atomFixture))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if stringValue(feed.Meta.Type) != "atom" || stringValue(feed.Meta.Version) != "1.0" {
		t.Fatalf("meta = %+v", feed.Meta)
	}
	if len(feed.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(feed.Items))
	}
	it := feed.Items[0]
	if stringValue(it.Title) != "Atom Entry" || stringValue(it.URL) != "https://example.com/entry" {
		t.Fatalf("item = %+v", it)
	}
	if stringValue(it.Description) != "Atom summary" || stringValue(it.Content) != "Atom full content" {
		t.Fatalf("description/content = %q / %q", stringValue(it.Description), stringValue(it.Content))
	}
	if stringValue(feed.Title) != "Example Feed" || stringValue(feed.Description) != "Atom examples" {
		t.Fatalf("feed metadata = %+v", feed)
	}
}

func TestParseFeedAtomUpdateOnlyKeepsPublishedNull(t *testing.T) {
	const updateOnly = `<feed xmlns="http://www.w3.org/2005/Atom">
		<title>F</title><link rel="alternate" href="https://example.com/"/>
		<entry><title>E</title><id>e1</id><link rel="alternate" href="/entry"/><updated>2026-01-02T15:04:05Z</updated></entry>
	</feed>`
	feed, err := parseFeed([]byte(updateOnly))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(feed.Items))
	}
	item := feed.Items[0]
	if item.Published != nil {
		t.Fatalf("published = %q, want null for update-only Atom entry", stringValue(item.Published))
	}
	if stringValue(item.Updated) != "2026-01-02T15:04:05.000Z" {
		t.Fatalf("updated = %q", stringValue(item.Updated))
	}
	if stringValue(item.URL) != "https://example.com/entry" {
		t.Fatalf("relative url did not resolve against feed homepage: %q", stringValue(item.URL))
	}
}

func TestParseFeedRSSResolvesRelativeItemURL(t *testing.T) {
	const relative = `<rss version="2.0"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>/news/1</link></item>
	</channel></rss>`
	feed, err := parseFeed([]byte(relative))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if got := stringValue(feed.Items[0].URL); got != "https://example.com/news/1" {
		t.Fatalf("item url = %q, want homepage-resolved absolute URL", got)
	}
}

func TestParseFeedMediaRSSContent(t *testing.T) {
	const mediaRSS = `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<media:content url="https://example.com/video.mp4" type="video/mp4" fileSize="123">
				<media:title>Video title</media:title><media:thumbnail url="https://example.com/thumb.jpg"/>
			</media:content>
		</item>
		<item><title>G</title><link>https://example.com/g</link>
			<media:group>
				<media:content url="https://example.com/audio.mp3" type="audio/mpeg" length="55"/>
				<media:title>Group title</media:title>
			</media:group>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(mediaRSS))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 2 || len(feed.Items[0].Media) != 1 || len(feed.Items[1].Media) != 1 {
		t.Fatalf("media shape = %+v", feed.Items)
	}
	video := feed.Items[0].Media[0]
	if video.URL != "https://example.com/video.mp4" || stringValue(video.Type) != "video" || stringValue(video.MimeType) != "video/mp4" {
		t.Fatalf("video media = %+v", video)
	}
	if video.Length == nil || *video.Length != 123 || stringValue(video.Title) != "Video title" || stringValue(video.Image) != "https://example.com/thumb.jpg" {
		t.Fatalf("video media metadata = %+v", video)
	}
	audio := feed.Items[1].Media[0]
	if audio.URL != "https://example.com/audio.mp3" || stringValue(audio.Type) != "audio" || stringValue(audio.Title) != "Group title" {
		t.Fatalf("group audio media = %+v", audio)
	}
	if audio.Length == nil || *audio.Length != 55 {
		t.Fatalf("group audio length = %+v", audio.Length)
	}
}

func TestFetchItemsWithoutGUIDUseLinkDedupeKeys(t *testing.T) {
	const noGUIDs = `<rss version="2.0"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>First</title><link>https://example.com/first</link><description>one</description></item>
		<item><title>Second</title><link>https://example.com/second</link><description>two</description></item>
	</channel></rss>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(noGUIDs))
	}))
	defer server.Close()

	host := &captureHost{}
	node := NewNode(nodestore.NewNode("feed-no-guids", "feedparse"), &Config{URL: server.URL}, host)
	node.fetch(context.Background())
	if len(host.messages) != 2 {
		t.Fatalf("messages = %d, want both no-GUID items with distinct links", len(host.messages))
	}
	node.fetch(context.Background())
	if len(host.messages) != 2 {
		t.Fatalf("messages after second fetch = %d, want dedupe without new emissions", len(host.messages))
	}
}

func TestParseFeedMediaRSSHTTPSNamespaceAlias(t *testing.T) {
	const aliasedHTTPS = `<rss version="2.0" xmlns:m="https://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<m:content url="https://example.com/video.mp4" type="video/mp4"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(aliasedHTTPS))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 {
		t.Fatalf("media shape = %+v, want HTTPS media namespace attachment", feed.Items)
	}
	if got := feed.Items[0].Media[0].URL; got != "https://example.com/video.mp4" {
		t.Fatalf("media url = %q", got)
	}
}

func TestParseFeedMediaRSSHTTPNamespaceAlias(t *testing.T) {
	const aliasedHTTP = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<m:content url="https://example.com/audio.mp3" type="audio/mpeg"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(aliasedHTTP))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 {
		t.Fatalf("media shape = %+v, want HTTP media namespace attachment", feed.Items)
	}
	if got := feed.Items[0].Media[0].URL; got != "https://example.com/audio.mp3" {
		t.Fatalf("media url = %q", got)
	}
}

func TestParseFeedMediaRSSReboundPrefix(t *testing.T) {
	const rebound = `<rss version="2.0"><channel>
		<title>F</title><link>https://example.com/</link>
		<item xmlns:m="https://search.yahoo.com/mrss/"><title>E</title><link>https://example.com/e</link>
			<m:content url="https://example.com/video.mp4" type="video/mp4"/>
		</item>
		<item xmlns:m="https://publisher.example.com/custom"><title>G</title><link>https://example.com/g</link>
			<m:content url="https://example.com/not-media"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(rebound))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 2 || len(feed.Items[0].Media) != 1 {
		t.Fatalf("media shape = %+v", feed.Items)
	}
	if len(feed.Items[1].Media) != 0 {
		t.Fatalf("rebound non-media prefix produced attachments: %+v", feed.Items[1].Media)
	}
}

func TestParseFeedMediaRSSNonUTF8Feed(t *testing.T) {
	const isoFeed = `<?xml version="1.0" encoding="ISO-8859-1"?><rss version="2.0" xmlns:m="https://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<m:content url="https://example.com/video.mp4" type="video/mp4"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(isoFeed))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 {
		t.Fatalf("media shape = %+v, want attachment in non-UTF8 feed", feed.Items)
	}
}

func TestParseFeedMediaRSSDefaultHTTPSNamespace(t *testing.T) {
	const defaultNamespace = `<rss version="2.0"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<content xmlns="https://search.yahoo.com/mrss/" url="https://example.com/video.mp4" type="video/mp4"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(defaultNamespace))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 {
		t.Fatalf("media shape = %+v, want default-namespace attachment", feed.Items)
	}
	if got := feed.Items[0].Media[0].URL; got != "https://example.com/video.mp4" {
		t.Fatalf("media url = %q", got)
	}
}

func TestParseFeedMediaRSSXMLBase(t *testing.T) {
	const xmlBaseFeed = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/" xml:base="https://cdn.example.com/feeds/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<m:content url="media/video.mp4" type="video/mp4"><m:thumbnail url="thumbs/video.jpg"/></m:content>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(xmlBaseFeed))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	media := feed.Items[0].Media[0]
	if media.URL != "https://cdn.example.com/feeds/media/video.mp4" || stringValue(media.Image) != "https://cdn.example.com/feeds/thumbs/video.jpg" {
		t.Fatalf("media did not resolve against xml:base: %+v", media)
	}
}

func TestParseFeedMediaRSSForeignEntryDoesNotShiftArticles(t *testing.T) {
	const foreignEntry = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/" xmlns:ext="https://example.com/ext"><channel>
		<title>F</title><link>https://example.com/</link>
		<ext:entry><m:content url="https://example.com/foreign.mp4"/></ext:entry>
		<item><title>A</title><link>https://example.com/a</link><m:content url="https://example.com/a.mp4"/></item>
		<item><title>B</title><link>https://example.com/b</link><m:content url="https://example.com/b.mp4"/></item>
	</channel></rss>`
	feed, err := parseFeed([]byte(foreignEntry))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 2 || len(feed.Items[0].Media) != 1 || len(feed.Items[1].Media) != 1 {
		t.Fatalf("media shape = %+v", feed.Items)
	}
	if feed.Items[0].Media[0].URL != "https://example.com/a.mp4" || feed.Items[1].Media[0].URL != "https://example.com/b.mp4" {
		t.Fatalf("media misaligned: %+v", feed.Items)
	}
}

func utf16LEASCII(s string) []byte {
	out := []byte{0xff, 0xfe}
	for i := 0; i < len(s); i++ {
		out = append(out, s[i], 0)
	}
	return out
}

func TestParseFeedMediaRSSUTF16AndHTMLEntity(t *testing.T) {
	const utf16Feed = `<?xml version="1.0" encoding="UTF-16"?><rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/"><channel>
		<title>F&nbsp;Feed</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<m:content url="https://example.com/video.mp4" type="video/mp4"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed(utf16LEASCII(utf16Feed))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 {
		t.Fatalf("media shape = %+v, want UTF-16 attachment", feed.Items)
	}
}

func TestParseFeedMediaRSSThumbnailOwnXMLBase(t *testing.T) {
	const thumbnailBase = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/" xml:base="https://example.com/video/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<m:content url="clip.mp4"><m:thumbnail xml:base="https://cdn.example.com/posters/" url="clip.jpg"/></m:content>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(thumbnailBase))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	media := feed.Items[0].Media[0]
	if media.URL != "https://example.com/video/clip.mp4" || stringValue(media.Image) != "https://cdn.example.com/posters/clip.jpg" {
		t.Fatalf("media base resolution = %+v", media)
	}
}

func TestParseFeedMediaRSSRelativeXMLBaseDedupesEnclosure(t *testing.T) {
	const relativeBase = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/" xml:base="/media/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<enclosure url="clip.mp4" type="video/mp4" length="10"/>
			<m:content url="clip.mp4" type="video/mp4"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(relativeBase))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 || feed.Items[0].Media[0].URL != "/media/clip.mp4" {
		t.Fatalf("relative-base media = %+v", feed.Items)
	}
}

func TestParseFeedMediaRSSEmptyThumbnailFallsThrough(t *testing.T) {
	const emptyFirst = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<m:content url="https://example.com/video.mp4"><m:thumbnail/><m:thumbnail url="https://example.com/thumb.jpg"/></m:content>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(emptyFirst))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if got := stringValue(feed.Items[0].Media[0].Image); got != "https://example.com/thumb.jpg" {
		t.Fatalf("thumbnail = %q", got)
	}
}

func TestParseFeedMediaRSSHTTPSNamespaceRewriteLeavesLinksUntouched(t *testing.T) {
	const linkFeed = `<rss version="2.0" xmlns:media="https://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://search.yahoo.com/mrss/</link>
			<media:content url="https://example.com/video.mp4" type="video/mp4"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(linkFeed))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if got := stringValue(feed.Items[0].URL); got != "https://search.yahoo.com/mrss/" {
		t.Fatalf("item link rewritten to %q", got)
	}
	if len(feed.Items[0].Media) != 1 {
		t.Fatalf("media missing: %+v", feed.Items[0])
	}
}

func TestParseFeedMediaRSSUnicodeNamespacePrefix(t *testing.T) {
	const unicodePrefix = `<rss version="2.0" xmlns:média="https://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<média:content url="https://example.com/video.mp4" type="video/mp4"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(unicodePrefix))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 {
		t.Fatalf("unicode-prefix media missing: %+v", feed.Items)
	}
}

func TestParseFeedMediaRSSRewriteLeavesQuotedDeclarationInCDATA(t *testing.T) {
	quoted := `<rss version="2.0" xmlns:média="https://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<description><![CDATA[<rss xmlns:média="https://search.yahoo.com/mrss/">]]></description>
			<média:content url="https://example.com/video.mp4" type="video/mp4"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(quoted))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 {
		t.Fatalf("unicode-prefix media missing: %+v", feed.Items)
	}
	want := `<rss xmlns:média="https://search.yahoo.com/mrss/">`
	if got := stringValue(feed.Items[0].Description); got != want {
		t.Fatalf("description rewritten to %q", got)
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
		"2006-01-02T22:04:05.000Z": 1136239445000,
		"2006-01-02T15:04:05Z":     1136214245000,
		"":                         0,
		"not a date":               0,
	}
	for in, want := range cases {
		if got := publishedMillis(in); got != want {
			t.Errorf("publishedMillis(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestJSONObjectIncludesExplicitNulls(t *testing.T) {
	object := jsonObject(feedItem{Title: nullableString("title"), Media: []feedMedia{}, Authors: []feedAuthor{}, Categories: []feedCategory{}})
	for _, key := range []string{"id", "description", "url", "published", "updated", "content", "image"} {
		value, ok := object[key]
		if !ok || value != nil {
			t.Errorf("object[%q] = %#v, ok=%v; want explicit null", key, value, ok)
		}
	}
	if items, ok := object["media"].([]any); !ok || len(items) != 0 {
		t.Errorf("media = %#v, want empty array", object["media"])
	}
}

type captureHost struct {
	messages []nodestore.MessageInterface
}

func (h *captureHost) Emit(wf, nodeID string, msg nodestore.MessageInterface, ports []string) error {
	h.messages = append(h.messages, msg)
	return nil
}
func (h *captureHost) EmitEvent(wf, nodeID, name, level, message string) {}
func (h *captureHost) InjectMessage(wf, from string, msg nodestore.MessageInterface) (string, chan nodestore.MessageInterface, error) {
	return "", nil, nil
}
func (h *captureHost) ResolveResponse(id string, msg nodestore.MessageInterface) error { return nil }
func (h *captureHost) DiscardPending(id string)                                        {}
func (h *captureHost) LookupNode(wf, nodeID string) (nodestore.NodeInterface, bool) {
	return nil, false
}
func (h *captureHost) RunningFlow(wf string) (nodestore.WorkflowInterface, bool) { return nil, false }
func (h *captureHost) RunContext(wf string) context.Context                      { return context.Background() }
func (h *captureHost) GetOrCreateNodeState(wf, nodeID string, factory func() interface{}) interface{} {
	return factory()
}
func (h *captureHost) ExecuteDownstream(ctx context.Context, wf, from string, workflow nodestore.WorkflowInterface, msg nodestore.MessageInterface, ports []string) {
}
func (h *captureHost) NodeEnv(wf, nodeID, name string) (interface{}, bool) { return nil, false }
func (h *captureHost) ResolvedContextStore() nodebase.ContextStore         { return nil }
func (h *captureHost) LoadTLSConfig(wf, ref string) (*tls.Config, error)   { return nil, nil }
func (h *captureHost) FileRootPath() string                                { return "" }
func (h *captureHost) ExecAllowed() bool                                   { return false }
func (h *captureHost) SharedHTTPRouter() nodebase.HTTPRouter               { return nil }
func (h *captureHost) HTTPAuthFunc() func(r *http.Request) (string, bool)  { return nil }
func (h *captureHost) QueueService() nodebase.QueueService                 { return nil }

func TestFetchSendArrayEmitsWholeFeedMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(rssFixture))
	}))
	defer server.Close()

	host := &captureHost{}
	node := NewNode(nodestore.NewNode("feed-whole", "feedparse"), &Config{
		URL:       server.URL,
		SendArray: true,
	}, host)
	node.fetch(context.Background())

	if len(host.messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(host.messages))
	}
	msg := host.messages[0]
	if msg.GetPayload() != nil {
		t.Fatalf("payload = %#v, want nil (whole feed is the message object)", msg.GetPayload())
	}
	metadata := msg.GetMetadata()
	if stringOfMap(metadata, "title") != "DZone" {
		t.Fatalf("metadata title = %#v", metadata["title"])
	}
	meta, ok := metadata["meta"].(map[string]any)
	if !ok || meta["type"] != "rss" || meta["version"] != "2.0" {
		t.Fatalf("metadata meta = %#v", metadata["meta"])
	}
	items, ok := metadata["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("metadata items = %#v", metadata["items"])
	}
	first, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("first item = %#v", items[0])
	}
	if first["description"] != "<p>Hello</p>" || first["content"] != "<p>Hello full</p>" {
		t.Fatalf("first description/content = %#v / %#v", first["description"], first["content"])
	}
	if first["published"] != "2006-01-02T22:04:05.000Z" {
		t.Fatalf("first published = %#v", first["published"])
	}
}

func stringOfMap(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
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

func TestParseFeedMediaRSSForeignLiteralMediaPrefixWithLegitimateMedia(t *testing.T) {
	const mixed = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item xmlns:media="https://publisher.example/custom"><title>E</title><link>https://example.com/e</link>
			<media:content url="https://example.com/foreign-direct" type="video/mp4"/>
			<m:content url="https://example.com/legitimate-direct" type="video/mp4"/>
			<media:group><media:content url="https://example.com/foreign-group" type="video/mp4"/></media:group>
			<m:group><m:content url="https://example.com/legitimate-group" type="video/mp4"/></m:group>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(mixed))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 {
		t.Fatalf("items = %d", len(feed.Items))
	}
	media := feed.Items[0].Media
	if len(media) != 2 {
		t.Fatalf("media = %+v, want only legitimate direct and group attachments", media)
	}
	if media[0].URL != "https://example.com/legitimate-direct" || media[1].URL != "https://example.com/legitimate-group" {
		t.Fatalf("media urls = %+v", media)
	}
}

func TestParseFeedAtomStructuredMetadataAndInheritance(t *testing.T) {
	const structured = `<feed xmlns="http://www.w3.org/2005/Atom">
		<title>F</title>
		<link rel="alternate" href="https://example.com/"/>
		<generator uri="https://generator.example/" version="2.1">Fixture Atom Generator</generator>
		<author><name>Feed Author</name><email>feed@example.com</email><uri>https://example.com/feed-author</uri></author>
		<category term="golang" label="Go" scheme="https://example.com/categories/golang"/>
		<entry>
			<title>Inherited</title><id>inherited</id><link rel="alternate" href="https://example.com/inherited"/>
		</entry>
		<entry>
			<title>Own</title><id>own</id><link rel="alternate" href="https://example.com/own"/>
			<author><name>Item Author</name><uri>https://example.com/item-author</uri></author>
			<category term="rss" label="RSS" scheme="https://example.com/categories/rss"/>
		</entry>
	</feed>`
	feed, err := parseFeed([]byte(structured))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if feed.Generator == nil || stringValue(feed.Generator.Label) != "Fixture Atom Generator" || stringValue(feed.Generator.Version) != "2.1" || stringValue(feed.Generator.URL) != "https://generator.example/" {
		t.Fatalf("generator = %+v", feed.Generator)
	}
	if len(feed.Authors) != 1 || stringValue(feed.Authors[0].URL) != "https://example.com/feed-author" {
		t.Fatalf("feed authors = %+v", feed.Authors)
	}
	if len(feed.Categories) != 1 || stringValue(feed.Categories[0].Term) != "golang" || stringValue(feed.Categories[0].Label) != "Go" || stringValue(feed.Categories[0].URL) != "https://example.com/categories/golang" {
		t.Fatalf("feed categories = %+v", feed.Categories)
	}
	if len(feed.Items) != 2 {
		t.Fatalf("items = %d", len(feed.Items))
	}
	inherited := feed.Items[0]
	if len(inherited.Authors) != 1 || stringValue(inherited.Authors[0].URL) != "https://example.com/feed-author" {
		t.Fatalf("inherited authors = %+v", inherited.Authors)
	}
	if len(inherited.Categories) != 1 || stringValue(inherited.Categories[0].Term) != "golang" || stringValue(inherited.Categories[0].Label) != "Go" {
		t.Fatalf("inherited categories = %+v", inherited.Categories)
	}
	own := feed.Items[1]
	if len(own.Authors) != 1 || stringValue(own.Authors[0].Name) != "Item Author" || stringValue(own.Authors[0].URL) != "https://example.com/item-author" {
		t.Fatalf("own authors = %+v", own.Authors)
	}
	if len(own.Categories) != 1 || stringValue(own.Categories[0].Term) != "rss" || stringValue(own.Categories[0].Label) != "RSS" || stringValue(own.Categories[0].URL) != "https://example.com/categories/rss" {
		t.Fatalf("own categories = %+v", own.Categories)
	}
}

func TestParseFeedMediaRSSNestedForeignItemDoesNotDisplaceAttachments(t *testing.T) {
	const nested = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/" xmlns:ext="https://example.com/ext"><channel>
		<title>F</title><link>https://example.com/</link>
		<ext:related><item><title>Related article</title></item></ext:related>
		<item><title>Real</title><link>https://example.com/real</link><m:content url="https://example.com/real.mp4" type="video/mp4"/></item>
	</channel></rss>`
	feed, err := parseFeed([]byte(nested))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 || feed.Items[0].Media[0].URL != "https://example.com/real.mp4" {
		t.Fatalf("media shape = %+v", feed.Items)
	}
}

func TestParseFeedMediaRSSForeignGroupContentDoesNotDropValidContent(t *testing.T) {
	const mixedGroup = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/" xmlns:publisher="https://publisher.example/custom"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>E</title><link>https://example.com/e</link>
			<m:group>
				<m:content url="https://example.com/video.mp4" type="video/mp4"/>
				<publisher:content>Transcript</publisher:content>
			</m:group>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(mixedGroup))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 || feed.Items[0].Media[0].URL != "https://example.com/video.mp4" {
		t.Fatalf("media shape = %+v", feed.Items)
	}
}

func TestParseFeedMediaRSSIllegalXMLCharacterDoesNotDropAttachments(t *testing.T) {
	feedBytes := []byte(`<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/"><channel><title>F</title><link>https://example.com/</link><item><title>Bad`)
	feedBytes = append(feedBytes, 0x0b)
	feedBytes = append(feedBytes, []byte(`title</title><link>https://example.com/e</link><m:content url="https://example.com/video.mp4" type="video/mp4"/></item></channel></rss>`)...)
	feed, err := parseFeed(feedBytes)
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Media) != 1 || feed.Items[0].Media[0].URL != "https://example.com/video.mp4" {
		t.Fatalf("media shape = %+v", feed.Items)
	}
}

func TestParseFeedAtomSourceAuthorBeatsFeedAuthor(t *testing.T) {
	const sourceAuthors = `<feed xmlns="http://www.w3.org/2005/Atom">
		<title>F</title><link rel="alternate" href="https://example.com/"/>
		<author><name>Aggregator</name><uri>https://example.com/aggregator</uri></author>
		<entry>
			<title>Republished</title><id>e1</id><link rel="alternate" href="https://example.com/e"/>
			<source><author><name>Publisher</name><uri>https://publisher.example/</uri></author></source>
		</entry>
	</feed>`
	feed, err := parseFeed([]byte(sourceAuthors))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 1 || len(feed.Items[0].Authors) != 1 {
		t.Fatalf("item authors = %+v", feed.Items)
	}
	if stringValue(feed.Items[0].Authors[0].Name) != "Publisher" || stringValue(feed.Items[0].Authors[0].URL) != "https://publisher.example/" {
		t.Fatalf("source author = %+v", feed.Items[0].Authors[0])
	}
}

func TestParseFeedMediaRSSRootLevelItemNamespaceChecked(t *testing.T) {
	const input = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/"><channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>Channel</title><link>https://example.com/channel</link>
			<m:content url="https://example.com/channel-media" type="video/mp4"/>
		</item>
	</channel>
	<item xmlns:media="https://publisher.example/custom"><title>Root</title><link>https://example.com/root</link>
		<media:content url="https://example.com/foreign-root" type="video/mp4"/>
		<m:content url="https://example.com/root-media" type="video/mp4"/>
	</item></rss>`
	feed, err := parseFeed([]byte(input))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 2 {
		t.Fatalf("items = %d", len(feed.Items))
	}
	if len(feed.Items[0].Media) != 1 || feed.Items[0].Media[0].URL != "https://example.com/channel-media" {
		t.Fatalf("channel media = %+v", feed.Items[0].Media)
	}
	if len(feed.Items[1].Media) != 1 || feed.Items[1].Media[0].URL != "https://example.com/root-media" {
		t.Fatalf("root media = %+v", feed.Items[1].Media)
	}
}

func TestParseFeedMediaRSSRootLevelItemOrderedAfterChannelItem(t *testing.T) {
	const input = `<rss version="2.0" xmlns:m="http://search.yahoo.com/mrss/">
	<item><title>Root</title><link>https://example.com/root</link>
		<m:content url="https://example.com/root-media" type="video/mp4"/>
	</item>
	<channel>
		<title>F</title><link>https://example.com/</link>
		<item><title>Channel</title><link>https://example.com/channel</link>
			<m:content url="https://example.com/channel-media" type="video/mp4"/>
		</item>
	</channel></rss>`
	feed, err := parseFeed([]byte(input))
	if err != nil {
		t.Fatalf("parseFeed: %v", err)
	}
	if len(feed.Items) != 2 {
		t.Fatalf("items = %d", len(feed.Items))
	}
	if stringValue(feed.Items[0].Title) != "Channel" || stringValue(feed.Items[1].Title) != "Root" {
		t.Fatalf("item order = %q then %q", stringValue(feed.Items[0].Title), stringValue(feed.Items[1].Title))
	}
	if len(feed.Items[0].Media) != 1 || feed.Items[0].Media[0].URL != "https://example.com/channel-media" {
		t.Fatalf("first media = %+v", feed.Items[0].Media)
	}
	if len(feed.Items[1].Media) != 1 || feed.Items[1].Media[0].URL != "https://example.com/root-media" {
		t.Fatalf("second media = %+v", feed.Items[1].Media)
	}
}
