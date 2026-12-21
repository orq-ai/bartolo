package sdkcompat

import (
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// The original TS package enforces types and integer checks, while allowing
// sample identifiers that don't match the schema's pattern. Users can opt into
// enforcing the tighter OpenAPI constraints after migrating.
func (m *tsFile) checks(t *sdkmodel.Type) string {
	if m.strict {
		return sdkclient.ZodChecks(t)
	}
	if t.Kind == sdkmodel.KindInteger {
		return ".int()"
	}
	return ""
}

func schemaSuffix(out bool) string {
	if out {
		return "$outboundSchema"
	}
	return "$inboundSchema"
}

func (m *tsFile) validator(r sdkmodel.Ref, id string, out bool) string {
	t := r.Type
	var z string
	switch {
	case t.Kind == sdkmodel.KindArray:
		z = "z.array(" + m.validator(t.Elem, id, out) + ")" + m.checks(t)
	case t.Kind == sdkmodel.KindMap:
		z = "z.record(" + m.validator(t.Elem, id, out) + ")"
	case t.Kind == sdkmodel.KindString && t.Format == "binary":
		z = "v.blob"
		if id != "" {
			z = "z.union([" + m.symbol(id, schemaSuffix(out)) + ", v.blob])"
		}
	case id != "" && t.Declared():
		z = m.symbol(id, schemaSuffix(out))
	case t.Kind == sdkmodel.KindObject:
		if d := m.resolve(t, out); d != nil {
			z = m.symbol(d.id(), schemaSuffix(out))
		} else {
			z = "z.record(z.unknown())"
		}
	case t.Kind == sdkmodel.KindUnion:
		if d := m.resolve(t, out); d != nil {
			z = m.symbol(d.id(), schemaSuffix(out))
		} else {
			z = m.choices(t, nil, out)
		}
	case t.Kind == sdkmodel.KindEnum:
		if len(t.Values) == 1 {
			z = "z.literal(" + literal(t.Values[0]) + ")"
		} else {
			z = "v.values(" + literal(t.Values) + ")"
		}
	case t.Kind == sdkmodel.KindString:
		z = "z.string()" + m.checks(t)
		if t.Format == "date-time" {
			if out {
				z = "v.toDateString"
			} else {
				z = "v.fromDateString"
			}
		}
	case t.Kind == sdkmodel.KindNumber || t.Kind == sdkmodel.KindInteger:
		z = "z.number()" + m.checks(t)
	case t.Kind == sdkmodel.KindBoolean:
		z = "z.boolean()"
	default:
		z = "z.any()"
	}
	if r.Nullable {
		z += ".nullable()"
	}
	return z
}

func (m *tsFile) choices(t *sdkmodel.Type, d *projection, out bool) string {
	refs := flattened(t)
	var choices []string
	for _, a := range alternatives(t, d) {
		choices = append(choices, m.validator(refs[a.Index], a.Ref, out))
	}
	return "v.union([" + strings.Join(choices, ", ") + "])"
}

// A default beside a component reference stays server-side in the
// published clients. A strict client applies all declared defaults.
func componentSchema(origin string) bool {
	return strings.HasPrefix(origin, "#/components/schemas/") && strings.Count(origin, "/") == 3
}

func (m *tsFile) hasDefault(f *sdkmodel.Field) bool {
	origin := f.Type.Type.Origin
	component := componentSchema(origin)
	return primitiveDefault(f) && (!component || m.strict)
}

func (m *tsFile) object(d *projection, t *sdkmodel.Type, out bool) string {
	var fields []string
	for _, f := range t.Fields {
		if omit(d, f) {
			continue
		}
		z := m.validator(f.Type, d.Fields[f.Name].Ref, out)
		if !m.strict && strings.HasPrefix(t.Origin, "req:") && f.Type.Type.Kind == sdkmodel.KindString && f.Type.Type.Constraints.Pattern != "" {
			// The published client enforces patterns on parameters only.
			z += ".refine(value => value === null || new RegExp(" + literal(f.Type.Type.Constraints.Pattern) + ").test(String(value)))"
		}
		if !out && f.Name == "data" && strings.HasSuffix(t.Origin, "/content/text~1event-stream/schema") && f.Type.Type.Kind == sdkmodel.KindUnion {
			z = "v.eventData.pipe(" + z + ")"
		}
		// A discriminator is required even if its literal carries a default.
		if f.Name != m.discriminators[t] {
			if m.hasDefault(f) {
				z += ".default(" + literal(f.Default) + ")"
			} else if !f.Required {
				z += ".optional()"
			}
		}
		fields = append(fields, "["+literal(fieldName(d, f))+", "+literal(m.wireKey(t, f))+", "+z+"]")
	}
	extra := "undefined"
	if t.Additional != nil {
		extra = m.validator(*t.Additional, "", out)
	}
	entries := "[]"
	if len(fields) != 0 {
		entries = "[\n    " + strings.Join(fields, ",\n    ") + "\n  ]"
	}
	return "v.object(" + literal(out) + ", " + entries + ", " + extra + ", " + literal(m.strict && t.Closed && d.Role != "error") + ")"
}

func (m *tsFile) schemaBody(d *projection, t *sdkmodel.Type, out bool) string {
	switch d.Role {
	case "alias":
		return m.symbol(d.Target, schemaSuffix(out))
	case "file":
		return "v.upload"
	case "error":
		return "v.failure(" + m.object(m.names[d.Target], t, false) + ", " + d.Name + ")"
	case "headers":
		return "v.headers(" + m.symbol(d.Target, schemaSuffix(false)) + ")"
	case "media":
		var parts []string
		for _, a := range d.Cases {
			switch a.Tag {
			case "EventStream":
				parts = append(parts, "v.stream("+m.symbol(a.Ref, schemaSuffix(false))+")")
			case "ReadableStream":
				parts = append(parts, "z.instanceof(ReadableStream)")
			default:
				parts = append(parts, m.symbol(a.Ref, schemaSuffix(false)))
			}
		}
		return "v.union([" + strings.Join(parts, ", ") + "])"
	}
	if t.Kind == sdkmodel.KindUnion {
		return m.choices(t, d, out)
	}
	return m.object(d, t, out)
}

func (m *tsFile) schemas(d *projection, t *sdkmodel.Type) {
	if !d.In && !d.Out {
		return
	}
	m.use("../../lib/schemas", "z")
	for _, out := range []bool{false, true} {
		if out && !d.Out || !out && !d.In {
			continue
		}
		symbol := d.Name + schemaSuffix(out)
		m.line("/** @internal */")
		if d.Role == "" && t.Kind == sdkmodel.KindEnum {
			m.line("export const %s = z.nativeEnum(%s);", symbol, d.Name)
			continue
		}
		m.use("../../lib/schemas", "v")
		output, input := d.Name, "unknown"
		if out {
			output, input = d.Name+"$Outbound", d.Name
		}
		m.line("export const %s: z.ZodType<%s, z.ZodTypeDef, %s> = v.codec(() =>", symbol, output, input)
		m.line("  %s);", m.schemaBody(d, t, out))
	}
	to, from := d.To, d.From
	// Newly discovered types and directions have no historical helper name.
	if d.Role == "" && t.Kind != sdkmodel.KindEnum {
		if d.Out && to == "" {
			to = tsName(d.Name) + "ToJSON"
		}
		if d.In && from == "" {
			from = tsName(d.Name) + "FromJSON"
		}
	}
	if to != "" {
		m.line("export function %s(value: %s): string { return JSON.stringify(%s$outboundSchema.parse(value)); }", to, d.Name, d.Name)
	}
	if from != "" {
		m.line("export function %s(jsonString: string) { return v.read(%s$inboundSchema, jsonString); }", from, d.Name)
	}
}
