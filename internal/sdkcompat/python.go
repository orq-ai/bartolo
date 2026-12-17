package sdkcompat

import (
	"cmp"
	_ "embed"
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

func (c *Contract) python(files map[string][]byte, ops routes, o sdkclient.Options, extra additions) {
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
	files[prefix+"_bartolo.py"] = []byte(sdkclient.PyHeader + pyDispatch)
	if len(extra) > 0 {
		files[prefix+"_additions.py"] = []byte(sdkclient.PyHeader + pyAdditions)
	}
	for _, s := range c.Services {
		var b, init source
		b.WriteString(sdkclient.PyHeader)
		b.line("%s", s.Preamble)
		if ext, ok := extra[s.Module]; ok {
			b.line("from ._additions import additional as _additional")
			init.line("        extra = _additional(self.sdk_configuration)%s", strings.Join(append([]string{""}, ext.Path...), "."))
			for _, name := range append(ext.Children, ext.Methods...) {
				init.line("        self.%s = extra.%s", name, name)
			}
		}
		if len(s.Methods) > 0 {
			b.line("import json as _json")
			b.line("from . import _bartolo")
			for _, m := range s.Methods {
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
			b.line("    }\n\n    def __init__(%s) -> None:", s.Constructor)
			userAgent := ""
			if o.UserAgent != "" {
				userAgent = "        config.user_agent = " + literal(o.UserAgent) + "\n"
			}
			b.WriteString(strings.NewReplacer("{{additions}}", init.String(), "{{user_agent}}", userAgent).Replace(pyClient))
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
			m.pythonMethod(&b, ops[m.key()], false)
			m.pythonMethod(&b, ops[m.key()], true)
		}
		files[prefix+s.Module+".py"] = []byte(b.String())
	}
}

func pyBool(v bool) string {
	if v {
		return "True"
	}
	return "False"
}

func (m method) pythonMethod(b *source, op *sdkmodel.Operation, async bool) {
	p := m.Py
	prefix, suffix, await, ret := "", "", "", m.Returns
	if async {
		prefix, suffix, await, ret = "async ", "_async", "await ", p.AsyncReturns
	}
	b.line("")
	for _, d := range p.Decorators {
		b.line("    @%s", d)
	}
	if ret != "" {
		ret = " -> " + ret
	}
	b.line("    %sdef %s%s(%s)%s:", prefix, m.Name, suffix, m.Parameters, ret)
	b.line("        %s", literal(cmp.Or(op.Summary, op.ID)))
	b.line("        return %s_bartolo.call%s(", await, suffix)
	b.line("            self, _op_%s, %s,", m.Name, p.Request)
	b.line("            [")
	for _, r := range p.Results {
		var args []string
		args = append(args, literal(r.Status), literal(r.Media), literal(r.Kind))
		if r.Model != "" {
			args = append(args, "model="+r.Model)
		}
		if r.Wrapper != "" {
			args = append(args, "wrapper="+r.Wrapper)
		}
		if r.Sentinel != "" {
			args = append(args, "sentinel="+literal(r.Sentinel))
		}
		if r.Kind == "stream" {
			args = append(args, "required="+pyBool(r.Required))
		}
		b.line("                _bartolo.Reply(%s),", strings.Join(args, ", "))
	}
	b.line("            ],")
	if len(p.Body) != 0 {
		b.line("            encode=lambda request: utils.serialize_request_body(%s),", strings.Join(p.Body, ", "))
	}
	if p.Override {
		b.line("            accept=accept_header_override,")
	}
	tags := "None"
	if p.Tags != nil {
		tags = literal(p.Tags)
	}
	b.line("            server_url=server_url, timeout_ms=timeout_ms, http_headers=http_headers,")
	b.line("            retries=retries, tags=%s, stream=%s,", tags, pyBool(p.Stream))
	b.line("        )")
}
