package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// UIExtension is the identifier of the MCP Apps extension (SEP-1865). A view
// that serves at least one app declares it under capabilities.extensions.
const UIExtension = "io.modelcontextprotocol/ui"

// AppMIMEType is the MIME type of an MCP App's HTML resource.
const AppMIMEType = "text/html;profile=mcp-app"

// Visibility controls who may use a tool (ToolDef.Visibility).
type Visibility string

// Tool visibility values (ToolDef.Visibility).
const (
	// VisibleToModel lists the tool to the model.
	VisibleToModel Visibility = "model"
	// VisibleToApp lets the app's view call the tool.
	VisibleToApp Visibility = "app"
)

// Permission names a browser feature an MCP App may ask the host for
// (App.Permissions).
type Permission string

// Browser features an app may ask for (App.Permissions).
const (
	PermissionCamera         Permission = "camera"
	PermissionMicrophone     Permission = "microphone"
	PermissionGeolocation    Permission = "geolocation"
	PermissionClipboardWrite Permission = "clipboardWrite"
)

var appPermissions = []Permission{PermissionCamera, PermissionMicrophone, PermissionGeolocation, PermissionClipboardWrite}

// App is an MCP App (SEP-1865): an HTML view a host renders in a sandboxed
// iframe next to the results of the tools linked to it. It is served as a
// ui:// resource with MIME type AppMIMEType.
//
// An app follows its tools: an endpoint that lists tools serves it only when
// Tools is empty or it lists at least one of them. Clients known to lack MCP
// Apps support do not see it in resources/list, but can still read it.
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
	// renders. When listed, each of those tools carries a link to this app. A
	// tool can be linked to one app only. A name with no tool fails serve and
	// list.
	Tools []string
	// AppOnlyTools names the tools only an app's view may call. Each is listed
	// with visibility VisibleToApp, so the model is not offered it. A name with
	// no tool fails serve and list, and so does a tool whose Visibility includes
	// VisibleToModel. Several apps may name one tool.
	AppOnlyTools []string
	// File is the path of the HTML file, relative to the directory given with
	// --apps-dir. With that flag the server reads the file on every read, so a
	// view can be edited without a rebuild. Empty means HTML is always used.
	File string
	// CSP lists the origins the view may reach. An empty AppCSP keeps the
	// host's default, which allows none.
	CSP AppCSP
	// Permissions are the browser features the view asks the host for, from the
	// Permission constants.
	Permissions []Permission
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

func (a App) clone() App {
	out := a
	out.Tools = slices.Clone(a.Tools)
	out.AppOnlyTools = slices.Clone(a.AppOnlyTools)
	out.Permissions = slices.Clone(a.Permissions)
	out.CSP = AppCSP{
		ConnectDomains:  slices.Clone(a.CSP.ConnectDomains),
		ResourceDomains: slices.Clone(a.CSP.ResourceDomains),
		FrameDomains:    slices.Clone(a.CSP.FrameDomains),
		BaseURIDomains:  slices.Clone(a.CSP.BaseURIDomains),
	}
	if a.PrefersBorder != nil {
		border := *a.PrefersBorder
		out.PrefersBorder = &border
	}
	return out
}

// resource lowers the app to the resource that serves it, copying what it takes
// from the caller. The _meta goes on both the list entry and the content item:
// hosts read either and prefer the latter.
func (a App) resource() resourceDefinition {
	cloned := a.clone()
	err := cloned.validate()
	if err != nil {
		err = fmt.Errorf("app %q: %w", cloned.URI, err)
	}
	return resourceDefinition{
		metadata: &mcp.Resource{
			URI:         cloned.URI,
			Name:        cloned.Name,
			Title:       cloned.Title,
			Description: cloned.Description,
			MIMEType:    AppMIMEType,
			Meta:        cloned.meta(),
		},
		handler: cloned.handler(""),
		err:     err,
		app:     &cloned,
	}
}

