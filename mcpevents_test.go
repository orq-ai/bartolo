package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
)

// eventsSpec is a list operation with one x-bartolo-events entry. events is
// the YAML of that extension, indented under the operation.
func eventsSpec(events string) string {
	return `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /projects/{project_id}/runs:
    get:
      operationId: ListRuns
      summary: List runs
      tags: [Runs]
      parameters:
        - {name: project_id, in: path, required: true, schema: {type: string}}
        - {name: status, in: query, schema: {type: string, enum: [queued, done, failed]}, x-bartolo-mcp-header: Run-Status}
        - {name: sort, in: query, schema: {type: string}}
        - {name: order, in: query, schema: {type: string}}
        - {name: limit, in: query, schema: {type: integer}}
        - {name: page, in: query, schema: {type: integer}}
      x-bartolo-events:
` + events + `
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  data:
                    type: array
                    items:
                      type: object
                      description: One run.
                      properties:
                        id: {type: string}
                        status: {type: string}
                        created_at: {type: string, format: date-time}
                        owner: {type: object, properties: {email: {type: string}}}
                  has_more: {type: boolean}
`
}

const runCreatedEvent = `
        - name: run.created
          title: Run created
          description: Fires when a run is created in the project.
          arguments: [status]
          params: {sort: created_at, order: desc}
          limit_param: limit
          page_size: 25
          timestamp: created_at
          fields: [id, status, created_at]
          interval_seconds: 20
`

func TestEventsFromAListOperation(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, eventsSpec(runCreatedEvent)))
	op := findOp(api, "/projects/{project_id}/runs", "get")
	if len(op.Events) != 1 {
		t.Fatalf("events = %d, want 1", len(op.Events))
	}
	event := op.Events[0]

	if event.Name != "run.created" || event.Title != "Run created" || event.LimitFlag != "limit" || event.PageSize != 25 ||
		event.Timestamp != "created_at" || event.IntervalSeconds != 20 || strings.Join(event.ID, ",") != "id" {
		t.Errorf("event = %+v", event)
	}
	var routes []string
	for _, r := range event.Routes {
		routes = append(routes, fmt.Sprintf("%s/%s/%t", r.Prop, r.In, r.Required))
	}
	if got := strings.Join(routes, " "); got != "project_id/path/true status/query/false" {
		t.Errorf("routes = %s, want the required path parameter and the one named argument", got)
	}
	var params []string
	for _, p := range event.Params {
		params = append(params, p.Flag+"="+p.Value)
	}
	if got := strings.Join(params, " "); got != `order="desc" sort="created_at"` {
		t.Errorf("fixed params = %s", got)
	}

	// The arguments are the routed parameters only: never the paging or
	// fixed ones, and never a header annotation the server cannot check.
	input := schemaOf(t, event.InputSchema)
	properties, _ := input["properties"].(map[string]any)
	if len(properties) != 2 || properties["project_id"] == nil || properties["status"] == nil {
		t.Errorf("input properties = %v, want project_id and status", properties)
	}
	if got := toStringSlice(input["required"]); len(got) != 1 || got[0] != "project_id" {
		t.Errorf("required = %v, want project_id", got)
	}
	if strings.Contains(event.InputSchema, "x-mcp-header") {
		t.Errorf("the input schema kept x-mcp-header: %s", event.InputSchema)
	}
	if !strings.Contains(op.MCP.InputSchema, "x-mcp-header") {
		t.Errorf("the tool's own input schema must keep its header annotation: %s", op.MCP.InputSchema)
	}

	// The payload is one item of the list, projected to the named fields.
	payload := schemaOf(t, event.PayloadSchema)
	fields, _ := payload["properties"].(map[string]any)
	if len(fields) != 3 || fields["id"] == nil || fields["status"] == nil || fields["created_at"] == nil {
		t.Errorf("payload properties = %v, want id, status and created_at", fields)
	}
	if payload["type"] != "object" {
		t.Errorf("payload type = %v, want object", payload["type"])
	}

	if !api.HasMCPEvents() || !api.MCPNeedsTime() {
		t.Errorf("HasMCPEvents = %t, MCPNeedsTime = %t; want both", api.HasMCPEvents(), api.MCPNeedsTime())
	}
	if opts := strings.Join(api.MCPServerOptions(), "\n"); !strings.Contains(opts, "mcpserver.WithEvents(mcpEvents)") {
		t.Errorf("server options = %s, want WithEvents", opts)
	}
}

