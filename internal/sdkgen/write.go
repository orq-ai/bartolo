package sdkgen

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/gosdk"
	"github.com/orq-ai/bartolo/internal/infra"
	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/modfile"
)

// Plan owns just the generated sources. Package manifests are bootstrapped
// once and may subsequently contain user-owned dependencies and scripts.
type Plan struct {
	Language  string
	Output    string
	Lock      string
	Warnings  []string
	module    string
	namespace string
	files     map[string][]byte
}

// ModulePlan lets standalone Go infrastructure modules use the same
// preflight, path and ownership checks as SDKs.
func ModulePlan(m infra.Module) *Plan {
	return &Plan{Language: m.Target, Output: m.Output, module: m.Path, files: m.Files}
}

func (p *Plan) Write() error {
	return WriteAll([]*Plan{p})
}

// WriteAll checks every language before replacing the first file.
func WriteAll(plans []*Plan) error {
	type change struct {
		root *os.Root
		name string
		data []byte
	}
	var pending []change
	for _, p := range plans {
		if err := os.MkdirAll(p.Output, 0755); err != nil {
			return err
		}
		root, err := os.OpenRoot(p.Output)
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
		for _, name := range slices.Sorted(maps.Keys(p.files)) {
			changed, err := p.checkFile(root, name)
			if err != nil {
				return fmt.Errorf("%s: %w", filepath.Join(p.Output, name), err)
			}
			if changed {
				pending = append(pending, change{root, name, p.files[name]})
			}
		}
	}
	for _, item := range pending {
		if dir := filepath.Dir(item.name); dir != "." {
			if err := item.root.MkdirAll(dir, 0755); err != nil {
				return err
			}
		}
		if err := replace(item.root, item.name, item.data); err != nil {
			return fmt.Errorf("write %s: %w", filepath.Join(item.root.Name(), item.name), err)
		}
	}
	return nil
}

