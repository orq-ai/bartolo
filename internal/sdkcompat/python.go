package sdkcompat

import (
	"cmp"
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/dispatch.py
var pyDispatch string

//go:embed runtime/client.py.tmpl
var pyClient string

//go:embed runtime/additions.py
var pyAdditions string

func (c *Contract) python(files map[string][]byte, g *symbols, model *sdkmodel.Model, o sdkclient.Options, extra additions) error {
	ops := g.Ops
	var pkg source
	pkg.line(`[build-system]
requires = ["setuptools>=80", "wheel"]
build-backend = "setuptools.build_meta"

[project]
name = %s
version = %s
requires-python = ">=3.10"
dependencies = %s`, literal(c.Distribution), literal(o.Version), literal(c.Requires))
	if len(c.Extras) > 0 {
		pkg.line("\n[project.optional-dependencies]")
		for _, key := range slices.Sorted(maps.Keys(c.Extras)) {
			pkg.line("%s = %s", literal(key), literal(c.Extras[key]))
		}
	}
	pkg.line(`
[tool.setuptools.packages.find]
where = ["src"]

[tool.setuptools.package-data]
"*" = ["py.typed"]`)
	files["pyproject.toml"] = []byte(pkg.String())
	prefix := "src/" + c.Package + "/"
	c.support(files, "py", prefix, sdkclient.PyHeader)
	files[prefix+"py.typed"] = []byte{}
	var meta source
	meta.WriteString(sdkclient.PyHeader)
	meta.line("__title__ = %s", literal(c.Distribution))
	meta.line("__version__ = %s", literal(o.Version))
	meta.line("__openapi_doc_version__ = %s", literal(model.Version))
	meta.line("__gen_version__ = %s", literal(c.GeneratorVersion))
	meta.line("__user_agent__ = %s", literal(cmp.Or(o.UserAgent, c.UserAgent)))
	var servers []string
	for _, s := range model.Servers {
		servers = append(servers, s.URL)
	}
	if len(servers) == 0 {
		servers = []string{""}
	}
	meta.line("SERVERS = %s", literal(servers))
	files[prefix+"_version.py"] = []byte(meta.String())
	files[prefix+"_bartolo.py"] = []byte(sdkclient.PyHeader + pyDispatch)
	if len(extra) > 0 {
		files[prefix+"_additions.py"] = []byte(sdkclient.PyHeader + pyAdditions)
	}
	for _, s := range c.Services {
		var b, init source
		if _, ok := extra[s.Module]; ok {
			b.line("from ._additions import additional as _additional")
		}
		if len(s.Group) == 0 {
			b.line("from .utils.dynamic_imports import dynamic_import")
			b.line("from .httpclient import AsyncHttpClient, HttpClient")
			b.line("from .sdkconfiguration import SDKConfiguration")
			b.line("from .utils.logger import Logger")
			// The root loads services on first access. Make the annotations
			// resolvable by type checkers without eager runtime imports.
			if len(s.Children) > 0 {
				b.line("\nif TYPE_CHECKING:")
				for _, child := range s.Children {
					b.line("    from .%s import %s", child.Module, child.Class)
				}
			}
		} else {
			for _, child := range s.Children {
				b.line("from .%s import %s", child.Module, child.Class)
			}
		}
		if ext, ok := extra[s.Module]; ok {
			init.line("        extra = _additional(self.sdk_configuration)%s", strings.Join(append([]string{""}, ext.Path...), "."))
			for _, name := range append(ext.Children, ext.Methods...) {
				init.line("        self.%s = extra.%s", name, name)
			}
		}
		if len(s.Methods) > 0 {
			b.line("import json as _json")
			b.line("from . import _bartolo")
			for _, m := range s.Methods {
				if m.Py.Override != "" {
					b.line("\nclass %s(str, Enum):", m.Py.Override)
					for _, r := range m.Py.Results {
						if r.Kind != "error" && r.Kind != "empty" {
							b.line("    %s = %s", strings.ToUpper(pyName(r.Media)), literal(r.Media))
						}
					}
				}
				b.line("_op_%s = _json.loads(%s)", m.Name, literal(literal(describe(ops[m.key()], m, o))))
			}
		}
		b.line("\n\nclass %s(BaseSDK):", s.Name)
		for _, child := range s.Children {
			b.line("    %s: %s", child.Name, literal(child.Class))
		}
		if len(s.Group) == 0 {
			b.line("    _sub_sdk_map = {")
			for _, child := range s.Children {
				b.line("        %s: (%s, %s),", literal(child.Name), literal(c.Package+"."+child.Module), literal(child.Class))
			}
			b.line("    }\n")
			b.WriteString(strings.ReplaceAll(pyClient, "{{additions}}", init.String()))
		} else if len(s.Children) > 0 || init.Len() != 0 {
			b.line("\n    def __init__(self, sdk_config, parent_ref=None):")
			b.line("        super().__init__(sdk_config, parent_ref=parent_ref)")
			for _, child := range s.Children {
				b.line("        self.%s = %s(sdk_config, parent_ref=parent_ref)", child.Name, child.Class)
			}
			b.WriteString(init.String())
		} else if len(s.Methods) == 0 {
			b.line("    pass")
		}
		for _, m := range s.Methods {
			m, err := g.extendKeywords(m)
			if err != nil {
				return err
			}
			for _, async := range []bool{false, true} {
				if err := g.pythonMethod(&b, m, async); err != nil {
					return fmt.Errorf("%s.%s: %w", s.Name, m.Name, err)
				}
			}
		}
		var file source
		file.WriteString(sdkclient.PyHeader)
		pyImports(&file, pyServiceImports, b.String())
		file.WriteString(b.String())
		files[prefix+s.Module+".py"] = []byte(file.String())
	}
	return nil
}
