package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orq-ai/bartolo/mcpserver/codemode"
)

func codeCall(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, wantErr bool, contains string) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	msg := textOf(t, res)
	if res.IsError != wantErr || !strings.Contains(msg, contains) {
		t.Errorf("%s: got isError=%v %s, want isError=%v containing %q", name, res.IsError, msg, wantErr, contains)
	}
	if strings.Contains(msg, "validating ") || strings.Contains(msg, "do-not-echo") {
		t.Errorf("exposed raw schema diagnostics or submitted values: %s", msg)
	}
}

func TestCodeModeSearchAndExecute(t *testing.T) {
	cfg := &config{keep: []string{"echo_echo"}, discover: true, executor: codemode.Run}
	type wrappedKey struct{}
	var calls, envelopes atomic.Int32
	PatchTool("echo_delete", func(d *ToolDef) { d.OpenWorld = true })(cfg)
	WrapAll(func(next ToolHandler) ToolHandler {
		return func(ctx context.Context, args map[string]any) (any, error) {
			if ctx.Value(wrappedKey{}) != nil {
				calls.Add(1)
			} else {
				envelopes.Add(1)
			}
			return next(context.WithValue(ctx, wrappedKey{}, true), args)
		}
	})(cfg)
	rt, defs, err := prepareTools(generatedEchoTools, cfg, filterOptions{codeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if toolNames(defs) != "search,execute" || !strings.Contains(rt.instructions, "Code mode") {
		t.Fatalf("unexpected code mode: %s, %q", toolNames(defs), rt.instructions)
	}
	if !defs[0].ReadOnly || defs[0].OpenWorld || defs[1].ReadOnly || !defs[1].Destructive || !defs[1].OpenWorld {
		t.Fatal("behavior hints must describe all reachable operations")
	}
	if bytes.Contains(defs[1].InputSchema, []byte("uniqueItems")) {
		t.Fatal("duplicate writes should be rejected in the handler for all clients")
	}
	cs := newSession(t, defs)
	codeCall(t, cs, "search", nil, false, `"total":2`)
	codeCall(t, cs, "search", map[string]any{"group": "echo", "limit": 1}, false, `"next_offset":1`)
	codeCall(t, cs, "search", map[string]any{"query": "echo", "offset": 1}, false, `"name":"echo_echo"`)
	codeCall(t, cs, "search", map[string]any{"name": "echo_delete"}, false, `"open_world":true`)
	codeCall(t, cs, "search", map[string]any{"name": "echo_echo"}, false, `"input_schema"`)
	codeCall(t, cs, "search", map[string]any{"name": "echo_echo", "group": "echo"}, true, "name alone")
	codeCall(t, cs, "execute", map[string]any{"code": `const one = await call("echo_echo", {name:"a"}); return call("echo_echo", {name:one.echoed+"b"});`}, false, `"result":{"echoed":"ab"}`)
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_delete");`, "write_operations": []string{"echo_delete"}}, false, `"ok":true`)
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_delete");`, "write_operations": []string{"echo_delete", "echo_delete"}}, true, "duplicate name in write_operations")
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_delete");`}, true, "write_operations")
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_echo",{});`}, true, `required field "name"`)
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_echo",{name:["do-not-echo"]});`}, true, "check")
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_echo",{name:"ok",typo:true});`}, true, "unrecognized field")
	codeCall(t, cs, "execute", map[string]any{"code": `return call("execute");`}, true, "unavailable")
	codeCall(t, cs, "execute", map[string]any{"code": `return call("call_operation");`}, true, "unavailable")
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_echo",{name:"unused"});`, "write_operations": []string{"typo"}}, true, "available write")
	codeCall(t, cs, "execute", map[string]any{"code": "   "}, true, "non-empty")
	if envelopes.Load() == 0 {
		t.Fatal("outer tool calls were not wrapped")
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("expected exactly 3 wrapped operation calls, got %d", got)
	}
	codeCall(t, cs, "execute", map[string]any{"code": `for(let i=0;i<9;i++) call("echo_echo",{name:"hi"}); return true;`}, true, "at most 8")
	if got := calls.Load(); got != 3+maxCodeCalls {
		t.Errorf("call limit failed: %d", got)
	}
}

func TestCodeModeLeavesOutAppOnlyTools(t *testing.T) {
	cfg := &config{executor: codemode.Run}
	AddApp(ordersApp())(cfg)
	PatchTool("echo_echo", func(d *ToolDef) { d.Visibility = []Visibility{VisibleToModel} })(cfg)
	PatchTool("echo_delete", func(d *ToolDef) {
		d.Visibility = []Visibility{VisibleToApp}
		d.OpenWorld = true
	})(cfg)
	_, defs, err := prepareTools(generatedEchoTools, cfg, filterOptions{codeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if !defs[1].ReadOnly || defs[1].Destructive || defs[1].OpenWorld {
		t.Error("behavior hints must describe only the reachable operations")
	}
	cs := newSession(t, defs)
	codeCall(t, cs, "search", nil, false, `"total":1`)
	codeCall(t, cs, "search", map[string]any{"name": "echo_delete"}, true, `no operation named "echo_delete"`)
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_delete");`}, true, "unavailable")
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_delete");`, "write_operations": []string{"echo_delete"}}, true, "unrecognized field")
	codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_echo",{name:"a"});`}, false, `"echoed":"a"`)
}

func TestCodeModeWithOnlyAppOnlyTools(t *testing.T) {
	cfg := &config{executor: codemode.Run}
	AddApp(ordersApp())(cfg)
	for _, name := range []string{"echo_echo", "echo_delete"} {
		PatchTool(name, func(d *ToolDef) { d.Visibility = []Visibility{VisibleToApp} })(cfg)
	}
	_, _, err := prepareTools(generatedEchoTools, cfg, filterOptions{codeMode: true})
	if err == nil || !strings.Contains(err.Error(), "not every remaining tool is app-only") {
		t.Errorf("err = %v, want it to name app-only tools", err)
	}
}

func TestCodeModeRespectsPolicies(t *testing.T) {
	for _, test := range []struct {
		name string
		opt  Option
		f    filterOptions
	}{
		{"keep without discovery", KeepTools("echo_echo"), filterOptions{}},
		{"remove", RemoveTools("echo_delete"), filterOptions{}},
		{"read only", DiscoverTools(), filterOptions{readOnly: true}},
		{"tool selection", DiscoverTools(), filterOptions{tools: []string{"echo_echo"}}},
		{"group selection", PatchTool("echo_delete", func(d *ToolDef) { d.Group = "elsewhere" }), filterOptions{groups: []string{"echo"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := &config{executor: codemode.Run}
			test.opt(cfg)
			test.f.codeMode = true
			_, defs, err := prepareTools(generatedEchoTools, cfg, test.f)
			if err != nil {
				t.Fatal(err)
			}
			if !defs[1].ReadOnly || defs[1].Destructive || bytes.Contains(defs[1].InputSchema, []byte("write_operations")) {
				t.Fatal("read-only execution advertised a write")
			}
			cs := newSession(t, defs)
			codeCall(t, cs, "search", nil, false, `"total":1`)
			codeCall(t, cs, "search", map[string]any{"name": "echo_delete"}, true, "no operation")
			codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_delete")`}, true, "unavailable")
			codeCall(t, cs, "execute", map[string]any{"code": `return call("echo_delete")`, "write_operations": []string{"echo_delete"}}, true, "unrecognized field")
		})
	}
	_, _, err := prepareTools(generatedEchoTools, &config{executor: codemode.Run}, filterOptions{codeMode: true, tools: []string{"unknown"}})
	if err == nil {
		t.Fatal("empty catalog accepted")
	}
}

func TestCodeModeFlagIsOptIn(t *testing.T) {
	ordinary := Command("test", "1", generatedEchoTools)
	if ordinary.PersistentFlags().Lookup("code-mode") != nil {
		t.Fatal("ordinary builds must not advertise an unlinked engine")
	}
	for _, useMode := range []bool{false, true} {
		cmd := Command("test", "1", generatedEchoTools, WithCodeMode(codemode.Run))
		args := []string{"list", "--read-only"}
		if useMode {
			args = append(args, "--code-mode")
		}
		cmd.SetArgs(args)
		var b bytes.Buffer
		cmd.SetOut(&b)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		var tools []manifestTool
		if err := json.Unmarshal(b.Bytes(), &tools); err != nil {
			t.Fatal(err)
		}
		if (useMode && (len(tools) != 2 || tools[1].Name != "execute")) || (!useMode && (len(tools) != 1 || tools[0].Name != "echo_echo")) {
			t.Fatalf("unexpected manifest: %s", b.String())
		}
	}
}

func TestCodeModeBoundsConcurrentRuntimes(t *testing.T) {
	entered := make(chan struct{}, maxCodeRuntimes)
	var count atomic.Int32
	release := make(chan struct{})
	done := make(chan error, maxCodeRuntimes)
	handler := newOperationCatalog(generatedEchoTools()).executeCode(func(ctx context.Context, code string, call func(string, map[string]any) (any, error)) (json.RawMessage, error) {
		if count.Add(1) <= maxCodeRuntimes {
			entered <- struct{}{}
		} else {
			return json.RawMessage("1"), nil
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("no deadline on script")
		}
		select {
		case <-release:
			return json.RawMessage("1"), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	args := map[string]any{"code": "return 1"}
	for range maxCodeRuntimes {
		go func() {
			_, err := handler(t.Context(), args)
			done <- err
		}()
	}
	for range maxCodeRuntimes {
		<-entered
	}
	if _, err := handler(t.Context(), args); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("expected busy, got %v", err)
	}
	close(release)
	for range maxCodeRuntimes {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := handler(t.Context(), args); err != nil {
		t.Errorf("capacity was not released: %v", err)
	}
}
