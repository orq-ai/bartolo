package main

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func headerSpec(annotation string) string {
	return `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /widgets:
    post:
      operationId: CreateWidget
      parameters:
        - name: region
          in: query
          schema: ` + annotation + `
          x-bartolo-mcp-header: Region
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                tenant: {type: string, x-bartolo-mcp-header: Tenant}
      responses: {"200": {description: ok}}
`
}

// SEP-2243: an annotated parameter or body property carries x-mcp-header, so
// clients mirror its value into an Mcp-Param-* header.
func TestMCPHeaderAnnotation(t *testing.T) {
	op := findOp(mustProcessAPI(t, "t", loadTestSpec(t, headerSpec("{type: string}"))), "/widgets", "post")
	schema := schemaOf(t, op.MCP.InputSchema)
	if got := propOf(t, schema, "region")["x-mcp-header"]; got != "Region" {
		t.Errorf("region x-mcp-header = %v", got)
	}
	if got := propOf(t, schema, "tenant")["x-mcp-header"]; got != "Tenant" {
		t.Errorf("tenant x-mcp-header = %v", got)
	}
	resolveSchema(t, "annotated input", op.MCP.InputSchema)
}

func TestMCPHeaderAnnotationRejectsWhatTheSDKRefuses(t *testing.T) {
	for name, spec := range map[string]string{
		"array value": headerSpec("{type: array, items: {type: string}}"),
		"nullable":    headerSpec("{type: [string, \"null\"]}"),
		"bad name":    strings.Replace(headerSpec("{type: string}"), "x-bartolo-mcp-header: Region", `x-bartolo-mcp-header: "Re gion"`, 1),
		"duplicate":   strings.Replace(headerSpec("{type: string}"), "x-bartolo-mcp-header: Tenant", "x-bartolo-mcp-header: region", 1),
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("expected generation to fail")
				}
			}()
			mustProcessAPI(t, "t", loadTestSpec(t, spec))
		})
	}
}

func intPtr(n int) *int    { return &n }
func boolPtr(b bool) *bool { return &b }

// appHTML has what a careless quoting would break: backquotes, quotes, a
// backslash, template braces and newlines.
const appHTML = "<!doctype html>\n<script>const s = `a ${1} \"b\" \\n {{ .X }}`;</script>\n"

func fullMCPConfig() *MCPConfig {
	return &MCPConfig{
		Title:            "Acme",
		CodeMode:         true,
		Mode:             "both",
		CodeModeEndpoint: "/v2/compact",
		SetupPage:        true,
		Description:      "Acme's API as MCP tools.",
		WebsiteURL:       "https://acme.example",
		Icons:            []MCPIconConfig{{Src: "https://acme.example/icon.png", MIMEType: "image/png", Sizes: []string{"48x48"}}},
		ListTTLSeconds:   intPtr(120),
		TraceContext:     boolPtr(false),
		ProtocolVersions: []string{"2026-07-28", "2025-11-25"},
		ServerCard:       &MCPServerCardConfig{Name: "example.acme/api", Endpoint: "/v2/mcp", Repository: "https://github.com/acme/mcp"},
		Apps: []MCPAppConfig{{
			URI: "ui://acme/orders", Name: "orders", Title: "Orders", Description: "A table of orders.",
			HTML: "apps/orders.html", content: appHTML, Tools: []string{"orders_list"},
			AppTools:    []string{"orders_refresh"},
			CSP:         &MCPAppCSPConfig{ConnectDomains: []string{"https://api.acme.example"}},
			Permissions: []string{"clipboardWrite"}, PrefersBorder: boolPtr(false),
		}, {
			URI: "ui://acme/plain", Name: "plain", HTML: "apps/plain.html", content: "<p>plain</p>",
		}},
	}
}

