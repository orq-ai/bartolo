package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orq-ai/bartolo/cli"
	"github.com/orq-ai/bartolo/mcpserver/codemode"
)

const secondURI = "ui://acme/second"

func secondApp(tools ...string) App {
	return App{URI: secondURI, Name: "second", HTML: "<p>2</p>", Tools: tools}
}

func appOnlyApp(app App, names ...string) App {
	app.AppOnlyTools = names
	return app
}

func resourceURIs(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	uris := []string{}
	for _, resource := range res.Resources {
		uris = append(uris, resource.URI)
	}
	slices.Sort(uris)
	return uris
}

func readText(cs *mcp.ClientSession, uri string) (string, error) {
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return "", err
	}
	return res.Contents[0].Text, nil
}

func TestAppOnlyToolsFromTheApp(t *testing.T) {
	visibility := func(values ...Visibility) Option {
		return PatchTool("echo_delete", func(d *ToolDef) { d.Visibility = values })
	}
	const appOnly = `{"ui":{"visibility":["app"]}}`
	for name, tc := range map[string]struct {
		opts []Option
		want string
	}{
		"not linked":          {[]Option{AddApp(appOnlyApp(ordersApp("echo_echo"), "echo_delete"))}, appOnly},
		"linked and app-only": {[]Option{AddApp(appOnlyApp(ordersApp("echo_delete"), "echo_delete"))}, ordersAppLink},
		"named by several apps": {[]Option{AddApp(appOnlyApp(ordersApp(), "echo_delete")),
			AddApp(appOnlyApp(secondApp(), "echo_delete", "echo_delete"))}, appOnly},
		"already app-only": {[]Option{AddApp(appOnlyApp(ordersApp(), "echo_delete")), visibility(VisibleToApp)}, appOnly},
	} {
		t.Run(name, func(t *testing.T) {
			assertJSON(t, "_meta", toolMetas(t, appSession(t, tc.opts...))["echo_delete"], tc.want)
		})
	}
}

