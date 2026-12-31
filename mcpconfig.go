package main

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

	// ListTTLSeconds is how long clients may cache list and discover results
	// (SEP-2549). Default 300.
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
	// another generate, unless the server runs with --apps-dir, which reads a
	// path inside this directory from disk.
	HTML string `json:"html"`
	// Tools names the tools whose results the app renders, including tools from
	// custom code. The server checks the names when it starts.
	Tools []string `json:"tools,omitempty"`
	// AppTools names the tools only the app's view may call. The server checks
	// these names when it starts too.
	AppTools []string         `json:"app_tools,omitempty"`
	CSP      *MCPAppCSPConfig `json:"csp,omitempty"`
	// Permissions are the browser features the view asks for, named by the
	// values of the mcpserver.Permission constants.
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

// loadApps reads each app's HTML file that has not already been loaded.
// Bartolo reads .bartolo.json from the working directory, so a relative path
// is already relative to it.
func (c *MCPConfig) loadApps() error {
	if c == nil {
		return nil
	}
	for i := range c.Apps {
		app := &c.Apps[i]
		if app.content != "" {
			continue
		}
		if app.HTML == "" {
			return fmt.Errorf(".bartolo.json mcp.apps[%d].html is required (app %q)", i, app.URI)
		}
		data, err := os.ReadFile(app.HTML)
		var pathErr *fs.PathError
		switch {
		case errors.As(err, &pathErr):
			err = pathErr.Err
		case err != nil:
		case strings.TrimSpace(string(data)) == "":
			err = errors.New("the file is empty")
		case !utf8.Valid(data):
			err = errors.New("the file is not valid UTF-8")
		}
		if err != nil {
			return fmt.Errorf(".bartolo.json mcp.apps[%d].html %q: %w", i, app.HTML, err)
		}
		app.content = string(data)
	}
	return nil
}

// runtimeApp is the app as the generated server registers it.
func (a *MCPAppConfig) runtimeApp() mcpserver.App {
	app := mcpserver.App{
		URI: a.URI, Name: a.Name, Title: a.Title, Description: a.Description,
		HTML: a.content, Tools: a.Tools, AppOnlyTools: a.AppTools, Domain: a.Domain, PrefersBorder: a.PrefersBorder,
	}
	// --apps-dir only reads inside its directory. Slashes keep the generated
	// code the same on every platform.
	if path := filepath.Clean(a.HTML); a.HTML != "" && filepath.IsLocal(path) {
		app.File = filepath.ToSlash(path)
	}
	if len(a.Permissions) > 0 {
		app.Permissions = make([]mcpserver.Permission, len(a.Permissions))
		for i, p := range a.Permissions {
			app.Permissions[i] = mcpserver.Permission(p)
		}
	}
	if csp := a.CSP; csp != nil {
		app.CSP = mcpserver.AppCSP{
			ConnectDomains:  csp.ConnectDomains,
			ResourceDomains: csp.ResourceDomains,
			FrameDomains:    csp.FrameDomains,
			BaseURIDomains:  csp.BaseURIDomains,
		}
	}
	return app
}

// check reports a configuration the generated server could not honor, using the
// same validation the server runs at startup. Apps must be loaded first (see
// ensureConfigTargets).
func (c *MCPConfig) check() error {
	if c == nil {
		return nil
	}
	// These bounds come before runtimeOptions, which converts to a Duration.
	if c.ListTTLSeconds != nil && *c.ListTTLSeconds < 0 {
		return fmt.Errorf(".bartolo.json mcp.list_ttl_seconds cannot be negative")
	}
	if c.ListTTLSeconds != nil && int64(*c.ListTTLSeconds) > int64(math.MaxInt64/time.Second) {
		return fmt.Errorf(".bartolo.json mcp.list_ttl_seconds is too large")
	}
	if c.CodeModeEndpoint != "" && !c.includesCode() {
		return fmt.Errorf(".bartolo.json mcp.code_mode_endpoint requires code_mode or a code-capable mode")
	}
	if err := mcpserver.CheckOptions(c.runtimeOptions()...); err != nil {
		return fmt.Errorf(".bartolo.json mcp: %w", err)
	}
	return nil
}

// runtimeOptions are the options optionSource renders, as values, so check
// validates what the generated server will run with.
func (c *MCPConfig) runtimeOptions() []mcpserver.Option {
	var opts []mcpserver.Option
	if c.Mode != "" || c.CodeModeEndpoint != "" {
		opts = append(opts, mcpserver.SetServingMode(c.Mode, c.CodeModeEndpoint))
	}
	if c.SetupPage {
		opts = append(opts, mcpserver.PublishSetupPage())
	}
	if c.hasMetadata() {
		meta := mcpserver.Metadata{Title: c.Title, Description: c.Description, WebsiteURL: c.WebsiteURL}
		for _, icon := range c.Icons {
			meta.Icons = append(meta.Icons, mcpserver.Icon{Src: icon.Src, MIMEType: icon.MIMEType, Sizes: icon.Sizes})
		}
		opts = append(opts, mcpserver.SetMetadata(meta))
	}
	if c.ListTTLSeconds != nil {
		opts = append(opts, mcpserver.SetListTTL(time.Duration(*c.ListTTLSeconds)*time.Second))
	}
	if c.TraceContext != nil {
		opts = append(opts, mcpserver.SetTraceContext(*c.TraceContext))
	}
	if len(c.ProtocolVersions) > 0 {
		opts = append(opts, mcpserver.SetProtocolVersions(c.ProtocolVersions...))
	}
	if card := c.ServerCard; card != nil {
		opts = append(opts, mcpserver.PublishServerCard(mcpserver.ServerCard{
			Name: card.Name, Endpoint: card.Endpoint, PublicURL: card.PublicURL, Repository: card.Repository,
		}))
	}
	for i := range c.Apps {
		opts = append(opts, mcpserver.AddApp(c.Apps[i].runtimeApp()))
	}
	return opts
}