// writeFiles moves the test into an empty directory holding files.
func writeFiles(t *testing.T, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// check reads nothing: the files the apps name do not exist here.
func TestMCPConfigCheck(t *testing.T) {
	writeFiles(t, nil)
	if err := fullMCPConfig().check(); err != nil {
		t.Fatalf("a valid config was refused: %v", err)
	}
	var none *MCPConfig
	if err := none.check(); err != nil {
		t.Errorf("no mcp block must be valid: %v", err)
	}
	longest := fullMCPConfig()
	longest.ListTTLSeconds = intPtr(int(math.MaxInt64 / time.Second))
	if err := longest.check(); err != nil {
		t.Errorf("the longest TTL a Duration holds was refused: %v", err)
	}
	for name, tc := range map[string]struct {
		mutate func(*MCPConfig)
		want   string
	}{
		"unknown protocol version": {func(c *MCPConfig) { c.ProtocolVersions = []string{"1999-01-01"} }, `protocol version "1999-01-01" is not supported`},
		"negative TTL":             {func(c *MCPConfig) { c.ListTTLSeconds = intPtr(-1) }, `mcp.list_ttl_seconds cannot be negative`},
		"TTL past a Duration":      {func(c *MCPConfig) { c.ListTTLSeconds = intPtr(10000000000) }, `mcp.list_ttl_seconds is too large`},
		"card without description": {func(c *MCPConfig) { c.Description = "" }, `a server card needs a description`},
		"card name not namespaced": {func(c *MCPConfig) { c.ServerCard.Name = "acme" }, `server card name "acme"`},
		"relative website":         {func(c *MCPConfig) { c.WebsiteURL = "acme.example" }, `website URL "acme.example"`},
		"icon not a URL":           {func(c *MCPConfig) { c.Icons[0].Src = "icon.png" }, `icon "icon.png"`},
		"unknown mode":             {func(c *MCPConfig) { c.Mode = "automatic" }, `unknown MCP mode "automatic"`},
		"setup without card":       {func(c *MCPConfig) { c.ServerCard = nil }, `setup page requires a server card`},
		"overlapping endpoints":    {func(c *MCPConfig) { c.CodeModeEndpoint = c.ServerCard.Endpoint }, `need distinct paths`},
		"unlinked code endpoint":   {func(c *MCPConfig) { c.Mode, c.CodeMode = "normal", false }, `mcp.code_mode_endpoint requires`},
		"unknown app permission":   {func(c *MCPConfig) { c.Apps[0].Permissions = []string{"clipboard-write"} }, `unknown permission "clipboard-write"`},
		"app without a name":       {func(c *MCPConfig) { c.Apps[0].Name = "" }, `has no name`},
		"app URI not ui://":        {func(c *MCPConfig) { c.Apps[0].URI = "https://acme.example/orders" }, `the URI must start with "ui://"`},
		"duplicate app URI":        {func(c *MCPConfig) { c.Apps[1].URI = c.Apps[0].URI }, `duplicate resource URI`},
		"empty CSP origin":         {func(c *MCPConfig) { c.Apps[0].CSP.ConnectDomains = []string{""} }, `empty CSP domain`},
		"app HTML never loaded":    {func(c *MCPConfig) { c.Apps[0].content = "" }, `app "ui://acme/orders": no HTML`},
	} {
		c := fullMCPConfig()
		tc.mutate(c)
		if err := c.check(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want it to contain %q", name, err, tc.want)
		}
	}
}

func TestMCPListTTLTooLargeFailsGenerate(t *testing.T) {
	writeFiles(t, map[string]string{"openapi.yaml": headerSpec("{type: string}")})
	err := generateProject("openapi.yaml", &ProjectConfig{AppName: "acme", MCP: &MCPConfig{ListTTLSeconds: intPtr(10000000000)}}, false)
	if err == nil || err.Error() != ".bartolo.json mcp.list_ttl_seconds is too large" {
		t.Fatalf("error = %v", err)
	}
}

// assertNoZero reports every zero value in v and the structs below it.
func assertNoZero(t *testing.T, v reflect.Value, path string) {
	t.Helper()
	if v.IsZero() || (v.Kind() == reflect.Slice && v.Len() == 0) {
		t.Errorf("%s is not set", path)
		return
	}
	if v.Kind() == reflect.Pointer && v.Elem().Kind() == reflect.Struct {
		v = v.Elem()
	}
	if v.Kind() == reflect.Struct {
		for i := range v.NumField() {
			assertNoZero(t, v.Field(i), path+"."+v.Type().Field(i).Name)
		}
	}
}

func TestMCPRuntimeAppSetsEveryField(t *testing.T) {
	app := MCPAppConfig{
		URI: "ui://acme/orders", Name: "orders", Title: "Orders", Description: "A table of orders.",
		HTML: "apps/orders.html", content: appHTML, Tools: []string{"orders_list"},
		AppTools: []string{"orders_refresh"},
		CSP: &MCPAppCSPConfig{
			ConnectDomains: []string{"https://a.example"}, ResourceDomains: []string{"https://b.example"},
			FrameDomains: []string{"https://c.example"}, BaseURIDomains: []string{"https://d.example"},
		},
		Permissions: []string{"camera", "microphone", "geolocation", "clipboardWrite"},
		Domain:      "orders.example", PrefersBorder: boolPtr(false),
	}
	assertNoZero(t, reflect.ValueOf(app.runtimeApp()), "App")
}

// Every option the mcp block can produce must render as valid Go.
func TestMCPConfigRendersValidGo(t *testing.T) {
	api := mustProcessAPI(t, "acme", loadTestSpec(t, headerSpec("{type: string}")))
	api.MCPConfig = fullMCPConfig()
	src := renderCommandTemplate("templates/generated_mcp.tmpl", buildMCPTemplateData(api))
	if _, err := parser.ParseFile(token.NewFileSet(), "mcp_tools.go", src, 0); err != nil {
		t.Fatalf("generated mcp_tools.go does not parse: %v\n%s", err, src)
	}
	for _, want := range []string{
		`mcpserver.SetInstructions(mcpInstructions)`,
		`"github.com/orq-ai/bartolo/mcpserver/codemode"`,
		`mcpserver.WithCodeMode(codemode.Run)`,
		`mcpserver.SetServingMode("both", "/v2/compact")`,
		`mcpserver.PublishSetupPage()`,
		`mcpserver.SetListTTL(120 * time.Second)`,
		`mcpserver.SetTraceContext(false)`,
		`mcpserver.SetProtocolVersions([]string{"2026-07-28", "2025-11-25"}...)`,
		`mcpserver.SetMetadata(mcpserver.Metadata{Title: "Acme", Description: "Acme's API as MCP tools.", WebsiteURL: "https://acme.example", ` +
			`Icons: []mcpserver.Icon{{Src: "https://acme.example/icon.png", MIMEType: "image/png", Sizes: []string{"48x48"}}}})`,
		`mcpserver.PublishServerCard(mcpserver.ServerCard{Name: "example.acme/api", Endpoint: "/v2/mcp", PublicURL: "", Repository: "https://github.com/acme/mcp"})`,
		`"time"`,
		`mcpserver.AddApp(mcpserver.App{URI: "ui://acme/orders", Name: "orders", Title: "Orders", Description: "A table of orders.", HTML: ` + strconv.Quote(appHTML) +
			`, Tools: []string{"orders_list"}, AppOnlyTools: []string{"orders_refresh"}, File: "apps/orders.html", CSP: mcpserver.AppCSP{ConnectDomains: []string{"https://api.acme.example"}}, ` +
			`Permissions: []mcpserver.Permission{"clipboardWrite"}, PrefersBorder: new(false)})`,
		`mcpserver.AddApp(mcpserver.App{URI: "ui://acme/plain", Name: "plain", HTML: "<p>plain</p>", File: "apps/plain.html"})`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated source lacks %s", want)
		}
	}
	goMod := renderTemplate("templates/go.mod.tmpl", nil, map[string]string{"ModulePath": "example.com/acme"})
	if !strings.Contains(goMod, "\ngo 1.26") {
		t.Errorf("templates/go.mod.tmpl must declare go 1.26 for new(bool) syntax:\n%s", goMod)
	}
}

