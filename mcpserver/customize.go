package mcpserver

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// toolPatch is one PatchTool registration.
type toolPatch struct {
	name string
	fn   func(*ToolDef)
}

var (
	useMu      sync.Mutex
	globalOpts []Option
)

// Use registers MCP customizations from user-owned code (typically
// cli/custom.Register). Options are applied lazily when the mcp command runs or
// when `mcp list` prints the manifest, so Use may be called after Command has
// already constructed the cobra command (the generated register wiring).
//
// Successive Use calls append. Tests should call ResetForTest in t.Cleanup.
func Use(opts ...Option) {
	if len(opts) == 0 {
		return
	}
	useMu.Lock()
	defer useMu.Unlock()
	globalOpts = append(globalOpts, opts...)
}

// ResetForTest clears customizations registered via Use. It is intended for
// tests; production code should not need it.
func ResetForTest() {
	useMu.Lock()
	defer useMu.Unlock()
	globalOpts = nil
}

// AddTools appends extra tools to the generated set. Names that collide with a
// generated tool (after RemoveTools) fail at serve/list time.
func AddTools(tools ...ToolDef) Option {
	cloned := make([]ToolDef, len(tools))
	for i, tool := range tools {
		tool.Visibility = slices.Clone(tool.Visibility)
		cloned[i] = tool
	}
	return func(c *config) {
		c.extra = append(c.extra, cloned...)
	}
}

// KeepTools narrows the listed generated tools to the named ones: an allow-list
// for a server that should expose a curated subset of a large API. The rest are
// dropped, or with DiscoverTools stay reachable through its meta-tools. Tools
// from AddTools are always listed. A name with no generated tool fails
// serve/list, so an operation renamed in the API surfaces as an error rather
// than as a tool that silently disappeared. An app (AddApp) whose linked tools
// are all left out goes with them. Leaving out an app-only tool (see
// ToolDef.Visibility) that a remaining app needs fails, because the app could
// not call it: an app needs the tools in its AppOnlyTools, and every app needs
// an app-only tool that none names. Successive calls add to the list.
func KeepTools(names ...string) Option {
	return func(c *config) {
		c.keep = append(c.keep, names...)
	}
}

// HTTPRoute mounts an extra handler on the Streamable HTTP server, for routes a
// deployment needs next to the MCP endpoint: health-check aliases, discovery
// documents, robots.txt. Routes are served WITHOUT inbound auth or cross-origin
// protection. pattern uses net/http.ServeMux syntax and must not claim "/",
// which serves MCP.
func HTTPRoute(pattern string, handler http.Handler) Option {
	return func(c *config) {
		c.routes = append(c.routes, httpRoute{pattern: pattern, handler: handler})
	}
}

// httpRoute is one HTTPRoute registration.
type httpRoute struct {
	pattern string
	handler http.Handler
}

// RemoveTools drops generated tools by exact name. Missing names are ignored.
func RemoveTools(names ...string) Option {
	return func(c *config) {
		c.remove = append(c.remove, names...)
	}
}

// PatchTool mutates a generated tool by name. The name must exist after
// RemoveTools; otherwise serve/list fails. Tools from AddTools are the caller's
// own and are not patched.
func PatchTool(name string, fn func(*ToolDef)) Option {
	return func(c *config) {
		c.patches = append(c.patches, toolPatch{name: name, fn: fn})
	}
}

// WrapAll wraps every remaining tool handler after add/remove/patch. Wrappers
// run after JSON Schema validation. In code mode they apply both to the
// outer request and to each operation invoked by the script.
func WrapAll(wrap func(ToolHandler) ToolHandler) Option {
	return func(c *config) {
		c.wraps = append(c.wraps, wrap)
	}
}

// snapshotUseOpts returns a copy of options registered via Use.
func snapshotUseOpts() []Option {
	useMu.Lock()
	defer useMu.Unlock()
	return slices.Clone(globalOpts)
}

// mergeConfig copies cmdCfg and applies Use() options on top.
func mergeConfig(cmdCfg *config) *config {
	runtime := &config{
		instructions:        cmdCfg.instructions,
		envPrefix:           cmdCfg.envPrefix,
		extra:               slices.Clone(cmdCfg.extra),
		keep:                slices.Clone(cmdCfg.keep),
		discover:            cmdCfg.discover,
		executor:            cmdCfg.executor,
		remove:              slices.Clone(cmdCfg.remove),
		routes:              slices.Clone(cmdCfg.routes),
		resources:           slices.Clone(cmdCfg.resources),
		httpMiddleware:      slices.Clone(cmdCfg.httpMiddleware),
		forwardOAuth:        cmdCfg.forwardOAuth,
		receivingMiddleware: slices.Clone(cmdCfg.receivingMiddleware),
		patches:             slices.Clone(cmdCfg.patches),
		wraps:               slices.Clone(cmdCfg.wraps),
		settings:            cmdCfg.settings,
	}
	for _, o := range snapshotUseOpts() {
		o(runtime)
	}
	return runtime
}

// applyCustomizations runs KeepTools, then RemoveTools, then PatchTool, then
// AddTools, then validates the tools, links AddApp apps to their tools, and
// applies WrapAll. It does not apply --tools/--groups/--read-only filters.
func applyCustomizations(defs []ToolDef, cfg *config) ([]ToolDef, error) {
	out, err := keepTools(defs, cfg.keep)
	if err != nil {
		return nil, err
	}
	out = removeTools(out, cfg.remove)
	out, err = patchTools(out, cfg.patches)
	if err != nil {
		return nil, err
	}
	out, err = addTools(out, cfg.extra)
	if err != nil {
		return nil, err
	}
	if err := validateTools(out); err != nil {
		return nil, err
	}
	out, err = linkApps(out, cfg.resources)
	if err != nil {
		return nil, err
	}
	return wrapTools(out, cfg.wraps), nil
}

