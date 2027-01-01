// Package feedparse ports the node-red-node-feedparser "feedparse"
// node: a self-scheduling RSS/Atom poller that emits one message per
// new feed item.
//
// Contrib semantics replicated:
//   - fetches url on startup (2s delay) then every interval minutes
//   - dedupes items by id+published timestamp
//   - per item emits msg.article (the item object), msg.topic (title),
//     msg.payload (description), msg.link (url), msg.feed (feed url)
//   - sendarray emits the whole normalized feed as one message instead
//   - ignorefirst suppresses items on the first fetch only
package feedparse

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

//go:embed editor.html
var editorHTML string

// init registers the feedparse node.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        "feedparse",
			Name:        "Feed Parse",
			Description: "Polls an RSS/Atom feed and emits one message per new item (port of node-red-node-feedparser)",
			Icon:        "rss",
			Category:    "network",
			Set:         "contrib",
			Schema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"url": map[string]interface{}{
						"type":  "string",
						"title": "URL",
					},
					"interval": map[string]interface{}{
						"type":    "number",
						"title":   "Interval (minutes)",
						"default": 15,
					},
					"ignorefirst": map[string]interface{}{
						"type":    "boolean",
						"title":   "Ignore First",
						"default": false,
					},
					"sendarray": map[string]interface{}{
						"type":    "boolean",
						"title":   "Send Array",
						"default": false,
					},
				},
			},
			EditorHTML: editorHTML,
		},
		Factory: factory,
	})
}

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := new(Config)
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	return NewNode(n, c, e), nil
}

// Config mirrors the contrib node's configuration.
type Config struct {
	URL         string      `json:"url"`
	Interval    flexMinutes `json:"interval"`
	IgnoreFirst bool        `json:"ignorefirst"`
	SendArray   bool        `json:"sendarray"`
}

// flexMinutes accepts Node-RED's numeric-or-string interval.
type flexMinutes float64

// UnmarshalJSON accepts number or numeric string.
func (f *flexMinutes) UnmarshalJSON(data []byte) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	switch t := v.(type) {
	case float64:
		*f = flexMinutes(t)
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return err
		}
		*f = flexMinutes(n)
	}
	return nil
}

// Node is the self-scheduling feed poller.
type Node struct {
	*nodebase.BaseNode
	config     *Config
	host       nodebase.NodeHost
	workflowID string
	name       string

	mu        sync.Mutex
	seen      map[string]int64
	doneFirst bool
	cancel    context.CancelFunc
	done      chan struct{}
}

// NewNode creates the executor.
func NewNode(node nodestore.NodeInterface, config *Config, host nodebase.NodeHost) *Node {
	return &Node{
		BaseNode:   nodebase.NewBaseNode(node),
		config:     config,
		host:       host,
		workflowID: node.GetWorkflowID(),
		name:       nodebase.NodeName(node),
		seen:       map[string]int64{},
	}
}

// Validate requires a URL.
func (n *Node) Validate() error {
	if n.config.URL == "" {
		return fmt.Errorf("feedparse: url is required")
	}
	return nil
}

// Activate starts the poll loop: first fetch after 2s (contrib parity),
// then every interval minutes (default 15).
func (n *Node) Activate(ctx context.Context) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.cancel != nil {
		return nil
	}
	actx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	n.done = make(chan struct{})
	interval := time.Duration(float64(n.config.Interval)) * time.Minute
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	go n.loop(actx, interval)
	return nil
}

func (n *Node) loop(ctx context.Context, interval time.Duration) {
	defer close(n.done)
	first := time.NewTimer(2 * time.Second)
	defer first.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	select {
	case <-first.C:
		// Contrib parity: the 2s initial fetch does NOT set donefirst;
		// ignorefirst suppresses only this first fetch.
		n.fetch(ctx)
	case <-ctx.Done():
		return
	}
	for {
		select {
		case <-ticker.C:
			n.mu.Lock()
			n.doneFirst = true
			n.mu.Unlock()
			n.fetch(ctx)
		case <-ctx.Done():
			return
		}
	}
}

// Stop cancels the poll loop.
func (n *Node) Stop() error {
	n.mu.Lock()
	cancel := n.cancel
	done := n.done
	n.cancel = nil
	n.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	return nil
}

// Execute is a pass-through: the contrib node has no input handler,
// so wired messages are not consumed by it either way; returning the
// input keeps engine routing predictable.
func (n *Node) Execute(ctx context.Context, input nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	return input, nil
}

// fetch performs one poll cycle: GET, parse, dedupe, emit.
func (n *Node) fetch(ctx context.Context) {
	if n.config.URL == "" {
		n.emitEvent("error", "feedparse: invalid url")
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.config.URL, nil)
	if err != nil {
		n.emitEvent("error", "feedparse: failed fetch "+n.config.URL)
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		n.emitEvent("error", "feedparse: failed fetch "+n.config.URL)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		n.emitEvent("error", fmt.Sprintf("feedparse: bad status %d for %s", resp.StatusCode, n.config.URL))
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		n.emitEvent("error", "feedparse: failed fetch "+n.config.URL)
		return
	}
	feed, err := parseFeed(body)
	if err != nil {
		n.emitEvent("error", "feedparse: failed parse "+n.config.URL)
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.config.SendArray {
		// Contrib parity: the whole feed object is the message. In the
		// nodestore envelope, Node-RED's top-level message properties live in
		// metadata, so meta/items/title/etc. remain visible downstream.
		msg := nodestore.NewMessage().SetMetadata(jsonObject(feed))
		n.emit(msg)
		return
	}
	ignoreFirst := n.config.IgnoreFirst && !n.doneFirst
	for _, item := range feed.Items {
		ms := publishedMillis(stringValue(item.Published))
		// The wire id remains null when the source item has no GUID, but the
		// internal dedupe key falls back to the article URL. Prefixes keep a
		// literal GUID and a URL-shaped GUID in separate namespaces.
		key := "id:" + stringValue(item.ID)
		if item.ID == nil {
			key = "url:" + stringValue(item.URL)
		}
		if prev, ok := n.seen[key]; ok && (prev == 0 || prev == ms) {
			continue
		}
		n.seen[key] = ms
		if ignoreFirst {
			continue
		}
		msg := nodestore.NewMessage().
			SetPayload(stringValue(item.Description)).
			SetMetadata(map[string]any{
				"article": jsonObject(item),
				"topic":   stringValue(item.Title),
				"link":    stringValue(item.URL),
				"feed":    n.config.URL,
			})
		n.emit(msg)
	}
}

// jsonObject round-trips the normalized feed/item structs so the emitted
// message contains plain JSON values exactly as JSON.stringify(feed) did in
// the JavaScript implementation, including explicit null fields.
func jsonObject(value any) map[string]any {
	encoded, _ := json.Marshal(value)
	var object map[string]any
	_ = json.Unmarshal(encoded, &object)
	if object == nil {
		object = map[string]any{}
	}
	return object
}

func (n *Node) emit(msg nodestore.MessageInterface) {
	if n.host == nil {
		return
	}
	_ = n.host.Emit(n.workflowID, n.GetID(), msg, nil)
}

func (n *Node) emitEvent(level, message string) {
	if n.host == nil {
		return
	}
	n.host.EmitEvent(n.workflowID, n.GetID(), n.name, level, message)
}