func TestEventsDefaults(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, eventsSpec(`
        name: run.created
        description: Fires when a run is created.
`)))
	event := findOp(api, "/projects/{project_id}/runs", "get").Events[0]
	if len(event.Routes) != 1 || event.Routes[0].Prop != "project_id" {
		t.Errorf("routes = %+v, want only the required parameter", event.Routes)
	}
	if event.LimitFlag != "" || len(event.Params) != 0 || strings.Join(event.ID, ",") != "id" || len(event.Fields) != 0 {
		t.Errorf("event = %+v, want no limit, no fixed params, the id field and no projection", event)
	}
	// With no projection the payload is the whole item.
	fields, _ := schemaOf(t, event.PayloadSchema)["properties"].(map[string]any)
	if len(fields) != 4 {
		t.Errorf("payload properties = %v, want every field of the item", fields)
	}
	if api.MCPNeedsTime() {
		t.Error("an event type without an interval must not import time")
	}
}

// A server with no tools still serves its event types.
func TestEventsAloneEmitTheMCPSurface(t *testing.T) {
	spec := strings.Replace(eventsSpec(runCreatedEvent), "      x-bartolo-events:", "      x-bartolo-mcp-ignore: true\n      x-bartolo-events:", 1)
	api := mustProcessAPI(t, "example", loadTestSpec(t, spec))
	if len(api.includedMCPOperations()) != 0 {
		t.Fatalf("the operation should be hidden from the tool list")
	}
	if !api.HasMCPTools() || !api.HasMCPEvents() {
		t.Errorf("HasMCPTools = %t, HasMCPEvents = %t; want the mcp command registered for the event type", api.HasMCPTools(), api.HasMCPEvents())
	}
}

// processFailure returns the error a spec fails generation with, or nil.
func processFailure(doc *openapi3.T) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err, _ = r.(error)
			if err == nil {
				err = fmt.Errorf("%v", r)
			}
		}
	}()
	_, err = ProcessAPI("example", doc, nil)
	return err
}

