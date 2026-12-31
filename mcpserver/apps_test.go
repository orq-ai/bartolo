package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orq-ai/bartolo/mcpserver/codemode"
)

const ordersURI = "ui://acme/orders"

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
	appOnly := &ToolUI{ResourceURI: ordersURI, Visibility: []string{VisibleToApp}}
	custom := noopTool("custom")
	custom.UI = &ToolUI{ResourceURI: ordersURI}
	const link = `{"ui":{"resourceUri":"ui://acme/orders"}}`
	const appLink = `{"ui":{"resourceUri":"ui://acme/orders","visibility":["app"]}}`

	for name, tc := range map[string]struct {
		opts []Option
		tool string
		want string
	}{
		"named by the app":     {[]Option{AddApp(ordersApp("echo_echo"))}, "echo_echo", link},
		"not named by the app": {[]Option{AddApp(ordersApp("echo_echo"))}, "echo_delete", `null`},
		"patched": {[]Option{AddApp(ordersApp()),
			PatchTool("echo_echo", func(d *ToolDef) { d.UI = appOnly })}, "echo_echo", appLink},
		"named and patched keeps the visibility": {[]Option{AddApp(ordersApp("echo_echo")),
			PatchTool("echo_echo", func(d *ToolDef) { d.UI = appOnly })}, "echo_echo", appLink},
		"named, patch sets only the visibility": {[]Option{AddApp(ordersApp("echo_echo")),
			PatchTool("echo_echo", func(d *ToolDef) { d.UI = &ToolUI{Visibility: []string{VisibleToApp}} })}, "echo_echo", appLink},
		"custom tool sets UI":         {[]Option{AddApp(ordersApp()), AddTools(custom)}, "custom", link},
		"custom tool named by an app": {[]Option{AddApp(ordersApp("plain")), AddTools(noopTool("plain"))}, "plain", link},
		"renamed tool": {[]Option{AddApp(ordersApp("renamed")),
			PatchTool("echo_echo", func(d *ToolDef) { d.Name = "renamed" })}, "renamed", link},
		"visibility without a view": {[]Option{PatchTool("echo_echo",
			func(d *ToolDef) { d.UI = &ToolUI{Visibility: []string{VisibleToApp}} })}, "echo_echo", `{"ui":{"visibility":["app"]}}`},
		"named twice by one app":   {[]Option{AddApp(ordersApp("echo_echo", "echo_echo"))}, "echo_echo", link},
		"hidden tool may be named": {[]Option{AddApp(ordersApp("echo_echo", "echo_delete")), KeepTools("echo_echo")}, "echo_echo", link},
		"hidden tool visible to the model may be named": {[]Option{AddApp(ordersApp("echo_delete")), KeepTools("echo_echo"),
			PatchTool("echo_delete", func(d *ToolDef) { d.UI = &ToolUI{Visibility: []string{VisibleToModel, VisibleToApp}} })}, "echo_echo", `null`},
	} {
		t.Run(name, func(t *testing.T) {
			meta, ok := toolMetas(t, appSession(t, tc.opts...))[tc.tool]
			if !ok {
				t.Fatalf("%s is not listed", tc.tool)
			}
			assertJSON(t, "_meta", meta, tc.want)
		})
	}
}

// Two tools can share one ToolUI in custom code, so linking must not write to it.
func TestAppLinkDoesNotMutateSharedUI(t *testing.T) {
	shared := &ToolUI{Visibility: []string{VisibleToApp}}
	set := func(d *ToolDef) { d.UI = shared }
	second := App{URI: "ui://acme/second", Name: "second", HTML: "<p>2</p>", Tools: []string{"echo_delete"}}
	metas := toolMetas(t, appSession(t, AddApp(ordersApp("echo_echo")), AddApp(second),
		PatchTool("echo_echo", set), PatchTool("echo_delete", set)))
	assertJSON(t, "echo_echo", metas["echo_echo"], `{"ui":{"resourceUri":"ui://acme/orders","visibility":["app"]}}`)
	assertJSON(t, "echo_delete", metas["echo_delete"], `{"ui":{"resourceUri":"ui://acme/second","visibility":["app"]}}`)
	if shared.ResourceURI != "" {
		t.Errorf("the caller's ToolUI was changed: %+v", shared)
	}
}

