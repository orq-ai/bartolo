package sdkgen

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"go/version"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/orq-ai/bartolo/internal/gosdk"
	"golang.org/x/mod/modfile"
)

// Plan owns a fixed set of files in an SDK output directory. Anything else,
// including hand-written Go methods and subpackages, belongs to the user.
type Plan struct {
	Output   string
	Warnings []string
	module   string
	files    map[string][]byte
}

// Write checks every destination before replacing any file. Always preserve
// an existing matching go.mod, which may have hand-written dependencies.
func (p *Plan) Write() error {
	if err := os.MkdirAll(p.Output, 0755); err != nil {
		return err
	}
	root, err := os.OpenRoot(p.Output)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	pending := []string{}
	for _, name := range slices.Sorted(maps.Keys(p.files)) {
		changed, err := p.checkFile(root, name)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Join(p.Output, name), err)
		}
		if changed {
			pending = append(pending, name)
		}
	}
	for _, name := range pending {
		if err := replace(root, name, p.files[name]); err != nil {
			return fmt.Errorf("write %s: %w", filepath.Join(p.Output, name), err)
		}
	}
	return nil
}

func (p *Plan) checkFile(root *os.Root, name string) (bool, error) {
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
	if name == "go.mod" {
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
	if !bytes.HasPrefix(data, []byte(gosdk.Header)) {
		return false, errors.New("refusing to overwrite a file without the Bartolo SDK header")
	}
	return !bytes.Equal(data, p.files[name]), nil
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
