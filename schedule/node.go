// Package schedule contains the RRULE schedule trigger node.
package schedule

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

// Type is the schedule node's palette/deploy type.
const Type = "schedule"

// PayloadTypeTimestamp is the schedule-specific timestamp spelling.
const PayloadTypeTimestamp = "timestamp"

//go:embed editor.html
var editorHTML string

// EditorHTML returns the embedded editor markup and help text.
func EditorHTML() string { return editorHTML }

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	config := new(ScheduleConfig)
	if err := nodebase.DecodeConfig(n, config); err != nil {
		return nil, err
	}
	return NewScheduleNode(n, config, e), nil
}

// init registers the schedule node with the core set.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: Descriptor(),
		Factory:    factory,
	})
}

// Descriptor returns the schedule node's palette metadata and schema.
func Descriptor() nodebase.NodeDescriptor {
	return nodebase.NodeDescriptor{
		Type:        Type,
		Name:        "Schedule",
		Description: "Fires messages on an RFC 5545 RRULE recurrence schedule",
		Icon:        "calendar-clock",
		Category:    "Triggers",
		Set:         "core",
		Schema:      schema,
		EditorHTML:  editorHTML,
	}
}

// schema is the JSON schema the editor serves for the schedule node.
var schema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"rrule": map[string]any{
			"type":        "string",
			"format":      "textarea",
			"title":       "Recurrence Rule",
			"description": "RFC 5545 RRULE, either bare/one-line (RRULE:FREQ=DAILY) or two-line DTSTART/RRULE form",
			"order":       10,
		},
		"timezone": map[string]any{
			"type":        "string",
			"title":       "Timezone",
			"description": "Empty = server local; otherwise an IANA timezone such as UTC or America/New_York. Floating DTSTART/UNTIL values use this zone; explicit Z/TZID forms keep their declared zone",
			"order":       20,
		},
		"payloadType": map[string]any{
			"type":  "string",
			"title": "Payload Type",
			"enum":  []string{PayloadTypeTimestamp, nodebase.ValueTypeDate, nodebase.ValueTypeJSON, nodebase.ValueTypeString, nodebase.ValueTypeNumber, nodebase.ValueTypeBoolean, nodebase.ValueTypeEnvironment},
			"options": []map[string]any{
				{"value": PayloadTypeTimestamp, "title": "timestamp", "description": "Current time in milliseconds"},
				{"value": nodebase.ValueTypeDate, "title": "date", "description": "Current time in milliseconds"},
				{"value": nodebase.ValueTypeJSON, "title": "json", "description": "Parse the payload field as JSON"},
				{"value": nodebase.ValueTypeString, "title": "string", "description": "Use the payload field as literal text"},
				{"value": nodebase.ValueTypeNumber, "title": "number", "description": "Parse the payload field as a number"},
				{"value": nodebase.ValueTypeBoolean, "title": "boolean", "description": "Parse the payload field as true or false"},
				{"value": nodebase.ValueTypeEnvironment, "title": "environment variable", "description": "Read the environment variable named by the payload field"},
			},
			"default": nodebase.ValueTypeDate,
			"order":   30,
		},
		"payload": map[string]any{
			"type":        "string",
			"format":      "textarea",
			"title":       "Payload",
			"description": "Data emitted as the message payload — interpreted per Payload Type (unused for timestamp/date)",
			"order":       40,
			"hideIf":      map[string]any{"payloadType": []string{PayloadTypeTimestamp, nodebase.ValueTypeDate}},
		},
		"topic": map[string]any{
			"type":        "string",
			"title":       "Topic",
			"description": "Optional topic stamped into the message metadata",
			"order":       50,
		},
	},
	"required": []string{"rrule"},
}

// ScheduleConfig holds the schedule node's durable configuration.
type ScheduleConfig struct {
	// RRule is an RFC 5545 recurrence rule. Accepted forms are a bare
	// FREQ rule, an RRULE:-prefixed rule, or DTSTART/RRULE on two lines.
	RRule string `json:"rrule"`
	// Timezone is empty for server-local time or an IANA timezone name.
	Timezone string `json:"timezone"`
	// PayloadType is timestamp, date, json, string, number, boolean, or
	// environment. Empty defaults to date.
	PayloadType string `json:"payloadType"`
	// Payload is interpreted according to PayloadType on every fire.
	Payload string `json:"payload"`
	// Topic is copied into message metadata on every fire.
	Topic string `json:"topic"`
}

