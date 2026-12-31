package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// UIExtension is the identifier of the MCP Apps extension (SEP-1865). A server
// with at least one app declares it under capabilities.extensions.
const UIExtension = "io.modelcontextprotocol/ui"

// AppMIMEType is the MIME type of an MCP App's HTML resource.
const AppMIMEType = "text/html;profile=mcp-app"

// Tool visibility values (ToolDef.Visibility).
const (
	// VisibleToModel lists the tool to the model.
	VisibleToModel = "model"
	// VisibleToApp lets the app's view call the tool.
	VisibleToApp = "app"
)

// Browser features an app may ask for (App.Permissions).
const (
	PermissionCamera         = "camera"
	PermissionMicrophone     = "microphone"
	PermissionGeolocation    = "geolocation"
	PermissionClipboardWrite = "clipboardWrite"
)

var appPermissions = []string{PermissionCamera, PermissionMicrophone, PermissionGeolocation, PermissionClipboardWrite}

// App is an MCP App (SEP-1865): an HTML view a host renders in a sandboxed
// iframe next to the results of the tools linked to it. It is served as a
// ui:// resource with MIME type AppMIMEType.
type App struct {
	// URI identifies the app. It must use the ui:// scheme, e.g.
	// "ui://acme/orders".
	URI string
	// Name is the resource name. Required.
	Name string
	// Title is a human-readable display name.
	Title string
	// Description says what the view shows.
	Description string
	// HTML is the view: one self-contained HTML5 document. Required.
	HTML string
	// Tools names the tools, generated or from AddTools, whose results the app
	// renders. Each of those tools is listed with a link to this app. A tool can
	// be linked to one app only. A name with no tool fails serve and list.
	Tools []string
	// CSP lists the origins the view may reach. Nil keeps the host's default,
	// which allows none.
	CSP *AppCSP
	// Permissions are the browser features the view asks the host for, from the
	// Permission constants.
	Permissions []string
	// Domain asks the host for a dedicated sandbox origin. Its format depends
	// on the host.
	Domain string
	// PrefersBorder asks the host to draw (true) or omit (false) a border and
	// background. Nil lets the host decide.
	PrefersBorder *bool
}

// AppCSP is the content security policy an app asks the host to apply.
type AppCSP struct {
	// ConnectDomains are origins the view may fetch from (connect-src).
	ConnectDomains []string
	// ResourceDomains are origins it may load scripts, styles, images, fonts
	// and media from.
	ResourceDomains []string
	// FrameDomains are origins it may embed in nested frames (frame-src).
	FrameDomains []string
	// BaseURIDomains are origins allowed as the document base URI (base-uri).
	BaseURIDomains []string
}

// AddApp registers an MCP App and links it to the tools it names.
func AddApp(app App) Option {
	lowered := app.resource()
	return func(c *config) { c.resources = append(c.resources, lowered) }
}

// resource lowers the app to the resource that serves it, copying what it takes
// from the caller. The _meta goes on both the list entry and the content item:
// hosts read either and prefer the latter.
func (a App) resource() resourceDefinition {
	err := a.validate()
	if err != nil {
		err = fmt.Errorf("app %q: %w", a.URI, err)
	}
	meta := a.meta()
	contents := mcp.ResourceContents{URI: a.URI, MIMEType: AppMIMEType, Text: a.HTML, Meta: meta}
	return resourceDefinition{
		metadata: &mcp.Resource{
			URI:         a.URI,
			Name:        a.Name,
			Title:       a.Title,
			Description: a.Description,
			MIMEType:    AppMIMEType,
			Meta:        meta,
		},
		handler: func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			item := contents
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{&item}}, nil
		},
		err:   err,
		isApp: true,
		tools: slices.Clone(a.Tools),
	}
}

// validate checks what is specific to apps; validateResources checks the rest.
func (a App) validate() error {
	parsed, err := url.Parse(a.URI)
	if err != nil || !strings.HasPrefix(a.URI, "ui://") || strings.ContainsFunc(a.URI, spaceOrControl) || !namesView(parsed) {
		return errors.New(`the URI must start with "ui://" and name a host or a path, like "ui://acme/orders"`)
	}
	if strings.TrimSpace(a.HTML) == "" {
		return errors.New("no HTML")
	}
	// A resource's text travels as JSON, which would replace other bytes.
	if !utf8.ValidString(a.HTML) {
		return errors.New("the HTML is not valid UTF-8")
	}
	if err := checkValues("permission", a.Permissions, appPermissions); err != nil {
		return err
	}
	if a.CSP == nil {
		return nil
	}
	for _, domains := range [][]string{a.CSP.ConnectDomains, a.CSP.ResourceDomains, a.CSP.FrameDomains, a.CSP.BaseURIDomains} {
		for _, domain := range domains {
			if domain == "" {
				return errors.New("empty CSP domain")
			}
			// One entry is one source: a separator would add sources or
			// directives to the policy the host builds.
			if strings.ContainsFunc(domain, spaceOrControl) || strings.ContainsAny(domain, ";,") {
				return fmt.Errorf("CSP domain %q must be a single source without spaces, \";\" or \",\"", domain)
			}
		}
	}
	return nil
}

// namesView reports whether a ui:// URI has something to identify a view by: a
// host, or without one a path, as in "ui:///orders". A port alone is malformed.
func namesView(u *url.URL) bool {
	if u.Host != "" {
		return u.Hostname() != ""
	}
	return strings.Trim(u.Path, "/") != ""
}

