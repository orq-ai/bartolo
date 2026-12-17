// Package sdkcompat imports an existing SDK's public contract. It preserves
// user-supplied model modules, codecs, hooks and low-level support code. API
// service implementations and standalone endpoint functions are never assets.
package sdkcompat

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// The import step needs a local TypeScript compiler or Python's ast module.
// Rendering an existing lock is pure Go.
//
//go:embed extract/typescript.cjs
var typescriptExtractor string

//go:embed extract/python.py
var pythonExtractor string

const format = 1

type Contract struct {
	Format       int                 `json:"format"`
	Language     string              `json:"language"`
	Package      string              `json:"package"`
	Distribution string              `json:"distribution,omitempty"`
	Version      string              `json:"version"`
	Client       string              `json:"client"`
	Services     []service           `json:"services"`
	Dependencies map[string]string   `json:"dependencies,omitempty"`
	Peers        map[string]string   `json:"peers,omitempty"`
	Requires     []string            `json:"requires,omitempty"`
	Extras       map[string][]string `json:"extras,omitempty"`
	Assets       map[string]string   `json:"assets"`
}

type service struct {
	Name        string   `json:"name"`
	Module      string   `json:"module"`
	Group       []string `json:"group"`
	Preamble    string   `json:"preamble"`
	Constructor string   `json:"constructor,omitempty"`
	Children    []child  `json:"children"`
	Methods     []method `json:"methods"`
}

type child struct {
	Name   string `json:"name"`
	Class  string `json:"class"`
	Module string `json:"module"`
}

type method struct {
	Name       string     `json:"name"`
	ID         string     `json:"id"`
	Verb       string     `json:"verb"`
	Route      string     `json:"route"`
	Parameters string     `json:"parameters"`
	Returns    string     `json:"returns"`
	Arguments  []string   `json:"arguments,omitempty"`
	TS         *tsBinding `json:"ts,omitempty"`
	Py         *pyBinding `json:"py,omitempty"`
	Shape      string     `json:"shape"`
}

type tsBinding struct {
	Module      string   `json:"module"`
	Preamble    string   `json:"preamble"`
	Parameters  string   `json:"parameters"`
	Returns     string   `json:"returns"`
	Input       string   `json:"input"`
	Schema      string   `json:"schema,omitempty"`
	BodyKey     string   `json:"bodyKey,omitempty"`
	FormJSON    []string `json:"formJSON,omitempty"`
	HTTPMeta    bool     `json:"httpMeta,omitempty"`
	Accept      string   `json:"accept"`
	Matchers    []string `json:"matchers"`
	ResultTypes []string `json:"resultTypes"`
}

type pyBinding struct {
	AsyncReturns string     `json:"asyncReturns"`
	Decorators   []string   `json:"decorators,omitempty"`
	Request      string     `json:"request"`
	Accept       string     `json:"accept"`
	Override     bool       `json:"override,omitempty"`
	Stream       bool       `json:"stream,omitempty"`
	Body         []string   `json:"body,omitempty"`
	Tags         []string   `json:"tags"`
	Results      []pyResult `json:"results"`
}

type pyResult struct {
	Status   any    `json:"status"`
	Media    string `json:"media"`
	Kind     string `json:"kind"`
	Model    string `json:"model,omitempty"`
	Wrapper  string `json:"wrapper,omitempty"`
	Required bool   `json:"required,omitempty"`
	Sentinel string `json:"sentinel,omitempty"`
}