// ScheduleNode is a trigger that arms exactly one in-memory timer for the
// next RRULE occurrence, emits, then re-arms. Per-run state lives in the
// host's node-state slot because executors may be rebuilt between
// deliveries: a rebuilt executor sees started=true and does not double-arm.
type ScheduleNode struct {
	*nodebase.BaseNode
	config     *ScheduleConfig
	host       nodebase.NodeHost
	workflowID string

	localState *scheduleState
	localOnce  sync.Once
	stateRef   atomic.Pointer[scheduleState]
	stopped    atomic.Bool
}

type scheduleState struct {
	mu         sync.Mutex
	started    bool
	stopped    bool
	generation uint64
	timer      *time.Timer
}

// NewScheduleNode creates a schedule node executor.
func NewScheduleNode(node nodestore.NodeInterface, config *ScheduleConfig, host nodebase.NodeHost) *ScheduleNode {
	if config == nil {
		config = &ScheduleConfig{}
	}
	return &ScheduleNode{
		BaseNode:   nodebase.NewBaseNode(node),
		config:     config,
		host:       host,
		workflowID: node.GetWorkflowID(),
	}
}

// Validate checks deploy-time configuration. Invalid RRULEs and timezones
// are deploy errors, while valid exhausted/future rules are accepted and
// remain dormant.
func (n *ScheduleNode) Validate() error {
	if err := n.BaseNode.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(n.config.RRule) == "" {
		return fmt.Errorf("rrule is required")
	}
	payloadType := normalizedPayloadType(n.config.PayloadType)
	if !validPayloadType(payloadType) {
		return fmt.Errorf("invalid payloadType %q: must be timestamp, date, json, string, number, boolean, or environment", n.config.PayloadType)
	}
	if err := validatePayloadValue(payloadType, n.config.Payload); err != nil {
		return err
	}
	_, err := nodebase.CompileRecurrence(n.config.RRule, n.config.Timezone, time.Now())
	return err
}

// Activate validates the recurrence and arms the first occurrence. It is
// idempotent for the lifetime of the workflow run through the host's
// per-node state slot.
func (n *ScheduleNode) Activate(ctx context.Context) error {
	if err := n.Validate(); err != nil {
		return err
	}
	recurrence, err := nodebase.CompileRecurrence(n.config.RRule, n.config.Timezone, time.Now())
	if err != nil {
		return err
	}
	state := n.schedule()
	if n.stopped.Load() {
		state.mu.Lock()
		state.stopped = true
		state.mu.Unlock()
		return nil
	}

	state.mu.Lock()
	if state.started {
		state.mu.Unlock()
		return nil
	}
	state.started = true
	stopped := state.stopped
	state.mu.Unlock()
	if stopped {
		return nil
	}

	n.arm(ctx, state, recurrence, time.Now())
	return nil
}

// Execute is intentionally inert-invalid: schedule is a source trigger and
// does not process wired input. Deployment calls Activate instead.
func (n *ScheduleNode) Execute(ctx context.Context, input nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	return nil, fmt.Errorf("schedule is a trigger node and does not process input")
}

// Stop cancels the pending timer. It is idempotent and never resolves the
// host state slot: the engine may hold its run lock while stopping nodes, so
// activation caches the state pointer on this executor shell instead.
func (n *ScheduleNode) Stop() error {
	n.stopped.Store(true)
	state := n.stateRef.Load()
	if state == nil {
		return nil
	}
	state.mu.Lock()
	state.stopped = true
	state.generation++
	if state.timer != nil {
		state.timer.Stop()
		state.timer = nil
	}
	state.mu.Unlock()
	return nil
}

// StopKey deduplicates rebuilt executors in the runner's stopper registry.
func (n *ScheduleNode) StopKey() string {
	return n.workflowID + "/" + n.GetID()
}

// schedule resolves and caches the per-run state. It is called from
// activation, never from Stop.
func (n *ScheduleNode) schedule() *scheduleState {
	if state := n.stateRef.Load(); state != nil {
		return state
	}
	var state *scheduleState
	if n.host == nil {
		n.localOnce.Do(func() { n.localState = &scheduleState{} })
		state = n.localState
	} else {
		state = n.host.GetOrCreateNodeState(n.workflowID, n.GetID(), func() any {
			return &scheduleState{}
		}).(*scheduleState)
	}
	n.stateRef.Store(state)
	return state
}

