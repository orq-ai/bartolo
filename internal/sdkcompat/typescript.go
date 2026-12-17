package sdkcompat

import (
	"cmp"
	_ "embed"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
)

//go:embed runtime/dispatch.ts
var tsDispatch string

//go:embed runtime/additions.ts
var tsAdditions string

func (c *Contract) typescript(files map[string][]byte, ops routes, o sdkclient.Options, extra additions) {
	pkg := map[string]any{
		"name": c.Package, "version": o.Version, "main": "./dist/index.js", "types": "./dist/index.d.ts", "files": []string{"dist"},
		"exports": map[string]any{
			".":              map[string]string{"types": "./dist/index.d.ts", "default": "./dist/index.js"},
			"./package.json": "./package.json",
			"./*":            "./dist/*",
		},
		"scripts":         map[string]string{"build": "tsc -p tsconfig.json"},
		"typesVersions":   map[string]any{"*": map[string][]string{"*": {"dist/*", "*"}}},
		"devDependencies": map[string]string{"typescript": "^5.9.3"},
		"dependencies":    c.Dependencies, "peerDependencies": c.Peers,
	}
	exports := pkg["exports"].(map[string]any)
	if files["src/langchain/index.mts"] != nil {
		exports["./langchain"] = map[string]string{"types": "./dist/langchain/index.d.mts", "import": "./dist/langchain/index.mjs"}
	} else if files["langchain/index.mjs"] != nil {
		pkg["files"] = []string{"dist", "langchain"}
		exports["./langchain"] = map[string]string{"import": "./langchain/index.mjs"}
		exports["./langchain/*"] = "./langchain/*"
	}
	files["package.json"] = sdkclient.PackageJSON(pkg)
	files["tsconfig.json"] = []byte(`{
  "compilerOptions": {
    "target": "ES2022", "lib": ["ES2022", "DOM", "DOM.Iterable"],
    "module": "Node16", "moduleResolution": "Node16", "strict": true,
    "esModuleInterop": true, "declaration": true, "skipLibCheck": true,
    "rootDir": "src", "outDir": "dist"
  },
  "include": ["src"]
}
`)
	files["src/lib/bartolo.ts"] = []byte(sdkclient.TSHeader + tsDispatch)
	if len(extra) > 0 {
		files["src/lib/additions.ts"] = []byte(sdkclient.TSHeader + tsAdditions)
	}
	for _, s := range c.Services {
		for _, lazy := range []bool{false, true} {
			suffix := ""
			if lazy {
				suffix = ".lazy"
			}
			files["src/sdk/"+s.Module+suffix+".ts"] = s.tsService(ops, lazy, extra)
		}
		for _, m := range s.Methods {
			f := m.TS
			op := ops[m.key()]
			var b source
			b.WriteString(sdkclient.TSHeader)
			b.line("import { dispatch } from \"../lib/bartolo.js\";")
			b.line("%s\n", f.Preamble)
			b.line("export function %s(%s): %s {", f.Module, f.Parameters, f.Returns)
			b.line("  return new APIPromise(dispatch(")
			b.line("    client, %s,", literal(describe(op, m, o)))
			b.line("    %s, %s, %s,", f.Input, cmp.Or(f.Schema, "undefined"), literal(f.BodyKey))
			b.line("    M.match<%s>(\n      %s\n    ), options,", strings.Join(f.ResultTypes, ", "), strings.Join(f.Matchers, ",\n      "))
			b.line("  ));\n}")
			files["src/funcs/"+f.Module+".ts"] = []byte(b.String())
		}
	}
}

func (s service) tsService(ops routes, lazy bool, extra additions) []byte {
	var b source
	b.WriteString(sdkclient.TSHeader)
	preamble := s.Preamble
	if lazy {
		for _, child := range s.Children {
			preamble = strings.ReplaceAll(preamble, "./"+child.Module+".js", "./"+child.Module+".lazy.js")
		}
	}
	ext, extended := extra[s.Module]
	if extended {
		b.line(`import { additional } from "../lib/additions.js";`)
		b.line(`import type { AdditionalClient } from "../additional/client.js";`)
	}
	b.line("%s\n", preamble)
	b.line("export class %s extends ClientSDK {", s.Name)
	if extended {
		value, typ := "additional(this)", "AdditionalClient"
		for _, name := range ext.Path {
			value += "." + name
			typ += "[" + literal(name) + "]"
		}
		for _, name := range ext.Children {
			b.line("  get %s() { return %s.%s; }", name, value, name)
		}
		for _, name := range ext.Methods {
			b.line("  %s(...args: Parameters<%s[%s]>) {", name, typ, literal(name))
			b.line("    return %s.%s(...args);\n  }", value, name)
		}
	}
	for _, child := range s.Children {
		b.line("  private _%s?: %s;", child.Name, child.Class)
		b.line("  get %s(): %s {", child.Name, child.Class)
		b.line("    return this._%s ??= new %s(this._options);\n  }", child.Name, child.Class)
	}
	for _, m := range s.Methods {
		op := ops[m.key()]
		doc := strings.ReplaceAll(strings.Join(strings.Fields(cmp.Or(op.Summary, op.ID)), " "), "*/", "* /")
		if op.Deprecated {
			doc = "@deprecated " + doc
		}
		b.line("\n  /** %s */", doc)
		b.line("  async %s(%s): %s {", m.Name, m.Parameters, m.Returns)
		fn := m.TS.Module
		if lazy {
			b.line("    const { %s } = await import(%s);", fn, literal("../funcs/"+fn+".js"))
		}
		b.line("    return unwrapAsync(%s(%s));", fn, strings.Join(m.Arguments, ", "))
		b.line("  }")
	}
	b.line("}")
	return []byte(b.String())
}
