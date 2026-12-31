package mcpserver

import (
	"fmt"
	"io/fs"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Extension is what an MCP protocol extension, such as Skills, contributes to
// one server. The zero value contributes nothing beyond the declared capability.
type Extension struct {
	// Resources are served next to those of AddResource and validated with them
	// before the server starts.
	Resources []ExtensionResource
	// Skills are the rows of `mcp list --skills`. A server with any says so on
	// its setup page.
	Skills []SkillInfo
	// Install adds request handlers and middleware to a server that is not
	// serving yet; with SetServingMode("both") it runs for each endpoint. The SDK
	// sets cache hints on its own methods only, so handlers of other cacheable
	// methods call setCache on their results. May be nil.
	Install func(server *mcp.Server, setCache func(*mcp.Cacheable)) error
}

// ExtensionResource is a resource served by an extension.
type ExtensionResource struct {
	Metadata *mcp.Resource
	Handler  mcp.ResourceHandler
}

// SkillInfo describes one skill in `mcp list --skills`.
type SkillInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URI         string `json:"uri"`
	Files       int    `json:"files"`
}

// ExtensionInput is what an extension is loaded from.
type ExtensionInput struct {
	// ServerName is the name the server advertises to clients.
	ServerName string
	// Sources are the file systems of every AddExtension call with the same id.
	Sources []fs.FS
	// ResourceURIs are the URIs registered with AddResource, so an extension can
	// reject one that falls in its own namespace.
	ResourceURIs []string
}

// AddExtension serves the MCP extension with the given identifier and declares
// it in the server capabilities. Calls that share an id are merged: load runs
// once per start, or once per `mcp list`, with the sources of all of them. An
// error from load stops the server, and a nil Extension leaves the extension
// undeclared.
func AddExtension(id string, source fs.FS, load func(ExtensionInput) (*Extension, error)) Option {
	return func(c *config) {
		c.extensions = append(c.extensions, extensionSource{id: id, source: source, load: load})
	}
}

// extensionSource is one AddExtension registration.
type extensionSource struct {
	id     string
	source fs.FS
	load   func(ExtensionInput) (*Extension, error)
}

type loadedExtension struct {
	id string
	*Extension
}

func (c *config) loadExtensions() ([]loadedExtension, error) {
	var uris []string
	for _, r := range c.resources {
		if r.metadata != nil { // validateResources reports a nil one
			uris = append(uris, r.metadata.URI)
		}
	}
	var ids []string
	sources := map[string][]fs.FS{}
	loaders := map[string]func(ExtensionInput) (*Extension, error){}
	for _, e := range c.extensions {
		if !slices.Contains(ids, e.id) {
			ids = append(ids, e.id)
		}
		sources[e.id] = append(sources[e.id], e.source)
		loaders[e.id] = e.load
	}
	var loaded []loadedExtension
	for _, id := range ids {
		if loaders[id] == nil {
			return nil, fmt.Errorf("extension %q has no load function", id)
		}
		ext, err := loaders[id](ExtensionInput{ServerName: c.serverName, Sources: sources[id], ResourceURIs: slices.Clone(uris)})
		if err != nil {
			return nil, err
		}
		if ext != nil {
			loaded = append(loaded, loadedExtension{id, ext})
		}
	}
	return loaded, nil
}

func extensionResources(extensions []loadedExtension) []resourceDefinition {
	var defs []resourceDefinition
	for _, e := range extensions {
		for _, r := range e.Resources {
			defs = append(defs, resourceDefinition{metadata: r.Metadata, handler: r.Handler})
		}
	}
	return defs
}

func extensionSkills(extensions []loadedExtension) []SkillInfo {
	rows := []SkillInfo{}
	for _, e := range extensions {
		rows = append(rows, e.Skills...)
	}
	return rows
}
