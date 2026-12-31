package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orq-ai/bartolo/mcpserver/codemode"
)

const ordersURI = "ui://acme/orders"

// The _meta of a tool linked to ordersApp, and of one that is also app-only.
const (
	ordersLink    = `{"ui":{"resourceUri":"ui://acme/orders"},"ui/resourceUri":"ui://acme/orders"}`
	ordersAppLink = `{"ui":{"resourceUri":"ui://acme/orders","visibility":["app"]},"ui/resourceUri":"ui://acme/orders"}`
)

func ordersApp(tools ...string) App {
	return App{URI: ordersURI, Name: "orders", HTML: "<!doctype html><title>Orders</title>", Tools: tools}
}

// appSession connects an MCP Apps host to the server the options produce over
// the generated echo tools, on the same path as `mcp`.
func appSession(t *testing.T, opts ...Option) *mcp.ClientSession {
	t.Helper()
	cfg := &config{}
	for _, o := range opts {
		o(cfg)
	}
	runtime, defs, err := prepareTools(generatedEchoTools, cfg, filterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return sessionWith(t, runtime.serverInfo("t", "1"), defs, uiClient())
}

// assertJSON compares v's JSON encoding with want; "null" means absent.
func assertJSON(t *testing.T, what string, v any, want string) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var got, expected any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("%s = %s, want %s", what, data, want)
	}
}

func toolMetas(t *testing.T, cs *mcp.ClientSession) map[string]mcp.Meta {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	metas := map[string]mcp.Meta{}
	for _, tool := range res.Tools {
		metas[tool.Name] = tool.Meta
	}
	return metas
}

func TestAppLinksTools(t *testing.T) {
	appOnly := func(d *ToolDef) { d.Visibility = []Visibility{VisibleToApp} }

	for name, tc := range map[string]struct {
		opts   []Option
		tool   string
		want   string
		absent []string
	}{
		"named by the app":     {opts: []Option{AddApp(ordersApp("echo_echo"))}, tool: "echo_echo", want: ordersLink},
		"not named by the app": {opts: []Option{AddApp(ordersApp("echo_echo"))}, tool: "echo_delete", want: `null`},
		"named and patched keeps the visibility": {opts: []Option{AddApp(ordersApp("echo_echo")),
			PatchTool("echo_echo", appOnly)}, tool: "echo_echo", want: ordersAppLink},
		"custom tool named by an app": {opts: []Option{AddApp(ordersApp("plain")), AddTools(noopTool("plain"))}, tool: "plain", want: ordersLink},
		"renamed tool": {opts: []Option{AddApp(ordersApp("renamed")),
			PatchTool("echo_echo", func(d *ToolDef) { d.Name = "renamed" })}, tool: "renamed", want: ordersLink},
		"visibility without a view": {opts: []Option{AddApp(ordersApp()), PatchTool("echo_echo", appOnly)}, tool: "echo_echo", want: `{"ui":{"visibility":["app"]}}`},
		"named twice by one app":    {opts: []Option{AddApp(ordersApp("echo_echo", "echo_echo"))}, tool: "echo_echo", want: ordersLink},
		"hidden tool may be named":  {opts: []Option{AddApp(ordersApp("echo_echo", "echo_delete")), KeepTools("echo_echo")}, tool: "echo_echo", want: ordersLink, absent: []string{"echo_delete"}},
		"hidden tool visible to the model may be named": {opts: []Option{AddApp(ordersApp("echo_delete")), KeepTools("echo_echo"),
			PatchTool("echo_delete", func(d *ToolDef) { d.Visibility = []Visibility{VisibleToModel, VisibleToApp} })}, tool: "echo_echo", want: `null`, absent: []string{"echo_delete"}},
	} {
		t.Run(name, func(t *testing.T) {
			metas := toolMetas(t, appSession(t, tc.opts...))
			meta, ok := metas[tc.tool]
			if !ok {
				t.Fatalf("%s is not listed", tc.tool)
			}
			assertJSON(t, "_meta", meta, tc.want)
			for _, hidden := range tc.absent {
				if _, ok := metas[hidden]; ok {
					t.Errorf("hidden tool %q should not be listed", hidden)
				}
			}
		})
	}
}

