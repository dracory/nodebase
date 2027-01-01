package httptrigger

// Pack-local unit tests for the httpTrigger node — the request
// handler (method gate, body decode, param extraction, response
// correlation, 504 fallback) via httptest and a fake host.

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

// fakeHost returns a scripted injection channel.
type fakeHost struct {
	injected        nodestore.MessageInterface
	injectErr       error
	responseCh      chan nodestore.MessageInterface
	discarded       string
	sharedRouter    nodebase.HTTPRouter
	redactedCookies []string
}

func (h *fakeHost) Emit(wf, nodeID string, p nodestore.MessageInterface, ports []string) error {
	return nil
}
func (h *fakeHost) EmitEvent(wf, nodeID, name, level, message string) {}
func (h *fakeHost) InjectMessage(wf, from string, p nodestore.MessageInterface) (string, chan nodestore.MessageInterface, error) {
	if h.injectErr != nil {
		return "", nil, h.injectErr
	}
	h.injected = p
	return "req-1", h.responseCh, nil
}
func (h *fakeHost) ResolveResponse(id string, p nodestore.MessageInterface) error { return nil }
func (h *fakeHost) DiscardPending(id string)                                      { h.discarded = id }
func (h *fakeHost) LookupNode(wf, nodeID string) (nodestore.NodeInterface, bool) {
	return nil, false
}
func (h *fakeHost) RunningFlow(wf string) (nodestore.WorkflowInterface, bool) { return nil, false }
func (h *fakeHost) RunContext(wf string) context.Context                      { return context.Background() }
func (h *fakeHost) GetOrCreateNodeState(wf, nodeID string, f func() interface{}) interface{} {
	return f()
}
func (h *fakeHost) ExecuteDownstream(ctx context.Context, wf, from string, w nodestore.WorkflowInterface, p nodestore.MessageInterface, ports []string) {
}
func (h *fakeHost) NodeEnv(wf, nodeID, name string) (interface{}, bool) { return nil, false }
func (h *fakeHost) ResolvedContextStore() nodebase.ContextStore         { return nil }
func (h *fakeHost) LoadTLSConfig(wf, ref string) (*tls.Config, error)   { return nil, nil }
func (h *fakeHost) FileRootPath() string                                { return "" }
func (h *fakeHost) ExecAllowed() bool                                   { return false }
func (h *fakeHost) SharedHTTPRouter() nodebase.HTTPRouter               { return h.sharedRouter }
func (h *fakeHost) HTTPAuthFunc() func(r *http.Request) (string, bool)  { return nil }
func (h *fakeHost) QueueService() nodebase.QueueService                 { return nil }
func (h *fakeHost) RedactedHTTPRequestCookieNames() []string            { return h.redactedCookies }

func newNode(cfg *HTTPTriggerConfig, host *fakeHost) *HTTPTrigger {
	return NewHTTPTrigger(nodestore.NewNode("h1", "httpTrigger").SetWorkflowID("wf"), cfg, host)
}

func TestTriggerRoundTrip(t *testing.T) {
	host := &fakeHost{responseCh: make(chan nodestore.MessageInterface, 1)}
	n := newNode(&HTTPTriggerConfig{Method: http.MethodPost, Path: "/go/:id"}, host)
	n.params = []string{"id"}

	resp := nodestore.NewMessage().SetPayload("done").SetMetadata(map[string]interface{}{
		"statusCode":      201,
		"responseHeaders": map[string]string{"X-Custom": "v"},
	})
	host.responseCh <- resp

	req := httptest.NewRequest(http.MethodPost, "/go/7?q=1", bytes.NewReader([]byte(`{"k":2}`)))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	n.handleRequest(rec, req)

	if rec.Code != 201 {
		t.Fatalf("status wrong: %d", rec.Code)
	}
	if rec.Header().Get("X-Custom") != "v" {
		t.Fatal("response header not propagated")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("string response content type wrong: %q", ct)
	}
	if rec.Body.String() != "done" {
		t.Fatalf("body wrong: %q", rec.Body.String())
	}

	// Node-RED shape: POST payload is the decoded body; routing and
	// request-line context live on msg.req metadata.
	data := host.injected.GetPayload().(map[string]interface{})
	if data["k"] != float64(2) {
		t.Fatalf("injected payload wrong: %v", data)
	}
	reqMeta := host.injected.GetMetadata()["req"].(map[string]interface{})
	if reqMeta["method"] != http.MethodPost || reqMeta["params"].(map[string]string)["id"] != "7" {
		t.Fatalf("req metadata wrong: %v", reqMeta)
	}
	if host.injected.GetMetadata()["path"] != "/go/7" {
		t.Fatal("request metadata missing")
	}
}