func TestEventsMistakesFailGeneration(t *testing.T) {
	entry := func(extra string) string {
		return "\n        name: run.created\n        description: Fires when a run is created.\n" + extra
	}
	cases := []struct{ name, events, want string }{
		{"unknown setting", entry("        polling: fast\n"), `unknown field "polling"`},
		{"no name", "\n        description: Fires.\n", "name must match"},
		{"name outside the grammar", "\n        name: run created\n        description: Fires.\n", "name must match"},
		{"no description", "\n        name: run.created\n", "a description is required"},
		{"unknown argument", entry("        arguments: [state]\n"), `arguments names "state"`},
		{"required parameter as argument", entry("        arguments: [project_id]\n"), `arguments names "project_id"`},
		{"unknown fixed param", entry("        params: {direction: desc}\n"), `params names "direction"`},
		{"fixed and argument", entry("        arguments: [sort]\n        params: {sort: created_at}\n"), `arguments names "sort"`},
		{"fixed param not a scalar", entry("        params: {sort: [a, b]}\n"), "a fixed parameter is a string, a number or a boolean"},
		{"unknown limit param", entry("        limit_param: per_page\n"), `limit_param names "per_page"`},
		{"page size without limit", entry("        page_size: 10\n"), "page_size needs limit_param"},
		{"items not an array", entry("        items: has_more\n"), `items names "has_more"`},
		{"unknown id", entry("        id: uuid\n"), `id names "uuid"`},
		{"unknown timestamp", entry("        timestamp: createdAt\n"), `timestamp names "createdAt"`},
		{"unknown field", entry("        fields: [id, state]\n"), `fields names "state"`},
		{"nested field", entry("        fields: [owner.email]\n"), `fields names "owner.email"`},
		{"same name twice", "\n        - {name: a, description: A.}\n        - {name: a, description: Again.}\n", `event "a" is declared on`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := processFailure(loadTestSpec(t, eventsSpec(tc.events)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
			if !strings.Contains(err.Error(), "x-bartolo-events") {
				t.Errorf("error = %v, want it to name the extension", err)
			}
		})
	}

	t.Run("not a GET", func(t *testing.T) {
		spec := strings.Replace(eventsSpec(runCreatedEvent), "    get:", "    post:", 1)
		err := processFailure(loadTestSpec(t, spec))
		if err == nil || !strings.Contains(err.Error(), "needs a GET operation") {
			t.Fatalf("error = %v, want one about needing a GET operation", err)
		}
	})
}

func TestEventPayloadSchemaShapes(t *testing.T) {
	payload := func(t *testing.T, output string, wrap bool, event *MCPEvent) string {
		t.Helper()
		if len(event.ID) == 0 {
			event.ID = []string{"id"}
		}
		schema, err := eventPayloadSchema(&MCPTool{OutputSchema: output, WrapResult: wrap}, event)
		if err != nil {
			t.Fatalf("eventPayloadSchema: %v", err)
		}
		return schema
	}
	// Written with sorted keys, the way the generator emits compact JSON.
	item := `{"properties":{"at":{"type":"string"},"id":{"type":"string"}},"type":"object"}`

	if got := payload(t, "", false, &MCPEvent{}); got != `{"type":"object"}` {
		t.Errorf("no output schema: %s", got)
	}
	// A bare array response is wrapped as {"result": [...]} for the tool, and
	// may be nullable there.
	wrapped := `{"type":"object","properties":{"result":{"type":["array","null"],"items":` + item + `}}}`
	if got := payload(t, wrapped, true, &MCPEvent{}); got != item {
		t.Errorf("wrapped array: %s", got)
	}
	nested := `{"type":"object","properties":{"page":{"type":"object","properties":{"rows":{"type":"array","items":` + item + `}}}}}`
	if got := payload(t, nested, false, &MCPEvent{Items: "page.rows", Timestamp: "at"}); got != item {
		t.Errorf("items at a dotted path: %s", got)
	}
	only := `{"type":"object","properties":{"runs":{"type":"array","items":` + item + `},"total":{"type":"integer"}}}`
	if got := payload(t, only, false, &MCPEvent{}); got != item {
		t.Errorf("the only array of the response: %s", got)
	}
	scalars := `{"type":"object","properties":{"data":{"type":"array","items":{"type":"string"}}}}`
	if got := payload(t, scalars, false, &MCPEvent{}); got != `{"properties":{"value":{"type":"string"}},"type":"object"}` {
		t.Errorf("a list of scalars: %s", got)
	}
	// Nothing to check field names against: any object, and no error.
	opaque := `{"type":"object","properties":{"data":{"type":"array","items":{"type":"object"}}}}`
	if got := payload(t, opaque, false, &MCPEvent{ID: []string{"whatever"}, Fields: []string{"x"}}); got != `{"type":"object"}` {
		t.Errorf("items without listed properties: %s", got)
	}
	noArray := `{"type":"object","properties":{"name":{"type":"string"}}}`
	if got := payload(t, noArray, false, &MCPEvent{}); got != `{"type":"object"}` {
		t.Errorf("a response with no array: %s", got)
	}
}

// eventsUpstream is the API a generated server polls: a list of runs, newest
// first, that records the requests it gets.
type eventsUpstream struct {
	mu      sync.Mutex
	runs    []map[string]any
	queries []string
	auth    []string
}

func (u *eventsUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.queries = append(u.queries, r.URL.Path+"?"+r.URL.Query().Encode())
	u.auth = append(u.auth, r.Header.Get("Authorization"))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": u.runs, "has_more": false})
}

func (u *eventsUpstream) add(id string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	run := map[string]any{"id": id, "status": "done", "created_at": time.Now().UTC().Format(time.RFC3339Nano), "owner": map[string]any{"email": "a@example.com"}}
	u.runs = append([]map[string]any{run}, u.runs...)
}

// TestGeneratedServerPollsEvents generates, builds and runs a server from a
// spec with x-bartolo-events, then subscribes the way a client's SDK would:
// events/list, a first poll that starts from now, and a poll that reports the
// run created in between.
func TestGeneratedServerPollsEvents(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping binary build in -short mode")
	}
	repoRoot, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}

	upstream := &eventsUpstream{}
	upstream.add("run_1")
	api := httptest.NewServer(upstream)
	t.Cleanup(api.Close)

	spec := strings.Replace(eventsSpec(runCreatedEvent), "paths:", "servers:\n  - url: "+api.URL+"\npaths:", 1)
	specPath := filepath.Join(t.TempDir(), "openapi.yaml")
	if err := os.WriteFile(specPath, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir tempdir: %v", err)
	}
	t.Cleanup(func() { os.Chdir(repoRoot) })
	config := &ProjectConfig{
		AppName:             "eventsapp",
		AppVersion:          "0.1.0",
		ModulePath:          "github.com/acme/eventsapp",
		BartoloReplacePath:  repoRoot,
		BartoloVersion:      bartoloVersion,
		EnvPrefix:           "EVENTSAPP",
		SerializationFormat: "json",
		APIKeyEnvVar:        "EVENTSAPP_API_KEY",
		Targets:             []string{"cli", "mcp"},
	}
	if err := writeProjectScaffold(config, false); err != nil {
		t.Fatalf("writeProjectScaffold: %v", err)
	}
	if err := generateFromSpec(specPath); err != nil {
		t.Fatalf("generateFromSpec: %v", err)
	}
	run := func(name string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = tmp
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
		}
		return out
	}
	run("go", "mod", "tidy")
	bin := filepath.Join(tmp, "eventsapp-bin")
	run("go", "build", "-o", bin, "./cmd/eventsapp")

	// The manifest command prints what events/list will serve.
	var manifest []map[string]any
	if out := run(bin, "mcp", "events"); json.Unmarshal(out, &manifest) != nil || len(manifest) != 1 || manifest[0]["name"] != "run.created" {
		t.Fatalf("mcp events = %s, want the run.created event type", out)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	var stderr bytes.Buffer
	server := exec.Command(bin, "mcp", "--http", addr)
	server.Dir = tmp
	server.Stderr = &stderr
	if err := server.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_, _ = server.Process.Wait()
	})
	endpoint := "http://" + addr
	ready := false
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if resp, err := http.Get(endpoint + "/healthz"); err == nil {
			_ = resp.Body.Close()
			ready = true
			break
		}
	}
	if !ready {
		t.Fatalf("the server never answered /healthz\n%s", stderr.String())
	}

	const meta = `"_meta":{"io.modelcontextprotocol/clientCapabilities":{},"io.modelcontextprotocol/clientInfo":{"name":"t","version":"0"},"io.modelcontextprotocol/protocolVersion":"2026-07-28"}`
	rpc := func(method, params, name string) map[string]any {
		t.Helper()
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)
		req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", method)
		if name != "" {
			req.Header.Set("Mcp-Name", name)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v\n%s", method, err, stderr.String())
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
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
		if err := json.Unmarshal(payload, &msg); err != nil || msg.Error != nil {
			t.Fatalf("%s: HTTP %d: %s", method, resp.StatusCode, data)
		}
		return msg.Result
	}

	discover := rpc("server/discover", "{"+meta+"}", "")
	caps, _ := discover["capabilities"].(map[string]any)
	if ext, _ := caps["extensions"].(map[string]any); ext["io.modelcontextprotocol/events"] == nil {
		t.Errorf("capabilities = %v, want the events extension", caps)
	}
	listed, _ := rpc("events/list", "{"+meta+"}", "")["events"].([]any)
	if len(listed) != 1 {
		t.Fatalf("events/list = %v, want one event type", listed)
	}
	descriptor, _ := listed[0].(map[string]any)
	if got, _ := json.Marshal(descriptor["delivery"]); string(got) != `["poll"]` {
		t.Errorf("delivery = %s, want [\"poll\"]", got)
	}

	poll := func(cursor string) map[string]any {
		t.Helper()
		return rpc("events/poll", fmt.Sprintf(`{"name":"run.created","arguments":{"project_id":"p1","status":"done"},"cursor":%s,%s}`, cursor, meta), "run.created")
	}
	first := poll("null")
	cursor, _ := first["cursor"].(string)
	if events, _ := first["events"].([]any); len(events) != 0 || cursor == "" {
		t.Fatalf("first poll = %v, want no events and a cursor", first)
	}

	upstream.add("run_2")
	second := poll(fmt.Sprintf("%q", cursor))
	events, _ := second["events"].([]any)
	if len(events) != 1 {
		t.Fatalf("second poll = %v, want the one new run", second)
	}
	event, _ := events[0].(map[string]any)
	data, _ := json.Marshal(event["data"])
	if event["eventId"] != "run_2" || event["name"] != "run.created" || strings.Contains(string(data), "owner") || !strings.Contains(string(data), `"status":"done"`) {
		t.Errorf("event = %v, want run_2 with only the projected fields", event)
	}
	if second["nextPollMs"] != float64(20000) || second["truncated"] != false {
		t.Errorf("second poll = %v, want the 20 s interval and no gap", second)
	}

	// The poll reached the API with the path argument, the filter, the fixed
	// sort and the page size.
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	if len(upstream.queries) != 2 {
		t.Fatalf("the API was called %d times, want once per poll: %v", len(upstream.queries), upstream.queries)
	}
	if got, want := upstream.queries[1], "/projects/p1/runs?limit=25&order=desc&sort=created_at&status=done"; got != want {
		t.Errorf("the API was called with %s, want %s", got, want)
	}
}
