package sdkcompat

import (
	"cmp"
	_ "embed"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/dispatch.ts
var tsDispatch string

//go:embed runtime/additions.ts
var tsAdditions string

func (c *Contract) typescript(files map[string][]byte, g *symbols, model *sdkmodel.Model, o sdkclient.Options, extra additions) error {
	c.support(files, "ts", "src/", sdkclient.TSHeader)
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
	if c.Peers["@langchain/core"] != "" {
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
	var config source
	config.WriteString(sdkclient.TSHeader)
	var servers []string
	for _, s := range model.Servers {
		servers = append(servers, s.URL)
	}
	if len(servers) == 0 {
		servers = []string{""}
	}
	config.line("export const ServerList = %s as const;", literal(servers))
	config.line("export const SDK_METADATA = %s as const;", literal(record{"language": "typescript", "openapiDocVersion": model.Version, "sdkVersion": o.Version, "genVersion": c.GeneratorVersion, "userAgent": cmp.Or(o.UserAgent, c.UserAgent)}))
	config.Write(files["src/lib/config.ts"])
	files["src/lib/config.ts"] = []byte(config.String())
	calls := map[string]tsCall{}
	for _, s := range c.Services {
		for _, m := range s.Methods {
			call, err := g.tsCall(m)
			if err != nil {
				return err
			}
			calls[m.key()] = call
			files["src/funcs/"+m.TS.Module+".ts"] = c.tsFunction(m, call, g.Ops[m.key()], o)
		}
		for _, lazy := range []bool{false, true} {
			suffix := ""
			if lazy {
				suffix = ".lazy"
			}
			files["src/sdk/"+s.Module+suffix+".ts"] = s.tsService(g.Ops, calls, lazy, extra)
		}
	}
	return nil
}

func (s service) tsService(ops routes, calls map[string]tsCall, lazy bool, extra additions) []byte {
	var b source
	b.WriteString(sdkclient.TSHeader)
	if len(s.Methods) == 0 {
		b.line(`import { ClientSDK } from "../lib/sdks.js";`)
	} else {
		var signatures []string
		for _, method := range s.Methods {
			call := calls[method.key()]
			signatures = append(signatures, call.params, call.result)
		}
		tsModelImports(&b, strings.Join(signatures, " "))
		b.line(`import { ClientSDK, type RequestOptions } from "../lib/sdks.js";`)
		b.line(`import { unwrapAsync } from "../types/fp.js";`)
	}
	suffix := ""
	if lazy {
		suffix = ".lazy"
	}
	for _, child := range s.Children {
		b.line(`import { %s } from "./%s%s.js";`, child.Class, child.Module, suffix)
	}
	for _, m := range s.Methods {
		fn := m.TS
		if lazy {
			fn.acceptEnum(&b)
			continue
		}
		imports := fn.Module
		if fn.Override != "" {
			imports += ", " + fn.Override
			b.line(`export { %s } from "../funcs/%s.js";`, fn.Override, fn.Module)
		}
		b.line(`import { %s } from "../funcs/%s.js";`, imports, fn.Module)
	}
	ext, extended := extra[s.Module]
	if extended {
		b.line(`import { additional } from "../lib/additions.js";`)

		if len(ext.Methods) > 0 {
			b.line(`import type { AdditionalClient } from "../additional/client.js";`)
		}
	}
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
		call := calls[m.key()]
		b.line("  async %s(%s): Promise<%s> {", m.Name, call.params, call.result)
		fn := m.TS.Module
		if lazy {
			b.line("    const { %s } = await import(%s);", fn, literal("../funcs/"+fn+".js"))
		}
		b.line("    return unwrapAsync(%s(%s));", fn, strings.Join(append(append([]string{"this"}, m.Arguments...), "options"), ", "))
		b.line("  }")
	}
	b.line("}")
	return []byte(b.String())
}
