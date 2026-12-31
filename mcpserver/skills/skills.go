// Package skills serves Agent Skills through the MCP Skills extension
// (SEP-2640). It is separate from mcpserver because it needs a go-sdk version
// with the package extensions/skills, which mcpserver itself does not.
package skills

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orq-ai/bartolo/mcpserver"
	"go.yaml.in/yaml/v3"
)

const skillFile = "SKILL.md"

// Add serves the skills found in fsys: skills/list, skills/get, and one
// skill://<server-name>/<skill-path>/<file> resource per file.
//
// A skill is a directory that contains a SKILL.md; its slash-separated path
// inside fsys is the skill path, and the last path segment must equal the
// frontmatter name. <server-name> is the name the server advertises, in
// lowercase, with each run of characters other than a-z, 0-9, ".", "_" and "-"
// replaced by one "-", and without ".", "_" or "-" at either end. The files are read once, at startup, and any invalid
// skill fails the server with an error that names it (see Validate). An fsys
// without skills adds nothing, and a server without skills does not declare the
// extension.
//
// May be passed more than once; the sets are merged and duplicate skill names
// are an error.
//
// The detailed rules on files, links, names and size limits are under "Skill
// rules" in website/src/docs/mcp.md.
func Add(fsys fs.FS) mcpserver.Option {
	return mcpserver.AddExtension(sdk.ExtensionID, fsys, load)
}

// Validate is for callers that only want the check: it runs what the server
// runs on fsys at startup and returns the first problem, naming the skill.
// Unlike Add it also rejects an fsys without any skill, which is a misconfigured
// directory.
func Validate(fsys fs.FS) error {
	_, err := LoadFiles(fsys)
	return err
}

// LoadFiles validates fsys as Validate does and returns the content of every
// file the server would serve, keyed by its slash-separated path in fsys.
// bartolo generate uses it, so what it writes is what was validated.
func LoadFiles(fsys fs.FS) (map[string][]byte, error) {
	// The rules do not depend on the server name, which is not known here.
	loaded, files, err := loadSkills("server", []fs.FS{fsys})
	if err != nil {
		return nil, err
	}
	if len(loaded.entries) == 0 {
		return nil, errors.New("no skills found: a skill is a directory that contains a " + skillFile)
	}
	return files, nil
}

// skillSet is the content of one or more skill sources, ready to serve.
type skillSet struct {
	entries   []*sdk.Skill
	resources []mcpserver.ExtensionResource
}

func load(in mcpserver.ExtensionInput) (*mcpserver.Extension, error) {
	loaded, _, err := loadSkills(in.ServerName, in.Sources)
	if err != nil {
		return nil, err
	}
	if len(loaded.entries) == 0 {
		return nil, nil
	}
	for _, uri := range in.ResourceURIs {
		if skill := enclosingSkill(loaded.entries, uri); skill != nil {
			return nil, fmt.Errorf("resource %q is inside skill %q, whose manifest would not list it; add the file to the skill or use another URI",
				uri, skill.Frontmatter.Name())
		}
	}
	ext := &mcpserver.Extension{
		Resources: loaded.resources,
		Install: func(server *mcp.Server, setCache func(*mcp.Cacheable)) error {
			return install(server, loaded.entries, setCache)
		},
	}
	for _, skill := range loaded.entries {
		files, _ := skill.Resources.List()
		ext.Skills = append(ext.Skills, mcpserver.SkillInfo{
			Name:        skill.Frontmatter.Name(),
			Description: skill.Frontmatter.Description(),
			URI:         skill.URI,
			Files:       len(files),
		})
	}
	return ext, nil
}

var notInHost = regexp.MustCompile(`[^a-z0-9._-]+`)

// uriHost turns a server name into the authority of its skill URIs. It returns
// "" for a name without a letter a-z or digit.
func uriHost(serverName string) string {
	return strings.Trim(notInHost.ReplaceAllString(strings.ToLower(serverName), "-"), "-._")
}

// enclosingSkill is the entry whose root uri falls under, or nil. Paths are
// compared decoded, so percent-encoding does not hide a match.
func enclosingSkill(entries []*sdk.Skill, uri string) *sdk.Skill {
	u, err := url.Parse(uri)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		root, err := url.Parse(strings.TrimSuffix(entry.URI, skillFile))
		if err == nil && u.Scheme == root.Scheme && u.Host == root.Host && strings.HasPrefix(u.Path, root.Path) {
			return entry
		}
	}
	return nil
}

