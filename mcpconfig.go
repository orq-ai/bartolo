package main

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orq-ai/bartolo/mcpserver"
)

// MCPConfig is the `mcp` block of .bartolo.json: the protocol-level choices of
// the generated MCP server. Every field is optional. docs/mcp-conformance.md
// maps each one to the MCP SEP it implements.
type MCPConfig struct {
	// Title, Description, WebsiteURL and Icons describe the server to clients
	// (SEP-973) and fill its Server Card.
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	WebsiteURL  string          `json:"website_url,omitempty"`
	Icons       []MCPIconConfig `json:"icons,omitempty"`

	// CodeMode links the optional runtime even when Mode defaults to normal.
	CodeMode bool `json:"code_mode,omitempty"`
	// Mode selects the default tool surface. Both serves a second HTTP path.
	Mode             string `json:"mode,omitempty"`
	CodeModeEndpoint string `json:"code_mode_endpoint,omitempty"`
	SetupPage        bool   `json:"setup_page,omitempty"`

	// ListTTLSeconds is how long clients may cache server/discover and
	// tools/list results (SEP-2549). Default 300.
	ListTTLSeconds *int `json:"list_ttl_seconds,omitempty"`
	// TraceContext propagates a caller's W3C trace context to the API
	// (SEP-414). Default true.
	TraceContext *bool `json:"trace_context,omitempty"`
	// ProtocolVersions narrows the protocol versions the server accepts.
	ProtocolVersions []string `json:"protocol_versions,omitempty"`
	// ServerCard publishes an MCP Server Card (SEP-2127) next to the HTTP
	// endpoint. It needs Description.
	ServerCard *MCPServerCardConfig `json:"server_card,omitempty"`
	// Apps are the MCP Apps (SEP-1865) the server offers: HTML views a host
	// renders next to tool results.
	Apps []MCPAppConfig `json:"apps,omitempty"`
}

// MCPAppConfig is one MCP App (SEP-1865).
type MCPAppConfig struct {
	// URI identifies the app, e.g. "ui://acme/orders".
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	// HTML is the path of the view's HTML file, relative to .bartolo.json. Its
	// content is written into the generated code, so a change to the file needs
	// another generate.
	HTML string `json:"html"`
	// Tools names the tools whose results the app renders, including tools from
	// custom code. The server checks the names when it starts.
	Tools []string         `json:"tools,omitempty"`
	CSP   *MCPAppCSPConfig `json:"csp,omitempty"`
	// Permissions are the browser features the view asks for: camera,
	// microphone, geolocation, clipboard_write.
	Permissions   []string `json:"permissions,omitempty"`
	Domain        string   `json:"domain,omitempty"`
	PrefersBorder *bool    `json:"prefers_border,omitempty"`

	// content is the text of the HTML file, set by loadApps.
	content string
}

// MCPAppCSPConfig lists the origins an app's view may reach.
type MCPAppCSPConfig struct {
	ConnectDomains  []string `json:"connect_domains,omitempty"`
	ResourceDomains []string `json:"resource_domains,omitempty"`
	FrameDomains    []string `json:"frame_domains,omitempty"`
	BaseURIDomains  []string `json:"base_uri_domains,omitempty"`
}

// mcpAppPermissions maps each value of MCPAppConfig.Permissions to the field it
// sets, in the order an error lists them.
var mcpAppPermissions = []struct {
	name string
	set  func(*mcpserver.AppPermissions)
}{
	{"camera", func(p *mcpserver.AppPermissions) { p.Camera = true }},
	{"microphone", func(p *mcpserver.AppPermissions) { p.Microphone = true }},
	{"geolocation", func(p *mcpserver.AppPermissions) { p.Geolocation = true }},
	{"clipboard_write", func(p *mcpserver.AppPermissions) { p.ClipboardWrite = true }},
}

func mcpAppPermissionNames() []string {
	names := make([]string, len(mcpAppPermissions))
	for i, permission := range mcpAppPermissions {
		names[i] = permission.name
	}
	return names
}

// loadApps reads each app's HTML file. Bartolo reads .bartolo.json from the
// working directory, so a relative path is already relative to it.
func (c *MCPConfig) loadApps() error {
	for i := range c.Apps {
		app := &c.Apps[i]
		if app.HTML == "" {
			return fmt.Errorf(".bartolo.json mcp.apps[%d] (%q): html is required", i, app.URI)
		}
		data, err := os.ReadFile(app.HTML)
		if err != nil {
			return fmt.Errorf(".bartolo.json mcp.apps[%d] (%q): html: %w", i, app.URI, err)
		}
		app.content = string(data)
	}
	return nil
}

