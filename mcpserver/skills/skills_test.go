package skills

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orq-ai/bartolo/cli"
	"github.com/orq-ai/bartolo/mcpserver"
	"github.com/orq-ai/bartolo/mcpserver/codemode"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00")

func skillMD(name string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("---\nname: " + name + "\ndescription: Use " + name + ".\n---\n# " + name + "\n")}
}

// orqSkills has two sibling skills, one linking to a file of the other.
func orqSkills() fstest.MapFS {
	return fstest.MapFS{
		"README.md":              {Data: []byte("not part of any skill")},
		"orq-foo/SKILL.md":       {Data: []byte("---\nname: orq-foo\ndescription: Foo things.\nmetadata:\n  updated: 2026-12-31\n---\nSee [shared](../orq-shared/resources/x.md).\n")},
		"orq-foo/logo.png":       {Data: pngBytes},
		"orq-foo/scripts/run.py": {Data: []byte("print('<ok> & done')\r\n")},
		"orq-foo/.env":           {Data: []byte("SECRET=1")},
		"orq-foo/.git/config":    {Data: []byte("x")},
		"orq-shared/SKILL.md":    skillMD("orq-shared"),
		"orq-shared/resources/x.md": {
			Data: []byte("shared"),
		},
	}
}

// tools is an API with one operation.
func tools() []mcpserver.ToolDef {
	return []mcpserver.ToolDef{{
		Name: "echo", ReadOnly: true,
		Handler: func(_ context.Context, args map[string]any) (any, error) { return args, nil },
	}}
}

func noTools() []mcpserver.ToolDef { return nil }

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

type firstLine struct{ lines chan string }

func (w firstLine) Write(p []byte) (int, error) {
	select {
	case w.lines <- string(p):
	default:
	}
	return len(p), nil
}

// server is the real mcp command, serving over HTTP on a free port.
type server struct {
	name  string // "app" by default
	tools func() []mcpserver.ToolDef
	token string // enables bearer auth
	opts  []mcpserver.Option
}

// serve runs s until the test ends and returns its MCP endpoint.
func (s server) serve(t *testing.T) string {
	t.Helper()
	if s.name == "" {
		s.name = "app"
	}
	if s.tools == nil {
		s.tools = tools
	}
	args := []string{"--http", "127.0.0.1:0"}
	if s.token != "" {
		t.Setenv("SKILLS_MCP_TOKEN", s.token)
		args = append(args, "--http-auth", "bearer")
	}
	stdout, stderr := cli.Stdout, cli.Stderr
	lines := make(chan string, 1)
	cli.Stderr = firstLine{lines}
	cmd := mcpserver.Command(s.name, "1", s.tools, append(s.opts, mcpserver.SetEnvPrefix("SKILLS"))...)
	cmd.SetArgs(args)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	t.Cleanup(func() {
		http.DefaultClient.CloseIdleConnections() // shutdown waits seconds for an unused one
		cancel()
		<-done
		cli.Stdout, cli.Stderr = stdout, stderr
	})
	select {
	case line := <-lines:
		_, addr, ok := strings.Cut(line, "http://")
		if !ok {
			t.Fatalf("startup line = %q", line)
		}
		addr, _, _ = strings.Cut(addr, " ")
		return "http://" + addr + "/mcp"
	case err := <-done:
		done <- err
		t.Fatalf("server stopped: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start")
	}
	return ""
}

// connect opens a session of a client that knows the skills methods. An empty
// version asks for the newest one.
func connect(t *testing.T, endpoint, token, version string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil)
	if err := sdk.AddMethods(client); err != nil {
		t.Fatal(err)
	}
	transport := &mcp.StreamableClientTransport{Endpoint: endpoint}
	if token != "" {
		transport.HTTPClient = &http.Client{Transport: bearer(token)}
	}
	cs, err := client.Connect(t.Context(), transport, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// session connects to a server named "app" with the given options.
func session(t *testing.T, opts ...mcpserver.Option) *mcp.ClientSession {
	t.Helper()
	return connect(t, server{opts: opts}.serve(t), "", "")
}

// listCommand is the output of `mcp list` with args.
func listCommand(t *testing.T, args []string, opts ...mcpserver.Option) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	cmd := mcpserver.Command("app", "1", tools, opts...)
	cmd.SetOut(&buf)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(append([]string{"list"}, args...))
	err := cmd.Execute()
	return buf.String(), err
}

func listSkills(t *testing.T, cs *mcp.ClientSession) map[string]*sdk.Skill {
	t.Helper()
	found := map[string]*sdk.Skill{}
	for skill, err := range sdk.List(t.Context(), cs, nil, nil) {
		if err != nil {
			t.Fatal(err)
		}
		found[skill.Frontmatter.Name()] = skill
	}
	return found
}

func readOne(t *testing.T, cs *mcp.ClientSession, uri string) *mcp.ResourceContents {
	t.Helper()
	res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	if len(res.Contents) != 1 {
		t.Fatalf("read %s: %d contents", uri, len(res.Contents))
	}
	return res.Contents[0]
}

func rawContent(c *mcp.ResourceContents) []byte {
	if c.Blob != nil {
		return c.Blob
	}
	return []byte(c.Text)
}