// Two tools can share one Visibility slice in custom code, and each still links
// to its own app.
func TestAppLinksToolsSharingVisibility(t *testing.T) {
	shared := []Visibility{VisibleToApp}
	set := func(d *ToolDef) { d.Visibility = shared }
	second := App{URI: "ui://acme/second", Name: "second", HTML: "<p>2</p>", Tools: []string{"echo_delete"}}
	metas := toolMetas(t, appSession(t, AddApp(ordersApp("echo_echo")), AddApp(second),
		PatchTool("echo_echo", set), PatchTool("echo_delete", set)))
	assertJSON(t, "echo_echo", metas["echo_echo"], ordersAppLink)
	assertJSON(t, "echo_delete", metas["echo_delete"], `{"ui":{"resourceUri":"ui://acme/second","visibility":["app"]},"ui/resourceUri":"ui://acme/second"}`)
}

func TestAppResource(t *testing.T) {
	full := ordersApp()
	full.Title, full.Description = "Orders", "A table of orders."
	full.CSP = AppCSP{
		ConnectDomains:  []string{"https://api.acme.example"},
		ResourceDomains: []string{"https://cdn.acme.example"},
		FrameDomains:    []string{"https://frame.acme.example"},
		BaseURIDomains:  []string{"https://base.acme.example"},
	}
	full.Permissions = []Permission{PermissionCamera, PermissionMicrophone, PermissionGeolocation, PermissionClipboardWrite}
	full.Domain = "orders.acme.example"
	full.PrefersBorder = new(false)

	partial := ordersApp()
	partial.CSP = AppCSP{ConnectDomains: []string{"https://api.acme.example"}, FrameDomains: []string{}}
	partial.Permissions = []Permission{PermissionClipboardWrite}

	emptyCSP := ordersApp()
	emptyCSP.CSP = AppCSP{ConnectDomains: []string{}}

	for name, tc := range map[string]struct {
		app  App
		meta string
	}{
		"no preferences": {ordersApp(), `null`},
		"empty CSP":      {emptyCSP, `null`},
		"partial": {partial, `{"ui":{"csp":{"connectDomains":["https://api.acme.example"]},
			"permissions":{"clipboardWrite":{}}}}`},
		"everything": {full, `{"ui":{
			"csp":{"connectDomains":["https://api.acme.example"],"resourceDomains":["https://cdn.acme.example"],
				"frameDomains":["https://frame.acme.example"],"baseUriDomains":["https://base.acme.example"]},
			"permissions":{"camera":{},"microphone":{},"geolocation":{},"clipboardWrite":{}},
			"domain":"orders.acme.example","prefersBorder":false}}`},
	} {
		t.Run(name, func(t *testing.T) {
			cs := appSession(t, AddApp(tc.app))
			list, err := cs.ListResources(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(list.Resources) != 1 {
				t.Fatalf("resources = %v, want the app", list.Resources)
			}
			entry := list.Resources[0]
			if entry.URI != ordersURI || entry.MIMEType != AppMIMEType || entry.Name != "orders" ||
				entry.Title != tc.app.Title || entry.Description != tc.app.Description {
				t.Errorf("list entry = %+v", entry)
			}
			assertJSON(t, "list _meta", entry.Meta, tc.meta)

			read, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: ordersURI})
			if err != nil {
				t.Fatal(err)
			}
			if len(read.Contents) != 1 {
				t.Fatalf("contents = %v, want one item", read.Contents)
			}
			item := read.Contents[0]
			if item.URI != ordersURI || item.MIMEType != AppMIMEType || item.Text != tc.app.HTML {
				t.Errorf("content item = %+v", item)
			}
			assertJSON(t, "content _meta", item.Meta, tc.meta)
		})
	}
}

func TestUIExtensionNeedsAnApp(t *testing.T) {
	with := appSession(t, AddApp(ordersApp())).InitializeResult().Capabilities
	assertJSON(t, "extensions with an app", with.Extensions, `{"io.modelcontextprotocol/ui":{}}`)
	without := appSession(t).InitializeResult().Capabilities
	assertJSON(t, "extensions without an app", without.Extensions, `null`)
}

