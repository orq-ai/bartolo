// Package sdkcompat preserves public SDK names across generator migrations.
// All model definitions, validators and transport code are generated afresh.
package sdkcompat

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

//go:embed extract/bind.py
var nameBinder string

const format = 2

type Contract struct {
	UserAgent        string              `json:"userAgent,omitempty"`
	GeneratorVersion string              `json:"generatorVersion,omitempty"`
	Format           int                 `json:"format"`
	Language         string              `json:"language"`
	Package          string              `json:"package"`
	Distribution     string              `json:"distribution,omitempty"`
	Version          string              `json:"version"`
	Client           string              `json:"client"`
	Services         []service           `json:"services"`
	Dependencies     map[string]string   `json:"dependencies,omitempty"`
	Peers            map[string]string   `json:"peers,omitempty"`
	Requires         []string            `json:"requires,omitempty"`
	Extras           map[string][]string `json:"extras,omitempty"`
	Models           []projection        `json:"models"`
}

type service struct {
	Name     string   `json:"name"`
	Module   string   `json:"module"`
	Group    []string `json:"group"`
	Children []child  `json:"children"`
	Methods  []method `json:"methods"`
}

type child struct {
	Name   string `json:"name"`
	Class  string `json:"class"`
	Module string `json:"module"`
}

type method struct {
	Name      string     `json:"name"`
	ID        string     `json:"id"`
	Verb      string     `json:"verb"`
	Route     string     `json:"route"`
	Arguments []string   `json:"arguments,omitempty"`
	TS        *tsBinding `json:"ts,omitempty"`
	Py        *pyBinding `json:"py,omitempty"`
	Shape     string     `json:"shape"`
}

type tsBinding struct {
	Module       string       `json:"module"`
	Request      string       `json:"request,omitempty"`
	Optional     bool         `json:"optional,omitempty"`
	Override     string       `json:"override,omitempty"`
	AcceptNames  []acceptName `json:"acceptNames,omitempty"`
	BodyKey      string       `json:"bodyKey,omitempty"`
	BodyArgument bool         `json:"bodyArgument,omitempty"`
	Accept       string       `json:"accept"`
	Results      []tsResult   `json:"results"`
}

type acceptName struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type tsResult struct {
	Status string `json:"status"`
	Media  string `json:"media"`
	Model  string `json:"model,omitempty"`
}