// assertServesSkills checks what a client does with the orqSkills set: list, get,
// then read and verify every file.
func assertServesSkills(t *testing.T, cs *mcp.ClientSession) {
	t.Helper()
	listed := listSkills(t, cs)
	if len(listed) != 2 {
		t.Fatalf("listed %d skills, want 2", len(listed))
	}
	for name, count := range map[string]int{"orq-foo": 3, "orq-shared": 2} {
		got, err := sdk.Get(t.Context(), cs, &sdk.GetSkillParams{URI: "skill://app/" + name + "/SKILL.md"})
		if err != nil {
			t.Fatal(err)
		}
		files, _ := got.Skill.Resources.List()
		if len(files) != count {
			t.Errorf("%s has %d files, want %d", name, len(files), count)
		}
		for _, file := range files {
			if err := sdk.VerifyResource(listed[name], file.URI, rawContent(readOne(t, cs, file.URI))); err != nil {
				t.Error(err)
			}
		}
		if err := sdk.VerifySkillMD(got.Skill, rawContent(readOne(t, cs, got.Skill.URI))); err != nil {
			t.Error(err)
		}
	}
}

func wantInvalidParams(t *testing.T, what string, err error) {
	t.Helper()
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Errorf("%s: err = %v, want code -32602", what, err)
	}
}

func TestSkillsListGetAndRead(t *testing.T) {
	endpoint := server{opts: []mcpserver.Option{Add(orqSkills())}}.serve(t)
	// The handshake versions of the protocol predate the extension's envelope.
	for _, version := range []string{"2025-06-18", "2025-11-25", "2026-07-28"} {
		t.Run(version, func(t *testing.T) {
			cs := connect(t, endpoint, "", version)
			if got := cs.InitializeResult().ProtocolVersion; got != version {
				t.Fatalf("negotiated %s", got)
			}
			assertServesSkills(t, cs)
			_, err := sdk.Get(t.Context(), cs, &sdk.GetSkillParams{URI: "skill://app/nope/SKILL.md"})
			wantInvalidParams(t, "unknown skill", err)
		})
	}
}

func TestSkillResourceTypes(t *testing.T) {
	fsys := orqSkills()
	fsys["orq-foo/LICENSE"] = &fstest.MapFile{Data: []byte("MIT")}
	fsys["orq-foo/data.weird"] = &fstest.MapFile{Data: []byte{0xff, 0x00}}
	fsys["orq-foo/latin1.txt"] = &fstest.MapFile{Data: []byte{'c', 'a', 'f', 0xe9}}
	fsys["orq-foo/empty.png"] = &fstest.MapFile{}
	fsys["orq-foo/a b#c.ts"] = &fstest.MapFile{Data: []byte("let x")}
	fsys["orq-foo/_part.md"] = &fstest.MapFile{Data: []byte("kept")}
	cases := []struct {
		file, mime string
		blob       bool
	}{
		{"orq-foo/SKILL.md", "text/markdown", false},
		{"orq-foo/scripts/run.py", "text/x-python", false},
		{"orq-foo/logo.png", "image/png", true},
		{"orq-foo/empty.png", "image/png", true},
		{"orq-foo/LICENSE", "text/plain", false},
		{"orq-foo/latin1.txt", "text/plain", true},
		{"orq-foo/data.weird", "application/octet-stream", true},
		{"orq-foo/a b#c.ts", "text/x-typescript", false},
		{"orq-foo/_part.md", "text/markdown", false},
		{"orq-shared/SKILL.md", "text/markdown", false},
		{"orq-shared/resources/x.md", "text/markdown", false},

		{"orq-foo/t.markdown", "text/markdown", false},
		{"orq-foo/t.mdx", "text/markdown", false},
		{"orq-foo/t.csv", "text/csv", false},
		{"orq-foo/t.tsv", "text/tab-separated-values", false},
		{"orq-foo/t.html", "text/html", false},
		{"orq-foo/t.htm", "text/html", false},
		{"orq-foo/t.css", "text/css", false},
		{"orq-foo/t.xml", "application/xml", false},
		{"orq-foo/t.json", "application/json", false},
		{"orq-foo/t.jsonl", "application/x-ndjson", false},
		{"orq-foo/t.ndjson", "application/x-ndjson", false},
		{"orq-foo/t.yaml", "application/yaml", false},
		{"orq-foo/t.yml", "application/yaml", false},
		{"orq-foo/t.toml", "application/toml", false},
		{"orq-foo/t.js", "text/javascript", false},
		{"orq-foo/t.mjs", "text/javascript", false},
		{"orq-foo/t.cjs", "text/javascript", false},
		{"orq-foo/t.tsx", "text/x-typescript", false},
		{"orq-foo/t.jsx", "text/javascript", false},
		{"orq-foo/t.sh", "text/x-shellscript", false},
		{"orq-foo/t.bash", "text/x-shellscript", false},
		{"orq-foo/t.go", "text/x-go", false},
		{"orq-foo/t.rb", "text/x-ruby", false},
		{"orq-foo/t.rs", "text/x-rust", false},
		{"orq-foo/t.sql", "application/sql", false},
		{"orq-foo/t.svg", "image/svg+xml", false},
		{"orq-foo/t.jpg", "image/jpeg", true},
		{"orq-foo/t.jpeg", "image/jpeg", true},
		{"orq-foo/t.gif", "image/gif", true},
		{"orq-foo/t.webp", "image/webp", true},
		{"orq-foo/t.ico", "image/x-icon", true},
		{"orq-foo/t.pdf", "application/pdf", true},
		{"orq-foo/t.zip", "application/zip", true},
		{"orq-foo/t.gz", "application/gzip", true},
		{"orq-foo/t.tar", "application/x-tar", true},
		{"orq-foo/t.wasm", "application/wasm", true},
		{"orq-foo/t.mp3", "audio/mpeg", true},
		{"orq-foo/t.wav", "audio/wav", true},
		{"orq-foo/t.mp4", "video/mp4", true},
		{"orq-foo/t.woff", "font/woff", true},
		{"orq-foo/t.woff2", "font/woff2", true},
		{"orq-foo/t.ttf", "font/ttf", true},
		{"orq-foo/t.otf", "font/otf", true},
		{"orq-foo/UPPER.TXT", "text/plain", false},
	}
	untested := maps.Clone(skillFileTypes)
	for _, tc := range cases {
		delete(untested, strings.ToLower(path.Ext(tc.file)))
		if fsys[tc.file] == nil {
			// Plain text, so that only the extension can make it binary.
			fsys[tc.file] = &fstest.MapFile{Data: []byte("plain")}
		}
	}
	if len(untested) != 0 {
		t.Errorf("extensions without a case: %v", slices.Sorted(maps.Keys(untested)))
	}

	cs := session(t, Add(fsys))
	want := map[string]mcp.Resource{}
	for _, tc := range cases {
		uri := "skill://app/" + strings.NewReplacer(" ", "%20", "#", "%23").Replace(tc.file)
		c := readOne(t, cs, uri)
		if c.MIMEType != tc.mime || (c.Blob != nil) != tc.blob {
			t.Errorf("%s: %s, blob %t; want %s, %t", tc.file, c.MIMEType, c.Blob != nil, tc.mime, tc.blob)
		}
		name, _, _ := strings.Cut(tc.file, "/")
		r := mcp.Resource{URI: uri, MIMEType: tc.mime, Size: int64(len(fsys[tc.file].Data)), Name: tc.file}
		if path.Base(tc.file) == "SKILL.md" {
			r.Name, r.Description = name, map[string]string{"orq-foo": "Foo things.", "orq-shared": "Use orq-shared."}[name]
		}
		want[uri] = r
	}
	list, err := cs.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]mcp.Resource{}
	for _, r := range list.Resources {
		got[r.URI] = mcp.Resource{URI: r.URI, MIMEType: r.MIMEType, Size: r.Size, Name: r.Name, Description: r.Description}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("resources/list = %+v\nwant %+v", got, want)
	}
	var manifest, wantManifest []string
	files, _ := listSkills(t, cs)["orq-foo"].Resources.List()
	for _, f := range files {
		manifest = append(manifest, f.URI)
	}
	for uri := range want {
		if strings.HasPrefix(uri, "skill://app/orq-foo/") {
			wantManifest = append(wantManifest, uri)
		}
	}
	slices.Sort(manifest)
	slices.Sort(wantManifest)
	if !slices.Equal(manifest, wantManifest) {
		t.Errorf("orq-foo manifest = %v, want %v", manifest, wantManifest)
	}
}

