package sdkcompat

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed runtime/ts all:runtime/py
var templates embed.FS

func (c *Contract) support(files map[string][]byte, lang, prefix, header string) {
	root := "runtime/" + lang
	replace := strings.NewReplacer("ClientNameXX", c.Client, "clientnamexx", strings.ToLower(c.Client))
	err := fs.WalkDir(templates, root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, "."+lang) {
			return err
		}
		data, err := templates.ReadFile(path)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(path, root+"/")
		if name == "models/base.py" || name == "models/errors/base.ts" {
			name = strings.TrimSuffix(name, "base."+lang) + strings.ToLower(c.Client) + "error." + lang
		}
		banner := header
		switch name {
		case "hooks/global.ts", "hooks/registration.ts", "_hooks/globalhook.py", "_hooks/registration.py":
			banner = ""
		}
		files[prefix+name] = []byte(banner + replace.Replace(string(data)))
		return nil
	})
	if err != nil {
		panic(err)
	}
}