// The spec needs only the scheme, so a URI may name its view by host or path.
func TestAppURIForms(t *testing.T) {
	for _, uri := range []string{"ui://acme/orders", "ui://acme", "ui:///orders"} {
		t.Run(uri, func(t *testing.T) {
			app := ordersApp()
			app.URI = uri
			if err := CheckOptions(AddApp(app)); err != nil {
				t.Fatal(err)
			}
			read, err := appSession(t, AddApp(app)).ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri})
			if err != nil {
				t.Fatal(err)
			}
			if len(read.Contents) != 1 || read.Contents[0].Text != app.HTML {
				t.Errorf("contents = %v", read.Contents)
			}
		})
	}
}

// Only the normal endpoint lists linked and app-only tools, so only it serves
// the app (with private cacheScope). Code mode lists search/execute with public
// cacheScope and no UI metadata.
func TestAppsOnBothHTTPViews(t *testing.T) {
	cfg := &config{executor: codemode.Run}
	SetServingMode("both", "")(cfg)
	AddApp(ordersApp("echo_echo", "echo_delete"))(cfg)
	PatchTool("echo_delete", func(d *ToolDef) { d.Visibility = []Visibility{VisibleToApp} })(cfg)
	cmd := Command("t", "1", generatedEchoTools, WithCodeMode(codemode.Run))
	runtime := mergeConfig(cfg)
	defs, dual, err := runtime.prepareViews(generatedEchoTools, filterOptions{}, cmd.Flags(), true)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := transportHandler(t.Context(), runtime.serverInfo("t", "1"), defs, httpServeOptions{authMode: authModeNone, dual: dual})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	for _, endpoint := range []string{"/mcp", "/mcp/code"} {
		t.Run(endpoint, func(t *testing.T) {
			plain := connectMCPWith(t, srv.URL+endpoint, http.DefaultClient, nil)
			ui := connectMCPWith(t, srv.URL+endpoint, http.DefaultClient, uiClient())
			extensions := plain.InitializeResult().Capabilities.Extensions
			read, err := plain.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: ordersURI})
			if endpoint == "/mcp" {
				assertJSON(t, "extensions", extensions, `{"io.modelcontextprotocol/ui":{}}`)
				if err != nil {
					t.Fatal(err)
				}
				if len(read.Contents) != 1 || read.Contents[0].Text != ordersApp().HTML {
					t.Errorf("contents = %v", read.Contents)
				}
			} else {
				assertJSON(t, "extensions", extensions, `null`)
				if err == nil {
					t.Errorf("code mode served the app: %v", read.Contents)
				}
			}

			plainList, err := plain.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			uiList, err := ui.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if endpoint == "/mcp" {
				if plainList.CacheScope != "private" || uiList.CacheScope != "private" {
					t.Errorf("normal cacheScope = (%q, %q), want private", plainList.CacheScope, uiList.CacheScope)
				}
				if _, ok := toolMetas(t, plain)["echo_delete"]; ok {
					t.Errorf("plain client on /mcp should not see app-only tool")
				}
				uiMetas := toolMetas(t, ui)
				assertJSON(t, "echo_echo", uiMetas["echo_echo"], ordersLink)
				assertJSON(t, "echo_delete", uiMetas["echo_delete"], ordersAppLink)
			} else {
				if plainList.CacheScope != "public" || uiList.CacheScope != "public" {
					t.Errorf("code cacheScope = (%q, %q), want public", plainList.CacheScope, uiList.CacheScope)
				}
				for _, tool := range uiList.Tools {
					if tool.Meta != nil {
						t.Errorf("code tool %q should have no _meta, got %v", tool.Name, tool.Meta)
					}
				}
			}
		})
	}
}