func resolve(t *testing.T, base, ref string) string {
	t.Helper()
	b, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	r, err := url.Parse(ref)
	if err != nil {
		t.Fatal(err)
	}
	return b.ResolveReference(r).String()
}

func TestSkillLinksResolveToSiblingSkill(t *testing.T) {
	for _, tc := range []struct{ layout, prefix, want string }{
		{"flat", "", "skill://app/orq-shared/resources/x.md"},
		{"nested", "acme/tools/", "skill://app/acme/tools/orq-shared/resources/x.md"},
	} {
		t.Run(tc.layout, func(t *testing.T) {
			fsys := fstest.MapFS{}
			for name, file := range orqSkills() {
				fsys[tc.prefix+name] = file
			}
			cs := session(t, Add(fsys))
			foo := listSkills(t, cs)["orq-foo"]
			_, link, _ := strings.Cut(readOne(t, cs, foo.URI).Text, "](")
			link, _, _ = strings.Cut(link, ")")
			got := resolve(t, foo.URI, link)
			t.Logf("%s + %s = %s", foo.URI, link, got)
			if got != tc.want {
				t.Errorf("%q resolves to %s, want %s", link, got, tc.want)
			}
			if text := readOne(t, cs, got).Text; text != "shared" {
				t.Errorf("linked file = %q", text)
			}
			sibling := resolve(t, foo.URI, "../orq-shared/SKILL.md")
			if _, err := sdk.Get(t.Context(), cs, &sdk.GetSkillParams{URI: sibling}); err != nil {
				t.Errorf("skills/get %s: %v", sibling, err)
			}
			if text := readOne(t, cs, sibling).Text; !strings.Contains(text, "name: orq-shared") {
				t.Errorf("%s = %q", sibling, text)
			}
		})
	}
}

