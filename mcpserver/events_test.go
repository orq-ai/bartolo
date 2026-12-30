package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orq-ai/bartolo/cli"
)

const eventMeta = `"_meta":{"io.modelcontextprotocol/clientCapabilities":{},"io.modelcontextprotocol/clientInfo":{"name":"t","version":"0"},"io.modelcontextprotocol/protocolVersion":"2026-07-28"}`

// runEvent is an event type whose Poll replays a fixed batch and records the
// poll it was given.
func runEvent(seen *EventPoll) EventDef {
	return EventDef{
		Name:          "run.completed",
		Title:         "Run completed",
		Description:   "Fires when a run finishes.",
		Group:         "runs",
		InputSchema:   json.RawMessage(`{"type":"object","properties":{"project":{"type":"string"}},"additionalProperties":false}`),
		PayloadSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`),
		Poll: func(_ context.Context, poll *EventPoll) (*EventBatch, error) {
			if seen != nil {
				*seen = *poll
			}
			if poll.Cursor == "" {
				return &EventBatch{Cursor: "c1"}, nil
			}
			return &EventBatch{
				Events: []Event{{ID: "run_1", Timestamp: time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC), Data: map[string]any{"id": "run_1"}}},
				Cursor: "c2",
			}, nil
		},
	}
}

// eventServerFor serves info over Streamable HTTP the way `mcp --http` does.
func eventServerFor(t *testing.T, info serverInfo, opts httpServeOptions) *httptest.Server {
	t.Helper()
	if info.name == "" {
		info.name = "testapp"
	}
	if opts.authMode == "" {
		opts.authMode = authModeNone
	}
	handler, err := transportHandler(context.Background(), info, nil, opts)
	if err != nil {
		t.Fatalf("transportHandler: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

// rpcReply is one JSON-RPC response and the HTTP status it came with.
type rpcReply struct {
	status int
	result map[string]any
	err    map[string]any
}

func (r rpcReply) code() int {
	code, _ := r.err["code"].(float64)
	return int(code)
}

// eventRPC posts one 2026-07-28 request. name is the Mcp-Name header; pass
// "-" to send none.
func eventRPC(t *testing.T, url, method, params, name string, headers map[string]string) rpcReply {
	t.Helper()
	if params == "" {
		params = "{" + eventMeta + "}"
	}
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":%q,"params":%s}`, method, params)
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", method)
	if name != "-" {
		req.Header.Set("Mcp-Name", name)
	}
	for key, value := range headers {
		if value == "" {
			req.Header.Del(key)
		} else {
			req.Header.Set(key, value)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	// A reply is plain JSON or one SSE message.
	payload := data
	for _, line := range bytes.Split(data, []byte("\n")) {
		if rest, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
			payload = rest
		}
	}
	var msg struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil && resp.StatusCode < 400 {
		t.Fatalf("%s: reply is not JSON-RPC (HTTP %d): %s", method, resp.StatusCode, data)
	}
	return rpcReply{status: resp.StatusCode, result: msg.Result, err: msg.Error}
}

func pollParams(name, rest string) string {
	if rest != "" {
		rest += ","
	}
	return fmt.Sprintf(`{"name":%q,%s%s}`, name, rest, eventMeta)
}

func TestEventsExtensionIsDeclaredOnlyWithEventTypes(t *testing.T) {
	extensions := func(srv *httptest.Server) map[string]any {
		reply := eventRPC(t, srv.URL, "server/discover", "", "-", nil)
		caps, _ := reply.result["capabilities"].(map[string]any)
		ext, _ := caps["extensions"].(map[string]any)
		return ext
	}

	with := eventServerFor(t, serverInfo{events: []EventDef{runEvent(nil)}}, httpServeOptions{})
	settings, ok := extensions(with)[EventsExtension].(map[string]any)
	if !ok || len(settings) != 0 {
		t.Errorf("extensions = %v, want %s with an empty settings object", extensions(with), EventsExtension)
	}

	// Without event types the server offers nothing of the extension, and
	// says so the way the extension requires: Method not found.
	without := eventServerFor(t, serverInfo{}, httpServeOptions{})
	if ext := extensions(without); len(ext) != 0 {
		t.Errorf("a server without event types declared extensions: %v", ext)
	}
	for _, method := range []string{"events/list", "events/poll"} {
		reply := eventRPC(t, without.URL, method, pollParams("run.completed", ""), "run.completed", nil)
		if reply.code() != -32601 {
			t.Errorf("%s without event types: error = %v, want -32601", method, reply.err)
		}
	}
}

func TestEventsListDescribesEachType(t *testing.T) {
	ttl := 90 * time.Second
	srv := eventServerFor(t, serverInfo{events: []EventDef{runEvent(nil)}, settings: settings{listTTL: &ttl}, cacheScope: "private"}, httpServeOptions{})
	reply := eventRPC(t, srv.URL, "events/list", "", "-", nil)
	if reply.status != http.StatusOK || reply.err != nil {
		t.Fatalf("events/list: HTTP %d, error %v", reply.status, reply.err)
	}
	want := map[string]any{
		"name":          "run.completed",
		"title":         "Run completed",
		"description":   "Fires when a run finishes.",
		"delivery":      []any{"poll"},
		"inputSchema":   map[string]any{"type": "object", "properties": map[string]any{"project": map[string]any{"type": "string"}}, "additionalProperties": false},
		"payloadSchema": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
	}
	events, _ := reply.result["events"].([]any)
	if len(events) != 1 {
		t.Fatalf("events = %v, want one", reply.result["events"])
	}
	if got, _ := json.Marshal(events[0]); !jsonEqual(t, got, want) {
		t.Errorf("descriptor = %s", got)
	}
	if reply.result["resultType"] != "complete" || reply.result["ttlMs"] != float64(90000) || reply.result["cacheScope"] != "private" {
		t.Errorf("result = %v, want resultType complete with the list caching hints", reply.result)
	}
	if _, has := reply.result["nextCursor"]; has {
		t.Errorf("a single page must not carry nextCursor: %v", reply.result)
	}

	// No cursor was handed out, so none is valid.
	if reply := eventRPC(t, srv.URL, "events/list", `{"cursor":"x",`+eventMeta+`}`, "-", nil); reply.code() != -32602 {
		t.Errorf("events/list with a cursor: error = %v, want -32602", reply.err)
	}
}

func jsonEqual(t *testing.T, got []byte, want any) bool {
	t.Helper()
	var a, b any
	wantJSON, _ := json.Marshal(want)
	if json.Unmarshal(got, &a) != nil || json.Unmarshal(wantJSON, &b) != nil {
		return false
	}
	ga, _ := json.Marshal(a)
	gb, _ := json.Marshal(b)
	return bytes.Equal(ga, gb)
}

func TestEventsPollRoundTrip(t *testing.T) {
	var seen EventPoll
	srv := eventServerFor(t, serverInfo{events: []EventDef{runEvent(&seen)}}, httpServeOptions{})

	// A poll with no cursor starts from now: no events, and a position.
	first := eventRPC(t, srv.URL, "events/poll", pollParams("run.completed", `"arguments":{"project":"p1"},"cursor":null,"maxAgeMs":60000`), "run.completed", nil)
	if first.err != nil {
		t.Fatalf("first poll: %v", first.err)
	}
	if events, _ := first.result["events"].([]any); len(events) != 0 || first.result["cursor"] != "c1" {
		t.Errorf("first poll = %v, want no events and cursor c1", first.result)
	}
	if seen.Cursor != "" || seen.MaxAge != 0 || seen.MaxEvents != defaultMaxEvents || seen.Arguments["project"] != "p1" {
		t.Errorf("poll func saw %+v: want no cursor, no max age (it is ignored from now), the default cap and the arguments", seen)
	}

	second := eventRPC(t, srv.URL, "events/poll", pollParams("run.completed", `"cursor":"c1","maxAgeMs":60000,"maxEvents":5000`), "run.completed", nil)
	if second.err != nil {
		t.Fatalf("second poll: %v", second.err)
	}
	want := map[string]any{
		"resultType": "complete",
		"events": []any{map[string]any{
			"eventId":   "run_1",
			"name":      "run.completed",
			"timestamp": "2026-12-30T10:00:00Z",
			"data":      map[string]any{"id": "run_1"},
		}},
		"cursor":     "c2",
		"truncated":  false,
		"hasMore":    false,
		"nextPollMs": 30000,
	}
	delete(second.result, "_meta")
	if got, _ := json.Marshal(second.result); !jsonEqual(t, got, want) {
		t.Errorf("second poll = %s", got)
	}
	if seen.Cursor != "c1" || seen.MaxAge != time.Minute || seen.MaxEvents != maxMaxEvents || seen.Arguments == nil {
		t.Errorf("poll func saw %+v: want cursor c1, a one minute max age and the cap clamped to %d", seen, maxMaxEvents)
	}

	// maxAgeMs 0 means no replay, which a zero MaxAge (no bound) cannot say.
	if third := eventRPC(t, srv.URL, "events/poll", pollParams("run.completed", `"cursor":"c1","maxAgeMs":0`), "run.completed", nil); third.err != nil {
		t.Fatalf("third poll: %v", third.err)
	}
	if seen.MaxAge != time.Nanosecond {
		t.Errorf("maxAgeMs 0 reached the poll func as %v, want the smallest bound", seen.MaxAge)
	}
}

func TestEventsPollShapesTheBatch(t *testing.T) {
	batch := &EventBatch{}
	event := runEvent(nil)
	event.Poll = func(context.Context, *EventPoll) (*EventBatch, error) { return batch, nil }
	srv := eventServerFor(t, serverInfo{events: []EventDef{event}}, httpServeOptions{})
	poll := func() rpcReply {
		return eventRPC(t, srv.URL, "events/poll", pollParams("run.completed", `"cursor":"c"`), "run.completed", nil)
	}

	// An event type with no history answers cursor null; the interval is
	// floored so a server cannot ask for a tight loop.
	batch = &EventBatch{Truncated: true, HasMore: true, NextPoll: time.Millisecond}
	reply := poll()
	if cursor, has := reply.result["cursor"]; !has || cursor != nil {
		t.Errorf("cursor = %v (present %t), want an explicit null", cursor, has)
	}
	if reply.result["truncated"] != true || reply.result["hasMore"] != true || reply.result["nextPollMs"] != float64(1000) {
		t.Errorf("result = %v, want truncated, hasMore and a 1000 ms floor", reply.result)
	}

	// A batch the wire cannot carry is the event type's bug, not sent on.
	for name, broken := range map[string]*EventBatch{
		"no id":         {Events: []Event{{Data: map[string]any{}}}},
		"not an object": {Events: []Event{{ID: "1", Data: []string{"x"}}}},
		"nil payload":   {Events: []Event{{ID: "1"}}},
		"over the cap":  {Events: make([]Event, defaultMaxEvents+1)},
		"nil batch":     nil,
	} {
		batch = broken
		if reply := poll(); reply.code() != -32603 {
			t.Errorf("%s: error = %v, want -32603", name, reply.err)
		}
	}
}

func TestEventsPollErrors(t *testing.T) {
	failing := runEvent(nil)
	failing.Name = "failing"
	var fail error
	failing.Poll = func(context.Context, *EventPoll) (*EventBatch, error) {
		if fail == nil {
			panic("boom")
		}
		return nil, fail
	}
	srv := eventServerFor(t, serverInfo{events: []EventDef{runEvent(nil), failing}}, httpServeOptions{})

	requests := []struct {
		name, event, rest string
		code, status      int
	}{
		{"unknown event", "nope", "", EventNotFound, http.StatusOK},
		{"unknown argument", "run.completed", `"arguments":{"other":1}`, -32602, http.StatusBadRequest},
		{"wrong argument type", "run.completed", `"arguments":{"project":5}`, -32602, http.StatusBadRequest},
		{"arguments not an object", "run.completed", `"arguments":[1]`, -32602, http.StatusBadRequest},
		{"negative max age", "run.completed", `"maxAgeMs":-1`, -32602, http.StatusBadRequest},
		{"zero max events", "run.completed", `"maxEvents":0`, -32602, http.StatusBadRequest},
		{"fractional max events", "run.completed", `"maxEvents":1.5`, -32602, http.StatusBadRequest},
		{"oversized cursor", "run.completed", `"cursor":"` + strings.Repeat("x", maxEventCursorBytes+1) + `"`, -32602, http.StatusBadRequest},
	}
	for _, tc := range requests {
		reply := eventRPC(t, srv.URL, "events/poll", pollParams(tc.event, tc.rest), tc.event, nil)
		if reply.code() != tc.code || reply.status != tc.status {
			t.Errorf("%s: HTTP %d, error %v; want HTTP %d, code %d", tc.name, reply.status, reply.err, tc.status, tc.code)
		}
	}
	unknown := eventRPC(t, srv.URL, "events/poll", pollParams("nope", ""), "nope", nil)
	if data, _ := unknown.err["data"].(map[string]any); data["kind"] != "event" {
		t.Errorf("NotFound data = %v, want kind event", unknown.err["data"])
	}

	failures := []struct {
		name string
		err  error
		code int
	}{
		{"panic", nil, -32603},
		{"event error", &EventError{Code: EventForbidden, Message: "not yours", Data: map[string]any{"reason": "scope"}}, EventForbidden},
		{"wrapped event error", fmt.Errorf("wrapped: %w", &EventError{Code: EventUnsupported, Message: "no", Data: map[string]any{"feature": "x"}}), EventUnsupported},
		{"API 401", &cli.HTTPError{StatusCode: 401}, EventForbidden},
		{"API 403", &cli.HTTPError{StatusCode: 403}, EventForbidden},
		{"API 404", &cli.HTTPError{StatusCode: 404}, -32602},
		{"API 422", &cli.HTTPError{StatusCode: 422, Body: []byte(`{"error":"bad filter"}`)}, -32602},
		{"API 429", &cli.HTTPError{StatusCode: 429}, EventResourceExhausted},
		{"API 500", &cli.HTTPError{StatusCode: 500}, -32603},
		{"plain error", errors.New("dial tcp: refused"), -32603},
	}
	for _, tc := range failures {
		fail = tc.err
		reply := eventRPC(t, srv.URL, "events/poll", pollParams("failing", ""), "failing", nil)
		if reply.code() != tc.code {
			t.Errorf("%s: error = %v, want code %d", tc.name, reply.err, tc.code)
		}
	}
	fail = &cli.HTTPError{StatusCode: 429}
	limited := eventRPC(t, srv.URL, "events/poll", pollParams("failing", ""), "failing", nil)
	if data, _ := limited.err["data"].(map[string]any); data["limit"] != "upstream_rate_limit" {
		t.Errorf("ResourceExhausted data = %v, want the limit named", limited.err["data"])
	}
}

// The client must mirror params.name in Mcp-Name; a request that does not is
// rejected with HTTP 400 and HeaderMismatch before any poll runs.
func TestEventsPollChecksTheNameHeader(t *testing.T) {
	polled := 0
	event := runEvent(nil)
	event.Poll = func(context.Context, *EventPoll) (*EventBatch, error) {
		polled++
		return &EventBatch{Cursor: "c"}, nil
	}
	srv := eventServerFor(t, serverInfo{events: []EventDef{event}}, httpServeOptions{})

	for name, header := range map[string]string{
		"missing":        "-",
		"another event":  "run.started",
		"bad base64":     "=?base64?!!!?=",
		"base64, differ": "=?base64?cnVuLnN0YXJ0ZWQ=?=",
	} {
		reply := eventRPC(t, srv.URL, "events/poll", pollParams("run.completed", ""), header, nil)
		if reply.status != http.StatusBadRequest || reply.code() != mcp.CodeHeaderMismatch {
			t.Errorf("%s: HTTP %d, error %v; want HTTP 400 and code %d", name, reply.status, reply.err, mcp.CodeHeaderMismatch)
		}
	}
	if polled != 0 {
		t.Fatalf("a rejected request reached the poll func %d times", polled)
	}

	for name, header := range map[string]string{
		"plain":  "run.completed",
		"base64": "=?base64?cnVuLmNvbXBsZXRlZA==?=",
	} {
		if reply := eventRPC(t, srv.URL, "events/poll", pollParams("run.completed", ""), header, nil); reply.err != nil {
			t.Errorf("%s: %v", name, reply.err)
		}
	}
	if polled != 2 {
		t.Errorf("poll func ran %d times, want 2", polled)
	}

	// events/list has no name and needs no header.
	if reply := eventRPC(t, srv.URL, "events/list", "", "-", nil); reply.err != nil {
		t.Errorf("events/list without Mcp-Name: %v", reply.err)
	}
}

// The extension is defined for 2026-07-28 and later: an older client is told
// the method does not exist, on HTTP and in a session.
func TestEventsNeedTheStatelessProtocol(t *testing.T) {
	srv := eventServerFor(t, serverInfo{events: []EventDef{runEvent(nil)}}, httpServeOptions{})
	for _, method := range []string{"events/list", "events/poll"} {
		reply := eventRPC(t, srv.URL, method, `{"name":"run.completed"}`, "run.completed", map[string]string{"Mcp-Protocol-Version": "2025-11-25"})
		if reply.code() != -32601 {
			t.Errorf("%s on 2025-11-25: error = %v, want -32601", method, reply.err)
		}
	}
}

// A hosted server polls the API as the caller, and one trace spans the client,
// the server and the API, exactly as for a tool call.
func TestEventsPollCarriesCredentialAndTraceContext(t *testing.T) {
	const parent = "00-0af7651916cd43dd8448eb211c80319c-00f067aa0ba902b7-01"
	var authorization string
	var headers map[string]string
	event := runEvent(nil)
	event.Poll = func(ctx context.Context, _ *EventPoll) (*EventBatch, error) {
		authorization, _ = cli.RequestCredential(ctx)
		headers = cli.RequestHeaders(ctx)
		return &EventBatch{Cursor: "c"}, nil
	}
	srv := eventServerFor(t, serverInfo{events: []EventDef{event}, forwardCredentials: true}, httpServeOptions{authMode: authModeForward})

	reply := eventRPC(t, srv.URL, "events/poll", pollParams("run.completed", ""), "run.completed",
		map[string]string{"Authorization": "Bearer sk-alice", "traceparent": parent})
	if reply.err != nil {
		t.Fatalf("poll: %v", reply.err)
	}
	if authorization != "Bearer sk-alice" {
		t.Errorf("poll ran as %q, want the caller's credential", authorization)
	}
	if headers["traceparent"] != parent {
		t.Errorf("poll headers = %v, want the caller's traceparent", headers)
	}

	// Forward mode still requires a credential for events.
	polled := authorization
	authorization = "unset"
	unauthenticated := eventRPC(t, srv.URL, "events/poll", pollParams("run.completed", ""), "run.completed", nil)
	if unauthenticated.status != http.StatusUnauthorized || authorization != "unset" {
		t.Errorf("a poll without a credential ran (as %q after %q)", authorization, polled)
	}
	if unauthenticated.status != http.StatusUnauthorized {
		t.Errorf("events/list without a credential: HTTP %d, want 401", unauthenticated.status)
	}
}

func TestEventsOverStdioTransport(t *testing.T) {
	server, err := buildServer(serverInfo{name: "t", events: []EventDef{runEvent(nil)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	serverT, clientT := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil)
	if err := mcp.AddSendingCustomMethod[*pollEventsParams, *pollEventsResult](client, methodEventsPoll); err != nil {
		t.Fatal(err)
	}
	cs, err := client.Connect(context.Background(), clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	if _, ok := cs.InitializeResult().Capabilities.Extensions[EventsExtension]; !ok {
		t.Errorf("extensions = %v, want %s", cs.InitializeResult().Capabilities.Extensions, EventsExtension)
	}
	cursor := "c1"
	res, err := mcp.CallCustomMethod[*pollEventsParams, *pollEventsResult](context.Background(), cs, methodEventsPoll,
		&pollEventsParams{Name: "run.completed", Cursor: &cursor})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(res.Events) != 1 || res.Events[0].EventID != "run_1" || res.Cursor == nil || *res.Cursor != "c2" {
		t.Errorf("poll = %+v, want run_1 and cursor c2", res)
	}
}

func TestEventTypesAreValidated(t *testing.T) {
	valid := func() EventDef { return runEvent(nil) }
	cases := map[string]func(*EventDef){
		"name outside the grammar": func(d *EventDef) { d.Name = "run completed" },
		"no description":           func(d *EventDef) { d.Description = " " },
		"no poll func":             func(d *EventDef) { d.Poll = nil },
		"input schema not object":  func(d *EventDef) { d.InputSchema = json.RawMessage(`{"type":"string"}`) },
		"input schema not JSON":    func(d *EventDef) { d.InputSchema = json.RawMessage(`{`) },
		"payload schema not JSON":  func(d *EventDef) { d.PayloadSchema = json.RawMessage(`[`) },
		"header annotation": func(d *EventDef) {
			d.InputSchema = json.RawMessage(`{"type":"object","properties":{"region":{"type":"string","x-mcp-header":"Region"}}}`)
		},
	}
	for name, breakIt := range cases {
		def := valid()
		breakIt(&def)
		if _, err := buildServer(serverInfo{name: "t", events: []EventDef{def}}, nil); err == nil {
			t.Errorf("%s: buildServer accepted the event type", name)
		}
	}
	if _, err := buildServer(serverInfo{name: "t", events: []EventDef{valid(), valid()}}, nil); err == nil {
		t.Error("buildServer accepted two event types with one name")
	}

	// Schemas are optional: no arguments, any object payload.
	bare := EventDef{Name: "ping", Description: "Fires.", Poll: valid().Poll}
	event, err := newEventType(bare)
	if err != nil {
		t.Fatal(err)
	}
	if string(event.descriptor.InputSchema) != `{"type":"object"}` || string(event.descriptor.PayloadSchema) != `{"type":"object"}` {
		t.Errorf("default schemas = %s / %s", event.descriptor.InputSchema, event.descriptor.PayloadSchema)
	}
}

func TestEventCustomizations(t *testing.T) {
	poll := runEvent(nil).Poll
	generated := func() []EventDef {
		return []EventDef{
			{Name: "a", Description: "A.", Group: "one", Poll: poll},
			{Name: "b", Description: "B.", Group: "two", Poll: poll},
			{Name: "c", Description: "C.", Group: "two", Poll: poll},
		}
	}
	names := func(defs []EventDef) string {
		out := make([]string, len(defs))
		for i, d := range defs {
			out[i] = d.Name
		}
		return strings.Join(out, ",")
	}
	load := func(opts ...Option) ([]EventDef, error) {
		cfg := &config{}
		for _, o := range append([]Option{WithEvents(generated)}, opts...) {
			o(cfg)
		}
		return mergeConfig(cfg).loadEvents()
	}

	wrapped := 0
	defs, err := load(
		RemoveEvents("b", "missing"),
		PatchEvent("c", func(d *EventDef) { d.Name = "c2" }),
		AddEvents(EventDef{Name: "d", Description: "D.", Poll: poll}),
		WrapEvents(func(next EventPollFunc) EventPollFunc {
			return func(ctx context.Context, p *EventPoll) (*EventBatch, error) {
				wrapped++
				return next(ctx, p)
			}
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(defs); got != "a,c2,d" {
		t.Errorf("events = %s, want a,c2,d", got)
	}
	for _, d := range defs {
		if _, err := d.Poll(context.Background(), &EventPoll{}); err != nil {
			t.Fatal(err)
		}
	}
	if wrapped != 3 {
		t.Errorf("wrapper ran %d times, want once per event type", wrapped)
	}

	for name, opts := range map[string][]Option{
		"patch a missing event":   {PatchEvent("zzz", func(*EventDef) {})},
		"rename onto another":     {PatchEvent("a", func(d *EventDef) { d.Name = "b" })},
		"add an existing name":    {AddEvents(EventDef{Name: "a", Description: "A.", Poll: poll})},
		"add an invalid event":    {AddEvents(EventDef{Name: "x"})},
		"nil wrapper":             {WrapEvents(nil)},
		"wrapper returning a nil": {WrapEvents(func(EventPollFunc) EventPollFunc { return nil })},
	} {
		if _, err := load(opts...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}

	all := generated()
	for name, tc := range map[string]struct {
		filters filterOptions
		want    string
	}{
		"no filter":            {filterOptions{}, "a,b,c"},
		"by name":              {filterOptions{events: []string{"b", " c "}}, "b,c"},
		"by group":             {filterOptions{groups: []string{"two"}}, "b,c"},
		"name and group":       {filterOptions{events: []string{"a", "b"}, groups: []string{"two"}}, "b"},
		"read-only keeps all":  {filterOptions{readOnly: true}, "a,b,c"},
		"none":                 {filterOptions{noEvents: true}, ""},
		"tools narrow to none": {filterOptions{tools: []string{"echo"}}, ""},
		"tools plus events":    {filterOptions{tools: []string{"echo"}, events: []string{"a"}}, "a"},
	} {
		if got := names(selectEvents(all, tc.filters)); got != tc.want {
			t.Errorf("%s: events = %q, want %q", name, got, tc.want)
		}
	}
	cfg := &config{}
	if _, err := cfg.prepareEvents(filterOptions{noEvents: true, events: []string{"a"}}); err == nil {
		t.Error("--events with --no-events: no error")
	}
}

func TestEventsCommandPrintsTheManifest(t *testing.T) {
	t.Cleanup(ResetForTest)
	Use(AddEvents(EventDef{Name: "custom", Description: "Custom.", Group: "runs", Poll: runEvent(nil).Poll}))
	run := func(args ...string) []map[string]any {
		t.Helper()
		// A fresh command per run: cobra keeps flag values between runs.
		cmd := Command("testapp", "1.0.0", func() []ToolDef { return echoTools() },
			WithEvents(func() []EventDef { return []EventDef{runEvent(nil)} }))
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("mcp %s: %v", strings.Join(args, " "), err)
		}
		var manifest []map[string]any
		if err := json.Unmarshal(out.Bytes(), &manifest); err != nil {
			t.Fatalf("manifest is not a JSON array: %s", out.String())
		}
		return manifest
	}

	manifest := run("events")
	if len(manifest) != 2 || manifest[0]["name"] != "run.completed" || manifest[1]["name"] != "custom" {
		t.Fatalf("manifest = %v, want run.completed then custom", manifest)
	}
	if delivery, _ := manifest[0]["delivery"].([]any); len(delivery) != 1 || delivery[0] != "poll" {
		t.Errorf("delivery = %v, want [poll]", manifest[0]["delivery"])
	}
	if got := run("events", "--events", "custom"); len(got) != 1 || got[0]["name"] != "custom" {
		t.Errorf("--events custom = %v", got)
	}
	if got := run("events", "--no-events"); len(got) != 0 {
		t.Errorf("--no-events = %v, want none", got)
	}
}