// appOnlyServer links both echo tools to one app and hides echo_delete from
// the model.
func appOnlyServer(t *testing.T, protocolVersions ...string) (serverInfo, []ToolDef) {
	t.Helper()
	cfg := &config{}
	AddApp(ordersApp("echo_echo", "echo_delete"))(cfg)
	PatchTool("echo_delete", func(d *ToolDef) { d.Visibility = []Visibility{VisibleToApp} })(cfg)
	runtime, defs, err := prepareTools(generatedEchoTools, cfg, filterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info := runtime.serverInfo("t", "1")
	info.settings.protocolVersions = protocolVersions
	return info, defs
}

func uiClient() *mcp.ClientOptions {
	capabilities := &mcp.ClientCapabilities{}
	capabilities.AddExtension(UIExtension, map[string]any{"mimeTypes": []string{AppMIMEType}})
	return &mcp.ClientOptions{Capabilities: capabilities}
}

func clientWithUIExtension(settings map[string]any) *mcp.ClientOptions {
	capabilities := &mcp.ClientCapabilities{}
	capabilities.Extensions = map[string]any{UIExtension: settings}
	return &mcp.ClientOptions{Capabilities: capabilities}
}

// Before 2026-07-28 the capabilities come from initialize, from then on from
// each request's _meta.
func TestAppOnlyToolsFollowClientCapabilities(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		for name, tc := range map[string]struct {
			client *mcp.ClientOptions
			listed bool
		}{
			"without the extension":  {nil, false},
			"null extension value":   {clientWithUIExtension(nil), false},
			"empty extension object": {clientWithUIExtension(map[string]any{}), false},
			"non-HTML UI mimeTypes":  {clientWithUIExtension(map[string]any{"mimeTypes": []string{"text/uri-list"}}), false},
			"with HTML UI mimeTypes": {uiClient(), true},
		} {
			t.Run(version+" "+name, func(t *testing.T) {
				info, defs := appOnlyServer(t, version)
				cs := sessionWith(t, info, defs, tc.client)
				if got := cs.InitializeResult().ProtocolVersion; got != version {
					t.Fatalf("negotiated %s, want %s", got, version)
				}

				metas := toolMetas(t, cs)
				if _, ok := metas["echo_delete"]; ok != tc.listed {
					t.Errorf("app-only tool listed = %t, want %t", ok, tc.listed)
				}
				assertJSON(t, "echo_echo _meta", metas["echo_echo"], ordersLink)
				res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "echo_delete", Arguments: map[string]any{}})
				if err != nil || res.IsError {
					t.Errorf("calling the app-only tool: result = %+v, err = %v", res, err)
				}
			})
		}
	}
}

// Over stateless HTTP the server only sees per-request client capabilities from
// 2026-07-28 on; both UI and non-UI clients can still call app-only tools.
func TestAppOnlyToolsOverHTTP(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		client  *mcp.ClientOptions
		listed  bool
	}{
		{"2025-11-25 non-UI", "2025-11-25", nil, true},
		{"2025-11-25 UI", "2025-11-25", uiClient(), true},
		{"2026-07-28 non-UI", "2026-07-28", nil, false},
		{"2026-07-28 UI", "2026-07-28", uiClient(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, defs := appOnlyServer(t, tc.version)
			server, err := buildServer(info, defs)
			if err != nil {
				t.Fatal(err)
			}
			handler, err := buildHTTPHandler(t.Context(), server, httpServeOptions{authMode: authModeNone})
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(handler)
			t.Cleanup(srv.Close)
			cs := connectMCPWith(t, srv.URL+"/mcp", http.DefaultClient, tc.client)
			if got := cs.InitializeResult().ProtocolVersion; got != tc.version {
				t.Fatalf("negotiated %s, want %s", got, tc.version)
			}
			if _, ok := toolMetas(t, cs)["echo_delete"]; ok != tc.listed {
				t.Errorf("app-only tool listed = %t, want %t", ok, tc.listed)
			}
			res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "echo_delete", Arguments: map[string]any{}})
			if err != nil || res.IsError {
				t.Errorf("CallTool(echo_delete): res=%+v err=%v", res, err)
			}
		})
	}
}