// Links reach files whose names need escaping, and names that only look so.
func TestSkillURIsMatchResolvedLinks(t *testing.T) {
	links := map[string]string{ // link as written to file
		"notes%20(v2).md":                 "foo/notes (v2).md",
		"it's,%20a+b=c&d;e@f!$*~.md":      "foo/it's, a+b=c&d;e@f!$*~.md",
		"100%25%23%3F%5B1%5D.md":          "foo/100%#?[1].md",
		"../My%20Team%3A80/bar/a:b.md":    "My Team:80/bar/a:b.md",
		"caf%C3%A9/%22%3C%3E%5E%60%7C.md": "foo/café/\"<>^`|.md",
	}
	fsys := fstest.MapFS{"foo/SKILL.md": skillMD("foo"), "My Team:80/bar/SKILL.md": skillMD("bar")}
	for _, file := range links {
		fsys[file] = &fstest.MapFile{Data: []byte(file)}
	}
	cs := session(t, Add(fsys))
	listed := listSkills(t, cs)
	for link, file := range links {
		uri := resolve(t, "skill://app/foo/SKILL.md", link)
		if file == "My Team:80/bar/a:b.md" {
			uri = strings.Replace(uri, "%3A", ":", 1) // both spellings are valid; ":" is the one served
		}
		if got := readOne(t, cs, uri).Text; got != file {
			t.Errorf("%s = %q, want %q", uri, got, file)
		}
	}
	for _, skill := range listed {
		got, err := sdk.Get(t.Context(), cs, &sdk.GetSkillParams{URI: skill.URI})
		if err != nil {
			t.Fatal(err)
		}
		files, _ := got.Skill.Resources.List()
		for _, f := range files {
			if c := readOne(t, cs, f.URI); c.URI != f.URI {
				t.Errorf("read %s returned %s", f.URI, c.URI)
			}
		}
	}
}

func TestServerNameInSkillURIs(t *testing.T) {
	for name, host := range map[string]string{
		"app":            "app",
		"my_app-2.0":     "my_app-2.0",
		"Orq AI  CLI":    "orq-ai-cli",
		"@acme/tools:80": "acme-tools-80",
		"-._x_.-":        "x",
	} {
		cs := connect(t, server{name: name, opts: []mcpserver.Option{Add(fstest.MapFS{"foo/SKILL.md": skillMD("foo")})}}.serve(t), "", "")
		if got := cs.InitializeResult().ServerInfo.Name; got != name {
			t.Errorf("serverInfo name = %q, want %q", got, name)
		}
		want := "skill://" + host + "/foo/SKILL.md"
		if got := listSkills(t, cs)["foo"].URI; got != want {
			t.Errorf("%q: URI = %s, want %s", name, got, want)
		}
		readOne(t, cs, want)
	}
	for _, name := range []string{"", "--", "日本"} {
		cmd := mcpserver.Command(name, "1", tools, Add(orqSkills()))
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{"list"})
		want := fmt.Sprintf("skills: server name %q has no letter a-z or digit to use in skill:// URIs", name)
		if err := cmd.Execute(); err == nil || err.Error() != want {
			t.Errorf("%q: err = %v, want %s", name, err, want)
		}
	}
}

func TestSkillsPagination(t *testing.T) {
	const count = mcp.DefaultPageSize + 5
	fsys := fstest.MapFS{}
	for i := range count {
		name := fmt.Sprintf("s%d", i)
		fsys[name+"/SKILL.md"] = skillMD(name)
	}
	cs := session(t, Add(fsys))
	first, err := sdk.ListPage(t.Context(), cs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Skills) != mcp.DefaultPageSize || first.NextCursor == "" {
		t.Fatalf("first page: %d skills, cursor %q", len(first.Skills), first.NextCursor)
	}
	second, err := sdk.ListPage(t.Context(), cs, &sdk.ListSkillsParams{Cursor: first.NextCursor}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Skills) != 5 || second.NextCursor != "" {
		t.Errorf("second page: %d skills, cursor %q", len(second.Skills), second.NextCursor)
	}
	if got := len(listSkills(t, cs)); got != count {
		t.Errorf("both pages hold %d distinct skills, want %d", got, count)
	}
	_, err = sdk.ListPage(t.Context(), cs, &sdk.ListSkillsParams{Cursor: "%"}, nil)
	wantInvalidParams(t, "bad cursor", err)
}

func TestNestedSkillBelongsToBoth(t *testing.T) {
	cs := session(t, Add(fstest.MapFS{
		"acme/outer/SKILL.md":           skillMD("outer"),
		"acme/outer/sub/inner/SKILL.md": skillMD("inner"),
		"acme/outer/sub/inner/a.md":     {Data: []byte("a")},
	}))
	listed := listSkills(t, cs)
	for name, count := range map[string]int{"outer": 3, "inner": 2} {
		files, _ := listed[name].Resources.List()
		if len(files) != count {
			t.Errorf("%s lists %d files, want %d", name, len(files), count)
		}
	}
}