// loadSkills also returns the content of every file by its path in its source.
func loadSkills(serverName string, sources []fs.FS) (skillSet, map[string][]byte, error) {
	host := uriHost(serverName)
	var set skillSet
	files := map[string][]byte{}
	byName := map[string]string{} // skill name to skill path
	for _, fsys := range sources {
		if fsys == nil {
			return skillSet{}, nil, errors.New("skills: the file system is nil")
		}
		tree, err := scanSkills(host, fsys)
		if err != nil {
			return skillSet{}, nil, err
		}
		if host == "" && len(tree.roots) > 0 {
			return skillSet{}, nil, fmt.Errorf("skills: server name %q has no letter a-z or digit to use in skill:// URIs", serverName)
		}
		earlier := slices.Collect(maps.Values(byName))
		for _, root := range tree.roots {
			entry, err := tree.load(root)
			if err != nil {
				return skillSet{}, nil, fmt.Errorf("skill %q: %w", root, err)
			}
			name := entry.Frontmatter.Name()
			if other, exists := byName[name]; exists {
				return skillSet{}, nil, fmt.Errorf("duplicate skill name %q: %q and %q", name, other, root)
			}
			// A skill's manifest must list the files of the skills nested in it,
			// which it cannot do across separately loaded sources.
			for _, other := range earlier {
				if within(root, other) || within(other, root) {
					return skillSet{}, nil, fmt.Errorf("skill %q: nested with skill %q from another skills.Add call", root, other)
				}
			}
			byName[name] = root
			set.entries = append(set.entries, entry)
		}
		set.resources = append(set.resources, tree.resources()...)
		for _, f := range tree.files {
			files[f.path] = f.data
		}
	}
	return set, files, nil
}

func within(file, dir string) bool { return strings.HasPrefix(file, dir+"/") }

// skillTree is the part of a source that belongs to skills.
type skillTree struct {
	host    string // authority of the skill URIs
	fsys    fs.FS
	roots   []string                   // skill paths, sorted
	files   []*skillContent            // every file of any skill, once
	members map[string][]*skillContent // files by skill path, nested skills' included
	skill   map[string]*sdk.Skill      // loaded entries by skill path
}

// skillContent is one file of a skill. Its content is read once and kept, so
// what the server sends always matches the digest it published, and no request
// reaches the file system.
type skillContent struct {
	path   string
	owner  string // path of the innermost skill
	size   int64
	loaded bool
	data   []byte
}