func (c *MCPConfig) hasMetadata() bool {
	return c.Title != "" || c.Description != "" || c.WebsiteURL != "" || len(c.Icons) > 0
}

// optionSource renders runtimeOptions as Go expressions for the generated
// mcpOptions func. Keep the two in step.
func (c *MCPConfig) optionSource() []string {
	if c == nil {
		return nil
	}
	var opts []string
	if c.Mode != "" || c.CodeModeEndpoint != "" {
		opts = append(opts, fmt.Sprintf("mcpserver.SetServingMode(%q, %q)", c.Mode, c.CodeModeEndpoint))
	}
	if c.SetupPage {
		opts = append(opts, "mcpserver.PublishSetupPage()")
	}
	if c.hasMetadata() {
		var icons []string
		for _, icon := range c.Icons {
			icons = append(icons, fmt.Sprintf("{Src: %q, MIMEType: %q, Sizes: %s}", icon.Src, icon.MIMEType, goStrings(icon.Sizes)))
		}
		opts = append(opts, fmt.Sprintf("mcpserver.SetMetadata(mcpserver.Metadata{Title: %q, Description: %q, WebsiteURL: %q, Icons: []mcpserver.Icon{%s}})",
			c.Title, c.Description, c.WebsiteURL, strings.Join(icons, ", ")))
	}
	if c.ListTTLSeconds != nil {
		opts = append(opts, fmt.Sprintf("mcpserver.SetListTTL(%d * time.Second)", *c.ListTTLSeconds))
	}
	if c.TraceContext != nil {
		opts = append(opts, fmt.Sprintf("mcpserver.SetTraceContext(%t)", *c.TraceContext))
	}
	if len(c.ProtocolVersions) > 0 {
		opts = append(opts, fmt.Sprintf("mcpserver.SetProtocolVersions(%s...)", goStrings(c.ProtocolVersions)))
	}
	if card := c.ServerCard; card != nil {
		opts = append(opts, fmt.Sprintf("mcpserver.PublishServerCard(mcpserver.ServerCard{Name: %q, Endpoint: %q, PublicURL: %q, Repository: %q})",
			card.Name, card.Endpoint, card.PublicURL, card.Repository))
	}
	for i := range c.Apps {
		opts = append(opts, appOptionSource(c.Apps[i].runtimeApp()))
	}
	return opts
}

func appOptionSource(app mcpserver.App) string {
	var fields []string
	addString := func(name, value string) {
		if value != "" {
			fields = append(fields, name+": "+strconv.Quote(value))
		}
	}
	addString("URI", app.URI)
	addString("Name", app.Name)
	addString("Title", app.Title)
	addString("Description", app.Description)
	addString("HTML", app.HTML)
	if len(app.Tools) > 0 {
		fields = append(fields, "Tools: "+goStrings(app.Tools))
	}
	if len(app.AppOnlyTools) > 0 {
		fields = append(fields, "AppOnlyTools: "+goStrings(app.AppOnlyTools))
	}
	addString("File", app.File)
	if csp := appCSPSource(app.CSP); csp != "" {
		fields = append(fields, "CSP: "+csp)
	}
	if len(app.Permissions) > 0 {
		fields = append(fields, "Permissions: "+goTypedStrings("[]mcpserver.Permission", app.Permissions))
	}
	addString("Domain", app.Domain)
	if app.PrefersBorder != nil {
		fields = append(fields, fmt.Sprintf("PrefersBorder: new(%t)", *app.PrefersBorder))
	}
	return "mcpserver.AddApp(mcpserver.App{" + strings.Join(fields, ", ") + "})"
}

func appCSPSource(csp mcpserver.AppCSP) string {
	var fields []string
	for _, entry := range []struct {
		name   string
		values []string
	}{
		{"ConnectDomains", csp.ConnectDomains},
		{"ResourceDomains", csp.ResourceDomains},
		{"FrameDomains", csp.FrameDomains},
		{"BaseURIDomains", csp.BaseURIDomains},
	} {
		if len(entry.values) > 0 {
			fields = append(fields, entry.name+": "+goStrings(entry.values))
		}
	}
	if len(fields) == 0 {
		return ""
	}
	return "mcpserver.AppCSP{" + strings.Join(fields, ", ") + "}"
}

// goStrings renders values as a Go []string literal.
func goStrings(values []string) string {
	return goTypedStrings("[]string", values)
}

func goTypedStrings[T ~string](typ string, values []T) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(string(v))
	}
	return typ + "{" + strings.Join(quoted, ", ") + "}"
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