// arm computes the next occurrence strictly after `after` and installs the
// single pending timer. Exhausted rules simply leave timer nil (dormant —
// no ticker or polling goroutine). The state lock is held while AfterFunc is
// created and assigned, so a callback cannot observe a half-installed timer.
func (n *ScheduleNode) arm(ctx context.Context, state *scheduleState, recurrence *nodebase.Recurrence, after time.Time) {
	next, ok := recurrence.After(after)
	if !ok {
		state.mu.Lock()
		state.timer = nil
		state.mu.Unlock()
		return
	}
	delay := time.Until(next)
	if delay < 0 {
		delay = 0
	}

	state.mu.Lock()
	if state.stopped || ctx.Err() != nil {
		state.mu.Unlock()
		return
	}
	state.generation++
	generation := state.generation
	if state.timer != nil {
		state.timer.Stop()
	}
	state.timer = time.AfterFunc(delay, func() {
		n.timerFired(ctx, state, recurrence, next, generation)
	})
	state.mu.Unlock()
}

func (n *ScheduleNode) timerFired(ctx context.Context, state *scheduleState, recurrence *nodebase.Recurrence, occurrence time.Time, generation uint64) {
	state.mu.Lock()
	if state.stopped || state.generation != generation {
		state.mu.Unlock()
		return
	}
	state.timer = nil
	state.mu.Unlock()

	if ctx.Err() != nil || n.isStopped(state) {
		return
	}
	message := n.buildPayload(n.config.PayloadType, n.config.Payload)
	metadata := message.GetMetadata()
	metadata["scheduledAt"] = occurrence.Format(time.RFC3339)
	message.SetTimestamp(time.Now())
	_ = n.host.Emit(n.workflowID, n.GetID(), message, nil)

	if ctx.Err() == nil && !n.isStopped(state) {
		// Rearm from the actual fire time rather than catching up every
		// occurrence missed while the process/timer scheduler was late.
		n.arm(ctx, state, recurrence, time.Now())
	}
}

func (n *ScheduleNode) isStopped(state *scheduleState) bool {
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.stopped
}

// buildPayload materializes a fresh message for one fire. Timestamp/date are
// evaluated at fire time rather than deploy time.
func (n *ScheduleNode) buildPayload(payloadType, payload string) nodestore.MessageInterface {
	metadata := map[string]any{"origin": "schedule"}
	if n.config.Topic != "" {
		metadata["topic"] = n.config.Topic
	}
	message := nodestore.NewMessage().SetMetadata(metadata).SetTimestamp(time.Now())

	var data any
	switch normalizedPayloadType(payloadType) {
	case PayloadTypeTimestamp, nodebase.ValueTypeDate:
		data = float64(time.Now().UnixMilli())
	case nodebase.ValueTypeString:
		data = payload
	case nodebase.ValueTypeNumber:
		data, _ = strconv.ParseFloat(strings.TrimSpace(payload), 64)
	case nodebase.ValueTypeBoolean:
		data, _ = strconv.ParseBool(strings.TrimSpace(payload))
	case nodebase.ValueTypeEnvironment:
		data = os.Getenv(payload)
	default: // json
		if err := json.Unmarshal([]byte(payload), &data); err != nil {
			data = nil
		}
	}
	return message.SetPayload(data)
}

func normalizedPayloadType(payloadType string) string {
	if strings.TrimSpace(payloadType) == "" {
		return nodebase.ValueTypeDate
	}
	if payloadType == PayloadTypeTimestamp {
		return PayloadTypeTimestamp
	}
	return nodebase.NormalizeValueType(payloadType)
}

func validPayloadType(payloadType string) bool {
	switch payloadType {
	case PayloadTypeTimestamp, nodebase.ValueTypeDate, nodebase.ValueTypeJSON, nodebase.ValueTypeString, nodebase.ValueTypeNumber, nodebase.ValueTypeBoolean, nodebase.ValueTypeEnvironment:
		return true
	default:
		return false
	}
}

func validatePayloadValue(payloadType, payload string) error {
	trimmed := strings.TrimSpace(payload)
	switch payloadType {
	case nodebase.ValueTypeJSON:
		var value any
		if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
			return fmt.Errorf("payload is not valid JSON: %w", err)
		}
	case nodebase.ValueTypeNumber:
		if _, err := strconv.ParseFloat(trimmed, 64); err != nil {
			return fmt.Errorf("payload is not a valid number")
		}
	case nodebase.ValueTypeBoolean:
		if _, err := strconv.ParseBool(trimmed); err != nil {
			return fmt.Errorf("payload is not a valid boolean")
		}
	}
	return nil
}