func TestAppResource(t *testing.T) {
	border := false
	full := ordersApp()
	full.Title, full.Description = "Orders", "A table of orders."
	full.CSP = &AppCSP{
		ConnectDomains:  []string{"https://api.acme.example"},
		ResourceDomains: []string{"https://cdn.acme.example"},
		FrameDomains:    []string{"https://frame.acme.example"},
		BaseURIDomains:  []string{"https://base.acme.example"},
	}
	full.Permissions = AppPermissions{Camera: true, Microphone: true, Geolocation: true, ClipboardWrite: true}
	full.Domain = "orders.acme.example"
	full.PrefersBorder = &border

	partial := ordersApp()
	partial.CSP = &AppCSP{ConnectDomains: []string{"https://api.acme.example"}, FrameDomains: []string{}}
	partial.Permissions.ClipboardWrite = true

	emptyCSP := ordersApp()
	emptyCSP.CSP = &AppCSP{ConnectDomains: []string{}}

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

// Both HTTP endpoints serve the app, though code mode lists no linked tool.
func TestAppsOnBothHTTPViews(t *testing.T) {
	cfg := &config{executor: codemode.Run}
	SetServingMode("both", "")(cfg)
	AddApp(ordersApp("echo_echo"))(cfg)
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
			cs := connectMCP(t, srv.URL+endpoint, http.DefaultClient)
			assertJSON(t, "extensions", cs.InitializeResult().Capabilities.Extensions, `{"io.modelcontextprotocol/ui":{}}`)
			read, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: ordersURI})
			if err != nil {
				t.Fatal(err)
			}
			if len(read.Contents) != 1 || read.Contents[0].Text != ordersApp().HTML {
				t.Errorf("contents = %v", read.Contents)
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
	PatchTool("echo_delete", func(d *ToolDef) { d.UI = &ToolUI{Visibility: []string{VisibleToApp}} })(cfg)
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

// Before 2026-07-28 the capabilities come from initialize, from then on from
// each request's _meta.
func TestAppOnlyToolsFollowClientCapabilities(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		for name, tc := range map[string]struct {
			client *mcp.ClientOptions
			listed bool
		}{
			"without the extension": {nil, false},
			"with the extension":    {uiClient(), true},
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
				assertJSON(t, "echo_echo _meta", metas["echo_echo"], `{"ui":{"resourceUri":"ui://acme/orders"}}`)
				res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "echo_delete", Arguments: map[string]any{}})
				if err != nil || res.IsError {
					t.Errorf("calling the app-only tool: result = %+v, err = %v", res, err)
				}
			})
		}
	}
}

// The client never declares the extension. Over stateless HTTP the server only
// learns that from 2026-07-28 on.
func TestAppOnlyToolsOverHTTP(t *testing.T) {
	for version, listed := range map[string]bool{"2025-11-25": true, "2026-07-28": false} {
		t.Run(version, func(t *testing.T) {
			info, defs := appOnlyServer(t, version)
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
			cs := connectMCP(t, srv.URL+"/mcp", http.DefaultClient)
			if got := cs.InitializeResult().ProtocolVersion; got != version {
				t.Fatalf("negotiated %s, want %s", got, version)
			}
			if _, ok := toolMetas(t, cs)["echo_delete"]; ok != listed {
				t.Errorf("app-only tool listed = %t, want %t", ok, listed)
			}
		})
	}
}

// A list that differs by client must not be shared between clients.
func TestAppOnlyToolsMakeTheToolListPrivate(t *testing.T) {
	info, defs := appOnlyServer(t)
	for name, tc := range map[string]struct {
		cs   *mcp.ClientSession
		want string
	}{
		"app-only tool":    {sessionWith(t, info, defs), "private"},
		"no app-only tool": {appSession(t, AddApp(ordersApp("echo_echo"))), "public"},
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
			if resources.CacheScope != "public" {
				t.Errorf("resources/list cacheScope = %q, want public", resources.CacheScope)
			}
		})
	}
}

