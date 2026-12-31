package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/zip"

	"github.com/orq-ai/bartolo/mcpserver/skills"
)

// MCPSkillsConfig is the `mcp.skills` block: the Agent Skills the server offers
// through the MCP Skills extension (SEP-2640).
type MCPSkillsConfig struct {
	// Dir is a directory with one subdirectory per skill, each holding a
	// SKILL.md, relative to .bartolo.json. Its files are copied into the
	// generated code, so a change to them needs another generate.
	Dir string `json:"dir"`
	// Source is where `bartolo skills fetch` gets the contents of Dir.
	Source *MCPSkillsSource `json:"source,omitempty"`
}

// embeddedSkillsDir holds the copy inside cli/generated, because go:embed
// cannot read outside its package. The go command ignores directories that
// start with an underscore, so a skill's .go files are not built or tidied as
// packages of the generated project.
const embeddedSkillsDir = "_skills"

func (c *ProjectConfig) loadSkills() (map[string][]byte, error) {
	if c == nil || c.MCP == nil || c.MCP.Skills == nil {
		return nil, nil
	}
	return c.MCP.Skills.load()
}

// load validates the skills and returns their files by slash-separated path. It runs before anything is written,
// so a bad skill leaves the project as it was. Bartolo reads .bartolo.json from
// the working directory, so a relative path is already relative to it.
func (s *MCPSkillsConfig) load() (map[string][]byte, error) {
	if s.Dir == "" {
		return nil, errors.New(".bartolo.json mcp.skills.dir is required")
	}
	var files map[string][]byte
	err := checkSkillsDir(s.Dir)
	if err == nil {
		files, err = loadSkillFiles(os.DirFS(s.Dir))
	}
	if s.Source != nil && errors.Is(err, fs.ErrNotExist) {
		err = fmt.Errorf("%w; run `bartolo skills fetch` to create it", err)
	}
	if err != nil {
		return nil, fmt.Errorf(".bartolo.json mcp.skills.dir %q: %w", s.Dir, err)
	}
	return files, nil
}

func loadSkillFiles(fsys fs.FS) (map[string][]byte, error) {
	files, err := skills.LoadFiles(fsys)
	if err != nil {
		return nil, err
	}
	return files, checkModuleFiles(files)
}

// checkModuleFiles applies the module zip rules, which decide what `go install`
// gets and cover the names go:embed refuses, to the copies as they will sit in
// the generated project.
func checkModuleFiles(files map[string][]byte) error {
	goMod, err := os.ReadFile("go.mod")
	if errors.Is(err, fs.ErrNotExist) {
		// The go line decides what counts as vendored, so use the one the
		// scaffold is going to write.
		goMod = []byte(renderTemplate("templates/go.mod.tmpl", nil, map[string]string{"ModulePath": "example.com/project"}))
	} else if err != nil {
		return err
	}
	prefix := path.Join("cli", "generated", embeddedSkillsDir) + "/"
	entries := []zip.File{moduleFile{"go.mod", goMod}}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		entries = append(entries, moduleFile{prefix + name, files[name]})
	}
	checked, _ := zip.CheckFiles(entries) // its error repeats Invalid and SizeError
	var problems []error
	for _, f := range slices.Concat(checked.Omitted, checked.Invalid) {
		problems = append(problems, fmt.Errorf("file %q: go:embed or go install would leave it out or fail: %s",
			strings.TrimPrefix(f.Path, prefix), strings.ReplaceAll(f.Err.Error(), prefix, "")))
	}
	return errors.Join(append(problems, checked.SizeError)...)
}

// moduleFile is an in-memory zip.File, and its own fs.FileInfo.
type moduleFile struct {
	name string
	data []byte
}

func (f moduleFile) Path() string                { return f.name }
func (f moduleFile) Lstat() (fs.FileInfo, error) { return f, nil }
func (f moduleFile) Open() (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.data)), nil
}
func (f moduleFile) Name() string       { return path.Base(f.name) }
func (f moduleFile) Size() int64        { return int64(len(f.data)) }
func (f moduleFile) Mode() fs.FileMode  { return 0o600 }
func (f moduleFile) ModTime() time.Time { return time.Time{} }
func (f moduleFile) IsDir() bool        { return false }
func (f moduleFile) Sys() any           { return nil }

// checkSkillsDir refuses a path that is not a directory, and one that shares
// files with cli/generated.
func checkSkillsDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		return err
	}
	if !info.IsDir() {
		return errors.New("not a directory")
	}
	return checkSkillsOverlap(dir)
}

// checkSkillsOverlap keeps the skills apart from cli/generated: generate would
// delete them, or copy its own output into them. dir does not have to exist.
func checkSkillsOverlap(dir string) error {
	source, err := physicalPath(dir)
	if err != nil {
		return err
	}
	generated, err := physicalPath(filepath.Join("cli", "generated"))
	if err != nil {
		return err
	}
	if pathsOverlap(source, generated) {
		return errors.New("overlaps cli/generated, which every generate replaces; use a separate directory")
	}
	return nil
}

// writeGeneratedSkills copies the loaded skills into the generated package.
// resetGeneratedPackage has emptied it, so a removed skill does not linger.
func writeGeneratedSkills(files map[string][]byte) {
	for _, name := range slices.Sorted(maps.Keys(files)) {
		target := filepath.Join("cli", "generated", embeddedSkillsDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(target, files[name], 0600); err != nil {
			panic(err)
		}
	}
	// The project's ignore patterns, such as *.so, must not keep a skill file
	// out of git: a clone would build a server without it.
	ignore := "!" + embeddedSkillsDir + "/\n!" + embeddedSkillsDir + "/**\n"
	if err := os.WriteFile(filepath.Join("cli", "generated", ".gitignore"), []byte(ignore), 0600); err != nil {
		panic(err)
	}
}

// HasMCPSkills reports whether the generated server serves skills.
func (o *OpenAPI) HasMCPSkills() bool {
	return o.TargetMCP && o.MCPConfig != nil && o.MCPConfig.Skills != nil
}

// MCPSkillsOnly reports a server with skills and no tools, which the generated
// texts must not describe as exposing the API.
func (o *OpenAPI) MCPSkillsOnly() bool {
	return o.HasMCPSkills() && !o.HasMCPTools()
}

// HasMCPServer reports whether the generated CLI gets an `mcp` command. Skills
// alone are enough: they are useful without a single tool, and dropping a
// configured block silently would hide it.
func (o *OpenAPI) HasMCPServer() bool {
	return o.HasMCPTools() || o.HasMCPSkills()
}

// codeModeWarning reports a default mode that needs tools when the spec yields
// none. Custom code can still add them with mcpserver.AddTools, which generate
// cannot see, so this is a warning and not an error.
func (o *OpenAPI) codeModeWarning() string {
	if !o.HasMCPSkills() || o.HasMCPTools() {
		return ""
	}
	var effect string
	switch o.MCPConfig.Mode {
	case "code":
		effect = "`mcp`, `mcp --http` and `mcp list` fail"
	case "both":
		effect = "`mcp --http` fails (`mcp` over stdio and `mcp list` work)"
	default:
		return ""
	}
	return fmt.Sprintf("warning: .bartolo.json mcp.mode is %q, but no operation becomes an MCP tool. Unless custom code adds a tool, "+
		`%s with "no operations available for code mode". Remove mcp.mode to serve only the skills.`, o.MCPConfig.Mode, effect)
}

// EmbeddedSkillsDir names the skills copy for the generated go:embed directive.
func (o *OpenAPI) EmbeddedSkillsDir() string {
	return embeddedSkillsDir
}