// scanSkills finds the skills in fsys and the files that belong to them,
// without reading any content.
func scanSkills(host string, fsys fs.FS) (*skillTree, error) {
	tree := &skillTree{host: host, fsys: fsys, members: map[string][]*skillContent{}, skill: map[string]*sdk.Skill{}}
	var irregular, misspelled []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("skills: reading %q: %w", p, err)
		}
		if p == "." {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		isSkillFile := d.Name() == skillFile && d.Type().IsRegular()
		if strings.EqualFold(d.Name(), skillFile) {
			switch {
			case path.Dir(p) != ".":
				if !isSkillFile {
					misspelled = append(misspelled, p)
				}
			case d.Type().IsRegular():
				return fmt.Errorf("skills: %q at the root belongs to no skill; a skill must live in its own directory, as <name>/%s", p, skillFile)
			}
		}
		switch {
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			irregular = append(irregular, p)
			return nil
		case isSkillFile:
			tree.roots = append(tree.roots, path.Dir(p))
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("skills: reading %q: %w", p, err)
		}
		tree.files = append(tree.files, &skillContent{path: p, size: info.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(tree.roots)

	for _, p := range irregular {
		if owner := tree.owner(p); owner != "" {
			return nil, fmt.Errorf("skill %q: file %q is a symbolic link or not a regular file", owner, strings.TrimPrefix(p, owner+"/"))
		}
		// Ignoring a linked directory would drop its skills without a word.
		if info, err := fs.Stat(fsys, p); err == nil && info.IsDir() {
			return nil, fmt.Errorf("skills: %q is a symbolic link to a directory; skill directories cannot be symbolic links, so copy the files or point the skills directory at the real one", p)
		}
	}
	if len(misspelled) > 0 {
		return nil, fmt.Errorf("skills: %q must be a regular file named exactly %s", misspelled[0], skillFile)
	}
	tree.group()
	return tree, nil
}

// group drops the files outside every skill and files the rest under each skill
// that contains them.
func (t *skillTree) group() {
	grouped := t.files[:0]
	for _, f := range t.files {
		for dir := t.owner(f.path); dir != ""; dir = t.owner(dir) {
			if f.owner == "" {
				f.owner = dir
				grouped = append(grouped, f)
			}
			t.members[dir] = append(t.members[dir], f)
		}
	}
	t.files = grouped
}

// owner is the path of the innermost skill that contains file, or "".
func (t *skillTree) owner(file string) string {
	for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
		if _, found := slices.BinarySearch(t.roots, dir); found {
			return dir
		}
	}
	return ""
}

// load reads and validates the skill at root. Sizes are checked before any
// content is read.
func (t *skillTree) load(root string) (*sdk.Skill, error) {
	files := t.members[root]
	limits := sdk.BaselineLimits()
	var total int64
	for _, f := range files {
		total += f.size
		if total > limits.MaxTotalSize {
			return nil, fmt.Errorf("file %q brings the skill over the limit of %d bytes", strings.TrimPrefix(f.path, root+"/"), limits.MaxTotalSize)
		}
	}
	if len(files) > limits.MaxResourcesPerSkill {
		return nil, fmt.Errorf("%d files exceed the limit of %d", len(files), limits.MaxResourcesPerSkill)
	}

	entry := &sdk.Skill{URI: skillURI(t.host, root+"/"+skillFile)}
	manifest := make([]*sdk.Resource, 0, len(files))
	var instructions []byte
	for _, f := range files {
		if !f.loaded {
			data, err := fs.ReadFile(t.fsys, f.path)
			if err != nil {
				return nil, fmt.Errorf("reading file %q: %w", strings.TrimPrefix(f.path, root+"/"), err)
			}
			if data == nil {
				data = []byte{} // a nil Blob would go out as text
			}
			f.data, f.loaded = data, true
			f.size = int64(len(data))
		}
		manifest = append(manifest, &sdk.Resource{
			URI:    skillURI(t.host, f.path),
			Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(f.data)),
			Size:   f.size,
		})
		if f.path == root+"/"+skillFile {
			instructions = f.data
		}
	}
	entry.Resources = sdk.StaticResources(manifest...)

	var err error
	if entry.Frontmatter, err = parseFrontmatter(instructions); err != nil {
		return nil, fmt.Errorf("%s: %w", skillFile, err)
	}
	for _, field := range []string{"name", "description"} {
		if s, ok := entry.Frontmatter[field].(string); !ok || strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("%s: frontmatter needs a non-empty string %q", skillFile, field)
		}
	}
	if name := entry.Frontmatter.Name(); name != path.Base(root) {
		return nil, fmt.Errorf("%s: frontmatter name %q must equal the directory name %q", skillFile, name, path.Base(root))
	}
	// What a client does with the entry: the SDK's validation of the whole
	// entry, and its own parse of the frontmatter compared with ours.
	if err := sdk.VerifySkillMD(entry, instructions); err != nil {
		// The caller names the skill. Its URI would only confuse in Validate,
		// which does not know the server name.
		return nil, fmt.Errorf("%s: %s", skillFile, strings.ReplaceAll(err.Error(), fmt.Sprintf("skill %q ", entry.URI), ""))
	}
	t.skill[root] = entry
	return entry, nil
}

// skillURI is the skill:// URI of a file at a slash-separated path. It escapes
// only what RFC 3986 forbids in a path, because URL resolvers leave the rest of
// a relative link as written and clients look the result up as a string.
func skillURI(host, file string) string {
	var b strings.Builder
	b.WriteString("skill://" + host + "/")
	for _, c := range []byte(file) {
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("/-._~!$&'()*+,;=:@", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// parseFrontmatter returns the YAML frontmatter of a SKILL.md as published in
// its entry. Clients compare the two field by field, so nothing is dropped or
// normalized; a timestamp, which JSON lacks, keeps its original spelling.
func parseFrontmatter(data []byte) (sdk.Frontmatter, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if strings.HasPrefix(text, "\ufeff") {
		return nil, errors.New("starts with a byte order mark; save it as UTF-8 without one")
	}
	body, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return nil, errors.New(`must begin with YAML frontmatter between "---" lines`)
	}
	// The leading newline lets the closing line follow the opening one directly.
	lines := "\n" + body
	header, _, ok := strings.Cut(lines, "\n---\n")
	if !ok {
		if header, ok = strings.CutSuffix(lines, "\n---"); !ok {
			return nil, errors.New(`frontmatter has no closing "---" line`)
		}
	}
	header = strings.TrimPrefix(header, "\n") // keeps the line numbers in YAML errors
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(header+"\n"), &doc); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	keepTimestamps(&doc)
	var fields map[string]any
	if err := doc.Decode(&fields); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	return fields, nil
}

func keepTimestamps(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!timestamp" {
		node.Tag = "!!str"
	}
	for _, child := range node.Content {
		keepTimestamps(child)
	}
}