// Every documented key of an apps entry must survive bartolo rewriting
// .bartolo.json, and the HTML itself must stay out of it.
func TestMCPAppConfigJSONRoundTrip(t *testing.T) {
	const entry = `{
		"uri": "ui://acme/orders", "name": "orders", "title": "Orders", "description": "A table of orders.",
		"html": "apps/orders.html", "tools": ["orders_list"], "app_tools": ["orders_refresh"],
		"csp": {"connect_domains": ["https://a.example"], "resource_domains": ["https://b.example"],
			"frame_domains": ["https://c.example"], "base_uri_domains": ["https://d.example"]},
		"permissions": ["camera", "microphone", "geolocation", "clipboardWrite"],
		"domain": "orders.example", "prefers_border": false
	}`
	var app MCPAppConfig
	decoder := json.NewDecoder(strings.NewReader(entry))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&app); err != nil {
		t.Fatal(err)
	}
	app.content = appHTML
	data, err := json.Marshal(app)
	if err != nil {
		t.Fatal(err)
	}
	assert.JSONEq(t, entry, string(data))

	source := appOptionSource(app.runtimeApp())
	for _, part := range []string{
		`AppOnlyTools: []string{"orders_refresh"}, File: "apps/orders.html"`,
		`ConnectDomains: []string{"https://a.example"}, ResourceDomains: []string{"https://b.example"}`,
		`FrameDomains: []string{"https://c.example"}, BaseURIDomains: []string{"https://d.example"}`,
		`Permissions: []mcpserver.Permission{"camera", "microphone", "geolocation", "clipboardWrite"}`,
		`Domain: "orders.example"`,
		`PrefersBorder: new(false)`,
	} {
		if !strings.Contains(source, part) {
			t.Errorf("source lacks %s\n%s", part, source)
		}
	}
	app.PrefersBorder = boolPtr(true)
	if s := appOptionSource(app.runtimeApp()); !strings.Contains(s, `PrefersBorder: new(true)`) {
		t.Errorf("prefers_border=true missing:\n%s", s)
	}
	app.PrefersBorder = nil
	if s := appOptionSource(app.runtimeApp()); strings.Contains(s, `PrefersBorder`) {
		t.Errorf("nil prefers_border should be omitted:\n%s", s)
	}
}

