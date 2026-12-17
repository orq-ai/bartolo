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
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/gosdk"
	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/modfile"
)

// Plan owns just the generated sources. Package manifests are bootstrapped
// once and may subsequently contain user-owned dependencies and scripts.
type Plan struct {
	Language string
	Output   string
	Lock     string
	Warnings []string
	module   string
	files    map[string][]byte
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
		if mod.Go == nil || version.Compare("go"+mod.Go.Version, version.Lang("go"+gosdk.GoVersion)) < 0 {
			return false, fmt.Errorf("the generated SDK requires a go directive of %s or newer", gosdk.GoVersion)
		}
		return false, nil
	}
	if filepath.Base(name) == "py.typed" {
		return false, nil
	}
	header := gosdk.Header
	if p.Language == sdkclient.Python {
		header = sdkclient.PyHeader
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