// handler serves the app's HTML. With a directory (--apps-dir), an app that has
// a File is read from there on every request.
func (a App) handler(dir string) mcp.ResourceHandler {
	return func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		html := a.HTML
		if dir != "" && a.File != "" {
			var err error
			if html, err = readView(dir, a.File); err != nil {
				return nil, fmt.Errorf("app %q: %w", a.URI, err)
			}
		}
		item := &mcp.ResourceContents{
			URI:      a.URI,
			MIMEType: AppMIMEType,
			Text:     html,
			Meta:     a.meta(),
		}
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{item}}, nil
	}
}

// readView reads a view's HTML from disk, held to the same rules as App.HTML.
// Its errors name the file relative to dir: a client reads them, and has no
// business knowing where the server keeps its files.
func readView(dir, file string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, file))
	var pathErr *fs.PathError
	switch {
	case errors.As(err, &pathErr):
		err = pathErr.Err
	case err != nil:
	case strings.TrimSpace(string(data)) == "":
		err = errors.New("no HTML")
	case !utf8.Valid(data):
		err = errors.New("the HTML is not valid UTF-8")
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", file, err)
	}
	return string(data), nil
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
	if a.File != "" && !filepath.IsLocal(a.File) {
		return fmt.Errorf("file %q must be a relative path that stays inside the --apps-dir directory", a.File)
	}
	for _, name := range slices.Concat(a.Tools, a.AppOnlyTools) {
		if !validToolName.MatchString(name) {
			return fmt.Errorf("tool %q: name must match %s", name, validToolName)
		}
	}
	if strings.ContainsFunc(a.Domain, spaceOrControl) {
		return fmt.Errorf("domain %q must not contain spaces or control characters", a.Domain)
	}
	if err := checkValues("permission", a.Permissions, appPermissions); err != nil {
		return err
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
		if resource.app == nil {
			continue
		}
		for _, name := range resource.app.Tools {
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
	return slices.ContainsFunc(resources, func(r resourceDefinition) bool { return r.app != nil })
}

// servedResources leaves out the apps a view has no use for: those that name
// tools of which the view lists none.
func servedResources(resources []resourceDefinition, defs []ToolDef) []resourceDefinition {
	return slices.DeleteFunc(slices.Clone(resources), func(r resourceDefinition) bool {
		return r.app != nil && len(r.app.Tools) > 0 &&
			!slices.ContainsFunc(defs, func(d ToolDef) bool { return d.appURI == r.app.URI })
	})
}

func spaceOrControl(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

// linkApps points each tool an app names at that app, makes the tools in
// AppOnlyTools app-only, then checks every tool's visibility and that someone
// can still call it. validateResources has already rejected a tool that two
// apps link.
func linkApps(defs []ToolDef, resources []resourceDefinition) ([]ToolDef, error) {
	for i, d := range defs {
		if err := checkValues("visibility", d.Visibility, []Visibility{VisibleToModel, VisibleToApp}); err != nil {
			return nil, fmt.Errorf("tool %q: %w", d.Name, err)
		}
		defs[i].Visibility = slices.Clone(d.Visibility)
	}
	for _, resource := range resources {
		app := resource.app
		if app == nil {
			continue
		}
		if missing := missingTools(defs, slices.Concat(app.Tools, app.AppOnlyTools)); len(missing) > 0 {
			return nil, fmt.Errorf("app %q: no tool named %s", app.URI, strings.Join(missing, ", "))
		}
		for _, name := range app.Tools {
			defs[indexTool(defs, name)].appURI = app.URI
		}
		for _, name := range app.AppOnlyTools {
			i := indexTool(defs, name)
			if slices.Contains(defs[i].Visibility, VisibleToModel) {
				return nil, fmt.Errorf("app %q: tool %q is in AppOnlyTools, but its Visibility includes %q", app.URI, name, VisibleToModel)
			}
			defs[i].Visibility = []Visibility{VisibleToApp}
		}
	}
	if err := checkAppOnlyTools(defs, resources); err != nil {
		return nil, err
	}
	return defs, nil
}

// checkAppOnlyTools rejects an app-only tool that no app could ever call: the
// server has no apps, or KeepTools hid the tool from an app that is kept.
func checkAppOnlyTools(defs []ToolDef, resources []resourceDefinition) error {
	// An app is kept unless KeepTools hid every tool it links.
	var kept []*App
	for _, resource := range resources {
		app := resource.app
		if app == nil {
			continue
		}
		if len(app.Tools) == 0 || slices.ContainsFunc(app.Tools, func(name string) bool { return !defs[indexTool(defs, name)].hidden }) {
			kept = append(kept, app)
		}
	}
	for _, d := range defs {
		if d.modelMayUse() {
			continue
		}
		if !hasApp(resources) {
			return fmt.Errorf("tool %q is app-only, but the server has no apps", d.Name)
		}
		if !d.hidden {
			continue
		}
		names := func(app *App) bool {
			return slices.Contains(app.AppOnlyTools, d.Name) || slices.Contains(app.Tools, d.Name)
		}
		// A tool no app names may be called by any of them.
		named := slices.ContainsFunc(resources, func(r resourceDefinition) bool { return r.app != nil && names(r.app) })
		for _, app := range kept {
			if !named || names(app) {
				return fmt.Errorf("tool %q is app-only and removed by KeepTools, but app %q still needs it", d.Name, app.URI)
			}
		}
	}
	return nil
}

// checkValues rejects a value that is unknown or listed twice.
func checkValues[T ~string](kind string, values, valid []T) error {
	validNames := make([]string, len(valid))
	for i, v := range valid {
		validNames[i] = string(v)
	}
	for i, v := range values {
		if !slices.Contains(valid, v) {
			return fmt.Errorf("unknown %s %q, want %s", kind, v, strings.Join(validNames, ", "))
		}
		if slices.Contains(values[:i], v) {
			return fmt.Errorf("duplicate %s %q, want each of %s at most once", kind, v, strings.Join(validNames, ", "))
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

// hideFromNonApps leaves the named app-only tools out of tools/list, and the
// apps with the named URIs out of resources/list, for a client that does not
// support MCP Apps. Calls and reads are still served.
func hideFromNonApps(tools, apps map[string]bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if err != nil {
				return result, err
			}
			switch list := result.(type) {
			case *mcp.ListToolsResult:
				if lacksApps(req) {
					list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool { return tools[t.Name] })
				}
			case *mcp.ListResourcesResult:
				if lacksApps(req) {
					list.Resources = slices.DeleteFunc(list.Resources, func(r *mcp.Resource) bool { return apps[r.URI] })
				}
			}
			return result, nil
		}
	}
}

// lacksApps reports whether the client is known not to support MCP Apps.
func lacksApps(req mcp.Request) bool {
	server, ok := req.(interface {
		ClientCapabilities() *mcp.ClientCapabilities
	})
	if !ok {
		return false
	}
	// Nil means unknown, not unsupported: stateless HTTP before 2026-07-28
	// loses the capabilities a client sent in initialize.
	capabilities := server.ClientCapabilities()
	if capabilities == nil {
		return false
	}
	return !supportsAppMIME(capabilities.Extensions[UIExtension])
}

// supportsAppMIME reports whether a client's io.modelcontextprotocol/ui
// extension capability advertises AppMIMEType (SEP-1865 requires mimeTypes).
func supportsAppMIME(ext any) bool {
	obj, ok := ext.(map[string]any)
	if !ok || obj == nil {
		return false
	}
	switch types := obj["mimeTypes"].(type) {
	case []string:
		return slices.Contains(types, AppMIMEType)
	case []any:
		return slices.ContainsFunc(types, func(v any) bool {
			s, ok := v.(string)
			return ok && s == AppMIMEType
		})
	default:
		return false
	}
}

// meta is the tool's _meta, or nil when it has no app and the default
// visibility.
func (d ToolDef) meta() mcp.Meta {
	ui := map[string]any{}
	if d.appURI != "" {
		ui["resourceUri"] = d.appURI
	}
	if len(d.Visibility) > 0 {
		ui["visibility"] = slices.Clone(d.Visibility)
	}
	if len(ui) == 0 {
		return nil
	}
	meta := mcp.Meta{"ui": ui}
	if d.appURI != "" {
		// Older hosts read the flat key, which the official SDKs still send.
		meta["ui/resourceUri"] = d.appURI
	}
	return meta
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
			permissions[string(name)] = map[string]any{}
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

func (c AppCSP) meta() map[string]any {
	out := map[string]any{}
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