// runtimeApp is the app as the generated server registers it.
func (a *MCPAppConfig) runtimeApp() mcpserver.App {
	app := mcpserver.App{
		URI: a.URI, Name: a.Name, Title: a.Title, Description: a.Description,
		HTML: a.content, Tools: a.Tools, Domain: a.Domain, PrefersBorder: a.PrefersBorder,
	}
	for _, permission := range mcpAppPermissions {
		if slices.Contains(a.Permissions, permission.name) {
			permission.set(&app.Permissions)
		}
	}
	if csp := a.CSP; csp != nil {
		app.CSP = &mcpserver.AppCSP{
			ConnectDomains:  csp.ConnectDomains,
			ResourceDomains: csp.ResourceDomains,
			FrameDomains:    csp.FrameDomains,
			BaseURIDomains:  csp.BaseURIDomains,
		}
	}
	return app
}

// goLiteral renders v as a Go expression, leaving out zero fields. It reads the
// value itself, so a field cannot be validated but missing from the generated
// code. It handles the kinds the arguments of mcpOptions are made of; a
// duration must be whole seconds.
func goLiteral(v reflect.Value) string {
	switch v.Kind() {
	case reflect.String:
		return strconv.Quote(v.String())
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Int64:
		if d, ok := v.Interface().(time.Duration); ok && d%time.Second == 0 {
			return fmt.Sprintf("%d * time.Second", d/time.Second)
		}
	case reflect.Pointer:
		switch v.Elem().Kind() {
		case reflect.Bool:
			return "new(" + goLiteral(v.Elem()) + ")"
		case reflect.Struct:
			return "&" + goLiteral(v.Elem())
		}
	case reflect.Slice:
		items := make([]string, v.Len())
		for i := range items {
			items[i] = goLiteral(v.Index(i))
		}
		return v.Type().String() + "{" + strings.Join(items, ", ") + "}"
	case reflect.Struct:
		var fields []string
		for i := range v.NumField() {
			field := v.Field(i)
			if field.IsZero() || (field.Kind() == reflect.Slice && field.Len() == 0) {
				continue
			}
			fields = append(fields, v.Type().Field(i).Name+": "+goLiteral(field))
		}
		return v.Type().String() + "{" + strings.Join(fields, ", ") + "}"
	}
	panic(fmt.Sprintf("cannot render %s as Go source", v.Type()))
}

// MCPIconConfig is one server icon (SEP-973).
type MCPIconConfig struct {
	Src      string   `json:"src"`
	MIMEType string   `json:"mime_type,omitempty"`
	Sizes    []string `json:"sizes,omitempty"`
}

// MCPServerCardConfig configures the Server Card (SEP-2127).
type MCPServerCardConfig struct {
	// Name is the reverse-DNS server name, "namespace/name".
	Name string `json:"name"`
	// Endpoint is the URL path clients connect to. Default "/mcp".
	Endpoint string `json:"endpoint,omitempty"`
	// PublicURL is the endpoint's full public URL; by default it is built from
	// each request.
	PublicURL  string `json:"public_url,omitempty"`
	Repository string `json:"repository,omitempty"`
}

// loadAndCheck reads the app HTML files, then reports a configuration the
// generated server could not honor, using the same validation the server runs
// at startup.
func (c *MCPConfig) loadAndCheck() error {
	if c == nil {
		return nil
	}
	if err := c.loadApps(); err != nil {
		return err
	}
	if c.ListTTLSeconds != nil && *c.ListTTLSeconds < 0 {
		return fmt.Errorf(".bartolo.json mcp.list_ttl_seconds cannot be negative")
	}
	if c.CodeModeEndpoint != "" && !c.includesCode() {
		return fmt.Errorf(".bartolo.json mcp.code_mode_endpoint requires code_mode or a code-capable mode")
	}
	names := mcpAppPermissionNames()
	for i, app := range c.Apps {
		for _, permission := range app.Permissions {
			if !slices.Contains(names, permission) {
				return fmt.Errorf(".bartolo.json mcp.apps[%d] (%q): unknown permission %q; use %s",
					i, app.URI, permission, strings.Join(names, ", "))
			}
		}
		if err := mcpserver.CheckOptions(mcpserver.AddApp(app.runtimeApp())); err != nil {
			return fmt.Errorf(".bartolo.json mcp.apps[%d] (%q, html %q): %w", i, app.URI, app.HTML, err)
		}
	}
	if err := mcpserver.CheckOptions(c.runtimeOptions()...); err != nil {
		return fmt.Errorf(".bartolo.json mcp: %w", err)
	}
	return nil
}

