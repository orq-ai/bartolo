// Package sdkgen resolves SDK defaults, builds the language-neutral model
// and prepares generated files before a project is changed.
package sdkgen

import (
	"cmp"
	"fmt"
	"go/token"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/orq-ai/bartolo/internal/gosdk"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
	"golang.org/x/mod/module"
)

// Config is the sdk block in .bartolo.json. Commands only target the CLI/MCP.
type Config struct {
	Settings
	Operations []string   `json:"operations,omitempty"`
	Languages  *Languages `json:"languages,omitempty"`
}

// Settings can be overridden per language. Pointers distinguish a zero timeout
// or retry budget from an omitted option.
type Settings struct {
	Name       string `json:"name,omitempty"`
	ClientName string `json:"client_name,omitempty"`
	UserAgent  string `json:"user_agent,omitempty"`
	TimeoutMS  *int64 `json:"timeout_ms,omitempty"`
	Retries    *int   `json:"retries,omitempty"`
}

type Languages struct {
	Go *GoConfig `json:"go,omitempty"`
}

type GoConfig struct {
	Settings
	Module    string            `json:"module,omitempty"`
	Package   string            `json:"package,omitempty"`
	Output    string            `json:"output,omitempty"`
	TypeNames map[string]string `json:"type_names,omitempty"`
}

// DefaultConfig gives init --targets sdk an editable Go target.
func DefaultConfig(name string) *Config {
	return &Config{
		Settings:  Settings{Name: name},
		Languages: &Languages{Go: &GoConfig{Module: packageName(name) + "-go", Output: "sdk/go"}},
	}
}

func packageName(raw string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			return unicode.ToLower(r)
		}
		return -1
	}, raw)
	if name == "" || name == "_" {
		return "sdk"
	}
	if !token.IsIdentifier(name) || name == "main" {
		return "sdk" + name
	}
	return name
}

func (s Settings) check() error {
	if s.TimeoutMS != nil && (*s.TimeoutMS < 0 || *s.TimeoutMS > int64((1<<63-1)/time.Millisecond)) {
		return fmt.Errorf("timeout_ms out of range")
	}
	if s.Retries != nil && *s.Retries < 0 {
		return fmt.Errorf("retries cannot be negative")
	}
	if strings.ContainsAny(s.UserAgent, "\r\n") {
		return fmt.Errorf("invalid user_agent")
	}
	return nil
}

// Check validates all configuration even when sync has no spec to render.
func (c *Config) Check() error {
	if c == nil {
		return nil
	}
	if err := c.check(); err != nil {
		return fmt.Errorf("sdk: %w", err)
	}
	if c.Languages == nil {
		c.Languages = &Languages{Go: &GoConfig{}}
	}
	goConfig := c.Languages.Go
	if goConfig == nil {
		return fmt.Errorf("sdk.languages must enable at least one language (go)")
	}
	if err := goConfig.check(); err != nil {
		return fmt.Errorf("sdk.languages.go: %w", err)
	}
	if goConfig.Module != "" {
		if err := module.CheckImportPath(goConfig.Module); err != nil {
			return fmt.Errorf("sdk.languages.go.module: %w", err)
		}
	}
	if goConfig.Output != "" && strings.TrimSpace(goConfig.Output) == "" {
		return fmt.Errorf("sdk.languages.go.output cannot be blank")
	}
	if err := c.options("sdk", &sdkmodel.Model{}).Check(); err != nil {
		return fmt.Errorf("sdk.languages.go: %w", err)
	}
	if c.Operations != nil && len(c.Operations) == 0 {
		return fmt.Errorf("sdk.operations cannot be empty")
	}
	seen := make(map[string]bool, len(c.Operations))
	for _, id := range c.Operations {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("sdk.operations: operationId cannot be blank")
		}
		if seen[id] {
			return fmt.Errorf("sdk.operations: duplicate operationId %q", id)
		}
		seen[id] = true
	}
	return nil
}

func (c *Config) options(app string, model *sdkmodel.Model) gosdk.Options {
	g := c.Languages.Go
	name := cmp.Or(g.Name, c.Name, app, "sdk")
	pkg := cmp.Or(g.Package, packageName(name))
	opts := gosdk.Options{
		Module:     cmp.Or(g.Module, packageName(name)+"-go"),
		Package:    pkg,
		ClientName: cmp.Or(g.ClientName, c.ClientName, "Client"),
		UserAgent:  cmp.Or(g.UserAgent, c.UserAgent, pkg+"-go"),
		Timeout:    cmp.Or(model.Timeout, 30*time.Second),
		Retries:    2,
		TypeNames:  g.TypeNames,
	}
	if ms := cmp.Or(g.TimeoutMS, c.TimeoutMS); ms != nil {
		opts.Timeout = time.Duration(*ms) * time.Millisecond
	}
	if n := cmp.Or(g.Retries, c.Retries); n != nil {
		opts.Retries = *n
	}
	return opts
}

// Prepare validates the operation selection and renders in memory. An invalid
// SDK must not trigger the CLI's generated-directory cleanup.
func (c *Config) Prepare(app string, doc *openapi3.T) (*Plan, error) {
	if err := c.Check(); err != nil {
		return nil, err
	}
	g := c.Languages.Go
	model, err := sdkmodel.Build(doc, sdkmodel.Options{Names: g.TypeNames})
	if err != nil {
		return nil, err
	}
	if err := c.selectOperations(model); err != nil {
		return nil, err
	}
	opts := c.options(app, model)
	files, err := gosdk.Render(model, opts)
	if err != nil {
		return nil, fmt.Errorf("sdk.languages.go: %w", err)
	}
	return &Plan{
		Output: filepath.Clean(cmp.Or(g.Output, "sdk/go")), module: opts.Module,
		files: files, Warnings: model.Warnings,
	}, nil
}

func (c *Config) selectOperations(model *sdkmodel.Model) error {
	if len(c.Operations) == 0 {
		return nil
	}
	found := make(map[string]bool, len(c.Operations))
	for _, id := range c.Operations {
		found[id] = false
	}
	selected := make([]*sdkmodel.Operation, 0, len(found))
	for _, op := range model.Operations {
		matched, requested := found[op.ID]
		if !requested {
			continue
		}
		if matched {
			return fmt.Errorf("sdk.operations: ambiguous operationId %q", op.ID)
		}
		if op.ForLanguage("go") == nil {
			return fmt.Errorf("sdk.operations: %q is excluded by x-sdk-go.ignore", op.ID)
		}
		found[op.ID] = true
		selected = append(selected, op)
	}
	for _, id := range c.Operations {
		if !found[id] {
			return fmt.Errorf("sdk.operations: unknown operationId %q", id)
		}
	}
	model.Operations = selected
	return nil
}