// Caller ReceivingMiddleware runs outside hideAppOnlyTools, so it sees the
// filtered list sent to each client.
func TestHideAppOnlyToolsRunsBeforeCallerMiddleware(t *testing.T) {
	var seen []string
	info, defs := appOnlyServer(t, "2026-07-28")
	info.receivingMiddleware = []mcp.Middleware{func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if list, ok := res.(*mcp.ListToolsResult); ok {
				seen = nil
				for _, tool := range list.Tools {
					seen = append(seen, tool.Name)
				}
			}
			return res, err
		}
	}}

	for name, tc := range map[string]struct {
		client *mcp.ClientOptions
		want   []string
	}{
		"non-UI client": {nil, []string{"echo_echo"}},
		"UI client":     {uiClient(), []string{"echo_delete", "echo_echo"}},
	} {
		t.Run(name, func(t *testing.T) {
			cs := sessionWith(t, info, defs, tc.client)
			if _, err := cs.ListTools(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(seen, tc.want) {
				t.Errorf("caller middleware saw %v, want %v", seen, tc.want)
			}
		})
	}
}

// Concurrent tools/list (mixed clients) and resources/read on a shared HTTP
// server must not race or share mutable Meta maps across responses.
func TestAppConcurrentHTTPReadsAndLists(t *testing.T) {
	app := ordersApp("echo_echo", "echo_delete")
	app.CSP = AppCSP{ConnectDomains: []string{"https://api.acme.example"}}
	app.Permissions = []Permission{PermissionClipboardWrite}
	app.PrefersBorder = new(true)

	cfg := &config{}
	AddApp(app)(cfg)
	PatchTool("echo_delete", func(d *ToolDef) { d.Visibility = []Visibility{VisibleToApp} })(cfg)
	runtime, defs, err := prepareTools(generatedEchoTools, cfg, filterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info := runtime.serverInfo("t", "1")
	info.receivingMiddleware = []mcp.Middleware{func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if read, ok := res.(*mcp.ReadResourceResult); ok && len(read.Contents) > 0 && read.Contents[0].Meta != nil {
				// Mutating one response's Meta must not race with or corrupt other reads.
				read.Contents[0].Meta["injected"] = true
			}
			return res, err
		}
	}}
	server, err := buildServer(info, defs)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := buildHTTPHandler(t.Context(), server, httpServeOptions{authMode: authModeNone})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	plain := connectMCPWith(t, srv.URL+"/mcp", http.DefaultClient, nil)
	ui := connectMCPWith(t, srv.URL+"/mcp", http.DefaultClient, uiClient())

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(3)
		go func() {
			defer wg.Done()
			if _, ok := toolMetas(t, plain)["echo_delete"]; ok {
				t.Errorf("plain client saw app-only tool")
			}
		}()
		go func() {
			defer wg.Done()
			if _, ok := toolMetas(t, ui)["echo_delete"]; !ok {
				t.Errorf("UI client missed app-only tool")
			}
		}()
		go func() {
			defer wg.Done()
			read, err := ui.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: ordersURI})
			if err != nil || len(read.Contents) != 1 {
				t.Errorf("ReadResource: %v", err)
				return
			}
			uiMeta, _ := read.Contents[0].Meta["ui"].(map[string]any)
			if uiMeta == nil || uiMeta["prefersBorder"] != true {
				t.Errorf("unexpected ui meta: %v", read.Contents[0].Meta)
			}
		}()
	}
	wg.Wait()
}

