package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orq-ai/bartolo/mcpserver"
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
			CSP:         &MCPAppCSPConfig{ConnectDomains: []string{"https://api.acme.example"}},
			Permissions: []string{"clipboard_write"}, PrefersBorder: boolPtr(false),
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
		CSP: &MCPAppCSPConfig{
			ConnectDomains: []string{"https://a.example"}, ResourceDomains: []string{"https://b.example"},
			FrameDomains: []string{"https://c.example"}, BaseURIDomains: []string{"https://d.example"},
		},
		Permissions: []string{"camera", "microphone", "geolocation", "clipboard_write"},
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
		`mcpserver.SetProtocolVersions("2026-07-28", "2025-11-25")`,
		`mcpserver.SetMetadata(mcpserver.Metadata{Title: "Acme", Description: "Acme's API as MCP tools.", WebsiteURL: "https://acme.example", ` +
			`Icons: []mcpserver.Icon{mcpserver.Icon{Src: "https://acme.example/icon.png", MIMEType: "image/png", Sizes: []string{"48x48"}}}})`,
		`mcpserver.PublishServerCard(mcpserver.ServerCard{Name: "example.acme/api", Endpoint: "/v2/mcp", Repository: "https://github.com/acme/mcp"})`,
		`"time"`,
		`mcpserver.AddApp(mcpserver.App{URI: "ui://acme/orders", Name: "orders", Title: "Orders", Description: "A table of orders.", HTML: ` + strconv.Quote(appHTML) +
			`, Tools: []string{"orders_list"}, CSP: &mcpserver.AppCSP{ConnectDomains: []string{"https://api.acme.example"}}, ` +
			`Permissions: mcpserver.AppPermissions{ClipboardWrite: true}, PrefersBorder: new(false)})`,
		`mcpserver.AddApp(mcpserver.App{URI: "ui://acme/plain", Name: "plain", HTML: "<p>plain</p>"})`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated source lacks %s", want)
		}
	}
}

// fill sets v and everything below it to a non-zero value, and records the
// struct fields it passed as "Type.Field" and the strings it wrote.
func fill(t *testing.T, v reflect.Value, path string, fields, values map[string]bool) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		v.SetString(path)
		values[path] = true
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(t, v.Elem(), path, fields, values)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 2, 2))
		for i := range v.Len() {
			fill(t, v.Index(i), path+"."+strconv.Itoa(i), fields, values)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			name := v.Type().Field(i).Name
			fields[v.Type().String()+"."+name] = true
			fill(t, v.Field(i), path+"."+name, fields, values)
		}
	default:
		t.Fatalf("%s: teach fill and goLiteral about %s", path, v.Type())
	}
}

// Every field of mcpserver.App, nested ones included, reaches the generated
// source.
func TestMCPAppSourceHasEveryField(t *testing.T) {
	var app mcpserver.App
	wantFields, wantValues := map[string]bool{}, map[string]bool{}
	fill(t, reflect.ValueOf(&app).Elem(), "App", wantFields, wantValues)

	source := goLiteral(reflect.ValueOf(app))
	expr, err := parser.ParseExpr(source)
	if err != nil {
		t.Fatalf("source does not parse: %v\n%s", err, source)
	}
	gotFields, gotValues := map[string]bool{}, map[string]bool{}
	ast.Inspect(expr, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CompositeLit:
			for _, element := range node.Elts {
				if field, ok := element.(*ast.KeyValueExpr); ok {
					gotFields[types.ExprString(node.Type)+"."+types.ExprString(field.Key)] = true
				}
			}
		case *ast.BasicLit:
			value, err := strconv.Unquote(node.Value)
			if err != nil {
				t.Fatalf("%s: %v", node.Value, err)
			}
			gotValues[value] = true
		}
		return true
	})
	if !reflect.DeepEqual(gotFields, wantFields) {
		t.Errorf("fields = %v, want %v\n%s", gotFields, wantFields, source)
	}
	if !reflect.DeepEqual(gotValues, wantValues) {
		t.Errorf("strings = %v, want %v\n%s", gotValues, wantValues, source)
	}
}

// Every documented key of an apps entry must survive bartolo rewriting
// .bartolo.json, and the HTML itself must stay out of it.
func TestMCPAppConfigJSONRoundTrip(t *testing.T) {
	const entry = `{
		"uri": "ui://acme/orders", "name": "orders", "title": "Orders", "description": "A table of orders.",
		"html": "apps/orders.html", "tools": ["orders_list"],
		"csp": {"connect_domains": ["https://a.example"], "resource_domains": ["https://b.example"],
			"frame_domains": ["https://c.example"], "base_uri_domains": ["https://d.example"]},
		"permissions": ["camera", "microphone", "geolocation", "clipboard_write"],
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

	source := goLiteral(reflect.ValueOf(app.runtimeApp()))
	for _, part := range []string{
		`ConnectDomains: []string{"https://a.example"}, ResourceDomains: []string{"https://b.example"}`,
		`FrameDomains: []string{"https://c.example"}, BaseURIDomains: []string{"https://d.example"}`,
		`Camera: true, Microphone: true, Geolocation: true, ClipboardWrite: true`,
		`Domain: "orders.example"`,
	} {
		if !strings.Contains(source, part) {
			t.Errorf("source lacks %s\n%s", part, source)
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

// A sync with no spec only writes the scaffold, and still has to load the apps.
func TestMCPAppSyncWithoutSpec(t *testing.T) {
	writeFiles(t, map[string]string{
		"apps/orders.html": appHTML,
		".bartolo.json": `{"app_name": "acme", "module_path": "example.com/acme",
			"mcp": {"apps": [{"uri": "ui://acme/orders", "name": "orders", "html": "apps/orders.html"}]}}`,
	})
	t.Setenv("PATH", "") // keeps sync from running go mod tidy
	syncCmd(nil, nil)
	if _, err := os.Stat(filepath.Join("cmd", "acme", "main.go")); err != nil {
		t.Fatal(err)
	}
}

// Each permission in the config sets its own field and no other.
func TestMCPAppPermissions(t *testing.T) {
	want := map[string]mcpserver.AppPermissions{
		"camera":          {Camera: true},
		"microphone":      {Microphone: true},
		"geolocation":     {Geolocation: true},
		"clipboard_write": {ClipboardWrite: true},
	}
	for _, permission := range mcpAppPermissions {
		app := MCPAppConfig{Permissions: []string{permission.name}}
		if got := app.runtimeApp().Permissions; got != want[permission.name] {
			t.Errorf("%s: permissions = %+v, want %+v", permission.name, got, want[permission.name])
		}
	}

	c := &MCPConfig{Apps: []MCPAppConfig{{URI: "ui://acme/orders", Permissions: []string{"usb"}}}}
	err := c.check()
	if list := "camera, microphone, geolocation, clipboard_write"; err == nil || !strings.Contains(err.Error(), list) {
		t.Errorf("error = %v, want it to list %s", err, list)
	}
}
