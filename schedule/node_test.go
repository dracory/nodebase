package schedule

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

type fakeHost struct {
	mu         sync.Mutex
	states     map[string]any
	stateCalls int
	emitted    []nodestore.MessageInterface
}

func newFakeHost() *fakeHost { return &fakeHost{states: map[string]any{}} }

func (h *fakeHost) Emit(wf, nodeID string, p nodestore.MessageInterface, ports []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.emitted = append(h.emitted, p)
	return nil
}
func (h *fakeHost) emittedCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.emitted)
}
func (h *fakeHost) emittedAt(i int) nodestore.MessageInterface {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.emitted[i]
}
func (h *fakeHost) EmitEvent(wf, nodeID, name, level, message string) {}
func (h *fakeHost) InjectMessage(wf, from string, p nodestore.MessageInterface) (string, chan nodestore.MessageInterface, error) {
	return "", nil, nil
}
func (h *fakeHost) ResolveResponse(id string, p nodestore.MessageInterface) error { return nil }
func (h *fakeHost) DiscardPending(id string)                                      {}
func (h *fakeHost) LookupNode(wf, nodeID string) (nodestore.NodeInterface, bool) {
	return nil, false
}
func (h *fakeHost) RunningFlow(wf string) (nodestore.WorkflowInterface, bool) { return nil, false }
func (h *fakeHost) RunContext(wf string) context.Context                      { return context.Background() }
func (h *fakeHost) GetOrCreateNodeState(wf, nodeID string, f func() any) any {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stateCalls++
	key := wf + "/" + nodeID
	if s, ok := h.states[key]; ok {
		return s
	}
	s := f()
	h.states[key] = s
	return s
}
func (h *fakeHost) stateCallCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stateCalls
}
func (h *fakeHost) ExecuteDownstream(ctx context.Context, wf, from string, w nodestore.WorkflowInterface, p nodestore.MessageInterface, ports []string) {
}
func (h *fakeHost) NodeEnv(wf, nodeID, name string) (any, bool)        { return nil, false }
func (h *fakeHost) ResolvedContextStore() nodebase.ContextStore        { return nil }
func (h *fakeHost) LoadTLSConfig(wf, ref string) (*tls.Config, error)  { return nil, nil }
func (h *fakeHost) FileRootPath() string                               { return "" }
func (h *fakeHost) ExecAllowed() bool                                  { return false }
func (h *fakeHost) SharedHTTPRouter() nodebase.HTTPRouter              { return nil }
func (h *fakeHost) HTTPAuthFunc() func(r *http.Request) (string, bool) { return nil }
func (h *fakeHost) QueueService() nodebase.QueueService                { return nil }

func newHostedNode(cfg *ScheduleConfig) (*ScheduleNode, *fakeHost) {
	host := newFakeHost()
	return NewScheduleNode(nodestore.NewNode("n", Type).SetWorkflowID("wf"), cfg, host), host
}

func waitForEmits(t *testing.T, h *fakeHost, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if h.emittedCount() >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d emissions (got %d)", n, h.emittedCount())
}

func secondlyRule(count int, delay time.Duration) string {
	start := time.Now().UTC().Add(delay).Truncate(time.Second)
	if !start.After(time.Now().UTC()) {
		start = start.Add(time.Second)
	}
	limit := ""
	if count > 0 {
		limit = fmt.Sprintf(";COUNT=%d", count)
	}
	return fmt.Sprintf("DTSTART:%sZ\nRRULE:FREQ=SECONDLY;INTERVAL=1%s", start.Format("20060102T150405"), limit)
}

func validConfig() *ScheduleConfig {
	return &ScheduleConfig{
		RRule:       secondlyRule(0, 1500*time.Millisecond),
		Timezone:    "UTC",
		PayloadType: nodebase.ValueTypeString,
		Payload:     "hello",
		Topic:       "scheduled-topic",
	}
}

func TestScheduleValidateRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name string
		cfg  *ScheduleConfig
	}{
		{"missing rrule", &ScheduleConfig{PayloadType: nodebase.ValueTypeString}},
		{"invalid rrule", &ScheduleConfig{RRule: "FREQ=NOPE", PayloadType: nodebase.ValueTypeString}},
		{"invalid timezone", &ScheduleConfig{RRule: "FREQ=DAILY", Timezone: "Not/AZone", PayloadType: nodebase.ValueTypeString}},
		{"invalid payload type", &ScheduleConfig{RRule: "FREQ=DAILY", PayloadType: "jsonata"}},
		{"invalid json payload", &ScheduleConfig{RRule: "FREQ=DAILY", PayloadType: nodebase.ValueTypeJSON, Payload: "{"}},
		{"invalid number payload", &ScheduleConfig{RRule: "FREQ=DAILY", PayloadType: nodebase.ValueTypeNumber, Payload: "not-a-number"}},
		{"invalid boolean payload", &ScheduleConfig{RRule: "FREQ=DAILY", PayloadType: nodebase.ValueTypeBoolean, Payload: "sometimes"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node, _ := newHostedNode(tt.cfg)
			if err := node.Validate(); err == nil {
				t.Fatal("Validate() error = nil, want error")
			}
			if err := node.Activate(context.Background()); err == nil {
				t.Fatal("Activate() error = nil, want deploy-time error")
			}
		})
	}
}

func TestScheduleFiresPayloadTopicAndRearms(t *testing.T) {
	node, host := newHostedNode(validConfig())
	defer node.Stop()
	if err := node.Activate(context.Background()); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}

	waitForEmits(t, host, 2)
	first := host.emittedAt(0)
	if first.GetPayload() != "hello" {
		t.Fatalf("payload = %#v, want hello", first.GetPayload())
	}
	metadata := first.GetMetadata()
	if metadata["topic"] != "scheduled-topic" {
		t.Fatalf("topic metadata = %#v, want scheduled-topic", metadata["topic"])
	}
	if metadata["origin"] != "schedule" {
		t.Fatalf("origin metadata = %#v, want schedule", metadata["origin"])
	}
	if _, ok := metadata["scheduledAt"].(string); !ok {
		t.Fatalf("scheduledAt metadata missing or not a string: %#v", metadata["scheduledAt"])
	}
}

