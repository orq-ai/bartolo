package sdkclient

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/client.ts
var tsRuntime string

//go:embed runtime/validation.ts
var tsValidation string

// PackageJSON produces an editable manifest on the first generation.
func PackageJSON(pkg map[string]any) []byte {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(pkg); err != nil {
		panic(err)
	}
	return out.Bytes()
}

func (g *generator) typescript() map[string][]byte {
	pkg := map[string]any{
		"name": g.Package, "version": g.Version, "main": "./dist/index.js", "types": "./dist/index.d.ts",
		"files":           []string{"dist"},
		"exports":         map[string]string{".": "./dist/index.js", "./models": "./dist/models.js", "./models.js": "./dist/models.js"},
		"scripts":         map[string]string{"build": "tsc -p tsconfig.json"},
		"devDependencies": map[string]string{"typescript": "^5.9.3"},
	}
	files := map[string][]byte{
		"package.json": PackageJSON(pkg),
		"tsconfig.json": []byte(`{
  "compilerOptions": {
    "target": "ES2022", "module": "Node16", "moduleResolution": "Node16",
    "lib": ["ES2022", "DOM", "DOM.Iterable"], "strict": true, "declaration": true,
    "skipLibCheck": true, "outDir": "dist", "rootDir": "src"
  },
  "include": ["src"]
}
`),
		"src/index.ts": []byte(TSHeader + `export * from "./client.js";
export * from "./models.js";
export { APIError, SDKValidationError, type ClientOptions, type RequestOptions } from "./runtime.js";
`),
		"src/runtime.ts":    []byte(TSHeader + tsRuntime),
		"src/validation.ts": []byte(TSHeader + tsValidation),
	}
	var models, client source
	models.WriteString(TSHeader)
	// APIs returning only primitives still need an importable module.
	models.line("export {};")
	client.WriteString(TSHeader)
	client.line(`import type * as models from "./models.js";`)
	client.line(`import { Runtime, type ClientOptions, type RequestOptions, type Codecs } from "./runtime.js";`)
	codecs := map[string]any{}
	for _, t := range g.model.Types {
		g.tsDeclaration(&models, t, codecs)
	}
	// A string literal avoids both huge inferred structural types and JS's
	// special interpretation of the "__proto__" property in object literals.
	client.line("\nconst codecs: Codecs = JSON.parse(%s);", literal(literal(codecs)))
	for _, s := range g.services {
		g.tsService(&client, s)
	}
	files["src/models.ts"] = []byte(models.String())
	files["src/client.ts"] = []byte(client.String())
	return files
}

func (g *generator) tsRef(r sdkmodel.Ref, prefix string) string {
	name := "unknown"
	if t := r.Type; t != nil {
		switch {
		case t.Declared():
			name = prefix + g.types[t]
		case t.Kind == sdkmodel.KindArray:
			name = "Array<" + g.tsRef(t.Elem, prefix) + ">"
		case t.Kind == sdkmodel.KindMap:
			name = "{ [key: string]: " + g.tsRef(t.Elem, prefix) + " }"
		case t.Kind == sdkmodel.KindInteger:
			name = "number"
		case t.Kind == sdkmodel.KindString && t.Format == "binary":
			name = "Blob"
		case t.Kind == sdkmodel.KindNumber || t.Kind == sdkmodel.KindString || t.Kind == sdkmodel.KindBoolean:
			name = string(t.Kind)
		}
	}
	if r.Nullable {
		name += " | null"
	}
	return name
}

func optional(required bool) string {
	if required {
		return ""
	}
	return "?"
}

