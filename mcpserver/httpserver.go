package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orq-ai/bartolo/cli"
)

const (
	// httpShutdownTimeout bounds the graceful-shutdown drain on SIGINT/SIGTERM.
	httpShutdownTimeout = 10 * time.Second
	// httpReadTimeout bounds reading a whole request, body included; the SDK
	// caps bodies at mcp.DefaultMaxRequestBodyBytes. There is deliberately no
	// write timeout: a tool call's response is written when the upstream API
	// answers.
	httpReadTimeout = 30 * time.Second
	// httpIdleTimeout closes idle keep-alive connections.
	httpIdleTimeout = 2 * time.Minute
)

// httpServeOptions captures the resolved --http* flag surface for the
// Streamable HTTP transport.
type httpServeOptions struct {
	addr           string   // bind address, e.g. "127.0.0.1:8484"
	authMode       string   // authModeNone | authModeBearer | authModeOAuth
	allowedOrigins []string // origins trusted for cross-origin browser requests
	insecure       bool     // override the non-loopback + auth-none safety rail
	token          string   // static bearer token (authModeBearer)
	oauth          oauthConfig
	forwardOAuth   *oauthProvider
	routes         []httpRoute // extra unauthenticated routes (HTTPRoute)
	middleware     []func(http.Handler) http.Handler
	dual           *codeRoute
	// events turns on the Mcp-Name check for events/* requests. Set when the
	// server offers event types.
	events bool
}

// codeRoute is a second view of the same operations. Both transports sit
// behind one middleware stack, including auth, origin checks and tracing.
type codeRoute struct {
	endpoint     string
	instructions string
	defs         []ToolDef
	server       *mcp.Server
	primary      string
	override     string
}

// serveHTTP builds the shared MCP server and serves it over Streamable HTTP with
// the configured inbound auth, until the context is cancelled by SIGINT/SIGTERM.
//
// Each tool surface shares one *mcp.Server across requests: generated tools are
// stateless closures, and Streamable HTTP is served stateless (MCP 2026-07-28:
// no sessions, every request self-describing), so any number of replicas can
// sit behind a plain load balancer. Only forward mode sends the caller's
// credentials to the upstream API.
func serveHTTP(ctx context.Context, info serverInfo, defs []ToolDef, opts httpServeOptions) error {
	// Keep stdout clean in HTTP mode too: some formatter paths still target
	// cli.Stdout.
	redirectStdout()

	if err := validateBindAddr(opts.addr, opts.authMode, opts.insecure); err != nil {
		return err
	}

	handler, err := transportHandler(ctx, info, defs, opts)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", opts.addr)
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       httpReadTimeout,
		IdleTimeout:       httpIdleTimeout,
	}

	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(cli.Stderr, "%s MCP server listening on http://%s (auth: %s)\n", info.name, listener.Addr(), opts.authMode)

	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.Serve(listener) }()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), httpShutdownTimeout)
		defer cancel()
		return httpServer.Shutdown(shutdownCtx)
	}
}

func transportHandler(ctx context.Context, info serverInfo, defs []ToolDef, opts httpServeOptions) (http.Handler, error) {
	server, err := buildServer(info, defs)
	if err != nil {
		return nil, err
	}
	opts.events = len(info.events) > 0
	opts.publish(info)
	if route := opts.dual; route != nil {
		route.primary = info.settings.endpoint()
		route.override = info.settings.codeEndpoint
		code := info
		code.instructions = route.instructions
		code.settings = info.settings.codeSettings()
		route.server, err = buildServer(code, route.defs)
		if err != nil {
			return nil, err
		}
		opts.publish(code)
	}
	return buildHTTPHandler(ctx, server, opts)
}

func (opts *httpServeOptions) publish(info serverInfo) {
	if info.settings.serverCard != nil {
		opts.routes = append(opts.routes, httpRoute{
			pattern: "GET " + info.settings.endpoint() + "/server-card",
			handler: serverCardHandler(info, opts.authMode),
		})
	}
	if info.settings.setupPage {
		// Browser setup has to run before custom auth middleware, including OAuth discovery.
		opts.middleware = append([]func(http.Handler) http.Handler{setupPage(info, opts.authMode)}, opts.middleware...)
	}
}