type pyBinding struct {
	Request  string              `json:"request,omitempty"`
	Paths    map[string][]string `json:"paths,omitempty"`
	Accept   string              `json:"accept"`
	Override string              `json:"override,omitempty"`
	Response string              `json:"response,omitempty"`
	Results  []pyResult          `json:"results"`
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

var statusCode = regexp.MustCompile("^[1-5][0-9][0-9]$")
var moduleName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// Import writes a portable snapshot to a new directory. No source tree or
// package is modified. Only this explicit command launches an interpreter.
func Import(ctx context.Context, language, from, dest string, model *sdkmodel.Model) (int, error) {
	if err := newDestination(dest); err != nil {
		return 0, err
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
	graph := makeCatalog(model, ops).graph()
	var inventory struct {
		Discovery json.RawMessage `json:"discovery"`
	}
	if err := json.Unmarshal(data, &inventory); err != nil {
		return 0, err
	}
	graph["discovery"] = inventory.Discovery
	graph["services"] = contract.Services
	input, err := json.Marshal(graph)
	if err != nil {
		return 0, err
	}
	bind := exec.CommandContext(ctx, "python3", "-I", "-c", nameBinder)
	bind.Stdin = bytes.NewReader(input)
	stderr.Reset()
	bind.Stderr = &stderr
	mapped, err := bind.Output()
	if err != nil {
		return 0, fmt.Errorf("match OpenAPI schemas: %w\n%s", err, strings.TrimSpace(stderr.String()))
	}
	if err := json.Unmarshal(mapped, &contract.Models); err != nil {
		return 0, fmt.Errorf("read public names: %w", err)
	}
	if err := contract.checkModels(); err != nil {
		return 0, err
	}
	return len(ops), contract.save(dest)
}

func newDestination(dest string) error {
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		if err != nil {
			return err
		}
		return fmt.Errorf("lock destination %q already exists, choose a new directory", dest)
	}
	return nil
}

func (c *Contract) save(dest string) error {
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(parent, ".bartolo-lock-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(temp, "contract.json"), append(data, '\n'), 0644); err != nil {
		return err
	}
	if err = newDestination(dest); err != nil {
		return err
	}
	return os.Rename(temp, dest)
}

// Restrict the migration importer to the wire conventions it understands.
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
			len(m.TS.Results) > 0
	}
	return m.Py != nil && m.TS == nil && len(m.Py.Results) > 0 && len(m.Py.Paths) == len(m.Arguments)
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
			for _, arg := range m.Arguments {
				if !moduleName.MatchString(arg) {
					return fmt.Errorf("invalid argument %q for %s", arg, m.ID)
				}
			}
			if m.TS != nil {
				if m.TS.Override != "" && !moduleName.MatchString(m.TS.Override) {
					return fmt.Errorf("invalid accept type on %s", m.ID)
				}
				for _, item := range m.TS.AcceptNames {
					if !moduleName.MatchString(item.Name) {
						return fmt.Errorf("invalid accept member %q", item.Name)
					}
				}
				for _, res := range m.TS.Results {
					if !statusCode.MatchString(res.Status) {
						return fmt.Errorf("invalid status %q on %s", res.Status, m.ID)
					}
				}
				if functions[m.TS.Module] {
					return fmt.Errorf("duplicate TypeScript function module %q", m.TS.Module)
				}
				functions[m.TS.Module] = true
			} else {
				if m.Py.Override != "" && !moduleName.MatchString(m.Py.Override) {
					return fmt.Errorf("invalid accept type on %s", m.ID)
				}
				for _, arg := range m.Arguments {
					path, ok := m.Py.Paths[arg]
					if !ok || len(path) > 2 {
						return fmt.Errorf("invalid argument path for %s.%s", m.ID, arg)
					}
				}
				for _, r := range m.Py.Results {
					switch r.Kind {
					case "json", "stream", "headers", "text", "raw", "empty", "error":
					default:
						return fmt.Errorf("unknown response binding %q on %s", r.Kind, m.ID)
					}
					codes, ok := r.Status.([]any)
					if !ok {
						codes = []any{r.Status}
					}
					if len(codes) == 0 {
						return fmt.Errorf("missing status on %s", m.ID)
					}
					for _, code := range codes {
						if !statusCode.MatchString(fmt.Sprint(code)) {
							return fmt.Errorf("invalid response status on %s", m.ID)
						}
					}
				}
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

func (c *Contract) checkModels() error {
	if len(c.Models) == 0 {
		return fmt.Errorf("contract has no model names")
	}
	seen := map[string]bool{}
	for _, d := range c.Models {
		if !moduleName.MatchString(d.File) || !moduleName.MatchString(d.Name) || seen[d.id()] {
			return fmt.Errorf("invalid or duplicate model %q in %q", d.id(), d.File)
		}
		seen[d.id()] = true
		if (c.Language == sdkclient.TypeScript && d.Area != "components" && d.Area != "operations" && d.Area != "errors") || (c.Language == sdkclient.Python && d.Area != "") {
			return fmt.Errorf("invalid model namespace %q", d.Area)
		}
		switch d.Role {
		case "", "headers", "error":
			if d.Origin == "" {
				return fmt.Errorf("missing schema origin for %s", d.id())
			}
		case "alias", "file", "media", "runtime":
		default:
			return fmt.Errorf("unknown role %q for %s", d.Role, d.id())
		}
		if (d.Role == "headers" || d.Role == "error" || d.Role == "alias") && d.Target == "" {
			return fmt.Errorf("missing target for %s", d.id())
		}
		for _, label := range d.Fields {
			if label.Name != "" && !moduleName.MatchString(label.Name) {
				return fmt.Errorf("invalid field label %q on %s", label.Name, d.id())
			}
		}
		for _, name := range []string{d.To, d.From} {
			if name != "" && !moduleName.MatchString(name) {
				return fmt.Errorf("invalid model helper %q", name)
			}
		}
	}
	for _, d := range c.Models {
		refs := append([]string{d.Target}, d.DictOrder...)
		for _, f := range d.Fields {
			refs = append(refs, f.Ref)
		}
		for _, a := range d.Cases {
			refs = append(refs, a.Ref)
		}
		for _, ref := range refs {
			if ref != "" && !seen[ref] {
				return fmt.Errorf("unknown public type %q on %s", ref, d.id())
			}
		}
	}
	for _, s := range c.Services {
		for _, m := range s.Methods {
			var refs []string
			if m.TS != nil {
				refs = []string{m.TS.Request}
				for _, r := range m.TS.Results {
					refs = append(refs, r.Model)
				}
			} else if m.Py != nil {
				refs = []string{m.Py.Request, m.Py.Response}
				for _, r := range m.Py.Results {
					refs = append(refs, r.Model, r.Wrapper)
				}
			}
			for _, ref := range refs {
				if ref != "" && !seen[ref] {
					return fmt.Errorf("unknown public type %q on %s", ref, m.ID)
				}
			}
		}
	}
	return nil
}

func Load(dir, language string) (*Contract, error) {
	data, err := os.ReadFile(filepath.Join(dir, "contract.json"))
	if err != nil {
		return nil, err
	}
	var contract Contract
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&contract); err != nil {
		return nil, fmt.Errorf("invalid SDK naming contract (expected format %d): %w", format, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing data in SDK contract")
	}
	if err := contract.check(language); err != nil {
		return nil, err
	}
	if err := contract.checkModels(); err != nil {
		return nil, err
	}
	return &contract, nil
}