// A list that differs by client must not be shared between clients.
func TestAppOnlyToolsMakeTheToolListPrivate(t *testing.T) {
	info, defs := appOnlyServer(t)
	cfgRO := &config{}
	AddApp(ordersApp("echo_echo", "echo_delete"))(cfgRO)
	PatchTool("echo_delete", func(d *ToolDef) { d.Visibility = []Visibility{VisibleToApp} })(cfgRO)
	rtRO, defsRO, err := prepareTools(generatedEchoTools, cfgRO, filterOptions{readOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		cs   *mcp.ClientSession
		want string
	}{
		"app-only tool":                 {sessionWith(t, info, defs), "private"},
		"no app-only tool":              {appSession(t, AddApp(ordersApp("echo_echo"))), "public"},
		"read-only drops app-only tool": {sessionWith(t, rtRO.serverInfo("t", "1"), defsRO), "public"},
	} {
		t.Run(name, func(t *testing.T) {
			tools, err := tc.cs.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if tools.CacheScope != tc.want {
				t.Errorf("tools/list cacheScope = %q, want %q", tools.CacheScope, tc.want)
			}
			resources, err := tc.cs.ListResources(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			// The resource list hides the app from some clients.
			if resources.CacheScope != "private" {
				t.Errorf("resources/list cacheScope = %q, want private", resources.CacheScope)
			}
		})
	}
}

// The server serves what AddApp and AddTools were given, not what the caller's
// slices or pointers hold later.
func TestAddAppCopiesTheApp(t *testing.T) {
	border := true
	app := ordersApp("echo_echo")
	app.CSP = AppCSP{ConnectDomains: []string{"https://api.acme.example"}}
	app.Permissions = []Permission{PermissionClipboardWrite}
	app.PrefersBorder = &border
	opt := AddApp(app)
	app.Tools[0], app.CSP.ConnectDomains[0], app.Permissions[0], border = "echo_delete", "https://other.example", PermissionCamera, false

	vis := []Visibility{VisibleToApp}
	custom := noopTool("helper")
	custom.Visibility = vis
	addCustom := AddTools(custom)
	vis[0] = VisibleToModel

	cs := appSession(t, opt, addCustom)
	metas := toolMetas(t, cs)
	assertJSON(t, "echo_echo", metas["echo_echo"], ordersLink)
	assertJSON(t, "helper", metas["helper"], `{"ui":{"visibility":["app"]}}`)
	read, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: ordersURI})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, "content _meta", read.Contents[0].Meta,
		`{"ui":{"csp":{"connectDomains":["https://api.acme.example"]},"permissions":{"clipboardWrite":{}},"prefersBorder":true}}`)
}