// buildHTTPHandler assembles the http.Handler for the Streamable HTTP transport:
// the go-sdk streamable handler wrapped with the configured inbound auth and
// cross-origin protection, plus (in oauth mode) the RFC 9728 metadata endpoint.
// It is separated from serveHTTP so tests can drive it via httptest without
// binding a socket.
//
// Stateless is what lets clients negotiate 2026-07-28 over Streamable HTTP
// (the SDK caps a stateful handler at 2025-11-25). PropagateRequestCancellation
// cancels a tool call when its HTTP request goes away, which in turn aborts the
// upstream API request (see cli.SetRequestContext). The SDK also rejects a
// request reaching a loopback listener with a non-loopback Host header, which
// is the DNS-rebinding guard.
func buildHTTPHandler(ctx context.Context, server *mcp.Server, opts httpServeOptions) (http.Handler, error) {
	var streamable http.Handler = mcp.NewStreamableHTTPHandler(
		func(r *http.Request) *mcp.Server {
			if route := opts.dual; route != nil && r.URL.Path == route.endpoint {
				return route.server
			}
			return server
		},
		&mcp.StreamableHTTPOptions{
			Stateless:                    true,
			PropagateRequestCancellation: true,
		},
	)
	if opts.events {
		streamable = eventNameGuard(streamable)
	}

	protection, err := crossOriginProtection(opts.allowedOrigins)
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthHandler)
	mux.HandleFunc("GET /readyz", healthHandler)
	if err := mountRoutes(mux, opts.routes); err != nil {
		return nil, err
	}

	mcpHandler, err := withInboundAuth(ctx, mux, streamable, opts)
	if err != nil {
		return nil, err
	}
	mcpHandler, err = wrapHTTPHandler(mcpHandler, opts.middleware)
	if err != nil {
		return nil, err
	}
	protected := protection.Handler(mcpHandler)
	if route := opts.dual; route != nil {
		for _, endpoint := range []string{route.primary, route.endpoint} {
			for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
				req, err := http.NewRequest(method, endpoint, nil)
				if err != nil {
					return nil, err
				}
				if _, pattern := mux.Handler(req); pattern != "" {
					return nil, fmt.Errorf("MCP endpoint %q conflicts with HTTP route %q", endpoint, pattern)
				}
			}
			if err := mountRoutes(mux, []httpRoute{{pattern: endpoint, handler: protected}}); err != nil {
				return nil, err
			}
		}
	} else {
		mux.Handle("/", protected)
	}
	return mux, nil
}

// healthHandler answers liveness and readiness probes. The server holds no
// connections of its own to check: it is ready as soon as it listens.
func healthHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

// mountRoutes registers the HTTPRoute handlers, reporting a pattern the mux
// rejects (a conflict, or "/", which serves MCP) as an error rather than a
// panic.
func mountRoutes(mux *http.ServeMux, routes []httpRoute) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("HTTPRoute: %v", r)
		}
	}()
	for _, route := range routes {
		if route.pattern == "/" {
			return errors.New(`HTTPRoute: "/" serves MCP and cannot be replaced`)
		}
		mux.Handle(route.pattern, route.handler)
	}
	return nil
}

// withInboundAuth wraps next with the configured inbound auth. In oauth mode it
// also mounts the RFC 9728 metadata endpoint on mux: public discovery data,
// served without auth or an origin restriction.
func withInboundAuth(ctx context.Context, mux *http.ServeMux, next http.Handler, opts httpServeOptions) (http.Handler, error) {
	if opts.forwardOAuth != nil && opts.authMode != authModeForward {
		return nil, errors.New("ForwardOAuth requires --http-auth forward")
	}
	switch opts.authMode {
	case authModeNone:
		return next, nil
	case authModeBearer:
		if opts.token == "" {
			return nil, errors.New("bearer auth requires a token; set the <PREFIX>_MCP_TOKEN environment variable")
		}
		return bearerAuthMiddleware(opts.token)(next), nil
	case authModeForward:
		handler := forwardAuthMiddleware(next)
		if opts.forwardOAuth != nil {
			return opts.forwardOAuth.mount(mux, handler, opts.dual)
		}
		return handler, nil
	case authModeOAuth:
		provider, err := newOAuthProvider(ctx, opts.oauth)
		if err != nil {
			return nil, err
		}
		return provider.mount(mux, next, opts.dual)
	}
	return nil, fmt.Errorf("invalid --http-auth %q (want none|bearer|oauth|forward)", opts.authMode)
}

// crossOriginProtection rejects cross-origin browser requests with 403 unless
// their Origin is in allowed. Same-origin requests pass, as do non-browser
// clients, which send neither Origin nor Sec-Fetch-Site. This is the Origin
// validation the Streamable HTTP transport requires of every server.
func crossOriginProtection(allowed []string) (*http.CrossOriginProtection, error) {
	protection := http.NewCrossOriginProtection()
	for _, origin := range allowed {
		if origin = strings.TrimSpace(origin); origin == "" {
			continue
		}
		if err := protection.AddTrustedOrigin(origin); err != nil {
			return nil, fmt.Errorf("--http-allowed-origins: %w", err)
		}
	}
	return protection, nil
}
