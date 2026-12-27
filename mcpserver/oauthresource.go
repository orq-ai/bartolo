package mcpserver

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// OAuthResource identifies one MCP endpoint and its RFC 9728 metadata.
// All values come from startup configuration, never request headers.
type OAuthResource struct {
	URL          string
	MetadataURL  string
	MetadataPath string
}

// OAuthHandlers binds a public metadata document and authentication middleware
// to the same resource. Authenticate must validate or exchange MCP tokens for
// this resource before passing an upstream API credential to the next handler.
type OAuthHandlers struct {
	Metadata     http.Handler
	Authenticate func(http.Handler) http.Handler
}

type oauthProvider struct {
	primary    string
	bind       func(OAuthResource) OAuthHandlers
	legacyRoot bool
}

// ForwardOAuth adds a resource-specific OAuth exchange to --http-auth forward.
// bind runs once per active endpoint at startup. Keep token caches scoped to
// that binding. Code-only mode, like normal mode, uses the primary URL.
func ForwardOAuth(primary string, bind func(OAuthResource) OAuthHandlers) Option {
	return func(c *config) {
		c.forwardOAuth = &oauthProvider{primary: primary, bind: bind}
	}
}

// NewOAuthResource inserts the well-known suffix before the public resource
// path, as required by RFC 9728 section 3.1.
func NewOAuthResource(raw string) (OAuthResource, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		strings.Contains(raw, "#") || u.RawPath != "" || (u.Scheme != "https" && u.Scheme != "http") ||
		(u.Path != "" && (!literalPath.MatchString(u.Path) || path.Clean(u.Path) != u.Path)) {
		return OAuthResource{}, errors.New("OAuth resource must be an absolute HTTP(S) URL with a clean path and no credentials, query or fragment")
	}
	return OAuthResource{
		URL:          raw,
		MetadataURL:  resourceMetadataURL(raw) + u.Path,
		MetadataPath: resourceMetadataPath + u.Path,
	}, nil
}

func (p *oauthProvider) mount(mux *http.ServeMux, next http.Handler, dual *codeRoute) (http.Handler, error) {
	if p.bind == nil {
		return nil, errors.New("OAuth resource handler factory is required")
	}
	primary, err := NewOAuthResource(p.primary)
	if err != nil {
		// Single-endpoint JWT deployments may use an opaque audience. Such
		// identifiers have no public path from which to derive a second URI.
		if !p.legacyRoot || dual != nil || strings.Contains(p.primary, "://") {
			return nil, err
		}
		primary = OAuthResource{URL: p.primary, MetadataURL: resourceMetadataURL(p.primary), MetadataPath: resourceMetadataPath}
	}
	normal, err := p.mountResource(mux, next, primary)
	if err != nil || dual == nil {
		return normal, err
	}
	code, err := NewOAuthResource(codePublicURL(primary.URL, dual.override))
	if err != nil {
		return nil, err
	}
	compact, err := p.mountResource(mux, next, code)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == dual.endpoint {
			compact.ServeHTTP(w, r)
			return
		}
		normal.ServeHTTP(w, r)
	}), nil
}

func (p *oauthProvider) mountResource(mux *http.ServeMux, next http.Handler, resource OAuthResource) (http.Handler, error) {
	handlers := p.bind(resource)
	if handlers.Metadata == nil || handlers.Authenticate == nil {
		return nil, fmt.Errorf("incomplete OAuth handlers for %s", resource.URL)
	}
	protected := handlers.Authenticate(next)
	if protected == nil {
		return nil, fmt.Errorf("nil OAuth handler for %s", resource.URL)
	}
	pattern := resource.MetadataPath
	if strings.HasSuffix(pattern, "/") {
		pattern += "{$}"
	}
	if !p.legacyRoot {
		return protected, mountRoutes(mux, []httpRoute{{pattern: "GET " + pattern, handler: handlers.Metadata}})
	}
	// The SDK handler answers OPTIONS for browser discovery.
	routes := []httpRoute{{pattern: pattern, handler: handlers.Metadata}}
	if resource.URL == p.primary && pattern != resourceMetadataPath {
		routes = append(routes, httpRoute{pattern: resourceMetadataPath, handler: handlers.Metadata})
	}
	return protected, mountRoutes(mux, routes)
}