func TestTriggerMethodGate(t *testing.T) {
	host := &fakeHost{responseCh: make(chan nodestore.MessageInterface, 1)}
	n := newNode(&HTTPTriggerConfig{Method: http.MethodPost, Path: "/x"}, host)
	rec := httptest.NewRecorder()
	n.handleRequest(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method should be 405: %d", rec.Code)
	}
}

func TestTriggerBadBody(t *testing.T) {
	host := &fakeHost{responseCh: make(chan nodestore.MessageInterface, 1)}
	n := newNode(&HTTPTriggerConfig{Method: http.MethodPost, Path: "/x"}, host)
	rec := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader([]byte("{bad json")))
	badReq.Header.Set("Content-Type", "application/json")
	n.handleRequest(rec, badReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json should be 400: %d", rec.Code)
	}
}

func TestTriggerResponseTimeout(t *testing.T) {
	host := &fakeHost{responseCh: make(chan nodestore.MessageInterface)} // never answers
	n := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/x", ResponseTimeout: 0.02}, host)
	rec := httptest.NewRecorder()
	n.handleRequest(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("missing response should be 504: %d", rec.Code)
	}
	if host.discarded != "req-1" {
		t.Fatal("pending not discarded on timeout")
	}
}

func TestListenerSchemaOptionsExplainChoices(t *testing.T) {
	props := schema["properties"].(map[string]interface{})
	listener := props["listener"].(map[string]interface{})
	options, ok := listener["options"].([]map[string]interface{})
	if !ok || len(options) != 2 {
		t.Fatalf("listener schema should expose two rich options, got %#v", listener["options"])
	}
	if options[0]["value"] != "own" || options[0]["description"] == "" {
		t.Fatalf("own option should have an explanation: %#v", options[0])
	}
	if options[1]["value"] != "main" || options[1]["description"] == "" {
		t.Fatalf("main option should have an explanation: %#v", options[1])
	}

	port := props["port"].(map[string]interface{})
	showIf, ok := port["showIf"].(map[string]interface{})
	if !ok || showIf["listener"] != "own" {
		t.Fatalf("port should only show for the own listener: %#v", port["showIf"])
	}
}

func TestTriggerValidate(t *testing.T) {
	host := &fakeHost{}
	n := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/x"}, host)
	if err := n.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	// empty path fails
	if err := newNode(&HTTPTriggerConfig{Method: http.MethodGet}, host).Validate(); err == nil {
		t.Fatal("missing path should fail")
	}
	if err := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/x", Listener: "bogus"}, host).Validate(); err == nil {
		t.Fatal("bad listener should fail")
	}
	// duplicate path params produce an invalid mux pattern
	if err := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/u/:id/:id"}, host).Validate(); err == nil {
		t.Fatal("duplicate params should fail")
	}
	// empty method defaults to GET
	m := newNode(&HTTPTriggerConfig{Path: "/x"}, host)
	if err := m.Validate(); err != nil || m.config.Method != "GET" {
		t.Fatal("method should default to GET")
	}
}

// immediatePublishRouter models the host contract honestly: Handle makes
// the route live before it returns. It serves one request immediately so
// regressions in registration ordering are detected by the race detector
// and by missing route params.
type immediatePublishRouter struct {
	mux       *http.ServeMux
	published chan struct{}
}

func (r *immediatePublishRouter) Handle(pattern string, handler http.Handler) error {
	r.mux.Handle(pattern, handler)
	go func() {
		defer close(r.published)
		req := httptest.NewRequest(http.MethodGet, "/shared/42", nil)
		r.mux.ServeHTTP(httptest.NewRecorder(), req)
	}()
	return nil
}

func (r *immediatePublishRouter) Unregister(pattern string) {}

func TestSharedRouteParamsVisibleWhenHandlePublishesImmediately(t *testing.T) {
	router := &immediatePublishRouter{mux: http.NewServeMux(), published: make(chan struct{})}
	host := &fakeHost{responseCh: make(chan nodestore.MessageInterface, 1), sharedRouter: router}
	host.responseCh <- nodestore.NewMessage().SetPayload("ok")
	n := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/shared/:id", Listener: "main"}, host)

	if _, err := n.Execute(context.Background(), nil); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	select {
	case <-router.published:
	case <-time.After(time.Second):
		t.Fatal("published request did not complete")
	}
	reqMeta := host.injected.GetMetadata()["req"].(map[string]interface{})
	if got := reqMeta["params"].(map[string]string)["id"]; got != "42" {
		t.Fatalf("route param id = %q, want 42", got)
	}
}