func TestInvalidSkills(t *testing.T) {
	md := func(s string) fstest.MapFS { return fstest.MapFS{"foo/SKILL.md": {Data: []byte(s)}} }
	for name, tc := range map[string]struct {
		fsys fs.FS
		want []string
	}{
		"no frontmatter":        {md("# foo"), []string{`"foo"`, "SKILL.md", "frontmatter"}},
		"unclosed":              {md("---\nname: foo\n"), []string{`"foo"`, "closing"}},
		"empty frontmatter":     {md("---\n---\n"), []string{`skill "foo": SKILL.md: frontmatter needs a non-empty string "name"`}},
		"bad yaml":              {md("---\nname: [\n---\n"), []string{`"foo"`, "SKILL.md", "yaml"}},
		"no name":               {md("---\ndescription: x\n---\n"), []string{`"foo"`, "name"}},
		"no description":        {md("---\nname: foo\n---\n"), []string{`"foo"`, "description"}},
		"long description":      {md("---\nname: foo\ndescription: " + strings.Repeat("x", 1025) + "\n---\n"), []string{"foo", "1024"}},
		"name is not the dir":   {md("---\nname: bar\ndescription: x\n---\n"), []string{`"foo"`, `"bar"`}},
		"bad allowed-tools":     {md("---\nname: foo\ndescription: x\nallowed-tools: [a]\n---\n"), []string{"foo", "allowed-tools"}},
		"not JSON":              {md("---\nname: foo\ndescription: x\nn: .nan\n---\n"), []string{"foo", "JSON"}},
		"invalid name":          {fstest.MapFS{"Foo/SKILL.md": skillMD("Foo")}, []string{`"Foo"`, "lowercase"}},
		"root SKILL.md":         {fstest.MapFS{"SKILL.md": skillMD("foo")}, []string{"SKILL.md", "root"}},
		"misspelled":            {fstest.MapFS{"foo/Skill.md": skillMD("foo")}, []string{`skills: "foo/Skill.md" must be a regular file named exactly SKILL.md`}},
		"misspelled in a skill": {fstest.MapFS{"foo/SKILL.md": skillMD("foo"), "foo/bar/skill.md": skillMD("bar")}, []string{`skills: "foo/bar/skill.md" must be a regular file named exactly SKILL.md`}},
		"misspelled beside it":  {fstest.MapFS{"foo/SKILL.md": skillMD("foo"), "foo/Skill.MD": skillMD("foo")}, []string{`"foo/Skill.MD"`}},
		"symlink in skill":      {fstest.MapFS{"foo/SKILL.md": skillMD("foo"), "foo/x.md": {Data: []byte("SKILL.md"), Mode: fs.ModeSymlink}}, []string{`"foo"`, `"x.md"`, "symbolic link"}},
		"symlinked SKILL.md":    {fstest.MapFS{"foo/SKILL.md": {Data: []byte("x"), Mode: fs.ModeSymlink}}, []string{`"foo/SKILL.md"`, "regular file"}},
		"symlink after ignored": {fstest.MapFS{
			"a-link":       {Data: []byte("x"), Mode: fs.ModeSymlink},
			"foo/SKILL.md": skillMD("foo"),
			"foo/x.md":     {Data: []byte("SKILL.md"), Mode: fs.ModeSymlink},
		}, []string{`"foo"`, `"x.md"`, "symbolic link"}},
		"root skill.md":   {fstest.MapFS{"skill.md": skillMD("foo")}, []string{`"skill.md"`, "root", "own directory"}},
		"non-string name": {md("---\nname: 5\ndescription: x\n---\n"), []string{`"foo"`, `non-empty string "name"`}},
		"byte order mark": {md("\ufeff---\nname: foo\ndescription: x\n---\n"), []string{`"foo"`, "SKILL.md", "starts with a byte order mark"}},
		"duplicate name":  {fstest.MapFS{"a/foo/SKILL.md": skillMD("foo"), "b/foo/SKILL.md": skillMD("foo")}, []string{"duplicate", `"foo"`, "a/foo", "b/foo"}},
	} {
		t.Run(name, func(t *testing.T) {
			err := Validate(tc.fsys)
			if err == nil {
				t.Fatal("Validate accepted it")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err, want)
				}
			}
			for _, args := range [][]string{{"list"}, {"--http", "127.0.0.1:0"}, {}} {
				cmd := mcpserver.Command("app", "1", tools, Add(tc.fsys))
				cmd.SetOut(io.Discard)
				cmd.SetErr(io.Discard)
				cmd.SetArgs(args)
				// A server that starts despite the skill must not hang the test.
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				if got := cmd.ExecuteContext(ctx); got == nil || got.Error() != err.Error() {
					t.Errorf("mcp %v: err = %v, want %v", args, got, err)
				}
			}
		})
	}
	if Validate(nil) == nil {
		t.Error("Validate accepted a nil file system")
	}
	if err := Validate(orqSkills()); err != nil {
		t.Error(err)
	}
}

func TestSkillLimits(t *testing.T) {
	fsys := fstest.MapFS{"foo/SKILL.md": skillMD("foo")}
	for i := range 511 {
		fsys[fmt.Sprintf("foo/f%d.txt", i)] = &fstest.MapFile{Data: []byte("x")}
	}
	if err := Validate(fsys); err != nil {
		t.Errorf("512 files: %v", err)
	}
	fsys["foo/last.txt"] = &fstest.MapFile{}
	if err := Validate(fsys); err == nil || !strings.Contains(err.Error(), `"foo": 513 files`) {
		t.Errorf("513 files: %v", err)
	}

	head := skillMD("foo")
	big := make([]byte, 16<<20-len(head.Data))
	fsys = fstest.MapFS{"foo/SKILL.md": head, "foo/big.bin": {Data: big}}
	if err := Validate(fsys); err != nil {
		t.Errorf("16 MiB: %v", err)
	}
	fsys["foo/more.bin"] = &fstest.MapFile{Data: []byte("x")}
	if err := Validate(fsys); err == nil || !strings.Contains(err.Error(), `"foo": file "more.bin"`) {
		t.Errorf("16 MiB + 1: %v", err)
	}
}