// Errors that need no tool list also fail CheckOptions, which generate calls.
func TestAppValidation(t *testing.T) {
	with := func(edit func(*App)) Option {
		app := ordersApp()
		edit(&app)
		return AddApp(app)
	}
	read := func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) { return nil, nil }
	for name, tc := range map[string]struct {
		opts []Option
		want string
	}{
		"no URI":           {[]Option{with(func(a *App) { a.URI = "" })}, `app "": the URI`},
		"uppercase scheme": {[]Option{with(func(a *App) { a.URI = "UI://acme/orders" })}, `app "UI://acme/orders": the URI`},
		"port, no host":    {[]Option{with(func(a *App) { a.URI = "ui://:80/x" })}, `app "ui://:80/x": the URI`},
		"other scheme":     {[]Option{with(func(a *App) { a.URI = "https://acme/orders" })}, `app "https://acme/orders": the URI`},
		"opaque URI":       {[]Option{with(func(a *App) { a.URI = "ui:orders" })}, `app "ui:orders": the URI`},
		"nothing after ui": {[]Option{with(func(a *App) { a.URI = "ui://" })}, `app "ui://": the URI`},
		"unparsable URI":   {[]Option{with(func(a *App) { a.URI = "ui://acme/%zz" })}, `app "ui://acme/%zz": the URI`},
		"no name":          {[]Option{with(func(a *App) { a.Name = " " })}, `app "ui://acme/orders" has no name`},
		"no HTML":          {[]Option{with(func(a *App) { a.HTML = "\n" })}, `app "ui://acme/orders": no HTML`},
		"duplicate app":    {[]Option{AddApp(ordersApp()), AddApp(ordersApp())}, `app "ui://acme/orders": duplicate`},
		"URI of a resource": {[]Option{AddApp(ordersApp()), AddResource(&mcp.Resource{URI: ordersURI, Name: "r"}, read)},
			`resource "ui://acme/orders": duplicate resource URI`},
		"resource without a name": {[]Option{AddResource(&mcp.Resource{URI: "file:///x"}, read)}, `resource "file:///x" has no name`},
		"resource without a handler": {[]Option{AddResource(&mcp.Resource{URI: "file:///x", Name: "x"}, nil)},
			`resource "file:///x" has no handler`},
		"relative resource URI": {[]Option{AddResource(&mcp.Resource{URI: "x", Name: "x"}, read)}, `resource "x": the URI must be absolute`},
		"duplicate resource": {[]Option{AddResource(&mcp.Resource{URI: "file:///x", Name: "x"}, read), AddResource(&mcp.Resource{URI: "file:///x", Name: "y"}, read)},
			`resource "file:///x": duplicate resource URI`},
		"empty connect domain":  {[]Option{with(func(a *App) { a.CSP = AppCSP{ConnectDomains: []string{""}} })}, "empty CSP domain"},
		"empty resource domain": {[]Option{with(func(a *App) { a.CSP = AppCSP{ResourceDomains: []string{""}} })}, "empty CSP domain"},
		"empty frame domain":    {[]Option{with(func(a *App) { a.CSP = AppCSP{FrameDomains: []string{""}} })}, "empty CSP domain"},
		"empty base domain":     {[]Option{with(func(a *App) { a.CSP = AppCSP{BaseURIDomains: []string{""}} })}, "empty CSP domain"},
		"blank CSP domain":      {[]Option{with(func(a *App) { a.CSP = AppCSP{BaseURIDomains: []string{" "}} })}, `CSP domain " " must be a single source without spaces, ";" or ","`},
		"two origins in one":    {[]Option{with(func(a *App) { a.CSP = AppCSP{ConnectDomains: []string{"https://a.example https://b.example"}} })}, "must be a single source"},
		"CSP directive":         {[]Option{with(func(a *App) { a.CSP = AppCSP{ResourceDomains: []string{"https://a.example;script-src"}} })}, "must be a single source"},
		"CSP list":              {[]Option{with(func(a *App) { a.CSP = AppCSP{FrameDomains: []string{"https://a.example,https://b.example"}} })}, "must be a single source"},
		"space in URI":          {[]Option{with(func(a *App) { a.URI = "ui://acme/my orders" })}, `app "ui://acme/my orders": the URI`},
		"no host, query":        {[]Option{with(func(a *App) { a.URI = "ui://?x" })}, `app "ui://?x": the URI`},
		"no host, root path":    {[]Option{with(func(a *App) { a.URI = "ui:///" })}, `app "ui:///": the URI must start with "ui://" and name a host or a path`},
		"no host, fragment":     {[]Option{with(func(a *App) { a.URI = "ui:///#" })}, `app "ui:///#": the URI`},
		"HTML not UTF-8":        {[]Option{with(func(a *App) { a.HTML = "<p>caf\xe9</p>" })}, `app "ui://acme/orders": the HTML is not valid UTF-8`},
		"unknown permission": {[]Option{with(func(a *App) { a.Permissions = []Permission{"clipboard_write"} })},
			`app "ui://acme/orders": unknown permission "clipboard_write", want camera, microphone, geolocation, clipboardWrite`},
		"duplicate permission": {[]Option{with(func(a *App) { a.Permissions = []Permission{PermissionCamera, PermissionCamera} })},
			`app "ui://acme/orders": duplicate permission "camera", want each of camera, microphone, geolocation, clipboardWrite at most once`},
		"empty tool name":     {[]Option{with(func(a *App) { a.Tools = []string{""} })}, `app "ui://acme/orders": tool "": name must match`},
		"invalid tool name":   {[]Option{with(func(a *App) { a.Tools = []string{"orders list"} })}, `app "ui://acme/orders": tool "orders list": name must match`},
		"whitespace domain":   {[]Option{with(func(a *App) { a.Domain = " " })}, `app "ui://acme/orders": domain " " must not contain spaces or control characters`},
		"control char domain": {[]Option{with(func(a *App) { a.Domain = "orders.example\r\n" })}, `must not contain spaces or control characters`},
		"two apps name one tool": {[]Option{AddApp(ordersApp("echo_echo")), AddApp(App{URI: "ui://acme/second", Name: "second", HTML: "<p>2</p>", Tools: []string{"echo_echo"}})},
			`app "ui://acme/second": tool "echo_echo" is already linked to app "ui://acme/orders"`},
	} {
		t.Run(name, func(t *testing.T) {
			if err := CheckOptions(tc.opts...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("CheckOptions: err = %v, want %q", err, tc.want)
			}
			cfg := &config{}
			for _, o := range tc.opts {
				o(cfg)
			}
			if _, err := cfg.loadTools(generatedEchoTools); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("loadTools: err = %v, want %q", err, tc.want)
			}
			if _, err := buildServer(cfg.serverInfo("t", "1"), nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("buildServer: err = %v, want %q", err, tc.want)
			}
		})
	}
	if err := CheckOptions(AddApp(ordersApp("a_tool_only_the_server_knows"))); err != nil {
		t.Errorf("CheckOptions has no tools to check names against: %v", err)
	}
}