var moduleName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// Import writes a portable snapshot to a new directory. No source tree or
// package is modified. Only this explicit command launches an interpreter.
func Import(ctx context.Context, language, from, dest string, model *sdkmodel.Model) (int, error) {
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		if err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("lock destination %q already exists, choose a new directory", dest)
	}
	from, err := filepath.Abs(from)
	if err != nil {
		return 0, err
	}
	if err := supportedProfile(model, language); err != nil {
		return 0, err
	}
	var cmd *exec.Cmd
	switch language {
	case sdkclient.TypeScript:
		cmd = exec.CommandContext(ctx, "node", "-", from)
		cmd.Stdin = strings.NewReader(typescriptExtractor)
	case sdkclient.Python:
		cmd = exec.CommandContext(ctx, "python3", "-I", "-", from)
		cmd.Stdin = strings.NewReader(pythonExtractor)
	default:
		return 0, fmt.Errorf("sdk lock supports typescript and python")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("read %s declarations: %w\n%s", language, err, strings.TrimSpace(stderr.String()))
	}
	var contract Contract
	if err := json.Unmarshal(data, &contract); err != nil {
		return 0, fmt.Errorf("read SDK contract: %w", err)
	}
	contract.Format = format
	if err := contract.check(language); err != nil {
		return 0, err
	}
	ops, err := contract.bind(model, true)
	if err != nil {
		return 0, err
	}
	var count int
	for _, op := range model.Operations {
		if op.ForLanguage(language) != nil {
			count++
		}
	}
	if len(ops) != count {
		return 0, fmt.Errorf("contract covers %d of %d operations, use the matching release schema", len(ops), count)
	}
	root, err := os.OpenRoot(from)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Close() }()
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return 0, err
	}
	temp, err := os.MkdirTemp(parent, ".bartolo-lock-*")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	contract.Assets = map[string]string{}
	copyAsset := func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "__pycache__" {
				return fs.SkipDir
			}
			return nil
		}
		if !contract.asset(name) {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("refusing non-regular asset %s", name)
		}
		src, err := root.ReadFile(name)
		if err != nil {
			return err
		}
		file := filepath.Join(temp, "assets", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(file, src, 0644); err != nil {
			return err
		}
		contract.Assets[name] = digest(src)
		return nil
	}
	if err := fs.WalkDir(root.FS(), "src", copyAsset); err != nil {
		return 0, err
	}
	// The npm distribution publishes the integration as ESM and omits the
	// .mts sources. A full checkout takes precedence when both are present.
	if language == sdkclient.TypeScript && contract.Assets["src/langchain/index.mts"] == "" {
		if _, err := root.Stat("langchain/index.mjs"); err == nil {
			if err := fs.WalkDir(root.FS(), "langchain", copyAsset); err != nil {
				return 0, err
			}
		} else if !os.IsNotExist(err) {
			return 0, err
		}
	}
	if len(contract.Assets) == 0 {
		return 0, fmt.Errorf("no model or support files in %q", from)
	}
	data, err = json.MarshalIndent(contract, "", "  ")
	if err != nil {
		return 0, err
	}
	if err = os.WriteFile(filepath.Join(temp, "contract.json"), append(data, '\n'), 0644); err != nil {
		return 0, err
	}
	if err = os.Rename(temp, dest); err != nil {
		return 0, err
	}
	return len(ops), nil
}

// The imported bindings dispatch through the existing SDK's bearer-token
// transport. Avoid guessing how to encode an unfamiliar vendor layout.
func supportedProfile(model *sdkmodel.Model, language string) error {
	if language != sdkclient.TypeScript && language != sdkclient.Python {
		return fmt.Errorf("sdk lock supports typescript and python")
	}
	if len(model.Security) != 1 || model.Security[0].Type != "http" || !strings.EqualFold(model.Security[0].Scheme, "bearer") {
		return fmt.Errorf("sdk lock expects a single HTTP bearer scheme, use sdk generate without a lock for other authentication profiles")
	}
	for _, raw := range model.Operations {
		op := raw.ForLanguage(language)
		if op == nil {
			continue
		}
		if len(op.Security) != 1 || len(op.Security[0]) != 1 {
			return fmt.Errorf("unsupported lock security requirements for %s", op.ID)
		}
		if _, ok := op.Security[0][model.Security[0].Name]; !ok {
			return fmt.Errorf("unsupported lock security scheme for %s", op.ID)
		}
		for _, p := range op.Params {
			if (p.In != "query" || p.Style != "form") && (p.In != "path" || p.Style != "simple") {
				return fmt.Errorf("unsupported lock parameter %s %s on %s", p.In, p.Name, op.ID)
			}
		}
		if op.Body != nil {
			if len(op.Body.Contents) != 1 {
				return fmt.Errorf("expected a single request media type for %s", op.ID)
			}
			switch op.Body.Contents[0].MediaType {
			case "application/json", "multipart/form-data":
			default:
				return fmt.Errorf("unsupported lock request media type on %s", op.ID)
			}
		}
	}
	return nil
}

func (m method) validBinding(language string) bool {
	if language == sdkclient.TypeScript {
		return m.TS != nil && m.Py == nil && moduleName.MatchString(m.TS.Module) &&
			len(m.TS.ResultTypes) == 2 && len(m.TS.Matchers) > 0
	}
	return m.Py != nil && m.TS == nil && len(m.Py.Results) > 0 &&
		(len(m.Py.Body) == 0 || len(m.Py.Body) == 5)
}