// File is what --apps-dir joins to its directory, so only a path that stays
// inside it is written.
func TestMCPAppFile(t *testing.T) {
	for html, want := range map[string]string{
		"apps/orders.html":           "apps/orders.html",
		"./apps//x/../orders.html":   "apps/orders.html",
		"../apps/orders.html":        "",
		"apps/../../orders.html":     "",
		"/srv/acme/apps/orders.html": "",
		"":                           "",
	} {
		app := (&MCPAppConfig{URI: "ui://acme/orders", Name: "orders", HTML: html, content: appHTML}).runtimeApp()
		assert.Equal(t, want, app.File, "html %q", html)
		if want == "" {
			assert.NotContains(t, appOptionSource(app), "File:", "html %q", html)
		}
	}
}

// The html path is relative to .bartolo.json. A file generate cannot use fails
// before anything is written, and the error names it.
func TestMCPAppHTMLFile(t *testing.T) {
	writeFiles(t, map[string]string{
		"apps/orders.html": appHTML, "apps/empty.html": " \n", "apps/latin1.html": "<p>caf\xe9</p>",
		"openapi.yaml": headerSpec("{type: string}"),
	})
	project := func(html string) *ProjectConfig {
		return &ProjectConfig{AppName: "acme", MCP: &MCPConfig{
			Apps: []MCPAppConfig{{URI: "ui://acme/orders", Name: "orders", HTML: html}},
		}}
	}
	for html, want := range map[string]string{
		"apps/missing.html": `.bartolo.json mcp.apps[0].html "apps/missing.html": no such file or directory`,
		"apps/empty.html":   `.bartolo.json mcp.apps[0].html "apps/empty.html": the file is empty`,
		"apps/latin1.html":  `.bartolo.json mcp.apps[0].html "apps/latin1.html": the file is not valid UTF-8`,
		"":                  `.bartolo.json mcp.apps[0].html is required (app "ui://acme/orders")`,
	} {
		err := generateProject("openapi.yaml", project(html), false)
		if err == nil || err.Error() != want {
			t.Errorf("html %q: error = %v, want %s", html, err, want)
		}
		if _, err := os.Stat("cli"); !os.IsNotExist(err) {
			t.Fatalf("html %q: generation wrote files before failing", html)
		}
	}

	if err := generateProject("openapi.yaml", project("apps/orders.html"), false); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join("cli", "generated", "mcp_tools.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), strconv.Quote(appHTML)) {
		t.Errorf("generated source lacks the HTML:\n%s", source)
	}
}