// keepTools marks every tool not named in keep as hidden, or none when keep is
// empty.
func keepTools(defs []ToolDef, keep []string) ([]ToolDef, error) {
	out := slices.Clone(defs)
	if len(keep) == 0 {
		return out, nil
	}
	if missing := missingTools(defs, keep); len(missing) > 0 {
		return nil, fmt.Errorf("keep tools: no generated tool named %s", strings.Join(missing, ", "))
	}
	for i := range out {
		out[i].hidden = !slices.Contains(keep, out[i].Name)
	}
	return out, nil
}

// listedTools returns the tools that are not hidden.
func listedTools(defs []ToolDef) []ToolDef {
	return slices.DeleteFunc(slices.Clone(defs), func(d ToolDef) bool { return d.hidden })
}

// removeTools returns a copy of defs without the named tools.
func removeTools(defs []ToolDef, names []string) []ToolDef {
	return slices.DeleteFunc(slices.Clone(defs), func(d ToolDef) bool {
		return slices.Contains(names, d.Name)
	})
}

// patchTools applies each patch to the tool it names, in order. A patch may
// rename its tool, but not onto another tool's name.
func patchTools(defs []ToolDef, patches []toolPatch) ([]ToolDef, error) {
	for _, p := range patches {
		i := indexTool(defs, p.name)
		if i < 0 {
			return nil, fmt.Errorf("patch tool %q: no such tool", p.name)
		}
		tool := defs[i]
		p.fn(&tool)
		if j := indexTool(defs, tool.Name); j >= 0 && j != i {
			return nil, fmt.Errorf("patch tool %q: renamed to %q which already exists", p.name, tool.Name)
		}
		defs[i] = tool
	}
	return defs, nil
}

// addTools appends extra, rejecting any name already in use.
func addTools(defs, extra []ToolDef) ([]ToolDef, error) {
	for _, tool := range extra {
		if indexTool(defs, tool.Name) >= 0 {
			return nil, fmt.Errorf("add tool %q: name already exists", tool.Name)
		}
		defs = append(defs, tool)
	}
	return defs, nil
}

// wrapTools applies every WrapAll wrapper to every handler, in registration
// order (the last wrapper registered runs outermost).
func wrapTools(defs []ToolDef, wraps []func(ToolHandler) ToolHandler) []ToolDef {
	for i := range defs {
		for _, wrap := range wraps {
			defs[i].Handler = wrap(defs[i].Handler)
		}
	}
	return defs
}

// validateTools rejects a tool the server could not register: a name outside
// the MCP tool-name grammar, or no handler.
func validateTools(defs []ToolDef) error {
	for _, d := range defs {
		if !validToolName.MatchString(d.Name) {
			return fmt.Errorf("tool %q: name must match %s", d.Name, validToolName)
		}
		if d.Handler == nil {
			return fmt.Errorf("tool %q: no handler", d.Name)
		}
	}
	return nil
}

func indexTool(defs []ToolDef, name string) int {
	return slices.IndexFunc(defs, func(d ToolDef) bool { return d.Name == name })
}

// missingTools returns the names that no tool in defs has, in the order given.
func missingTools(defs []ToolDef, names []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return indexTool(defs, name) >= 0 })
}

// loadTools runs custom patches and wraps each operation once, even when both
// HTTP views use the same operations.
func (runtime *config) loadTools(tools func() []ToolDef) ([]ToolDef, error) {
	if err := validateResources(runtime.resources); err != nil {
		return nil, err
	}
	if err := validateMiddleware(runtime.httpMiddleware, runtime.receivingMiddleware); err != nil {
		return nil, err
	}
	return applyCustomizations(tools(), runtime)
}

// selectTools builds one view over the customized operations. Callers pass a
// separate config for each view so code guidance stays off the normal route.
func (runtime *config) selectTools(defs []ToolDef, f filterOptions) ([]ToolDef, error) {
	if f.codeMode {
		if !runtime.discover {
			defs = listedTools(defs)
		}
		// In code mode all filters apply to the underlying operations. The
		// discovery and code-mode tools themselves are never callable from JS.
		defs = filterTools(defs, f)
		mode, err := codeTools(defs, runtime.executor)
		if err != nil {
			return nil, err
		}
		runtime.instructions = strings.TrimSpace(runtime.instructions + " " + codeInstructions)
		if slices.ContainsFunc(mode, func(d ToolDef) bool { return !d.ReadOnly }) {
			runtime.instructions += " Confirm each write with the user before including it in write_operations."
		}
		return wrapTools(mode, runtime.wraps), nil
	}

	listed := filterTools(listedTools(defs), f)
	if !runtime.discover {
		return listed, nil
	}
	reachable := filterTools(defs, filterOptions{groups: f.groups, readOnly: f.readOnly})
	if runtime.settings.mode == "both" {
		// Apply explicit operation allowlists to both endpoints, even if a
		// caller also selected a discovery tool by name.
		reachable = filterTools(reachable, f)
	}
	meta := filterTools(discoveryTools(reachable), filterOptions{tools: f.tools, readOnly: f.readOnly})
	return addTools(listed, meta)
}