func TestAppOnlyToolsFromTheAppErrors(t *testing.T) {
	visibility := func(values ...Visibility) Option {
		return PatchTool("echo_delete", func(d *ToolDef) { d.Visibility = values })
	}
	app := AddApp(appOnlyApp(ordersApp(), "echo_delete"))
	const conflict = `app "ui://acme/orders": tool "echo_delete" is in AppOnlyTools, but its Visibility includes "model"`
	for name, tc := range map[string]struct {
		opts []Option
		want string
	}{
		"unknown names": {[]Option{AddApp(appOnlyApp(ordersApp("a", "echo_echo"), "b", "echo_delete", "c"))},
			`app "ui://acme/orders": no tool named a, b, c`},
		"visible to the model":   {[]Option{app, visibility(VisibleToModel)}, conflict},
		"visible to both":        {[]Option{app, visibility(VisibleToModel, VisibleToApp)}, conflict},
		"unknown visibility":     {[]Option{app, visibility("user")}, `tool "echo_delete": unknown visibility "user"`},
		"invalid name":           {[]Option{AddApp(appOnlyApp(ordersApp(), "a b"))}, `app "ui://acme/orders": tool "a b": name must match`},
		"file outside directory": {[]Option{AddApp(App{URI: ordersURI, Name: "o", HTML: "<p>x</p>", File: "../x.html"})}, `app "ui://acme/orders": file "../x.html" must be a relative path`},
		"absolute file":          {[]Option{AddApp(App{URI: ordersURI, Name: "o", HTML: "<p>x</p>", File: "/x.html"})}, `file "/x.html" must be a relative path`},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &config{}
			for _, o := range tc.opts {
				o(cfg)
			}
			if _, err := cfg.loadTools(generatedEchoTools); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestKeepToolsAndAppOnlyTools(t *testing.T) {
	tools := func() []ToolDef {
		return append(generatedEchoTools(), noopTool("helper"))
	}
	hidden := func(app string) string {
		return `tool "helper" is app-only and removed by KeepTools, but app "` + app + `" still needs it`
	}
	customAppOnly := PatchTool("helper", func(d *ToolDef) { d.Visibility = []Visibility{VisibleToApp} })
	for name, tc := range map[string]struct {
		opts []Option
		want string // empty means startup succeeds
	}{
		"the app that names it is hidden too": {[]Option{AddApp(appOnlyApp(ordersApp("echo_delete"), "helper"))}, ""},
		"the app that names it is kept":       {[]Option{AddApp(appOnlyApp(ordersApp("echo_echo", "echo_delete"), "helper"))}, hidden(ordersURI)},
		"the app that names it links nothing": {[]Option{AddApp(appOnlyApp(ordersApp(), "helper"))}, hidden(ordersURI)},
		"only an app that does not name it is kept": {[]Option{AddApp(secondApp("echo_echo")),
			AddApp(appOnlyApp(ordersApp("echo_delete"), "helper"))}, ""},
		"one of the apps that name it is kept": {[]Option{AddApp(appOnlyApp(ordersApp("echo_delete"), "helper")),
			AddApp(appOnlyApp(secondApp("echo_echo"), "helper"))}, hidden(secondURI)},
		"named by no app, one app kept": {[]Option{AddApp(ordersApp("echo_delete")), AddApp(secondApp("echo_echo")), customAppOnly}, hidden(secondURI)},
		"named by no app, no app kept":  {[]Option{AddApp(ordersApp("echo_delete")), customAppOnly}, ""},
		// The hidden app links helper, so helper is its tool and not the kept app's.
		"linked by a hidden app, another app kept": {[]Option{AddApp(ordersApp("helper")), AddApp(secondApp("echo_echo")), customAppOnly}, ""},
		"linked by the kept app":                   {[]Option{AddApp(ordersApp("helper", "echo_echo")), customAppOnly}, hidden(ordersURI)},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &config{}
			for _, o := range append(tc.opts, KeepTools("echo_echo")) {
				o(cfg)
			}
			// helper stands for a generated tool, so KeepTools can hide it.
			_, err := cfg.loadTools(tools)
			switch {
			case tc.want == "" && err != nil:
				t.Error(err)
			case tc.want != "" && (err == nil || err.Error() != tc.want):
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestAppIsServedWithItsTools(t *testing.T) {
	linked := AddApp(ordersApp("echo_delete"))
	for name, tc := range map[string]struct {
		opts    []Option
		filters filterOptions
		served  []string
	}{
		"listed":                {opts: []Option{linked}, served: []string{ordersURI}},
		"one of two listed":     {opts: []Option{AddApp(ordersApp("echo_echo", "echo_delete"))}, filters: filterOptions{readOnly: true}, served: []string{ordersURI}},
		"filtered by flags":     {opts: []Option{linked}, filters: filterOptions{readOnly: true}},
		"hidden by KeepTools":   {opts: []Option{linked, KeepTools("echo_echo")}},
		"hidden with discovery": {opts: []Option{linked, KeepTools("echo_echo"), DiscoverTools()}},
		"app without tools":     {opts: []Option{linked, AddApp(secondApp()), KeepTools("echo_echo")}, served: []string{secondURI}},
		"code mode":             {opts: []Option{linked, WithCodeMode(codemode.Run)}, filters: filterOptions{codeMode: true}},
		"code mode, app without tools": {opts: []Option{linked, AddApp(secondApp()), WithCodeMode(codemode.Run)},
			filters: filterOptions{codeMode: true}, served: []string{secondURI}},
		// Code mode's own tools are not the ones an app links, whatever their name.
		"code mode, linked tool named like a code tool": {opts: []Option{AddApp(ordersApp("search")),
			AddTools(noopTool("search")), WithCodeMode(codemode.Run)}, filters: filterOptions{codeMode: true}},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &config{}
			for _, o := range tc.opts {
				o(cfg)
			}
			runtime, defs, err := prepareTools(generatedEchoTools, cfg, tc.filters)
			if err != nil {
				t.Fatal(err)
			}
			cs := sessionWith(t, runtime.serverInfo("t", "1"), defs, uiClient())
			if got := resourceURIs(t, cs); !slices.Equal(got, tc.served) {
				t.Errorf("resources = %v, want %v", got, tc.served)
			}
			want := `null`
			if len(tc.served) > 0 {
				want = `{"io.modelcontextprotocol/ui":{}}`
			}
			assertJSON(t, "extensions", cs.InitializeResult().Capabilities.Extensions, want)
			if !slices.Contains(tc.served, ordersURI) {
				if _, err := readText(cs, ordersURI); err == nil || !strings.Contains(err.Error(), "Resource not found") {
					t.Errorf("read of an app that is not served: err = %v", err)
				}
			}
		})
	}
}

func TestAppListFollowsClientCapabilities(t *testing.T) {
	plainResource := AddResource(&mcp.Resource{URI: "file:///x", Name: "x"},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) { return nil, nil })
	cfg := &config{}
	AddApp(ordersApp("echo_echo"))(cfg)
	plainResource(cfg)
	runtime, defs, err := prepareTools(generatedEchoTools, cfg, filterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	all := []string{"file:///x", ordersURI}
	for name, tc := range map[string]struct {
		version string
		client  *mcp.ClientOptions
		http    bool
		want    []string
	}{
		"2025-11-25 non-UI":           {"2025-11-25", nil, false, []string{"file:///x"}},
		"2025-11-25 UI":               {"2025-11-25", uiClient(), false, all},
		"2026-07-28 non-UI":           {"2026-07-28", nil, false, []string{"file:///x"}},
		"2026-07-28 UI":               {"2026-07-28", uiClient(), false, all},
		"unknown client over HTTP":    {"2025-11-25", nil, true, all},
		"known non-UI client on HTTP": {"2026-07-28", nil, true, []string{"file:///x"}},
	} {
		t.Run(name, func(t *testing.T) {
			info := runtime.serverInfo("t", "1")
			info.settings.protocolVersions = []string{tc.version}
			var cs *mcp.ClientSession
			if tc.http {
				handler, err := transportHandler(t.Context(), info, defs, httpServeOptions{authMode: authModeNone})
				if err != nil {
					t.Fatal(err)
				}
				srv := httptest.NewServer(handler)
				t.Cleanup(srv.Close)
				cs = connectMCPWith(t, srv.URL+"/mcp", http.DefaultClient, tc.client)
			} else {
				cs = sessionWith(t, info, defs, tc.client)
			}
			if got := resourceURIs(t, cs); !slices.Equal(got, tc.want) {
				t.Errorf("resources = %v, want %v", got, tc.want)
			}
			list, err := cs.ListResources(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.version == "2026-07-28" && list.CacheScope != "private" {
				t.Errorf("cacheScope = %q, want private", list.CacheScope)
			}
			if text, err := readText(cs, ordersURI); err != nil || text != ordersApp().HTML {
				t.Errorf("read = %q, %v", text, err)
			}
		})
	}
}

func TestAppsDirReadsViewsFromDisk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "views", "orders.html")
	if err := os.Mkdir(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	onDisk := ordersApp()
	onDisk.File = "views/orders.html"
	onDisk.Permissions = []Permission{PermissionCamera}

	cfg := &config{}
	AddApp(onDisk)(cfg)
	AddApp(secondApp())(cfg)
	runtime, defs, err := prepareTools(generatedEchoTools, cfg, filterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info := runtime.serverInfo("t", "1")
	builtin := sessionWith(t, info, defs, uiClient())
	info.appsDir = dir
	cs := sessionWith(t, info, defs, uiClient())

	for _, content := range []string{"<p>first</p>", "<p>edited</p>"} {
		write(content)
		if text, err := readText(cs, ordersURI); err != nil || text != content {
			t.Errorf("read = %q, %v, want %q", text, err, content)
		}
	}
	res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: ordersURI})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, "content _meta", res.Contents[0].Meta, `{"ui":{"permissions":{"camera":{}}}}`)
	if res.TTLMs != 0 {
		t.Errorf("ttlMs of a view read from disk = %d, want 0", res.TTLMs)
	}
	if text, err := readText(cs, secondURI); err != nil || text != secondApp().HTML {
		t.Errorf("app without File: %q, %v", text, err)
	}
	if text, err := readText(builtin, ordersURI); err != nil || text != onDisk.HTML {
		t.Errorf("without --apps-dir: %q, %v", text, err)
	}
	handler, err := transportHandler(t.Context(), info, defs, httpServeOptions{authMode: authModeNone})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	overHTTP := connectMCPWith(t, srv.URL+"/mcp", http.DefaultClient, uiClient())
	if text, err := readText(overHTTP, ordersURI); err != nil || text != "<p>edited</p>" {
		t.Errorf("over HTTP: %q, %v", text, err)
	}

	for name, tc := range map[string]struct {
		spoil func()
		want  string
	}{
		"empty":      {func() { write(" \n") }, "views/orders.html: no HTML"},
		"not UTF-8":  {func() { write("<p>caf\xe9</p>") }, "views/orders.html: the HTML is not valid UTF-8"},
		"unreadable": {func() { _ = os.Remove(path) }, "views/orders.html: no such file or directory"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.spoil()
			for transport, session := range map[string]*mcp.ClientSession{"stdio": cs, "http": overHTTP} {
				text, err := readText(session, ordersURI)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("%s: read = %q, %v, want an error with %q", transport, text, err, tc.want)
				}
				// A client has no business knowing where the server keeps its files.
				if err != nil && strings.Contains(err.Error(), dir) {
					t.Errorf("%s: the error names the server's directory: %v", transport, err)
				}
			}
		})
	}
}

func TestAppsDirMustBeADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{
		filepath.Join(t.TempDir(), "missing"): "--apps-dir: stat ",
		"":                                    "--apps-dir: stat ",
		file:                                  "is not a directory",
	} {
		for _, transport := range [][]string{nil, {"--http", "127.0.0.1:0"}} {
			cmd := Command("t", "1", generatedEchoTools)
			cmd.SetArgs(append([]string{"--apps-dir=" + dir}, transport...))
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("--apps-dir=%q %v: err = %v, want %q", dir, transport, err, want)
			}
		}
	}
}

// The flag reaches the server that `mcp` starts over stdio.
func TestAppsDirFlag(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "orders.html"), []byte("<p>from disk</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	serverIn, clientOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	clientIn, serverOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, stdout, cliOut := os.Stdin, os.Stdout, cli.Stdout
	os.Stdin, os.Stdout = serverIn, serverOut
	t.Cleanup(func() { os.Stdin, os.Stdout, cli.Stdout = stdin, stdout, cliOut })

	app := ordersApp()
	app.File = "orders.html"
	cmd := Command("t", "1", generatedEchoTools, AddApp(app))
	cmd.SetArgs([]string{"--apps-dir", dir})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(t.Context()) }()

	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, uiClient()).
		Connect(t.Context(), &mcp.IOTransport{Reader: clientIn, Writer: clientOut}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := readText(cs, ordersURI); err != nil || text != "<p>from disk</p>" {
		t.Errorf("read = %q, %v", text, err)
	}
	_ = cs.Close()
	_ = clientOut.Close()
	<-done
}