// Target conflicts are reported before reading app HTML files from disk.
func TestMCPAppTargetConflictCheckedBeforeLoadingHTML(t *testing.T) {
	writeFiles(t, map[string]string{"openapi.yaml": headerSpec("{type: string}")})
	err := generateProject("openapi.yaml", &ProjectConfig{
		AppName: "acme",
		Targets: []string{"cli"},
		MCP: &MCPConfig{
			Apps: []MCPAppConfig{{URI: "ui://acme/orders", Name: "orders", HTML: "apps/missing.html"}},
		},
	}, false)
	want := `.bartolo.json: add "mcp" to targets or remove the mcp block`
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %s", err, want)
	}
}

// Sync loads app HTML both without a spec (preserving mcp.apps in .bartolo.json)
// and with a spec (re-embedding updated HTML in generated mcp_tools.go).
func TestMCPAppSync(t *testing.T) {
	const configJSON = `{"app_name": "acme", "module_path": "example.com/acme",
		"mcp": {"apps": [{"uri": "ui://acme/orders", "name": "orders", "html": "apps/orders.html"}]}}`

	t.Run("without spec preserves apps config", func(t *testing.T) {
		writeFiles(t, map[string]string{"apps/orders.html": appHTML, ".bartolo.json": configJSON})
		t.Setenv("PATH", "") // keeps sync from running go mod tidy
		if err := syncProject(""); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join("cmd", "acme", "main.go")); err != nil {
			t.Fatal(err)
		}
		saved, err := os.ReadFile(".bartolo.json")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(saved), `"ui://acme/orders"`) || strings.Contains(string(saved), "<!doctype html>") {
			t.Errorf(".bartolo.json should keep mcp.apps without HTML content:\n%s", saved)
		}
	})

	t.Run("without spec fails on missing HTML", func(t *testing.T) {
		writeFiles(t, map[string]string{".bartolo.json": configJSON})
		err := syncProject("")
		if err == nil || !strings.Contains(err.Error(), `mcp.apps[0].html "apps/orders.html"`) {
			t.Fatalf("error = %v, want missing HTML error", err)
		}
	})

	t.Run("with spec embeds updated HTML", func(t *testing.T) {
		const updated = "<!doctype html><title>Updated</title>\n"
		writeFiles(t, map[string]string{
			"apps/orders.html": updated,
			"openapi.yaml":     headerSpec("{type: string}"),
			".bartolo.json":    configJSON,
		})
		t.Setenv("PATH", "")
		if err := syncProject("openapi.yaml"); err != nil {
			t.Fatal(err)
		}
		src, err := os.ReadFile(filepath.Join("cli", "generated", "mcp_tools.go"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), strconv.Quote(updated)) {
			t.Errorf("mcp_tools.go lacks updated HTML:\n%s", src)
		}
	})
}

// The runtime refuses a permission the spec does not name, and generate reports
// it before writing anything.
func TestMCPAppUnknownPermissionFailsGenerate(t *testing.T) {
	writeFiles(t, map[string]string{"apps/orders.html": appHTML, "openapi.yaml": headerSpec("{type: string}")})
	err := generateProject("openapi.yaml", &ProjectConfig{AppName: "acme", MCP: &MCPConfig{
		Apps: []MCPAppConfig{{URI: "ui://acme/orders", Name: "orders", HTML: "apps/orders.html", Permissions: []string{"usb"}}},
	}}, false)
	want := `.bartolo.json mcp: app "ui://acme/orders": unknown permission "usb", want camera, microphone, geolocation, clipboardWrite`
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %s", err, want)
	}
	if _, err := os.Stat("cli"); !os.IsNotExist(err) {
		t.Fatal("generation wrote files before failing")
	}
}
