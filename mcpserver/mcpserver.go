// Package mcpserver is the runtime support library for the MCP server surface
// that Bartolo emits inside every generated CLI. It is imported only by the
// generated MCP code (cli/generated/mcp_tools.go and register.go), which keeps
// the Model Context Protocol SDK out of the `cli` package's import graph — an
// existing generated CLI that merely re-runs `go mod tidy` must not transitively
// pull in the go-sdk through `cli`.
//
// The generator produces a []ToolDef describing each API operation as an MCP
// tool: a raw JSON Schema input/output schema, HTTP-derived annotations, a
// routing table telling the handler where each argument goes, and a handler
// closure that calls the existing generated client func. This package turns
// those definitions into a running MCP server over stdio or Streamable HTTP
// (spec 2026-07-28) and a `mcp list` manifest command. User-owned extra and
// patched tools are registered from cli/custom via Use.
package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ArgRoute describes where a single top-level tool input property is sent on
// the wire when APITool reconstructs the underlying API call.
type ArgRoute struct {
	// Prop is the property name in the tool input schema.
	Prop string
	// WireName is the OpenAPI parameter name or request-body property name.
	// It is empty for a body sent whole (a non-object request body).
	WireName string
	// In is one of "path", "query", "header", or "body".
	In string
	// Flag is the CLI flag name the generated client func reads an optional
	// parameter from.
	Flag string
	// Required marks a parameter the client func takes as a positional
	// argument (see APIRequest.Arg).
	Required bool
}

// ToolDef is the generator-produced description of one MCP tool. Schemas are
// carried as raw JSON so the full fidelity of the OpenAPI schema (oneOf/anyOf/
// enum/nested objects) survives without generating Go structs per operation.
type ToolDef struct {
	// Name is the unique tool name (matches ^[a-zA-Z0-9_-]{1,128}$).
	Name string
	// Title is a human-readable display name (OpenAPI summary).
	Title string
	// Description is the LLM-facing description.
	Description string
	// Group is the command group the operation belongs to (used by --groups).
	Group string
	// InputSchema is a JSON Schema 2020-12 object describing the tool arguments.
	InputSchema json.RawMessage
	// OutputSchema is the JSON Schema for the structured result. nil → omitted.
	OutputSchema json.RawMessage

	// ReadOnly/Destructive/Idempotent/OpenWorld map to the MCP tool annotations
	// and default from the HTTP method; x-bartolo-mcp-hints overrides them per
	// operation.
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool

	// Routes maps each top-level input property to its wire destination.
	Routes []ArgRoute
	// WrapResult reports that OutputSchema wraps a non-object response body as
	// {"result": ...}; APITool wraps the decoded value to match.
	WrapResult bool
	// Handler executes the underlying API call. args is the validated,
	// unmarshaled tool arguments. It returns the decoded response value (any
	// JSON-serializable value) or an error; a *cli.HTTPError is surfaced as a
	// structured error result.
	Handler ToolHandler

	// Visibility says who may use the tool: VisibleToModel, VisibleToApp, or
	// both. Empty leaves the host default, which is both. App.AppOnlyTools sets
	// it to VisibleToApp. A tool without VisibleToModel requires at least one
	// registered app, fails startup if KeepTools drops it while an app still
	// needs it, is left out of DiscoverTools and code mode, is hidden from
	// tools/list for clients known to lack MCP Apps support, and marks
	// tools/list cacheScope "private".
	Visibility []Visibility

	// appURI is the URI of the app that names the tool in App.Tools.
	appURI string
	// hidden marks a generated tool KeepTools left out: not listed, and only
	// reachable through DiscoverTools (or code mode when DiscoverTools is on).
	// linkApps rejects a hidden app-only tool that an app still needs.
	hidden bool
	// Discovery calls preserve object results and wrap only unstructured
	// values in structuredContent. Their text stays compatible with old clients.
	dynamicResult bool
}

// ToolHandler is the business-logic callback for one MCP tool. It runs after
// JSON Schema validation. Wrappers registered via WrapAll / PatchTool wrap this
// function, not the protocol handler.
type ToolHandler func(ctx context.Context, args map[string]any) (any, error)

// ToolResult lets a handler attach result metadata for the view. A handler may
// return it, or a pointer to it, in place of the bare value. DiscoverTools and
// code mode pass on Value only.
type ToolResult struct {
	Value any            // handled exactly like a bare return value
	Meta  map[string]any // sent as the result's _meta; empty means none
}

// annotations builds the MCP tool annotations for this definition. The API
// domain is closed by default (OpenWorld false); an operation can opt in with
// x-bartolo-mcp-hints when it calls beyond the API.
func (d ToolDef) annotations() *mcp.ToolAnnotations {
	destructive := d.Destructive
	openWorld := d.OpenWorld
	return &mcp.ToolAnnotations{
		Title:           d.Title,
		ReadOnlyHint:    d.ReadOnly,
		DestructiveHint: &destructive,
		IdempotentHint:  d.Idempotent,
		OpenWorldHint:   &openWorld,
	}
}