// initializeBody is the raw response to an initialize request.
func initializeBody(t *testing.T, opts ...mcpserver.Option) string {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server{opts: opts}.serve(t), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestSkillsCapabilityOnlyWithSkills(t *testing.T) {
	const want = `{"jsonrpc":"2.0","id":1,"result":{"capabilities":{"prompts":{},"resources":{},"tools":{}},"protocolVersion":"2025-11-25","serverInfo":{"name":"app","version":"1"}}}`
	for name, opts := range map[string][]mcpserver.Option{
		"no Add":               nil,
		"source has no skills": {Add(fstest.MapFS{"README.md": {}})},
	} {
		if got := initializeBody(t, opts...); !strings.Contains(got, want) {
			t.Errorf("%s: initialize = %s", name, got)
		}
	}
	got := initializeBody(t, Add(orqSkills()))
	if !strings.Contains(got, `"extensions":{"io.modelcontextprotocol/skills":{}}`) {
		t.Errorf("initialize = %s", got)
	}
	cs := session(t)
	_, err := mcp.CallCustomMethod[*sdk.ListSkillsParams, *sdk.ListSkillsResult](t.Context(), cs, sdk.MethodList, &sdk.ListSkillsParams{})
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeMethodNotFound {
		t.Errorf("skills/list without skills: err = %v, want Method not found", err)
	}
}

func TestAddMerges(t *testing.T) {
	t.Cleanup(mcpserver.ResetForTest)
	mcpserver.Use(Add(fstest.MapFS{"custom/SKILL.md": skillMD("custom")}))
	listed := listSkills(t, session(t, Add(orqSkills())))
	if len(listed) != 3 || listed["custom"] == nil || listed["orq-foo"] == nil {
		t.Errorf("listed %v", listed)
	}
	for want, second := range map[string]fstest.MapFS{
		"duplicate skill name": {"x/orq-foo/SKILL.md": skillMD("orq-foo")},
		"nested with skill":    {"orq-foo/inner/SKILL.md": skillMD("inner")},
	} {
		if _, err := listCommand(t, nil, Add(orqSkills()), Add(second)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}

func TestSetupPageNamesWhatTheServerOffers(t *testing.T) {
	for name, tc := range map[string]struct {
		skills bool
		tools  func() []mcpserver.ToolDef
		want   []string
	}{
		"tools":  {false, tools, []string{"This endpoint lists individual tools for your assistant.", "list the available tools."}},
		"skills": {true, noTools, []string{"This endpoint offers skills for your assistant.", "list the available skills."}},
		"both":   {true, tools, []string{"This endpoint lists individual tools and skills for your assistant.", "list the available tools and skills."}},
	} {
		t.Run(name, func(t *testing.T) {
			opts := []mcpserver.Option{mcpserver.SetMetadata(mcpserver.Metadata{Description: "d"}), mcpserver.PublishServerCard(mcpserver.ServerCard{Name: "example.test/t"}), mcpserver.PublishSetupPage()}
			if tc.skills {
				opts = append(opts, Add(orqSkills()))
			}
			r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server{tools: tc.tools, opts: opts}.serve(t), nil)
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Accept", "text/html")
			resp, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			page, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(string(page), want) {
					t.Errorf("page does not say %q:\n%s", want, page)
				}
			}
		})
	}
}

func TestAddResourceUnderASkillIsRejected(t *testing.T) {
	handler := func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) { return nil, nil }
	start := func(uri string) error {
		_, err := listCommand(t, nil, mcpserver.AddResource(&mcp.Resource{URI: uri, Name: "x"}, handler), Add(orqSkills()))
		return err
	}
	for _, uri := range []string{
		"skill://app/orq-foo/SKILL.md",
		"skill://app/orq-foo/extra.md",
		"SKILL://app/orq-foo/deep/extra.md",
		"skill://app/orq-foo/%65xtra.md",
	} {
		err := start(uri)
		if err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(uri, "SKILL:")) || !strings.Contains(err.Error(), `skill "orq-foo"`) {
			t.Errorf("%s: err = %v", uri, err)
		}
	}
	for _, uri := range []string{"skill://app/orq-foo-bar/x.md", "skill://orq-foo/x.md", "skill://other/orq-foo/x.md", "file://app/orq-foo/x.md"} {
		if err := start(uri); err != nil {
			t.Errorf("%s: %v", uri, err)
		}
	}
}

func TestSkillsOverHTTPInBothModes(t *testing.T) {
	endpoint := server{token: "secret", opts: []mcpserver.Option{
		mcpserver.WithCodeMode(codemode.Run), mcpserver.SetServingMode("both", ""), Add(orqSkills()),
	}}.serve(t)
	for suffix, tool := range map[string]string{"": "echo", "/code": "execute"} {
		for _, version := range []string{"2025-11-25", "2026-07-28"} {
			t.Run("mcp"+suffix+" "+version, func(t *testing.T) {
				cs := connect(t, endpoint+suffix, "secret", version)
				tools, err := cs.ListTools(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				names := ""
				for _, d := range tools.Tools {
					names += d.Name + " "
				}
				if !strings.Contains(names, tool) {
					t.Errorf("tools = %s", names)
				}
				assertServesSkills(t, cs)
			})
		}
		resp, err := http.Post(endpoint+suffix, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"skills/list"}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: unauthenticated skills/list = %d, want 401", endpoint+suffix, resp.StatusCode)
		}
	}
}