func TestTriggerRoutePattern(t *testing.T) {
	n := newNode(&HTTPTriggerConfig{Path: "u/:id"}, &fakeHost{})
	pat, params := n.routePattern()
	if pat != "/u/{id}" || len(params) != 1 || params[0] != "id" {
		t.Fatalf("pattern wrong: %q %v", pat, params)
	}
}

func TestTriggerStopIdempotent(t *testing.T) {
	n := newNode(&HTTPTriggerConfig{}, &fakeHost{})
	if err := n.Stop(); err != nil {
		t.Fatalf("stop without server should be nil: %v", err)
	}
}

func TestTriggerBodyParsing(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        string
		want        interface{}
	}{
		{"json", "application/json", `{"k":2}`, map[string]interface{}{"k": float64(2)}},
		{"json vendor suffix", "application/vnd.api+json", `[1,2]`, []interface{}{float64(1), float64(2)}},
		{"form", "application/x-www-form-urlencoded", "a=1&b=x&b=y", map[string]interface{}{"a": "1", "b": []string{"x", "y"}}},
		{"text", "text/plain; charset=utf-8", "hello", "hello"},
		{"binary", "application/octet-stream", "\x01\x02", []byte{1, 2}},
		{"no content type", "", "raw", "raw"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := &fakeHost{responseCh: make(chan nodestore.MessageInterface, 1)}
			n := newNode(&HTTPTriggerConfig{Method: http.MethodPost, Path: "/x"}, host)
			host.responseCh <- nodestore.NewMessage().SetPayload("ok")

			req := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader([]byte(tc.body)))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			rec := httptest.NewRecorder()
			n.handleRequest(rec, req)

			if rec.Code != 200 {
				t.Fatalf("status wrong: %d", rec.Code)
			}
			got := host.injected.GetPayload()
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("body wrong: %#v want %#v", got, tc.want)
			}
		})
	}
}

func TestTriggerMethodsPutOptions(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodOptions, http.MethodPatch, http.MethodHead, http.MethodDelete} {
		host := &fakeHost{responseCh: make(chan nodestore.MessageInterface, 1)}
		n := newNode(&HTTPTriggerConfig{Method: method, Path: "/x"}, host)
		host.responseCh <- nodestore.NewMessage().SetPayload("ok")
		rec := httptest.NewRecorder()
		n.handleRequest(rec, httptest.NewRequest(method, "/x", nil))
		if rec.Code != 200 {
			t.Fatalf("%s rejected: %d", method, rec.Code)
		}
	}
}

func TestTriggerLowercaseMethod(t *testing.T) {
	n := newNode(&HTTPTriggerConfig{Method: "post", Path: "/x"}, &fakeHost{})
	if err := n.Validate(); err != nil {
		t.Fatalf("lowercase method rejected: %v", err)
	}
	if n.config.Method != http.MethodPost {
		t.Fatalf("method not normalized: %q", n.config.Method)
	}
}

func TestTriggerInvalidMethod(t *testing.T) {
	n := newNode(&HTTPTriggerConfig{Method: "FROBNICATE", Path: "/x"}, &fakeHost{})
	if err := n.Validate(); err == nil {
		t.Fatal("bogus method should fail validation")
	}
}

func TestTriggerReqMetadata(t *testing.T) {
	host := &fakeHost{responseCh: make(chan nodestore.MessageInterface, 1)}
	n := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/x"}, host)
	host.responseCh <- nodestore.NewMessage().SetPayload("ok")

	req := httptest.NewRequest(http.MethodGet, "/x?a=1&a=2&b=x", nil)
	req.Header.Set("X-Trace", "abc")
	req.AddCookie(&http.Cookie{Name: "sid", Value: "s3cret"})
	rec := httptest.NewRecorder()
	n.handleRequest(rec, req)

	reqMeta, ok := host.injected.GetMetadata()["req"].(map[string]interface{})
	if !ok {
		t.Fatalf("req metadata missing: %v", host.injected.GetMetadata())
	}
	if reqMeta["headers"].(map[string]interface{})["x-trace"] != "abc" {
		t.Fatalf("headers not surfaced in Node-RED shape: %v", reqMeta["headers"])
	}
	if reqMeta["cookies"].(map[string]string)["sid"] != "s3cret" {
		t.Fatalf("cookies not surfaced: %v", reqMeta["cookies"])
	}
	if reqMeta["method"] != http.MethodGet || reqMeta["path"] != "/x" {
		t.Fatalf("req fields wrong: %v", reqMeta)
	}
	query := reqMeta["query"].(map[string]interface{})
	if query["b"] != "x" || !reflect.DeepEqual(query["a"], []string{"1", "2"}) {
		t.Fatalf("query not flattened in Node-RED shape: %v", query)
	}
	if !reflect.DeepEqual(host.injected.GetPayload(), query) {
		t.Fatalf("GET payload should be the query object: %#v", host.injected.GetPayload())
	}
}

