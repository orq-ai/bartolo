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
	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkcompat"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
	"golang.org/x/mod/module"
)

// Config is the sdk block in .bartolo.json. Commands only target the CLI/MCP.
type Config struct {
	Settings
	ExtraSpec  string     `json:"extra_spec,omitempty"`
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
	Go         *GoConfig      `json:"go,omitempty"`
	TypeScript *PackageConfig `json:"typescript,omitempty"`
	Python     *PackageConfig `json:"python,omitempty"`
	Rust       *PackageConfig `json:"rust,omitempty"`
	Ruby       *PackageConfig `json:"ruby,omitempty"`
	PHP        *PackageConfig `json:"php,omitempty"`
	Java       *PackageConfig `json:"java,omitempty"`
	Kotlin     *PackageConfig `json:"kotlin,omitempty"`
	CSharp     *PackageConfig `json:"csharp,omitempty"`
	Unity      *PackageConfig `json:"unity,omitempty"`
	Swift      *PackageConfig `json:"swift,omitempty"`
	Dart       *PackageConfig `json:"dart,omitempty"`
	Elixir     *PackageConfig `json:"elixir,omitempty"`
}

// PackageConfig describes a published package. The crate and gem keys are
// language-specific alternatives to package, which is also used by the CLI.
type PackageConfig struct {
	Settings
	StrictValidation bool              `json:"strict_validation,omitempty"`
	Package          string            `json:"package,omitempty"`
	Distribution     string            `json:"distribution,omitempty"`
	Crate            string            `json:"crate,omitempty"`
	Gem              string            `json:"gem,omitempty"`
	Module           string            `json:"module,omitempty"`
	Namespace        string            `json:"namespace,omitempty"`
	Lock             string            `json:"lock,omitempty"`
	Version          string            `json:"version,omitempty"`
	Output           string            `json:"output,omitempty"`
	TypeNames        map[string]string `json:"type_names,omitempty"`
}

func (l *Languages) Enabled() []string {
	var enabled []string
	if l.Go != nil {
		enabled = append(enabled, "go")
	}
	for _, lang := range sdkmodel.Languages {
		if l.PackageConfig(lang) != nil {
			enabled = append(enabled, lang)
		}
	}
	return enabled
}

// Only selects one target for an ad-hoc invocation of sdk generate.
func (c *Config) Only(language string) error {
	all := cmp.Or(c.Languages, &Languages{})
	selected := &Languages{}
	if language == "go" {
		selected.Go = cmp.Or(all.Go, &GoConfig{})
	} else if !selected.setPackage(language, cmp.Or(all.PackageConfig(language), &PackageConfig{})) {
		return fmt.Errorf("unknown language %q (%s)", language, strings.Join(sdkmodel.Languages, ", "))
	}
	c.Languages = selected
	return nil
}

// packageSlot maps each renderer to the corresponding JSON field.
func (l *Languages) packageSlot(lang string) **PackageConfig {
	switch lang {
	case sdkclient.TypeScript:
		return &l.TypeScript
	case sdkclient.Python:
		return &l.Python
	case sdkclient.Rust:
		return &l.Rust
	case sdkclient.Ruby:
		return &l.Ruby
	case sdkclient.PHP:
		return &l.PHP
	case sdkclient.Java:
		return &l.Java
	case sdkclient.Kotlin:
		return &l.Kotlin
	case sdkclient.CSharp:
		return &l.CSharp
	case sdkclient.Unity:
		return &l.Unity
	case sdkclient.Swift:
		return &l.Swift
	case sdkclient.Dart:
		return &l.Dart
	case sdkclient.Elixir:
		return &l.Elixir
	default:
		return nil
	}
}

func (l *Languages) setPackage(lang string, cfg *PackageConfig) bool {
	slot := l.packageSlot(lang)
	if slot == nil {
		return false
	}
	*slot = cfg
	return true
}

