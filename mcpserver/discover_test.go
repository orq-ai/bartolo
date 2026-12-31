package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// discoveryFixture lists echo_echo and leaves echo_delete reachable only
// through the meta-tools.
func discoveryFixture(t *testing.T, f filterOptions) []ToolDef {
	t.Helper()
	cfg := &config{keep: []string{"echo_echo"}, discover: true}
	_, listed, err := prepareTools(generatedEchoTools, cfg, f)
	if err != nil {
		t.Fatal(err)
	}
	return listed
}

func toolNames(defs []ToolDef) string {
	names := make([]string, len(defs))
	for i, d := range defs {
		names[i] = d.Name
	}
	return strings.Join(names, ",")
}

func TestDiscoverToolsListsMetaToolsAfterKeptOnes(t *testing.T) {
	got := toolNames(discoveryFixture(t, filterOptions{}))
	want := "echo_echo,search_operations,describe_operation,call_read_operation,call_operation"
	if got != want {
		t.Errorf("listed = %s, want %s", got, want)
	}

	// --read-only drops call_operation and keeps writes out of the catalog.
	if got := toolNames(discoveryFixture(t, filterOptions{readOnly: true})); strings.Contains(got, "call_operation,") || strings.HasSuffix(got, ",call_operation") {
		t.Errorf("--read-only must not list call_operation: %s", got)
	}
}

func TestDiscoveryFindsDescribesAndCallsHiddenTools(t *testing.T) {
	cs := newSession(t, discoveryFixture(t, filterOptions{}))
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}

	found := call(searchOperationsTool, map[string]any{"query": "delete"})
	if !strings.Contains(textOf(t, found), `"name":"echo_delete"`) {
		t.Errorf("search should find the hidden tool: %s", textOf(t, found))
	}

	described := call(describeOperationTool, map[string]any{"name": "echo_delete"})
	var desc map[string]any
	if err := json.Unmarshal([]byte(textOf(t, described)), &desc); err != nil || desc["input_schema"] == nil || desc["destructive"] != true {
		t.Errorf("describe = %s", textOf(t, described))
	}

	// A write goes through call_operation, never call_read_operation.
	if res := call(callReadOperationTool, map[string]any{"name": "echo_delete", "arguments": map[string]any{"id": "x"}}); !res.IsError {
		t.Errorf("call_read_operation must refuse a write")
	}
	if res := call(callOperationTool, map[string]any{"name": "echo_delete", "arguments": map[string]any{"id": "x"}}); res.IsError {
		t.Errorf("call_operation failed: %s", textOf(t, res))
	}

	// Arguments are validated against the operation's own schema.
	if res := call(callReadOperationTool, map[string]any{"name": "echo_echo", "arguments": map[string]any{}}); !res.IsError || !strings.Contains(textOf(t, res), "invalid arguments") {
		t.Errorf("a missing required argument should be refused: %s", textOf(t, res))
	}
	if res := call(callOperationTool, map[string]any{"name": "nope"}); !res.IsError {
		t.Errorf("an unknown operation should be refused")
	}
}

func TestDiscoveryWithoutQueryListsGroups(t *testing.T) {
	cs := newSession(t, discoveryFixture(t, filterOptions{}))
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: searchOperationsTool, Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(textOf(t, res), `"group":"echo"`) {
		t.Errorf("an empty search should list the groups: %s", textOf(t, res))
	}
}

func TestDiscoveryStructuredResults(t *testing.T) {
	for _, tc := range []struct {
		name             string
		value            any
		text, structured string
	}{
		{name: "object", value: map[string]any{"id": 1}, text: `{"id":1}`, structured: `{"id":1}`},
		{name: "array", value: []int{1, 2}, text: "[1,2]", structured: `{"result":[1,2]}`},
		{name: "text", value: "hello", text: "hello", structured: `{"result":"hello"}`},
		{name: "empty", value: nil, text: "null", structured: "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			def := ToolDef{Name: "test", ReadOnly: true, Handler: func(context.Context, map[string]any) (any, error) {
				return tc.value, nil
			}}
			cs := newSession(t, discoveryTools([]ToolDef{def}))
			for _, name := range []string{callOperationTool, callReadOperationTool} {
				res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{"name": "test"}})
				if err != nil {
					t.Fatal(err)
				}
				data, err := json.Marshal(res.StructuredContent)
				if err != nil || string(data) != tc.structured || textOf(t, res) != tc.text {
					t.Fatalf("%s: text=%q structured=%s err=%v", name, textOf(t, res), data, err)
				}
			}
		})
	}
}

func TestDiscoveryLeavesOutAppOnlyTools(t *testing.T) {
	cfg := &config{discover: true}
	AddApp(ordersApp())(cfg)
	PatchTool("echo_echo", func(d *ToolDef) { d.Visibility = []Visibility{VisibleToModel} })(cfg)
	PatchTool("echo_delete", func(d *ToolDef) {
		d.Visibility = []Visibility{VisibleToApp}
		d.OpenWorld = true
	})(cfg)
	AddTools(ToolDef{
		Name:       "app_read",
		ReadOnly:   true,
		OpenWorld:  true,
		Visibility: []Visibility{VisibleToApp},
		Handler:    func(context.Context, map[string]any) (any, error) { return map[string]any{"ok": true}, nil },
	})(cfg)
	_, listed, err := prepareTools(generatedEchoTools, cfg, filterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed {
		if (tool.Name == callReadOperationTool || tool.Name == callOperationTool) && tool.OpenWorld {
			t.Errorf("%s should not inherit OpenWorld from app-only tools", tool.Name)
		}
	}
	cs := sessionWith(t, serverInfo{name: "t"}, listed, uiClient())

	codeCall(t, cs, searchOperationsTool, map[string]any{"query": "delete"}, false, `"total":0`)
	codeCall(t, cs, searchOperationsTool, map[string]any{"query": "echo"}, false, `"name":"echo_echo"`)
	for _, tool := range []string{describeOperationTool, callReadOperationTool, callOperationTool} {
		codeCall(t, cs, tool, map[string]any{"name": "echo_delete"}, true, `no operation named "echo_delete"`)
	}
	codeCall(t, cs, callOperationTool, map[string]any{"name": "echo_echo", "arguments": map[string]any{"name": "a"}}, false, `"echoed":"a"`)

	// The host, not the server, hides the listed tool; the app calls it directly.
	assertJSON(t, "echo_delete _meta", toolMetas(t, cs)["echo_delete"], `{"ui":{"visibility":["app"]}}`)
	codeCall(t, cs, "echo_delete", nil, false, `"ok":true`)
}
