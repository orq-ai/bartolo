package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func readNothing(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	return &mcp.ReadResourceResult{}, nil
}

// infoFor resolves opts the way Command does for a server named "t".
func infoFor(t *testing.T, opts ...Option) serverInfo {
	t.Helper()
	cfg := &config{serverName: "t"}
	for _, o := range opts {
		o(cfg)
	}
	runtime := mergeConfig(cfg)
	loaded, err := runtime.loadExtensions()
	if err != nil {
		t.Fatal(err)
	}
	return serverInfo{name: "t", version: "1", settings: runtime.settings, resources: runtime.resources, extensions: loaded}
}

func TestExtensionContributions(t *testing.T) {
	t.Cleanup(ResetForTest)
	var inputs []ExtensionInput
	var seen []string
	load := func(in ExtensionInput) (*Extension, error) {
		inputs = append(inputs, in)
		return &Extension{
			Resources: []ExtensionResource{{Metadata: &mcp.Resource{URI: "x://a", Name: "a"}, Handler: readNothing}},
			Install: func(server *mcp.Server, setCache func(*mcp.Cacheable)) error {
				var c mcp.Cacheable
				setCache(&c)
				if c.TTLMs != 300000 || c.CacheScope != "public" {
					t.Errorf("cache = %+v", c)
				}
				server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
					return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
						seen = append(seen, method)
						return next(ctx, method, req)
					}
				})
				return nil
			},
		}, nil
	}
	first, second := fstest.MapFS{"1": {}}, fstest.MapFS{"2": {}}
	Use(AddExtension("example/x", second, load))
	info := infoFor(t, AddResource(&mcp.Resource{URI: "x://mine", Name: "mine"}, readNothing), AddExtension("example/x", first, load))
	if len(inputs) != 1 || inputs[0].ServerName != "t" || !slices.Equal(inputs[0].ResourceURIs, []string{"x://mine"}) || len(inputs[0].Sources) != 2 {
		t.Fatalf("load inputs = %+v", inputs)
	}
	for i, name := range []string{"1", "2"} {
		if _, err := fs.Stat(inputs[0].Sources[i], name); err != nil {
			t.Errorf("source %d: %v", i, err)
		}
	}

	cs := sessionWith(t, info, nil)
	if _, ok := cs.InitializeResult().Capabilities.Extensions["example/x"]; !ok {
		t.Error("the extension is not declared")
	}
	list, err := cs.ListResources(t.Context(), nil)
	if err != nil || len(list.Resources) != 2 {
		t.Errorf("resources = %+v, %v", list, err)
	}
	if !slices.Contains(seen, "resources/list") {
		t.Errorf("middleware saw %v", seen)
	}
}

func TestExtensionFailures(t *testing.T) {
	resource := func(uri string) []ExtensionResource {
		return []ExtensionResource{{Metadata: &mcp.Resource{URI: uri, Name: "a"}, Handler: readNothing}}
	}
	for want, load := range map[string]func(ExtensionInput) (*Extension, error){
		"cannot load":          func(ExtensionInput) (*Extension, error) { return nil, errors.New("cannot load") },
		"has no load function": nil,
		"must be absolute":     func(ExtensionInput) (*Extension, error) { return &Extension{Resources: resource("a")}, nil },
		`URI "x://mine"`:       func(ExtensionInput) (*Extension, error) { return &Extension{Resources: resource("x://mine")}, nil },
		`"example/x": cannot start`: func(ExtensionInput) (*Extension, error) {
			return &Extension{Install: func(*mcp.Server, func(*mcp.Cacheable)) error { return errors.New("cannot start") }}, nil
		},
	} {
		cmd := Command("app", "1", generatedEchoTools, AddResource(&mcp.Resource{URI: "x://mine", Name: "mine"}, readNothing), AddExtension("example/x", nil, load))
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"--http", "127.0.0.1:0"})
		if err := cmd.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}

func TestNilExtensionIsNotDeclared(t *testing.T) {
	info := infoFor(t, AddExtension("example/x", nil, func(ExtensionInput) (*Extension, error) { return nil, nil }))
	if len(info.extensions) != 0 {
		t.Errorf("extensions = %+v", info.extensions)
	}
}

func TestListSkillsFlag(t *testing.T) {
	list := func(args []string, opts ...Option) string {
		var buf bytes.Buffer
		cmd := Command("app", "1", generatedEchoTools, opts...)
		cmd.SetOut(&buf)
		cmd.SetArgs(append([]string{"list"}, args...))
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	if got := list([]string{"--skills"}); got != "[]\n" {
		t.Errorf("without skills: %q", got)
	}
	offer := AddExtension("example/x", nil, func(ExtensionInput) (*Extension, error) {
		return &Extension{Skills: []SkillInfo{{"a", "d", "skill://app/a/SKILL.md", 1}}}, nil
	})
	if got := list([]string{"--skills"}, offer); !strings.Contains(got, `"uri": "skill://app/a/SKILL.md"`) || strings.Contains(got, "echo_echo") {
		t.Errorf("with skills: %s", got)
	}
	if list(nil, offer) != list(nil) {
		t.Error("skills changed the default list")
	}
}

func TestSetupPageMentionsSkillsOnlyWhenOffered(t *testing.T) {
	page := func(ext *Extension) string {
		info := infoFor(t, SetMetadata(Metadata{Description: "d"}), PublishServerCard(ServerCard{Name: "example.test/t"}), PublishSetupPage(),
			AddExtension("example/x", nil, func(ExtensionInput) (*Extension, error) { return ext, nil }))
		handler, err := transportHandler(t.Context(), info, echoTools(), httpServeOptions{authMode: authModeNone})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/mcp", nil)
		r.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Body.String()
	}
	if got := page(&Extension{}); strings.Contains(got, "skills") || !strings.Contains(got, "individual tools for") {
		t.Errorf("page without skills = %s", got)
	}
	if got := page(&Extension{Skills: []SkillInfo{{Name: "a"}}}); !strings.Contains(got, "individual tools and skills for") {
		t.Errorf("page with skills = %s", got)
	}
}