func TestAppLinkValidation(t *testing.T) {
	visibility := func(values ...Visibility) Option {
		return PatchTool("echo_echo", func(d *ToolDef) { d.Visibility = values })
	}
	for name, tc := range map[string]struct {
		opts []Option
		want string
	}{
		"app-only tool without any app": {[]Option{visibility(VisibleToApp)},
			`tool "echo_echo" is app-only, but the server has no apps`},
		"hidden app-only tool": {[]Option{AddApp(ordersApp()), visibility(VisibleToApp), KeepTools("echo_delete")},
			`tool "echo_echo" is app-only and removed by KeepTools, but app "ui://acme/orders" still needs it`},
		"hidden app-only tool with discovery": {[]Option{AddApp(ordersApp()), visibility(VisibleToApp), KeepTools("echo_delete"), DiscoverTools()},
			`tool "echo_echo" is app-only and removed by KeepTools`},
		"unknown tool":       {[]Option{AddApp(ordersApp("x"))}, `app "ui://acme/orders": no tool named x`},
		"every unknown tool": {[]Option{AddApp(ordersApp("a", "echo_echo", "b"))}, `app "ui://acme/orders": no tool named a, b`},
		"removed tool":       {[]Option{AddApp(ordersApp("echo_delete")), RemoveTools("echo_delete")}, `no tool named echo_delete`},
		"unknown visibility": {[]Option{AddApp(ordersApp("echo_echo")), visibility("user")},
			`tool "echo_echo": unknown visibility "user", want model, app`},
		"duplicate visibility": {[]Option{visibility(VisibleToApp, VisibleToApp)},
			`tool "echo_echo": duplicate visibility "app"`},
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

func TestAppInManifest(t *testing.T) {
	t.Cleanup(ResetForTest)
	Use(
		AddApp(ordersApp("echo_echo")),
		PatchTool("echo_delete", func(d *ToolDef) { d.Visibility = []Visibility{VisibleToApp} }),
	)
	runList := func(opts []Option, args ...string) (string, error) {
		t.Helper()
		cmd := Command("t", "1", generatedEchoTools, opts...)
		cmd.SetArgs(append([]string{"list"}, args...))
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&bytes.Buffer{})
		err := cmd.Execute()
		return out.String(), err
	}

	out, err := runList(nil)
	if err != nil {
		t.Fatal(err)
	}
	var tools []map[string]any
	if err := json.Unmarshal([]byte(out), &tools); err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 {
		t.Fatalf("listed %d tools, want 2", len(tools))
	}
	assertJSON(t, "echo_echo _meta", tools[0]["_meta"], ordersLink)
	assertJSON(t, "echo_delete _meta", tools[1]["_meta"], `{"ui":{"visibility":["app"]}}`)

	// A filter that drops the linked tool is not an error.
	if out, err := runList(nil, "--tools", "echo_delete"); err != nil || strings.Contains(out, "echo_echo") {
		t.Errorf("--tools did not filter: err=%v out=%s", err, out)
	}
	// Command options and Use options merge and report duplicate URIs.
	if _, err := runList([]Option{AddApp(ordersApp())}); err == nil || !strings.Contains(err.Error(), "duplicate resource URI") {
		t.Errorf("duplicate app between Command and Use: err = %v", err)
	}
	// Unknown tools named by an app fail `mcp list`.
	if _, err := runList([]Option{AddApp(App{URI: "ui://acme/bad", Name: "bad", HTML: "<p>x</p>", Tools: []string{"missing_tool"}})}); err == nil || !strings.Contains(err.Error(), "no tool named missing_tool") {
		t.Errorf("unknown app tool in mcp list: err = %v", err)
	}
}