func (p *Plan) checkFile(root *os.Root, name string) (bool, error) {
	if !fs.ValidPath(name) || !filepath.IsLocal(name) {
		return false, errors.New("invalid generated file path")
	}
	for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
		info, err := root.Lstat(parent)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() {
			return false, fmt.Errorf("%s is not a directory or is a symlink", parent)
		}
	}
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("refusing to overwrite a non-regular file")
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return false, err
	}
	if bytes.Equal(data, p.files[name]) {
		return false, nil
	}
	// Extension points belong to the application, including on the first
	// run in a project which already has its own hooks.
	if name == "src/hooks/global.ts" || name == "src/hooks/registration.ts" ||
		strings.HasSuffix(name, "/_hooks/globalhook.py") || strings.HasSuffix(name, "/_hooks/registration.py") {
		return false, nil
	}
	if (p.Language == sdkclient.Dart && name == "lib/"+p.module+".dart") || (p.Language == sdkclient.Elixir && name == "lib/"+p.module+".ex") {
		return false, nil
	}
	if (sdkclient.UsesNamespace(p.Language) || p.Language == sdkclient.Dart) && isManifest(name) {
		return false, p.checkManifest(name, data)
	}
	if p.Language == sdkclient.Unity && strings.HasSuffix(name, ".meta") {
		// The editor owns import settings and GUIDs after scaffolding.
		return false, nil
	}
	if p.Language == sdkclient.Rust && name == "Cargo.toml" {
		return false, p.checkCargo(data)
	}
	if p.Language == sdkclient.Ruby && name == p.module+".gemspec" {
		return false, p.checkGem(data)
	}
	// The package entry points are user-owned after scaffolding. They can
	// import custom modules alongside the generated files.
	if (p.Language == sdkclient.Rust && name == "src/lib.rs") ||
		(p.Language == sdkclient.Ruby && name == "lib/"+p.module+".rb") {
		return false, nil
	}
	switch name {
	case "package.json":
		var pkg struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(data, &pkg); err != nil {
			return false, err
		}
		if pkg.Name != p.module {
			return false, fmt.Errorf("existing package %q differs from configured package %q", pkg.Name, p.module)
		}
		return false, nil
	case "pyproject.toml":
		var pkg struct{ Project struct{ Name string } }
		if err := toml.Unmarshal(data, &pkg); err != nil {
			return false, err
		}
		if pkg.Project.Name != p.module {
			return false, fmt.Errorf("existing distribution %q differs from configured distribution %q", pkg.Project.Name, p.module)
		}
		return false, nil
	case "tsconfig.json":
		return false, nil
	case "go.mod":
		mod, err := modfile.ParseLax(name, data, nil)
		if err != nil {
			return false, err
		}
		if mod.Module == nil || mod.Module.Mod.Path != p.module {
			return false, fmt.Errorf("existing module %q differs from configured module %q", modfile.ModulePath(data), p.module)
		}
		required := gosdk.GoVersion
		if p.Language == "terraform" || p.Language == "operator" {
			generated, err := modfile.ParseLax(name, p.files[name], nil)
			if err != nil {
				return false, err
			}
			required = generated.Go.Version
		}
		if mod.Go == nil || version.Compare("go"+mod.Go.Version, version.Lang("go"+required)) < 0 {
			return false, fmt.Errorf("the generated %s requires a go directive of %s or newer", p.Language, required)
		}
		return false, nil
	}
	if filepath.Base(name) == "py.typed" {
		return false, nil
	}
	header := gosdk.Header
	if p.Language == "terraform" || p.Language == "operator" {
		switch name {
		case "custom.go", "Dockerfile":
			return false, nil
		}
		header = infra.Header
		switch filepath.Ext(name) {
		case ".yaml":
			header = infra.YAMLHeader
		case ".md":
			header = infra.DocHeader
		}
	}
	if p.Language == sdkclient.Python || p.Language == sdkclient.Ruby || p.Language == sdkclient.Elixir {
		header = sdkclient.PyHeader
	}
	if p.Language == sdkclient.PHP && filepath.Ext(name) == ".php" {
		header = sdkclient.PHPHeader
	}
	if filepath.Base(name) == "schema.json" && sdkclient.UsesSchema(p.Language) {
		header = sdkclient.SchemaHeader
	}
	if !bytes.HasPrefix(data, []byte(header)) || !bytes.HasPrefix(p.files[name], []byte(header)) {
		return false, errors.New("refusing to overwrite a file without the Bartolo SDK header")
	}
	return true, nil
}

func replace(root *os.Root, name string, data []byte) error {
	tmp := ".bartolo-" + rand.Text()
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

type cargoManifest struct {
	Package      struct{ Name string }
	Dependencies map[string]any
}

func (p *Plan) checkCargo(data []byte) error {
	var existing, generated cargoManifest
	if err := toml.Unmarshal(data, &existing); err != nil {
		return err
	}
	if existing.Package.Name != p.module {
		return fmt.Errorf("existing crate %q differs from configured crate %q", existing.Package.Name, p.module)
	}
	if err := toml.Unmarshal(p.files["Cargo.toml"], &generated); err != nil {
		return err
	}
	missing := []string{}
	for name := range generated.Dependencies {
		if _, ok := existing.Dependencies[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		slices.Sort(missing)
		return fmt.Errorf("add the required dependencies before regenerating: %s", strings.Join(missing, ", "))
	}
	return nil
}

// A gemspec is executable Ruby. Read only a literal name assignment and
// never evaluate a package's code during generation.
var gemName = regexp.MustCompile(`(?m)^\s*\w+\.name\s*=\s*['"]([^'"]+)['"]\s*(?:#.*)?$`)

func (p *Plan) checkGem(data []byte) error {
	match := gemName.FindSubmatch(data)
	if match == nil {
		return errors.New("expected a literal gem name in the existing gemspec")
	}
	if name := string(match[1]); name != p.module {
		return fmt.Errorf("existing gem %q differs from configured gem %q", name, p.module)
	}
	return nil
}