func TestTriggerRedactsConfiguredCookies(t *testing.T) {
	host := &fakeHost{
		responseCh:      make(chan nodestore.MessageInterface, 1),
		redactedCookies: []string{"noderun_session_abc"},
	}
	n := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/x"}, host)
	host.responseCh <- nodestore.NewMessage().SetPayload("ok")

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Cookie", "noderun_session_abc=admin-secret; sid=s3cret; noderun_session_abc_extra=kept")
	rec := httptest.NewRecorder()
	n.handleRequest(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status wrong: %d", rec.Code)
	}
	metadata := host.injected.GetMetadata()
	reqMeta := metadata["req"].(map[string]interface{})
	if got := reqMeta["headers"].(map[string]interface{})["cookie"]; got != "sid=s3cret; noderun_session_abc_extra=kept" {
		t.Fatalf("flattened cookie header wrong: %#v", got)
	}
	cookies := reqMeta["cookies"].(map[string]string)
	if _, leaked := cookies["noderun_session_abc"]; leaked {
		t.Fatalf("redacted cookie leaked in req.cookies: %v", cookies)
	}
	if cookies["sid"] != "s3cret" || cookies["noderun_session_abc_extra"] != "kept" {
		t.Fatalf("unrelated cookies not preserved: %v", cookies)
	}
	rawHeaders := metadata["headers"].(http.Header)
	if got := rawHeaders.Get("Cookie"); got != "sid=s3cret; noderun_session_abc_extra=kept" {
		t.Fatalf("raw cookie header wrong: %q", got)
	}
}

func TestTriggerRedactingOnlyCookieOmitsCookieHeader(t *testing.T) {
	host := &fakeHost{
		responseCh:      make(chan nodestore.MessageInterface, 1),
		redactedCookies: []string{"noderun_session_abc"},
	}
	n := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/x"}, host)
	host.responseCh <- nodestore.NewMessage().SetPayload("ok")

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Cookie", "noderun_session_abc=admin-secret")
	rec := httptest.NewRecorder()
	n.handleRequest(rec, req)

	metadata := host.injected.GetMetadata()
	reqMeta := metadata["req"].(map[string]interface{})
	if _, present := reqMeta["headers"].(map[string]interface{})["cookie"]; present {
		t.Fatalf("cookie header should be omitted after redaction: %v", reqMeta["headers"])
	}
	if cookies := reqMeta["cookies"].(map[string]string); len(cookies) != 0 {
		t.Fatalf("cookies should be empty after redaction: %v", cookies)
	}
	if got := metadata["headers"].(http.Header).Get("Cookie"); got != "" {
		t.Fatalf("raw cookie header should be empty after redaction, got %q", got)
	}
}

func TestTriggerSwaggerCorsTolerated(t *testing.T) {
	node := nodestore.NewNode("h1", "httpTrigger").SetWorkflowID("wf")
	node.GetData()["method"] = "put"
	node.GetData()["path"] = "/x"
	node.GetData()["swaggerDoc"] = map[string]interface{}{"openapi": "3.0.0"}
	node.GetData()["cors"] = true
	if _, err := factory(node, &fakeHost{}); err != nil {
		t.Fatalf("Node-RED export fields rejected: %v", err)
	}
}

func TestTriggerBinaryResponse(t *testing.T) {
	host := &fakeHost{responseCh: make(chan nodestore.MessageInterface, 1)}
	n := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/x"}, host)
	original := []byte{0, 1, 2, 0xff, 'P', 'D', 'F'}
	host.responseCh <- nodestore.NewMessage().SetPayload(original)
	rec := httptest.NewRecorder()
	n.handleRequest(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("binary response content type wrong: %q", ct)
	}
	if !bytes.Equal(rec.Body.Bytes(), original) {
		t.Fatalf("binary response = %v, want original bytes %v", rec.Body.Bytes(), original)
	}
}

func TestTriggerJSONResponse(t *testing.T) {
	host := &fakeHost{responseCh: make(chan nodestore.MessageInterface, 1)}
	n := newNode(&HTTPTriggerConfig{Method: http.MethodGet, Path: "/x"}, host)
	host.responseCh <- nodestore.NewMessage().SetPayload(map[string]interface{}{"ok": true})
	rec := httptest.NewRecorder()
	n.handleRequest(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("json response content type wrong: %q", ct)
	}
	var body map[string]interface{}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil || body["ok"] != true {
		t.Fatalf("json response wrong: %v", rec.Body.String())
	}
	_ = time.Now()
}