// The server serves what AddApp was given, not what the caller's slices hold later.
func TestAddAppCopiesTheApp(t *testing.T) {
	app := ordersApp("echo_echo")
	app.CSP = &AppCSP{ConnectDomains: []string{"https://api.acme.example"}}
	opt := AddApp(app)
	app.Tools[0], app.CSP.ConnectDomains[0] = "echo_delete", "https://other.example"

	cs := appSession(t, opt)
	assertJSON(t, "echo_echo", toolMetas(t, cs)["echo_echo"], `{"ui":{"resourceUri":"ui://acme/orders"}}`)
	read, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: ordersURI})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, "content _meta", read.Contents[0].Meta, `{"ui":{"csp":{"connectDomains":["https://api.acme.example"]}}}`)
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
		"empty connect domain":  {[]Option{with(func(a *App) { a.CSP = &AppCSP{ConnectDomains: []string{""}} })}, "empty CSP domain"},
		"empty resource domain": {[]Option{with(func(a *App) { a.CSP = &AppCSP{ResourceDomains: []string{""}} })}, "empty CSP domain"},
		"empty frame domain":    {[]Option{with(func(a *App) { a.CSP = &AppCSP{FrameDomains: []string{""}} })}, "empty CSP domain"},
		"empty base domain":     {[]Option{with(func(a *App) { a.CSP = &AppCSP{BaseURIDomains: []string{""}} })}, "empty CSP domain"},
		"blank CSP domain":      {[]Option{with(func(a *App) { a.CSP = &AppCSP{BaseURIDomains: []string{" "}} })}, `CSP domain " " must be a single source without spaces, ";" or ","`},
		"two origins in one":    {[]Option{with(func(a *App) { a.CSP = &AppCSP{ConnectDomains: []string{"https://a.example https://b.example"}} })}, "must be a single source"},
		"CSP directive":         {[]Option{with(func(a *App) { a.CSP = &AppCSP{ResourceDomains: []string{"https://a.example;script-src"}} })}, "must be a single source"},
		"CSP list":              {[]Option{with(func(a *App) { a.CSP = &AppCSP{FrameDomains: []string{"https://a.example,https://b.example"}} })}, "must be a single source"},
		"space in URI":          {[]Option{with(func(a *App) { a.URI = "ui://acme/my orders" })}, `app "ui://acme/my orders": the URI`},
		"no host, query":        {[]Option{with(func(a *App) { a.URI = "ui://?x" })}, `app "ui://?x": the URI`},
		"no host, root path":    {[]Option{with(func(a *App) { a.URI = "ui:///" })}, `app "ui:///": the URI must start with "ui://" and name a host or a path`},
		"no host, fragment":     {[]Option{with(func(a *App) { a.URI = "ui:///#" })}, `app "ui:///#": the URI`},
		"HTML not UTF-8":        {[]Option{with(func(a *App) { a.HTML = "<p>caf\xe9</p>" })}, `app "ui://acme/orders": the HTML is not valid UTF-8`},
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
	second := App{URI: "ui://acme/second", Name: "second", HTML: "<p>2</p>", Tools: []string{"echo_echo"}}
	ui := func(ui ToolUI) Option {
		return PatchTool("echo_echo", func(d *ToolDef) { d.UI = &ui })
	}
	for name, tc := range map[string]struct {
		opts []Option
		want string
	}{
		"hidden app-only tool": {[]Option{ui(ToolUI{Visibility: []string{VisibleToApp}}), KeepTools("echo_delete")},
			`tool "echo_echo" is app-only and removed by KeepTools, so it can never be called`},
		"hidden app-only tool with discovery": {[]Option{ui(ToolUI{Visibility: []string{VisibleToApp}}), KeepTools("echo_delete"), DiscoverTools()},
			`tool "echo_echo" is app-only and removed by KeepTools`},
		"unknown tool":       {[]Option{AddApp(ordersApp("x"))}, `app "ui://acme/orders": no tool named x`},
		"every unknown tool": {[]Option{AddApp(ordersApp("a", "echo_echo", "b"))}, `app "ui://acme/orders": no tool named a, b`},
		"removed tool":       {[]Option{AddApp(ordersApp("echo_delete")), RemoveTools("echo_delete")}, `no tool named echo_delete`},
		"patched to another app": {[]Option{AddApp(ordersApp()), AddApp(second), ui(ToolUI{ResourceURI: ordersURI})},
			`app "ui://acme/second": tool "echo_echo" is already linked to app "ui://acme/orders"`},
		"unregistered app": {[]Option{ui(ToolUI{ResourceURI: ordersURI})}, `tool "echo_echo": no app with URI "ui://acme/orders"`},
		"empty UI":         {[]Option{AddApp(ordersApp()), ui(ToolUI{})}, `tool "echo_echo": empty UI: set ResourceURI or Visibility`},
		"link to a plain resource": {[]Option{AddResource(&mcp.Resource{URI: ordersURI, Name: "r"},
			func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) { return nil, nil }),
			ui(ToolUI{ResourceURI: ordersURI})}, `no app with URI "ui://acme/orders"`},
		"unknown visibility": {[]Option{AddApp(ordersApp()), ui(ToolUI{ResourceURI: ordersURI, Visibility: []string{"user"}})},
			`tool "echo_echo": unknown visibility "user"`},
		"duplicate visibility": {[]Option{AddApp(ordersApp()), ui(ToolUI{ResourceURI: ordersURI, Visibility: []string{"app", "app"}})},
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
	Use(AddApp(ordersApp("echo_echo")))
	list := func(args ...string) string {
		t.Helper()
		cmd := Command("t", "1", generatedEchoTools)
		cmd.SetArgs(append([]string{"list"}, args...))
		var out bytes.Buffer
		cmd.SetOut(&out)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	var tools []map[string]any
	if err := json.Unmarshal([]byte(list()), &tools); err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 {
		t.Fatalf("listed %d tools, want 2", len(tools))
	}
	assertJSON(t, "echo_echo _meta", tools[0]["_meta"], `{"ui":{"resourceUri":"ui://acme/orders"}}`)
	if _, ok := tools[1]["_meta"]; ok {
		t.Errorf("an unlinked tool has _meta: %v", tools[1])
	}
	// A filter that drops the linked tool is not an error.
	if out := list("--tools", "echo_delete"); strings.Contains(out, "echo_echo") {
		t.Errorf("--tools did not filter: %s", out)
	}
}