func TestToolResultMeta(t *testing.T) {
	shared := map[string]any{"example/view": "v"}
	value := map[string]any{"a": 1.0}
	returning := func(name string, out any, edit ...func(*ToolDef)) ToolDef {
		d := noopTool(name)
		d.Handler = func(context.Context, map[string]any) (any, error) { return out, nil }
		for _, e := range edit {
			e(&d)
		}
		return d
	}
	schema := func(d *ToolDef) { d.OutputSchema = []byte(`{"type":"object"}`) }
	defs := []ToolDef{
		returning("bare_object", value),
		returning("object", ToolResult{Value: value, Meta: shared}),
		returning("pointer", &ToolResult{Value: value, Meta: shared}),
		returning("bare_text", "hello"),
		returning("text", ToolResult{Value: "hello", Meta: shared}),
		returning("bare_empty", nil, schema),
		returning("empty", ToolResult{Meta: shared}, schema),
		returning("no_meta", ToolResult{Value: value, Meta: map[string]any{}}),
		returning("nil_pointer", (*ToolResult)(nil)),
		returning("nested", ToolResult{Value: &ToolResult{Value: value, Meta: map[string]any{"example/view": "inner", "example/inner": 1}},
			Meta: shared}),
		returning("bad_meta", ToolResult{Value: value, Meta: map[string]any{"example/view": make(chan int)}}),
		returning("bare_nil", nil),
	}
	cs := sessionWith(t, serverInfo{name: "t", version: "1"}, defs)
	call := func(name string) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatalf("%s: %+v, %v", name, res, err)
		}
		return res
	}
	for name, tc := range map[string]struct {
		bare string
		meta bool
	}{
		"object": {"bare_object", true}, "pointer": {"bare_object", true}, "text": {"bare_text", true},
		"empty": {"bare_empty", true}, "no_meta": {"bare_object", false}, "nil_pointer": {"bare_nil", false},
	} {
		got, want := call(name), call(tc.bare)
		assertJSON(t, name+" content", got.Content, jsonOf(t, want.Content))
		assertJSON(t, name+" structuredContent", got.StructuredContent, jsonOf(t, want.StructuredContent))
		if _, ok := got.Meta["example/view"]; ok != tc.meta {
			t.Errorf("%s _meta = %v, want the handler's keys: %t", name, got.Meta, tc.meta)
		}
	}
	// A wrapper may wrap a handler's ToolResult in its own: the outer keys win.
	nested := call("nested")
	assertJSON(t, "nested structuredContent", nested.StructuredContent, jsonOf(t, call("bare_object").StructuredContent))
	if nested.Meta["example/view"] != "v" || nested.Meta["example/inner"] != 1.0 {
		t.Errorf("nested _meta = %v, want the outer example/view and the inner example/inner", nested.Meta)
	}
	bad, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "bad_meta", Arguments: map[string]any{}})
	if err != nil || !bad.IsError || !strings.Contains(textOf(t, bad), "failed to serialize result metadata") {
		t.Errorf("metadata that is not JSON: %+v, %v, want a tool error", bad, err)
	}
	// The SDK adds its own keys to a result's _meta, never to the handler's map.
	assertJSON(t, "handler's map", shared, `{"example/view":"v"}`)
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// DiscoverTools and code mode reach operations without a view, so they pass on
// the value alone.
func TestToolResultThroughMetaTools(t *testing.T) {
	tool := noopTool("wrapped")
	tool.ReadOnly = true
	tool.Handler = func(context.Context, map[string]any) (any, error) {
		return ToolResult{Value: map[string]any{"a": 1}, Meta: map[string]any{"example/view": "v"}}, nil
	}
	c := newOperationCatalog([]ToolDef{tool})
	out, err := c.call(t.Context(), map[string]any{"name": "wrapped"})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, "result", out, `{"a":1}`)
}