// validateAppTools reports a tool that two apps name. It does not check that
// the tools exist, which needs the tool list (linkApps does).
func validateAppTools(resources []resourceDefinition) error {
	linked := map[string]string{} // tool name to the URI of the app naming it
	for _, resource := range resources {
		for _, name := range resource.tools {
			uri := resource.metadata.URI
			if current := linked[name]; current != "" && current != uri {
				return fmt.Errorf("app %q: tool %q is already linked to app %q", uri, name, current)
			}
			linked[name] = uri
		}
	}
	return nil
}

func hasApp(resources []resourceDefinition) bool {
	return slices.ContainsFunc(resources, func(r resourceDefinition) bool { return r.isApp })
}

func spaceOrControl(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

// linkApps points each tool an app names at that app, then checks every tool's
// visibility and that someone can still call it. validateResources has already
// rejected a tool that two apps name.
func linkApps(defs []ToolDef, resources []resourceDefinition) ([]ToolDef, error) {
	for _, resource := range resources {
		if missing := missingTools(defs, resource.tools); len(missing) > 0 {
			return nil, fmt.Errorf("app %q: no tool named %s", resource.metadata.URI, strings.Join(missing, ", "))
		}
		for _, name := range resource.tools {
			defs[indexTool(defs, name)].appURI = resource.metadata.URI
		}
	}
	for _, d := range defs {
		if err := checkValues("visibility", d.Visibility, []string{VisibleToModel, VisibleToApp}); err != nil {
			return nil, fmt.Errorf("tool %q: %w", d.Name, err)
		}
		if d.hidden && !d.modelMayUse() {
			return nil, fmt.Errorf("tool %q is app-only and removed by KeepTools, so it can never be called", d.Name)
		}
	}
	return defs, nil
}

// checkValues rejects a value that is unknown or listed twice.
func checkValues(kind string, values, valid []string) error {
	for i, v := range values {
		if !slices.Contains(valid, v) {
			return fmt.Errorf("unknown %s %q, want %s", kind, v, strings.Join(valid, ", "))
		}
		if slices.Contains(values[:i], v) {
			return fmt.Errorf("duplicate %s %q, want each of %s at most once", kind, v, strings.Join(valid, ", "))
		}
	}
	return nil
}

// modelMayUse reports whether the model may use the tool. A host can hide an
// app-only tool from tools/list, but cannot see inside the server's meta-tools.
func (d ToolDef) modelMayUse() bool {
	return len(d.Visibility) == 0 || slices.Contains(d.Visibility, VisibleToModel)
}

// appOnlyTools names the tools the model may not use.
func appOnlyTools(defs []ToolDef) map[string]bool {
	names := map[string]bool{}
	for _, d := range defs {
		if !d.modelMayUse() {
			names[d.Name] = true
		}
	}
	return names
}

// hideAppOnlyTools leaves the named tools out of tools/list for a client that
// does not support MCP Apps. Calls to them are still served.
func hideAppOnlyTools(names map[string]bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			list, ok := result.(*mcp.ListToolsResult)
			if err != nil || !ok || !lacksApps(req) {
				return result, err
			}
			list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool { return names[t.Name] })
			return list, nil
		}
	}
}

// lacksApps reports whether the client is known not to support MCP Apps.
func lacksApps(req mcp.Request) bool {
	list, ok := req.(*mcp.ListToolsRequest)
	if !ok {
		return false
	}
	// Nil means unknown, not unsupported: stateless HTTP before 2026-07-28
	// loses the capabilities a client sent in initialize.
	capabilities := list.ClientCapabilities()
	if capabilities == nil {
		return false
	}
	_, supported := capabilities.Extensions[UIExtension]
	return !supported
}

// meta is the tool's _meta, or nil when it has no app and the default
// visibility.
func (d ToolDef) meta() mcp.Meta {
	ui := map[string]any{}
	if d.appURI != "" {
		ui["resourceUri"] = d.appURI
	}
	if len(d.Visibility) > 0 {
		ui["visibility"] = d.Visibility
	}
	if len(ui) == 0 {
		return nil
	}
	return mcp.Meta{"ui": ui}
}

// meta is the resource's _meta, or nil when the app leaves every choice to the
// host.
func (a App) meta() mcp.Meta {
	ui := map[string]any{}
	if csp := a.CSP.meta(); len(csp) > 0 {
		ui["csp"] = csp
	}
	if len(a.Permissions) > 0 {
		permissions := map[string]any{}
		for _, name := range a.Permissions {
			permissions[name] = map[string]any{}
		}
		ui["permissions"] = permissions
	}
	if a.Domain != "" {
		ui["domain"] = a.Domain
	}
	if a.PrefersBorder != nil {
		ui["prefersBorder"] = *a.PrefersBorder
	}
	if len(ui) == 0 {
		return nil
	}
	return mcp.Meta{"ui": ui}
}

func (c *AppCSP) meta() map[string]any {
	out := map[string]any{}
	if c == nil {
		return out
	}
	for key, domains := range map[string][]string{
		"connectDomains":  c.ConnectDomains,
		"resourceDomains": c.ResourceDomains,
		"frameDomains":    c.FrameDomains,
		"baseUriDomains":  c.BaseURIDomains,
	} {
		if len(domains) > 0 {
			out[key] = slices.Clone(domains)
		}
	}
	return out
}