func (c *Contract) check(language string) error {
	if c.Format != format || c.Language != language || len(c.Services) == 0 || len(c.Services[0].Group) != 0 || c.Services[0].Name != c.Client {
		return fmt.Errorf("invalid %s SDK contract (expected format %d)", language, format)
	}
	opts := sdkclient.Options{Language: language, Package: c.Package, Distribution: c.Distribution, Version: c.Version, ClientName: c.Client}
	if err := opts.Check(); err != nil {
		return err
	}
	seen := map[string]bool{}
	functions := map[string]bool{}
	methods := 0
	for _, s := range c.Services {
		if !moduleName.MatchString(s.Module) || !moduleName.MatchString(s.Name) || seen[s.Module] {
			return fmt.Errorf("invalid or duplicate service module %q", s.Module)
		}
		seen[s.Module] = true
		names := make(map[string]bool)
		for _, child := range s.Children {
			if !moduleName.MatchString(child.Name) || !moduleName.MatchString(child.Class) || !moduleName.MatchString(child.Module) || names[child.Name] {
				return fmt.Errorf("invalid or duplicate child of %s: %q", s.Name, child.Name)
			}
			names[child.Name] = true
		}
		for _, m := range s.Methods {
			if !moduleName.MatchString(m.Name) || names[m.Name] || m.ID == "" || m.Verb == "" || !strings.HasPrefix(m.Route, "/") {
				return fmt.Errorf("invalid or duplicate method %s.%s", s.Name, m.Name)
			}
			if !m.validBinding(language) {
				return fmt.Errorf("incomplete %s contract for %s", language, m.ID)
			}
			if m.TS != nil {
				if functions[m.TS.Module] {
					return fmt.Errorf("duplicate TypeScript function module %q", m.TS.Module)
				}
				functions[m.TS.Module] = true
			}
			methods++
			names[m.Name] = true
		}
	}
	if methods == 0 {
		return fmt.Errorf("SDK contract contains no operations")
	}
	return nil
}

func (c *Contract) asset(name string) bool {
	if !fs.ValidPath(name) || !filepath.IsLocal(name) || strings.Contains(name, "\\") {
		return false
	}
	ext := path.Ext(name)
	if c.Language == sdkclient.TypeScript {
		if path.Dir(name) == "langchain" {
			return ext == ".mjs" || strings.HasSuffix(name, ".d.mts")
		}
		if ext != ".ts" && ext != ".mts" {
			return false
		}
		switch name {
		case "src/core.ts", "src/index.ts", "src/node.ts", "src/sdk/index.ts":
			return true
		}
		for _, dir := range []string{"models", "types", "lib", "hooks", "langchain"} {
			if strings.HasPrefix(name, "src/"+dir+"/") {
				return true
			}
		}
		return false
	}
	base := "src/" + c.Package + "/"
	if !strings.HasPrefix(name, base) {
		return false
	}
	rel := strings.TrimPrefix(name, base)
	if rel == "py.typed" {
		return true
	}
	if ext != ".py" && ext != ".pyi" {
		return false
	}
	switch rel {
	case "__init__.py", "_version.py", "basesdk.py", "httpclient.py", "sdkconfiguration.py", "function_tools.py":
		return true
	}
	for _, dir := range []string{"models", "types", "utils", "_hooks", "integrations", "langchain", "openai_agents_instrumentation", "traced"} {
		if strings.HasPrefix(rel, dir+"/") {
			return true
		}
	}
	return false
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func Load(dir, language string) (*Contract, error) {
	data, err := os.ReadFile(filepath.Join(dir, "contract.json"))
	if err != nil {
		return nil, err
	}
	var contract Contract
	if err := json.Unmarshal(data, &contract); err != nil {
		return nil, err
	}
	if err := contract.check(language); err != nil {
		return nil, err
	}
	if len(contract.Assets) == 0 {
		return nil, fmt.Errorf("SDK contract has no assets")
	}
	return &contract, nil
}

func (c *Contract) assets(dir string) (map[string][]byte, error) {
	root, err := os.OpenRoot(filepath.Join(dir, "assets"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	files := map[string][]byte{}
	for _, name := range slices.Sorted(maps.Keys(c.Assets)) {
		if !c.asset(name) {
			return nil, fmt.Errorf("invalid compatibility asset %q", name)
		}
		data, err := root.ReadFile(name)
		if err != nil {
			return nil, err
		}
		if digest(data) != c.Assets[name] {
			return nil, fmt.Errorf("%s differs from contract.json", name)
		}
		files[name] = data
	}
	return files, nil
}