func (g *generator) tsDeclaration(b *source, t *sdkmodel.Type, codecs map[string]any) {
	name := g.types[t]
	if t.Deprecated {
		b.line("/** @deprecated */")
	}
	switch t.Kind {
	case sdkmodel.KindObject:
		b.line("export interface %s {", name)
		fields := make([]fieldRule, 0, len(t.Fields))
		for _, f := range t.Fields {
			prefix := ""
			if f.ReadOnly {
				prefix = "readonly "
			}
			b.line("  %s%s%s: %s;", prefix, g.fields[f], optional(f.Required && !f.ReadOnly), g.tsRef(f.Type, ""))
			fields = append(fields, fieldRule{
				Name: g.fields[f], Wire: f.Name, Type: g.codec(f.Type), Required: f.Required,
				ReadOnly: f.ReadOnly, WriteOnly: f.WriteOnly,
			})
		}
		if t.Additional != nil {
			b.line("  [key: string]: unknown;")
		}
		b.line("}\n")
		obj := map[string]any{"fields": fields, "closed": t.Closed}
		if t.Additional != nil {
			obj["extra"] = g.codec(*t.Additional)
		}
		codecs[name] = obj
	case sdkmodel.KindUnion:
		var types []string
		var variants []*rule
		tags := map[string]*rule{}
		for _, v := range t.Variants {
			types = append(types, g.tsRef(v.Type, ""))
			ref := g.codec(v.Type)
			variants = append(variants, ref)
			for _, tag := range v.Tags {
				tags[tag] = ref
			}
		}
		union := map[string]any{"variants": variants}
		if t.Discriminator != nil {
			union["property"] = t.Discriminator.Property
			union["tags"] = tags
		}
		codecs[name] = union
		b.line("export type %s = %s;\n", name, tsUnion(types))
	case sdkmodel.KindEnum:
		codecs[name] = map[string]any{"enum": t.Values}
		var values []string
		for _, v := range t.Values {
			values = append(values, literal(v))
		}
		b.line("export type %s = %s;\n", name, tsUnion(values))
	case sdkmodel.KindArray, sdkmodel.KindMap:
		wrapper, end := "Array<", ">"
		if t.Kind == sdkmodel.KindMap {
			wrapper, end = "{ [key: string]: ", " }"
		}
		b.line("export type %s = %s%s%s;\n", name, wrapper, g.tsRef(t.Elem, ""), end)
		codecs[name] = map[string]any{"collection": g.inlineRule(t)}
	}
}

func tsUnion(types []string) string {
	if len(types) == 0 {
		return "unknown"
	}
	return strings.Join(slices.Compact(types), " | ")
}

func (g *generator) tsService(b *source, s *service) {
	b.line("\nexport class %s {", s.class)
	for _, child := range s.children {
		b.line("  readonly %s: %s;", child.name, child.class)
	}
	if s.path == "" {
		b.line("  private readonly runtime: Runtime;")
		b.line("  constructor(options: ClientOptions = {}) {")
		b.line("    this.runtime = new Runtime(options, codecs, { serverURL: %s, userAgent: %s, timeoutMs: %d, retries: %d });", literal(g.server()), literal(g.UserAgent), g.TimeoutMS, g.Retries)
	} else {
		b.line("  constructor(private readonly runtime: Runtime) {")
	}
	for _, child := range s.children {
		b.line("    this.%s = new %s(this.runtime);", child.name, child.class)
	}
	b.line("  }")
	for _, m := range s.methods {
		doc := summary(m.op)
		if m.op.Deprecated {
			doc = "@deprecated " + doc
		}
		b.line("\n  /** %s */", doc)
		arg, value := "", "{}"
		if len(m.params) > 0 || m.body != nil {
			var fields []string
			for _, v := range m.params {
				fields = append(fields, v.name+optional(v.p.Required)+": "+g.tsRef(v.p.Type, "models."))
			}
			if m.body != nil {
				fields = append(fields, m.bodyName+optional(m.op.Body.Required)+": "+g.tsContent(m.body, true))
			}
			arg = "request: { " + strings.Join(fields, "; ") + " }"
			if !m.required() {
				arg += " = {}"
			}
			arg += ", "
			value = "request"
		}
		var returns []string
		for _, status := range slices.Sorted(maps.Keys(m.results)) {
			returns = append(returns, g.tsContent(m.results[status], false))
		}
		if len(returns) == 0 {
			returns = []string{"void"}
		}
		b.line("  %s(%soptions: RequestOptions = {}): Promise<%s> {", m.name, arg, tsUnion(returns))
		b.line("    return this.runtime.call(%s, %s, options);", literal(g.wire(m)), value)
		b.line("  }")
		if m.page != nil {
			g.tsPagination(b, m, arg, tsUnion(returns))
		}
	}
	b.line("}")
}

func (g *generator) tsContent(c *sdkmodel.Content, input bool) string {
	if c == nil {
		return "void"
	}
	switch c.Encoding {
	case sdkmodel.EncodingBinary, sdkmodel.EncodingOther:
		if input {
			return "Blob"
		}
		return "Uint8Array"
	case sdkmodel.EncodingText:
		return "string"
	}
	typ := g.tsRef(c.Type, "models.")
	if streaming(c) {
		typ = "AsyncIterable<" + typ + ">"
	}
	return typ
}
