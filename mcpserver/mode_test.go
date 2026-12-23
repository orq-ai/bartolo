package mcpserver

import (
	"bytes"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orq-ai/bartolo/mcpserver/codemode"
)

func TestServingModeManifest(t *testing.T) {
	for _, tc := range []struct {
		name, mode, flags, want, failure string
	}{
		{name: "default normal", want: "echo_echo,echo_delete"},
		{name: "configured code", mode: "code", want: "search,execute"},
		{name: "dual lists normal", mode: "both", want: "echo_echo,echo_delete"},
		{name: "normal override", mode: "code", flags: "--mode normal", want: "echo_echo,echo_delete"},
		{name: "code override", mode: "both", flags: "--mode code", want: "search,execute"},
		{name: "legacy alias", flags: "--code-mode", want: "search,execute"},
		{name: "legacy opt out", mode: "code", flags: "--code-mode=false", want: "echo_echo,echo_delete"},
		{name: "conflict", flags: "--code-mode --mode normal", failure: "either"},
		{name: "invalid mode", flags: "--mode auto", failure: "unknown MCP mode"},
		{name: "explicit dual needs HTTP", flags: "--mode both", failure: "requires --http"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := Command("test", "1", generatedEchoTools, WithCodeMode(codemode.Run), SetServingMode(tc.mode, ""))
			cmd.SetArgs(append([]string{"list"}, strings.Fields(tc.flags)...))
			var b bytes.Buffer
			cmd.SetOut(&b)
			cmd.SetErr(io.Discard)
			err := cmd.Execute()
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("expected %q, got %v", tc.failure, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var tools []manifestTool
			if err := json.Unmarshal(b.Bytes(), &tools); err != nil {
				t.Fatal(err)
			}
			names := make([]string, 0, len(tools))
			for _, tool := range tools {
				names = append(names, tool.Name)
			}
			if got := strings.Join(names, ","); got != tc.want {
				t.Errorf("tools = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDualEndpoints(t *testing.T) {
	const base = "https://api.example/v2/mcp"
	cfg := &config{executor: codemode.Run}
	SetServingMode("both", "")(cfg)
	SetMetadata(Metadata{Title: "Books & more", Description: "Browse a library."})(cfg)
	PublishServerCard(ServerCard{Name: "example.test/books", Endpoint: "/v2/mcp", PublicURL: base})(cfg)
	PublishSetupPage()(cfg)
	code, err := cfg.selectTools(generatedEchoTools(), filterOptions{codeMode: true, readOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	info := serverInfo{name: "books", version: "1", settings: cfg.settings}
	opts := httpServeOptions{
		authMode: authModeBearer, token: "test-token",
		dual: &codeRoute{endpoint: cfg.settings.codePath(), instructions: cfg.instructions, defs: code},
	}
	handler, err := transportHandler(t.Context(), info, echoTools(), opts)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	for _, ep := range []string{"/v2/mcp", "/v2/mcp/code"} {
		t.Run(ep, func(t *testing.T) {
			for _, tc := range []struct {
				name, method, accept, version string
				status                        int
			}{
				{"anonymous browser", "GET", "text/html", "", 200},
				{"event stream", "GET", "text/html,text/event-stream", "", 401},
				{"json", "GET", "text/html, application/json", "", 401},
				{"html disabled", "GET", "text/html;q=0", "", 401},
				{"mcp version", "GET", "text/html", "2026-07-28", 401},
				{"protocol post", "POST", "text/html", "", 401},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r := httptest.NewRequest(tc.method, ep+"?ignore=private", nil)
					r.Header.Set("Accept", tc.accept)
					r.Header.Set("X-Forwarded-Host", "untrusted.example")
					r.Header.Set("Mcp-Protocol-Version", tc.version)
					w := httptest.NewRecorder()
					handler.ServeHTTP(w, r)
					if w.Code != tc.status {
						t.Fatalf("status %d, want %d", w.Code, tc.status)
					}
					if tc.status != 200 {
						return
					}
					page := html.UnescapeString(w.Body.String())
					if strings.Contains(page, "private") || strings.Contains(page, "untrusted") || strings.Contains(page, "test-token") {
						t.Fatal("setup URL included request data or credentials")
					}
					_, rest, _ := strings.Cut(page, "<pre><code>")
					snippet, _, _ := strings.Cut(rest, "</code></pre>")
					var config struct {
						Servers map[string]struct {
							URL string `json:"url"`
						} `json:"mcpServers"`
					}
					if err := json.Unmarshal([]byte(snippet), &config); err != nil {
						t.Fatal(err)
					}
					if config.Servers["books"].URL != "https://api.example"+ep {
						t.Errorf("wrong endpoint in %s", snippet)
					}
				})
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest("GET", ep+"/server-card", nil))
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"url":"https://api.example`+ep+`"`) {
				t.Fatalf("unexpected server card %s", w.Body.String())
			}
		})
	}
	normal := connectMCP(t, srv.URL+"/v2/mcp", bearerHTTPClient(opts.token))
	assertEchoRoundTrip(t, normal)
	if strings.Contains(normal.InitializeResult().Instructions, "Code mode") {
		t.Error("normal route has code instructions")
	}
	cs := connectMCP(t, srv.URL+"/v2/mcp/code", bearerHTTPClient(opts.token))
	if !strings.Contains(cs.InitializeResult().Instructions, "Code mode") {
		t.Error("missing code instructions")
	}
	codeCall(t, cs, "search", nil, false, `"total":1`)
	codeCall(t, cs, "execute", map[string]any{"code": `return await call("echo_echo",{name:"ok"})`}, false, "ok")
	codeCall(t, cs, "execute", map[string]any{"code": `return await call("echo_delete")`}, true, "unavailable")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/v2/mcp/other", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("unrecognized path = %d", w.Code)
	}
}

func TestServingModeConfiguration(t *testing.T) {
	t.Parallel()
	for _, ep := range []string{"/mcp", "/mcp/server-card", "/readyz", "/healthz", "/../mcp", "/mcp/", "/mcp/{name}", "mcp", "/a%2fb", "//evil", "/foo?bar"} {
		t.Run(ep, func(t *testing.T) {
			if err := CheckOptions(SetServingMode("both", ep)); err == nil {
				t.Errorf("accepted %q", ep)
			}
		})
	}
	if err := CheckOptions(PublishSetupPage()); err == nil {
		t.Error("accepted a setup page without a server card")
	}
}

func TestDualModeFiltersAndCustomPath(t *testing.T) {
	cfg := &config{executor: codemode.Run, discover: true}
	SetServingMode("both", "/from-config")(cfg)
	PublishServerCard(ServerCard{Name: "example.test/books", Endpoint: "/v2/mcp", PublicURL: "https://api.example/v2/mcp"})(cfg)
	cmd := Command("books", "1", generatedEchoTools, WithCodeMode(codemode.Run))
	if err := cmd.ParseFlags([]string{"--code-mode-endpoint", "/compact"}); err != nil {
		t.Fatal(err)
	}
	loads := 0
	filter := filterOptions{tools: []string{"echo_echo", searchOperationsTool}}
	normal, code, err := cfg.prepareViews(func() []ToolDef {
		loads++
		return generatedEchoTools()
	}, filter, cmd.Flags(), true)
	if err != nil {
		t.Fatal(err)
	}
	if loads != 1 || code == nil || code.endpoint != "/compact" {
		t.Fatalf("loaded %d times, code route = %+v", loads, code)
	}
	if got := cfg.settings.codeSettings().serverCard.PublicURL; got != "https://api.example/compact" {
		t.Errorf("code URL = %q", got)
	}
	if got := cfg.settings.serverCard.PublicURL; got != "https://api.example/v2/mcp" {
		t.Errorf("primary URL = %q", got)
	}
	codeCall(t, newSession(t, normal), searchOperationsTool, nil, false, `"total":1`)
	cs := newSession(t, code.defs)
	codeCall(t, cs, "search", nil, false, `"total":1`)
	codeCall(t, cs, "execute", map[string]any{"code": `return await call("echo_delete")`}, true, "unavailable")
}