func TestSkillsCacheHintsAndMiddleware(t *testing.T) {
	var methods []string
	var mu sync.Mutex
	opts := []mcpserver.Option{Add(orqSkills()), mcpserver.SetListTTL(90 * time.Second), mcpserver.ReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			mu.Lock()
			defer mu.Unlock()
			methods = append(methods, method)
			return next(ctx, method, req)
		}
	})}
	cs := connect(t, server{token: "secret", opts: opts}.serve(t), "secret", "2026-07-28")
	page, err := sdk.ListPage(t.Context(), cs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := sdk.Get(t.Context(), cs, &sdk.GetSkillParams{URI: "skill://app/orq-foo/SKILL.md"})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for method, c := range map[string]mcp.Cacheable{"skills/list": page.Cacheable, "skills/get": got.Cacheable} {
		if c.TTLMs != 90000 || c.CacheScope != "private" {
			t.Errorf("%s cache = %+v, want 90000 private", method, c)
		}
		if !strings.Contains(strings.Join(methods, " "), method) {
			t.Errorf("%s did not pass through ReceivingMiddleware: %v", method, methods)
		}
	}
}

func TestSkillsHonorProtocolVersions(t *testing.T) {
	cs := session(t, Add(orqSkills()), mcpserver.SetProtocolVersions("2025-11-25"))
	if got := cs.InitializeResult().ProtocolVersion; got != "2025-11-25" {
		t.Fatalf("negotiated %s", got)
	}
	assertServesSkills(t, cs)
}

func TestListCommand(t *testing.T) {
	list := func(args []string, opts ...mcpserver.Option) string {
		out, err := listCommand(t, args, opts...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if with, without := list(nil, Add(orqSkills())), list(nil); with != without {
		t.Errorf("skills changed mcp list:\n%s\nwant\n%s", with, without)
	}
	const want = `[
  {
    "name": "orq-foo",
    "description": "Foo things.",
    "uri": "skill://app/orq-foo/SKILL.md",
    "files": 3
  },
  {
    "name": "orq-shared",
    "description": "Use orq-shared.",
    "uri": "skill://app/orq-shared/SKILL.md",
    "files": 2
  }
]
`
	if got := list([]string{"--skills"}, Add(orqSkills())); got != want {
		t.Errorf("mcp list --skills = %s", got)
	}
}

// Reads are lookups in the set loaded at startup, so no URI reaches a file
// outside it, nor one that was left out on purpose.
func TestSkillReadsCannotEscape(t *testing.T) {
	cs := session(t, Add(orqSkills()))
	for _, uri := range []string{
		"skill://app/orq-foo/../README.md",
		"skill://app/orq-foo/../orq-shared/SKILL.md",
		"skill://app/orq-foo/%2e%2e/README.md",
		"skill://app/orq-foo/..%2fREADME.md",
		"skill://app/orq-foo/../../../../etc/passwd",
		"skill://app/orq-foo//etc/passwd",
		"skill:///etc/passwd",
		"skill://../README.md",
		"skill://app/README.md",
		"skill://orq-foo/SKILL.md",
		"skill://app/orq-foo/.env",
		"skill://app/orq-foo/.git/config",
		"skill://app/orq-foo",
		"file:///etc/passwd",
	} {
		_, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri})
		wantInvalidParams(t, "read "+uri, err)
		_, err = sdk.Get(t.Context(), cs, &sdk.GetSkillParams{URI: uri})
		wantInvalidParams(t, "get "+uri, err)
	}
}

func TestLoadFiles(t *testing.T) {
	fsys := orqSkills()
	got, err := LoadFiles(fsys)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{}
	for _, name := range []string{"orq-foo/SKILL.md", "orq-foo/logo.png", "orq-foo/scripts/run.py", "orq-shared/SKILL.md", "orq-shared/resources/x.md"} {
		want[name] = fsys[name].Data
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files = %q", got)
	}
	for _, bad := range []fs.FS{nil, fstest.MapFS{"README.md": {}}, fstest.MapFS{"foo/SKILL.md": skillMD("bar")}} {
		files, err := LoadFiles(bad)
		if want := Validate(bad); files != nil || err == nil || want == nil || err.Error() != want.Error() {
			t.Errorf("LoadFiles(%v) = %v, %v; Validate = %v", bad, files, err, want)
		}
	}
}