func (l *Languages) PackageConfig(lang string) *PackageConfig {
	if slot := l.packageSlot(lang); slot != nil {
		return *slot
	}
	return nil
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

// InitConfig lets init write a multi-language project without a Go target.
func InitConfig(name string, languages []string) (*Config, error) {
	cfg := DefaultConfig(name)
	if len(languages) == 0 {
		return cfg, nil
	}
	g := cfg.Languages.Go
	cfg.Languages = &Languages{}
	for _, raw := range languages {
		lang := strings.TrimSpace(raw)
		if lang == "go" {
			cfg.Languages.Go = g
		} else if !cfg.Languages.setPackage(lang, &PackageConfig{}) {
			return nil, fmt.Errorf("unknown SDK language %q (%s)", lang, strings.Join(sdkmodel.Languages, ", "))
		}
	}
	return cfg, cfg.Check()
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
	if c.ExtraSpec != "" && strings.TrimSpace(c.ExtraSpec) == "" {
		return fmt.Errorf("sdk.extra_spec cannot be blank")
	}
	if c.Languages == nil {
		c.Languages = &Languages{Go: &GoConfig{}}
	}
	if len(c.Languages.Enabled()) == 0 {
		return fmt.Errorf("sdk.languages must enable at least one language (%s)", strings.Join(sdkmodel.Languages, ", "))
	}
	for _, lang := range c.Languages.Enabled() {
		if lang == "go" {
			if err := c.checkGo(); err != nil {
				return err
			}
			continue
		}
		p := c.Languages.PackageConfig(lang)
		if p.Lock != "" && c.ExtraSpec != "" {
			return fmt.Errorf("sdk.languages.%s: a lock pins the published API, omit sdk.extra_spec", lang)
		}
		if err := p.checkPackage(lang); err != nil {
			return fmt.Errorf("sdk.languages.%s: %w", lang, err)
		}
		if p.Lock != "" && (len(p.TypeNames) > 0 || c.Operations != nil) {
			return fmt.Errorf("sdk.languages.%s: a lock pins the complete published API, omit type_names and sdk.operations", lang)
		}
		if p.Output != "" && strings.TrimSpace(p.Output) == "" {
			return fmt.Errorf("sdk.languages.%s.output cannot be blank", lang)
		}
		if err := c.packageOptions(lang, "sdk", &sdkmodel.Model{}).Check(); err != nil {
			return fmt.Errorf("sdk.languages.%s: %w", lang, err)
		}
	}
	return c.checkOperations()
}

func (p PackageConfig) checkPackage(lang string) error {
	if err := p.check(); err != nil {
		return err
	}
	if lang != sdkclient.Rust && p.Crate != "" {
		return fmt.Errorf("crate is only supported for Rust")
	}
	if lang != sdkclient.Ruby && (p.Gem != "" || p.Module != "") {
		return fmt.Errorf("gem and module are only supported for Ruby")
	}
	if p.Namespace != "" && !sdkclient.UsesNamespace(lang) {
		return fmt.Errorf("namespace is not supported for %s", lang)
	}
	if lang == sdkclient.TypeScript || lang == sdkclient.Python {
		return nil
	}
	if p.Lock != "" || p.StrictValidation {
		return fmt.Errorf("lock and strict_validation apply only to TypeScript or Python migrations")
	}
	if alias := cmp.Or(p.Crate, p.Gem); alias != "" && p.Package != "" && p.Package != alias {
		return fmt.Errorf("conflicting package names %q and %q", p.Package, alias)
	}
	return nil
}

func (c *Config) checkGo() error {
	goConfig := c.Languages.Go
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
	return nil
}

func (c *Config) checkOperations() error {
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

func (c *Config) packageOptions(lang, app string, model *sdkmodel.Model) sdkclient.Options {
	p := c.Languages.PackageConfig(lang)
	name := cmp.Or(p.Name, c.Name, app, "sdk")
	words := sdkclient.Words(name)
	if len(words) == 0 {
		words = []string{"sdk"}
	}
	pkg := cmp.Or(p.Package, p.Crate, p.Gem, strings.Join(words, "-")+"-sdk")
	if sdkclient.UsesSchema(lang) && cmp.Or(p.Package, p.Crate, p.Gem) == "" {
		if pkg[0] >= '0' && pkg[0] <= '9' {
			pkg = "sdk-" + pkg
		}
		vendor := strings.TrimSuffix(pkg, "-sdk")
		switch lang {
		case sdkclient.Dart, sdkclient.Elixir:
			pkg = strings.ReplaceAll(pkg, "-", "_")
		case sdkclient.PHP:
			pkg = vendor + "/" + pkg
		case sdkclient.Kotlin:
			// A project building both JVM clients must be able to install
			// them side by side without overwriting the Java artifact.
			pkg += "-kotlin"
		case sdkclient.Unity:
			pkg = "com." + vendor + ".sdk"
		}
	}
	if lang == sdkclient.Python {
		pkg = cmp.Or(p.Package, strings.Join(words, "_")+"_sdk")
		if p.Package == "" && pkg[0] >= '0' && pkg[0] <= '9' {
			pkg = "sdk_" + pkg
		}
	}
	opts := sdkclient.Options{
		Language: lang, Package: pkg, Distribution: p.Distribution, Version: cmp.Or(p.Version, "0.1.0"),
		ClientName: cmp.Or(p.ClientName, c.ClientName, "Client"),
		UserAgent:  cmp.Or(p.UserAgent, c.UserAgent, pkg+"-"+lang),
		TimeoutMS:  cmp.Or(model.Timeout, 30*time.Second).Milliseconds(),
		Retries:    2, TypeNames: p.TypeNames,
	}
	if sdkclient.UsesNamespace(lang) {
		opts.Namespace = cmp.Or(p.Namespace, sdkclient.DefaultNamespace(lang, pkg))
	}
	if lang == sdkclient.Ruby {
		opts.ModuleName = cmp.Or(p.Module, sdkclient.RubyModule(pkg))
	}
	if lang == sdkclient.Python {
		opts.Distribution = cmp.Or(p.Distribution, strings.ReplaceAll(pkg, "_", "-"))
	}
	if ms := cmp.Or(p.TimeoutMS, c.TimeoutMS); ms != nil {
		opts.TimeoutMS = *ms
	}
	if retries := cmp.Or(p.Retries, c.Retries); retries != nil {
		opts.Retries = *retries
	}
	return opts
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
func (c *Config) Prepare(app string, doc *openapi3.T) ([]*Plan, error) {
	if err := c.Check(); err != nil {
		return nil, err
	}
	var plans []*Plan
	for _, lang := range c.Languages.Enabled() {
		plan, err := c.prepareLanguage(app, doc, lang)
		if err != nil {
			return nil, fmt.Errorf("sdk.languages.%s: %w", lang, err)
		}
		plans = append(plans, plan)
	}
	return plans, nil
}

func (c *Config) prepareLanguage(app string, doc *openapi3.T, lang string) (*Plan, error) {
	var names map[string]string
	var output string
	if lang == "go" {
		names, output = c.Languages.Go.TypeNames, c.Languages.Go.Output
	} else {
		p := c.Languages.PackageConfig(lang)
		names, output = p.TypeNames, p.Output
	}
	preserve := lang != "go" && c.Languages.PackageConfig(lang).Lock != ""
	model, err := sdkmodel.Build(doc, sdkmodel.Options{Names: names, PreserveShapes: preserve})
	if err != nil {
		return nil, err
	}
	if err := c.selectOperations(model, lang); err != nil {
		return nil, err
	}
	plan := &Plan{Language: lang, Output: filepath.Clean(cmp.Or(output, filepath.Join("sdk", lang))), Warnings: model.Warnings}
	if lang == "go" {
		opts := c.options(app, model)
		plan.files, err = gosdk.Render(model, opts)
		plan.module = opts.Module
	} else {
		opts := c.packageOptions(lang, app, model)
		p := c.Languages.PackageConfig(lang)
		if p.Lock != "" {
			plan.Lock = p.Lock
			contract, loadErr := sdkcompat.Load(p.Lock, lang)
			if loadErr != nil {
				return nil, loadErr
			}
			if cmp.Or(p.Package, contract.Package) != contract.Package || cmp.Or(p.Distribution, contract.Distribution) != contract.Distribution || cmp.Or(p.ClientName, c.ClientName, contract.Client) != contract.Client {
				return nil, fmt.Errorf("package, distribution or client name conflicts with the published contract")
			}
			opts.Package, opts.Distribution, opts.ClientName = contract.Package, contract.Distribution, contract.Client
			opts.Version = cmp.Or(p.Version, contract.Version)
			// A locked package already has a published user agent.
			opts.UserAgent = cmp.Or(p.UserAgent, c.UserAgent)
			opts.StrictValidation = p.StrictValidation
			plan.files, err = contract.Render(model, opts)
		} else {
			plan.files, err = sdkclient.Render(model, opts)
		}
		plan.module = cmp.Or(opts.Distribution, opts.Package)
		plan.namespace = opts.Namespace
	}
	return plan, err
}

func (c *Config) selectOperations(model *sdkmodel.Model, lang string) error {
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
		if op.ForLanguage(lang) == nil {
			return fmt.Errorf("sdk.operations: %q is excluded by x-sdk-%s.ignore", op.ID, lang)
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
