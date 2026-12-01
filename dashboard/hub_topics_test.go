package dashboard

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestTopicSubscribeSnapshotAndUpdates proves the multiplexing contract:
// a topic client connects for a workflow with NO widget scope (stopped
// or widget-less), subscribes, receives the snapshotter's initial payload
// and then live PublishTopic frames — the badge-transport shape.
func TestTopicSubscribeSnapshotAndUpdates(t *testing.T) {
	host := newStubHost()
	hub := newHub(t, host)
	hub.SetTopicSnapshotter(func(workflowID, topic string) (interface{}, bool) {
		if topic != "run-locations" {
			return nil, false
		}
		return map[string]interface{}{"counts": map[string]int{"n1": 3}}, true
	})

	// The workflow is not running at all — a legacy client would be
	// refused, but the topic client must connect fine.
	conn, closeSrv := dialWS(t, hub, "?flow=stopped-wf&topics=run-locations")
	defer closeSrv()
	defer conn.Close(websocket.StatusNormalClosure, "")

	// First frame is the (empty) manifest for the scope-less workflow.
	first := readMsg(t, conn)
	if first["type"] != "manifest" {
		t.Fatalf("first frame type=%v, want manifest", first["type"])
	}

	frame, _ := json.Marshal(map[string]string{"type": "subscribe", "topic": "run-locations"})
	if err := conn.Write(context.Background(), websocket.MessageText, frame); err != nil {
		t.Fatalf("subscribe write: %v", err)
	}
	snap := readMsg(t, conn)
	if snap["type"] != "topic-snapshot" || snap["topic"] != "run-locations" {
		t.Fatalf("snapshot frame=%v", snap)
	}
	data := snap["data"].(map[string]interface{})
	counts := data["counts"].(map[string]interface{})
	if counts["n1"].(float64) != 3 {
		t.Fatalf("snapshot counts=%v", counts)
	}

	hub.PublishTopic("stopped-wf", "run-locations", map[string]interface{}{"counts": map[string]int{"n1": 4}})
	upd := readMsg(t, conn)
	if upd["type"] != "topic-update" || upd["topic"] != "run-locations" {
		t.Fatalf("update frame=%v", upd)
	}
	updCounts := upd["data"].(map[string]interface{})["counts"].(map[string]interface{})
	if updCounts["n1"].(float64) != 4 {
		t.Fatalf("update counts=%v", updCounts)
	}

	// Unsubscribed topic does not reach the session.
	hub.PublishTopic("stopped-wf", "other-topic", map[string]interface{}{"x": 1})
	hub.PublishTopic("stopped-wf", "run-locations", map[string]interface{}{"counts": map[string]int{"n1": 5}})
	next := readMsg(t, conn)
	if next["topic"] != "run-locations" {
		t.Fatalf("unsubscribed topic leaked or ordering broken: %v", next)
	}
}

// TestTopicSessionSurvivesUndeploy proves topic-subscribed sessions keep
// their connection when the workflow scope is torn down, while
// widget-only sessions close as before — the multiplexed undeploy rule.
func TestTopicSessionSurvivesUndeploy(t *testing.T) {
	host := newStubHost()
	wf := widgetFlow("wf-live")
	host.addFlow(wf)
	hub := newHub(t, host)
	hub.SetTopicSnapshotter(func(workflowID, topic string) (interface{}, bool) {
		return map[string]interface{}{}, true
	})
	hub.WorkflowActivated(wf)

	conn, closeSrv := dialWS(t, hub, "?flow=wf-live&topics=run-locations")
	defer closeSrv()
	defer conn.Close(websocket.StatusNormalClosure, "")
	_ = readMsg(t, conn) // manifest

	frame, _ := json.Marshal(map[string]string{"type": "subscribe", "topic": "run-locations"})
	if err := conn.Write(context.Background(), websocket.MessageText, frame); err != nil {
		t.Fatalf("subscribe write: %v", err)
	}
	_ = readMsg(t, conn) // topic-snapshot

	host.removeFlow("wf-live")
	hub.WorkflowStopped("wf-live")

	// The close frame arrives but the connection stays open and topic
	// updates keep flowing — stopped-workflow badge visibility.
	deadline := time.Now().Add(2 * time.Second)
	for {
		msg := readMsg(t, conn)
		if msg["type"] == "close" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never received close frame")
		}
	}
	hub.PublishTopic("wf-live", "run-locations", map[string]interface{}{"counts": map[string]int{"n1": 2}})
	msg := readMsg(t, conn)
	if msg["type"] != "topic-update" {
		t.Fatalf("post-undeploy frame=%v, want topic-update", msg)
	}
}

// TestLegacyClientUnchanged proves the legacy path is untouched: no
// topics param, unknown workflow → connection refused as before.
func TestLegacyClientUnchanged(t *testing.T) {
	host := newStubHost()
	hub := newHub(t, host)
	srv := httptest.NewServer(hub)
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?flow=nope"
	conn, _, err := websocket.Dial(context.Background(), url, nil)
	if err == nil {
		// The upgrade itself may succeed depending on where the refusal
		// happens; the socket must then be closed by the server promptly.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, readErr := conn.Read(ctx)
		if readErr == nil {
			t.Fatalf("legacy client to unknown workflow must be refused")
		}
	}
}