func TestNestedAliasesAreRejected(t *testing.T) {
	bomb := "a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n"
	for i := 1; i < 10; i++ {
		bomb += fmt.Sprintf("a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 10), ", "))
	}
	start := time.Now()
	err := Validate(fstest.MapFS{"foo/SKILL.md": {Data: []byte("---\nname: foo\ndescription: x\n" + bomb + "---\n")}})
	if err == nil || !strings.Contains(err.Error(), "yaml: document contains excessive aliasing") {
		t.Errorf("err = %.200v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("rejected after %s", took)
	}
}

func TestFilesOutsideSkillsAreIgnored(t *testing.T) {
	link := &fstest.MapFile{Data: []byte("x"), Mode: fs.ModeSymlink}
	files, err := LoadFiles(fstest.MapFS{
		"CLAUDE.md":    link,
		"SKILL.md":     link,
		"docs/pipe":    {Mode: fs.ModeNamedPipe},
		"linked":       link,
		"foo/SKILL.md": skillMD("foo"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files["foo/SKILL.md"] == nil {
		t.Errorf("files = %v", slices.Collect(maps.Keys(files)))
	}
}

func TestSymlinksOutsideSkills(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "skills")
	for name, data := range map[string][]byte{
		"skills/foo/SKILL.md":   skillMD("foo").Data,
		"skills/AGENTS.md":      []byte("x"),
		"shared/audit/SKILL.md": skillMD("audit").Data,
	} {
		file := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, name string) {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skipf("cannot create symlinks: %v", err)
		}
	}
	link("AGENTS.md", "CLAUDE.md")
	link("nowhere", "dangling")
	files, err := LoadFiles(os.DirFS(root))
	if err != nil || len(files) != 1 || files["foo/SKILL.md"] == nil {
		t.Fatalf("file links: %v, %v", slices.Collect(maps.Keys(files)), err)
	}

	link(filepath.Join("..", "shared", "audit"), "audit")
	err = Validate(os.DirFS(root))
	if err == nil || !strings.Contains(err.Error(), `"audit"`) || !strings.Contains(err.Error(), "skill directories cannot be symbolic links") {
		t.Errorf("linked skill directory: err = %v", err)
	}
}

func TestFirstFolderIsAnOrdinarySegment(t *testing.T) {
	for _, folder := range []string{"a<b", "my team", "a?b", "a#b", "a@b", "a%41", "a:80", "[::1]", "Café", "A-z0._~!$&'()*+,;="} {
		cs := session(t, Add(fstest.MapFS{folder + "/foo/SKILL.md": skillMD("foo")}))
		skill := listSkills(t, cs)["foo"]
		if skill == nil {
			t.Fatalf("%s: not listed", folder)
		}
		if u, err := url.Parse(skill.URI); err != nil || u.Host != "app" || u.Path != "/"+folder+"/foo/SKILL.md" {
			t.Errorf("%s: URI = %s", folder, skill.URI)
		}
		readOne(t, cs, skill.URI)
	}
}

func TestSkillFilesAreGroupedByOwner(t *testing.T) {
	tree, err := scanSkills("app", fstest.MapFS{
		"README.md":                {},
		"outer/SKILL.md":           skillMD("outer"),
		"outer/sub/inner/SKILL.md": skillMD("inner"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.files) != 2 || len(tree.members["outer"]) != 2 || len(tree.members["outer/sub/inner"]) != 1 {
		t.Errorf("%d files, members %v", len(tree.files), tree.members)
	}
}

func TestSkillWithCRLF(t *testing.T) {
	const md = "---\r\nname: foo\r\ndescription: Foo.\r\n---\r\nBody\r\n"
	cs := session(t, Add(fstest.MapFS{"foo/SKILL.md": {Data: []byte(md)}}))
	skill := listSkills(t, cs)["foo"]
	if skill == nil || skill.Frontmatter.Description() != "Foo." {
		t.Fatalf("skill = %+v", skill)
	}
	got := readOne(t, cs, skill.URI).Text
	if got != md {
		t.Errorf("served %q", got)
	}
	if err := sdk.VerifySkillMD(skill, []byte(got)); err != nil {
		t.Error(err)
	}
}

func TestSkillsCacheScope(t *testing.T) {
	for token, want := range map[string]string{"": "public", "secret": "private"} {
		cs := connect(t, server{token: token, opts: []mcpserver.Option{Add(orqSkills())}}.serve(t), token, "2026-07-28")
		page, err := sdk.ListPage(t.Context(), cs, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if page.CacheScope != want {
			t.Errorf("token %q: cacheScope = %q, want %q", token, page.CacheScope, want)
		}
	}
}

func TestSkillsNeedTheBearerToken(t *testing.T) {
	endpoint := server{token: "secret", opts: []mcpserver.Option{Add(orqSkills())}}.serve(t)
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"skills/list","params":{}}`,
		`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"skill://app/orq-foo/SKILL.md"}}`,
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || bytes.Contains(data, []byte("orq-foo")) {
			t.Errorf("%s: %d %s", body, resp.StatusCode, data)
		}
	}
}

func TestSkillsConcurrentHTTPClients(t *testing.T) {
	endpoint := server{token: "secret", opts: []mcpserver.Option{Add(orqSkills())}}.serve(t)
	var wg sync.WaitGroup
	for range 12 {
		cs := connect(t, endpoint, "secret", "")
		wg.Go(func() {
			for range 10 {
				page, err := sdk.ListPage(t.Context(), cs, nil, nil)
				if err != nil || len(page.Skills) != 2 {
					t.Errorf("skills/list = %v, %v", page, err)
					return
				}
				res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "skill://app/orq-foo/logo.png"})
				if err != nil || len(res.Contents) != 1 || !bytes.Equal(res.Contents[0].Blob, pngBytes) {
					t.Errorf("resources/read = %v, %v", res, err)
					return
				}
			}
		})
	}
	wg.Wait()
}