// resources serves every loaded file once, however many skills list it.
func (t *skillTree) resources() []mcpserver.ExtensionResource {
	defs := make([]mcpserver.ExtensionResource, 0, len(t.files))
	for _, f := range t.files {
		owner := t.skill[f.owner]
		name := owner.Frontmatter.Name()
		metadata := &mcp.Resource{URI: skillURI(t.host, f.path), Size: f.size}
		if metadata.URI == owner.URI {
			metadata.Name = name
			metadata.Description = owner.Frontmatter.Description()
		} else {
			metadata.Name = name + strings.TrimPrefix(f.path, f.owner)
		}
		contents := mcp.ResourceContents{URI: metadata.URI}
		var isText bool
		contents.MIMEType, isText = contentType(f.path, f.data)
		metadata.MIMEType = contents.MIMEType
		if isText {
			contents.Text = string(f.data)
		} else {
			contents.Blob = f.data
		}
		defs = append(defs, mcpserver.ExtensionResource{
			Metadata: metadata,
			Handler: func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				out := contents
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{&out}}, nil
			},
		})
	}
	return defs
}

type fileType struct {
	mime   string
	binary bool
}

// skillFileTypes covers what skills commonly carry. It is a fixed table because
// mime.TypeByExtension also reads the host's tables, which differ per machine
// and call a .ts file video.
var skillFileTypes = map[string]fileType{
	".md": {"text/markdown", false}, ".markdown": {"text/markdown", false}, ".mdx": {"text/markdown", false},
	".txt": {"text/plain", false}, ".csv": {"text/csv", false}, ".tsv": {"text/tab-separated-values", false},
	".html": {"text/html", false}, ".htm": {"text/html", false}, ".css": {"text/css", false}, ".xml": {"application/xml", false},
	".json": {"application/json", false}, ".jsonl": {"application/x-ndjson", false}, ".ndjson": {"application/x-ndjson", false},
	".yaml": {"application/yaml", false}, ".yml": {"application/yaml", false}, ".toml": {"application/toml", false},
	".js": {"text/javascript", false}, ".mjs": {"text/javascript", false}, ".cjs": {"text/javascript", false},
	".ts": {"text/x-typescript", false}, ".tsx": {"text/x-typescript", false}, ".jsx": {"text/javascript", false},
	".py": {"text/x-python", false}, ".sh": {"text/x-shellscript", false}, ".bash": {"text/x-shellscript", false},
	".go": {"text/x-go", false}, ".rb": {"text/x-ruby", false}, ".rs": {"text/x-rust", false}, ".sql": {"application/sql", false},
	".svg": {"image/svg+xml", false}, ".png": {"image/png", true}, ".jpg": {"image/jpeg", true}, ".jpeg": {"image/jpeg", true},
	".gif": {"image/gif", true}, ".webp": {"image/webp", true}, ".ico": {"image/x-icon", true},
	".pdf": {"application/pdf", true}, ".zip": {"application/zip", true}, ".gz": {"application/gzip", true},
	".tar": {"application/x-tar", true}, ".wasm": {"application/wasm", true},
	".mp3": {"audio/mpeg", true}, ".wav": {"audio/wav", true}, ".mp4": {"video/mp4", true},
	".woff": {"font/woff", true}, ".woff2": {"font/woff2", true}, ".ttf": {"font/ttf", true}, ".otf": {"font/otf", true},
}

// contentType returns a file's MIME type and whether to send it as text. Only
// content that survives a JSON string unchanged is text: anything else would
// not match its digest on the client. A file without a known extension is
// text/plain or application/octet-stream by the same test.
func contentType(name string, data []byte) (string, bool) {
	isText := utf8.Valid(data) && bytes.IndexByte(data, 0) < 0
	known, ok := skillFileTypes[strings.ToLower(path.Ext(name))]
	switch {
	case ok:
		return known.mime, isText && !known.binary
	case isText:
		return "text/plain", true
	}
	return "application/octet-stream", false
}

// install adds skills/list and skills/get. The SDK applies
// ServerOptions.SetCacheable to its own list methods only, so the cache hints of
// these two are set here; without that an authenticated server would mark them
// public.
func install(server *mcp.Server, entries []*sdk.Skill, setCache func(*mcp.Cacheable)) error {
	if err := sdk.Add(server, entries, &sdk.ServerOptions{Limits: sdk.BaselineLimits()}); err != nil {
		return err
	}
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if err != nil {
				return result, err
			}
			switch r := result.(type) {
			case *sdk.ListSkillsResult:
				setCache(&r.Cacheable)
			case *sdk.GetSkillResult:
				setCache(&r.Cacheable)
			}
			return result, nil
		}
	})
	return nil
}
