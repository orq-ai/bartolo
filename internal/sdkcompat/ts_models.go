package sdkcompat

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

type tsFile struct {
	*symbols
	area, file string
	imports    map[string]map[string]bool
	source
}

func (g *symbols) typescriptModels(files map[string][]byte, c *Contract) error {
	modules := map[string]*tsFile{}
	for _, d := range g.models {
		name := d.Area + "/" + d.File
		if modules[name] == nil {
			modules[name] = &tsFile{symbols: g, area: d.Area, file: d.File, imports: map[string]map[string]bool{}}
		}
		if d.Role == "runtime" {
			continue
		}
		if err := modules[name].declare(d); err != nil {
			return fmt.Errorf("model %s: %w", d.id(), err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(modules)) {
		m := modules[name]
		index := "src/models/" + m.area + "/index.ts"
		if files[index] == nil {
			files[index] = []byte(sdkclient.TSHeader)
		}
		files[index] = append(files[index], []byte("export * from \"./"+m.file+".js\";\n")...)
		if m.Len() == 0 {
			continue
		}
		var b source
		b.WriteString(sdkclient.TSHeader)
		for _, from := range slices.Sorted(maps.Keys(m.imports)) {
			symbols := slices.Sorted(maps.Keys(m.imports[from]))
			if strings.HasPrefix(symbols[0], "*") {
				b.line("import %s from %s;", symbols[0], literal(from+".js"))
			} else {
				b.line("import { %s } from %s;", strings.Join(symbols, ", "), literal(from+".js"))
			}
		}
		b.WriteString(m.String())
		files["src/models/"+name+".ts"] = []byte(b.String())
	}
	return nil
}

func (m *tsFile) use(from, name string) string {
	if m.imports[from] == nil {
		m.imports[from] = map[string]bool{}
	}
	m.imports[from][name] = true
	return name
}

func (m *tsFile) symbol(id, suffix string) string {
	d := m.names[id]
	if d == nil {
		return "unknown"
	}
	name := d.Name + suffix
	if d.Area != m.area {
		m.use("../"+d.Area+"/index", "* as "+d.Area)
		return d.Area + "." + name
	}
	if d.File != m.file {
		m.use("./"+d.File, name)
	}
	return name
}

func (m *tsFile) typeName(id string, wire bool) string {
	suffix := ""
	if d := m.names[id]; d != nil && wire && d.Wire {
		suffix = "$Outbound"
	}
	return m.symbol(id, suffix)
}

func (g *symbols) resolve(t *sdkmodel.Type, out bool) *projection {
	var first *projection
	for _, d := range g.byOrigin[t.Origin] {
		if d.Role != "" {
			continue
		}
		if out && d.Out || !out && d.In {
			return d
		}
		if first == nil {
			first = d
		}
	}
	return first
}

func (m *tsFile) ref(r sdkmodel.Ref, id string, wire bool) string {
	t := r.Type
	var value string
	switch {
	case t.Kind == sdkmodel.KindArray:
		value = "Array<" + m.ref(t.Elem, id, wire) + ">"
	case t.Kind == sdkmodel.KindMap:
		value = "{ [k: string]: " + m.ref(t.Elem, id, wire) + " }"
	case t.Kind == sdkmodel.KindString && t.Format == "binary":
		value = "Blob"
		if id != "" {
			value = m.typeName(id, wire) + " | Blob"
		}
	case wire && t.Kind == sdkmodel.KindEnum && id != "":
		value = string(t.Base)
		if value == "integer" {
			value = "number"
		}
	case id != "" && t.Declared():
		value = m.typeName(id, wire)
	case t.Kind == sdkmodel.KindEnum:
		value = tsValues(t.Values)
	case t.Kind == sdkmodel.KindUnion:
		value = m.union(t, m.resolve(t, wire), wire)
	case t.Kind == sdkmodel.KindObject:
		if d := m.resolve(t, wire); d != nil {
			value = m.typeName(d.id(), wire)
		} else {
			value = "Record<string, unknown>"
		}
	case t.Kind == sdkmodel.KindInteger:
		value = "number"
	case t.Kind == sdkmodel.KindString && t.Format == "date-time" && !wire:
		value = "Date"
	default:
		value = string(t.Kind)
	}
	if r.Nullable {
		value += " | null"
	}
	return value
}

func tsValues(values []any) string {
	var parts []string
	for _, v := range values {
		parts = append(parts, literal(v))
	}
	return strings.Join(parts, " | ")
}

// Preserve the published branch order. New variants follow the OpenAPI order.
func alternatives(t *sdkmodel.Type, d *projection) []alternative {
	var choices []alternative
	refs := flattened(t)
	used := make([]bool, len(refs))
	if d != nil {
		for _, a := range d.Cases {
			if a.Index >= 0 && a.Index < len(refs) && !used[a.Index] {
				choices = append(choices, a)
				used[a.Index] = true
			}
		}
	}
	for i, ok := range used {
		if !ok && (t.Discriminator == nil || t.Discriminator.Inferred || i >= len(t.Variants) || len(t.Variants[i].Tags) > 0) {
			choices = append(choices, alternative{Index: i})
		}
	}
	return choices
}

func (m *tsFile) union(t *sdkmodel.Type, d *projection, wire bool) string {
	refs := flattened(t)
	var parts []string
	for _, a := range alternatives(t, d) {
		r := refs[a.Index]
		part := m.ref(r, a.Ref, wire)
		if a.Tag != "" {
			for _, f := range r.Type.Fields {
				if f.Name == a.Tag {
					part = "(" + part + " & { " + tsKey(a.Tag) + ": " + tsValues(f.Type.Type.Values) + "; })"
					break
				}
			}
		}
		if d != nil || !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " | ")
}

func tsKey(key string) string {
	if moduleName.MatchString(key) {
		return key
	}
	return literal(key)
}

func tsName(key string) string {
	parts := sdkclient.Words(key)
	if len(parts) == 0 {
		return key
	}
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return strings.Join(parts, "")
}

// Words are ASCII. Preserve a value that contains only punctuation or
// non-ASCII characters so tsKey can quote it without splitting a rune.
func tsMember(key string) string {
	name := tsName(key)
	if len(name) > 0 && name[0] >= 'a' && name[0] <= 'z' {
		return strings.ToUpper(name[:1]) + name[1:]
	}
	return name
}

func omit(d *projection, f *sdkmodel.Field) bool {
	return d.Out && !d.In && f.ReadOnly || d.In && !d.Out && f.WriteOnly
}

func primitiveDefault(f *sdkmodel.Field) bool {
	if f.Default == nil {
		return false
	}
	switch f.Type.Type.Kind {
	case sdkmodel.KindString, sdkmodel.KindInteger, sdkmodel.KindNumber, sdkmodel.KindBoolean, sdkmodel.KindEnum:
		return true
	}
	return false
}

func fieldName(d *projection, f *sdkmodel.Field) string {
	if name := d.Fields[f.Name].Name; name != "" {
		return name
	}
	return tsName(cmp.Or(f.SDKName, f.Name))
}

func (m *tsFile) wireKey(t *sdkmodel.Type, f *sdkmodel.Field) string {
	if strings.HasPrefix(t.Origin, "req:") && f.SDKName != "" {
		return f.SDKName
	}
	if f.Name == "requestBody" && m.bodyKeys[t.Origin] != "" {
		return m.bodyKeys[t.Origin]
	}
	return f.Name
}

func (m *tsFile) fields(d *projection, t *sdkmodel.Type, wire, class bool) {
	for _, f := range t.Fields {
		if omit(d, f) {
			continue
		}
		name := fieldName(d, f)
		if class && name == "message" {
			continue
		}
		if wire {
			name = m.wireKey(t, f)
		}
		typ := m.ref(f.Type, d.Fields[f.Name].Ref, wire)
		opt := ""
		defaulted := (wire || d.In && !d.Out) && m.hasDefault(f)
		if f.Type.Type.Kind == sdkmodel.KindAny || !f.Required && f.Name != m.discriminators[t] && !defaulted {
			opt = "?"
			typ += " | undefined"
		}
		if class && opt == "" {
			opt = "!"
		}
		if f.Deprecated {
			m.line("  /** @deprecated */")
		}
		m.line("  %s%s: %s;", tsKey(name), opt, typ)
	}
	if t.Additional != nil && !class {
		if wire {
			m.line("  [additionalProperties: string]: unknown;")
		} else {
			m.line("  additionalProperties?: { [k: string]: %s } | undefined;", m.ref(*t.Additional, "", false))
		}
	}
}

func (m *tsFile) declaration(d *projection, t *sdkmodel.Type, wire bool) error {
	name := d.Name
	if wire {
		m.line("/** @internal */")
		name += "$Outbound"
	}
	switch d.Role {
	case "alias":
		m.line("export type %s = %s;", name, m.typeName(d.Target, wire))
	case "file":
		m.line("export type %s = { fileName: string; content: ReadableStream<Uint8Array> | Blob | ArrayBuffer | Uint8Array };", name)
	case "media":
		var parts []string
		for _, a := range d.Cases {
			switch a.Tag {
			case "EventStream":
				m.use("../../lib/event-streams", "EventStream")
				parts = append(parts, "EventStream<"+m.typeName(a.Ref, false)+">")
			case "ReadableStream":
				parts = append(parts, "ReadableStream<Uint8Array>")
			default:
				parts = append(parts, m.typeName(a.Ref, false))
			}
		}
		m.line("export type %s = %s;", name, strings.Join(parts, " | "))
	case "headers":
		m.line("export type %s = { headers: { [k: string]: Array<string> }; result: %s };", name, m.typeName(d.Target, false))
	case "error":
		parent := m.baseError
		if parent == "" {
			return fmt.Errorf("missing base error")
		}
		m.use("./"+strings.ToLower(parent), parent)
		data := m.names[d.Target]
		if data == nil || t == nil {
			return fmt.Errorf("missing error payload for %s", name)
		}
		m.line("export class %s extends %s {", name, parent)
		m.fields(data, t, false, true)
		m.line("  data$: %s;", data.Name)
		m.line("  constructor(err: %s, httpMeta: { response: Response; request: Request; body: string }) {", data.Name)
		m.line("    super(messageFor(err, httpMeta), httpMeta);")
		m.line("    Object.assign(this, err); this.data$ = err;")
		m.line("  }\n}")
		m.use("../../lib/schemas", "messageFor")
	default:
		switch t.Kind {
		case sdkmodel.KindObject:
			m.line("export type %s = {", name)
			m.fields(d, t, wire, false)
			m.line("};")
		case sdkmodel.KindUnion:
			m.line("export type %s = %s;", name, m.union(t, d, wire))
		case sdkmodel.KindEnum:
			m.use("../../types/enums", "ClosedEnum")
			m.line("export const %s = {", name)
			for _, v := range t.Values {
				key := fmt.Sprint(v)
				prop := cmp.Or(d.Members[key], tsMember(key))
				m.line("  %s: %s,", tsKey(prop), literal(v))
			}
			m.line("} as const;")
			m.line("export type %s = ClosedEnum<typeof %s>;", name, name)
		default:
			return fmt.Errorf("unexpected schema kind %s", t.Kind)
		}
	}
	return nil
}

func (m *tsFile) declare(d *projection) error {
	t := m.Keys[d.Origin]
	m.line("")
	if err := m.declaration(d, t, false); err != nil {
		return err
	}
	if d.Wire {
		if err := m.declaration(d, t, true); err != nil {
			return err
		}
	}
	m.schemas(d, t)
	return nil
}