func TestSchedulePayloadTypes(t *testing.T) {
	t.Setenv("SCHEDULE_TEST_ENV", "from-env")
	tests := []struct {
		name        string
		payloadType string
		payload     string
		want        any
	}{
		{"string", nodebase.ValueTypeString, "text", "text"},
		{"number", nodebase.ValueTypeNumber, "12.5", 12.5},
		{"boolean true", nodebase.ValueTypeBoolean, "true", true},
		{"boolean false", nodebase.ValueTypeBoolean, "false", false},
		{"json object", nodebase.ValueTypeJSON, `{"a":1}`, map[string]any{"a": float64(1)}},
		{"environment", nodebase.ValueTypeEnvironment, "SCHEDULE_TEST_ENV", "from-env"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			cfg.PayloadType = tt.payloadType
			cfg.Payload = tt.payload
			node, _ := newHostedNode(cfg)
			got := node.buildPayload(tt.payloadType, tt.payload).GetPayload()
			if fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", tt.want) {
				t.Fatalf("payload = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestScheduleRebuiltExecutorDoesNotDoubleArm(t *testing.T) {
	cfg := validConfig()
	cfg.RRule = secondlyRule(1, 2*time.Second)
	first, host := newHostedNode(cfg)
	defer first.Stop()
	if err := first.Activate(context.Background()); err != nil {
		t.Fatalf("first Activate() error = %v", err)
	}

	state, ok := host.states["wf/n"].(*scheduleState)
	if !ok {
		t.Fatalf("host state missing or wrong type: %#v", host.states["wf/n"])
	}
	state.mu.Lock()
	initialTimer := state.timer
	state.mu.Unlock()
	if initialTimer == nil {
		t.Fatal("schedule timer was not armed")
	}

	second := NewScheduleNode(nodestore.NewNode("n", Type).SetWorkflowID("wf"), cfg, host)
	defer second.Stop()
	if err := second.Activate(context.Background()); err != nil {
		t.Fatalf("rebuilt Activate() error = %v", err)
	}
	state.mu.Lock()
	if state.timer != initialTimer {
		state.mu.Unlock()
		t.Fatal("rebuilt executor re-armed the schedule timer")
	}
	state.mu.Unlock()
}

func TestScheduleStopCancelsPendingTimer(t *testing.T) {
	cfg := validConfig()
	cfg.RRule = secondlyRule(1, 1200*time.Millisecond)
	node, host := newHostedNode(cfg)
	if err := node.Activate(context.Background()); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	node.Stop()
	node.Stop()
	time.Sleep(1500 * time.Millisecond)
	if got := host.emittedCount(); got != 0 {
		t.Fatalf("emitted count after Stop() = %d, want 0", got)
	}
}

func TestScheduleExhaustedAndNotStartedRulesAreDormant(t *testing.T) {
	past := &ScheduleConfig{
		RRule:       "DTSTART:20200101T000000Z\nRRULE:FREQ=DAILY;COUNT=1",
		Timezone:    "UTC",
		PayloadType: nodebase.ValueTypeString,
	}
	node, host := newHostedNode(past)
	if err := node.Activate(context.Background()); err != nil {
		t.Fatalf("exhausted Activate() error = %v", err)
	}
	state := host.states["wf/n"].(*scheduleState)
	state.mu.Lock()
	exhaustedTimer := state.timer
	state.mu.Unlock()
	if exhaustedTimer != nil {
		t.Fatal("exhausted rule left a pending timer")
	}
	time.Sleep(100 * time.Millisecond)
	if got := host.emittedCount(); got != 0 {
		t.Fatalf("exhausted emitted count = %d, want 0", got)
	}
	node.Stop()

	future := validConfig()
	future.RRule = secondlyRule(1, 48*time.Hour)
	node, host = newHostedNode(future)
	defer node.Stop()
	if err := node.Activate(context.Background()); err != nil {
		t.Fatalf("future Activate() error = %v", err)
	}
	state = host.states["wf/n"].(*scheduleState)
	state.mu.Lock()
	futureTimer := state.timer
	state.mu.Unlock()
	if futureTimer == nil {
		t.Fatal("not-yet-started rule did not arm its single future timer")
	}
	time.Sleep(100 * time.Millisecond)
	if got := host.emittedCount(); got != 0 {
		t.Fatalf("not-yet-started emitted count = %d, want 0", got)
	}
}

func TestScheduleDescriptorSchemaAndEmbeddedEditorHelp(t *testing.T) {
	descriptor := Descriptor()
	if descriptor.Type != "schedule" || descriptor.Category != "Triggers" || descriptor.Name != "Schedule" || descriptor.Icon != "calendar" {
		t.Fatalf("unexpected descriptor: %#v", descriptor)
	}
	properties, ok := descriptor.Schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties missing: %#v", descriptor.Schema)
	}
	for _, field := range []string{"rrule", "timezone", "payloadType", "payload", "topic"} {
		if _, ok := properties[field]; !ok {
			t.Fatalf("schema field %q missing", field)
		}
	}
	help := EditorHTML()
	for _, want := range []string{"RRULE:FREQ=DAILY", "BYDAY=MO,TU,WE,TH,FR", "invalid values are deployment errors", "in-memory", "Exactly-at-start occurrences are exclusive"} {
		if !strings.Contains(help, want) {
			t.Fatalf("embedded editor help does not contain %q", want)
		}
	}
}

func TestScheduleStopDoesNotResolveHostState(t *testing.T) {
	node, host := newHostedNode(validConfig())
	if err := node.Stop(); err != nil {
		t.Fatalf("Stop() before activation error = %v", err)
	}
	if got := host.stateCallCount(); got != 0 {
		t.Fatalf("Stop() before activation resolved host state %d times, want 0", got)
	}
	if err := node.Activate(context.Background()); err != nil {
		t.Fatalf("Activate() after Stop() error = %v", err)
	}
	state := host.states["wf/n"].(*scheduleState)
	state.mu.Lock()
	if state.timer != nil {
		state.mu.Unlock()
		t.Fatal("Activate() after Stop() armed a timer")
	}
	state.mu.Unlock()

	active, activeHost := newHostedNode(validConfig())
	if err := active.Activate(context.Background()); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	resolutions := activeHost.stateCallCount()
	if resolutions == 0 {
		t.Fatal("Activate() did not resolve the per-run state")
	}
	if err := active.Stop(); err != nil {
		t.Fatalf("Stop() after activation error = %v", err)
	}
	if got := activeHost.stateCallCount(); got != resolutions {
		t.Fatalf("Stop() after activation re-resolved host state: before %d, after %d", resolutions, got)
	}
}