// mcpOption is one option of the generated server, both as the value
// loadAndCheck validates and as the Go source mcpOptions is written with.
type mcpOption struct {
	value  mcpserver.Option
	source string
}

// newMCPOption calls the mcpserver constructor fn, exported as name, and renders
// that same call with goLiteral.
func newMCPOption(name string, fn any, args ...any) mcpOption {
	values := make([]reflect.Value, len(args))
	literals := make([]string, len(args))
	for i, arg := range args {
		values[i] = reflect.ValueOf(arg)
		literals[i] = goLiteral(values[i])
	}
	return mcpOption{
		value:  reflect.ValueOf(fn).Call(values)[0].Interface().(mcpserver.Option),
		source: "mcpserver." + name + "(" + strings.Join(literals, ", ") + ")",
	}
}

func (c *MCPConfig) options() []mcpOption {
	if c == nil {
		return nil
	}
	var opts []mcpOption
	add := func(name string, fn any, args ...any) {
		opts = append(opts, newMCPOption(name, fn, args...))
	}
	if c.Mode != "" || c.CodeModeEndpoint != "" {
		add("SetServingMode", mcpserver.SetServingMode, c.Mode, c.CodeModeEndpoint)
	}
	if c.SetupPage {
		add("PublishSetupPage", mcpserver.PublishSetupPage)
	}
	if c.Title != "" || c.Description != "" || c.WebsiteURL != "" || len(c.Icons) > 0 {
		meta := mcpserver.Metadata{Title: c.Title, Description: c.Description, WebsiteURL: c.WebsiteURL}
		for _, icon := range c.Icons {
			meta.Icons = append(meta.Icons, mcpserver.Icon{Src: icon.Src, MIMEType: icon.MIMEType, Sizes: icon.Sizes})
		}
		add("SetMetadata", mcpserver.SetMetadata, meta)
	}
	if c.ListTTLSeconds != nil {
		add("SetListTTL", mcpserver.SetListTTL, time.Duration(*c.ListTTLSeconds)*time.Second)
	}
	if c.TraceContext != nil {
		add("SetTraceContext", mcpserver.SetTraceContext, *c.TraceContext)
	}
	if len(c.ProtocolVersions) > 0 {
		versions := make([]any, len(c.ProtocolVersions))
		for i, version := range c.ProtocolVersions {
			versions[i] = version
		}
		add("SetProtocolVersions", mcpserver.SetProtocolVersions, versions...)
	}
	if card := c.ServerCard; card != nil {
		add("PublishServerCard", mcpserver.PublishServerCard, mcpserver.ServerCard{
			Name: card.Name, Endpoint: card.Endpoint, PublicURL: card.PublicURL, Repository: card.Repository,
		})
	}
	for i := range c.Apps {
		add("AddApp", mcpserver.AddApp, c.Apps[i].runtimeApp())
	}
	return opts
}

func (c *MCPConfig) runtimeOptions() []mcpserver.Option {
	var values []mcpserver.Option
	for _, option := range c.options() {
		values = append(values, option.value)
	}
	return values
}

func (c *MCPConfig) optionSource() []string {
	var sources []string
	for _, option := range c.options() {
		sources = append(sources, option.source)
	}
	return sources
}

// MCPServerOptions are the Go expressions passed to mcpserver.Command in the
// generated code: the server instructions, then the `mcp` block's options.
func (o *OpenAPI) MCPServerOptions() []string {
	return append([]string{"mcpserver.SetInstructions(mcpInstructions)"}, o.MCPConfig.optionSource()...)
}

// MCPNeedsTime reports whether the generated options use the time package.
func (o *OpenAPI) MCPNeedsTime() bool {
	return o.MCPConfig != nil && o.MCPConfig.ListTTLSeconds != nil
}

// MCPHasCodeMode keeps the JavaScript engine out of ordinary generated binaries.
func (o *OpenAPI) MCPHasCodeMode() bool {
	return o.MCPConfig.includesCode()
}

func (c *MCPConfig) includesCode() bool {
	return c != nil && (c.CodeMode || c.Mode == "code" || c.Mode == "both")
}
