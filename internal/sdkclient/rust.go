package sdkclient

import (
	"embed"
	"fmt"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/rust/*.rs runtime/rust/Cargo.toml.tmpl
var rustRuntime embed.FS

func (g *generator) rust() map[string][]byte {
	read := func(name string) string {
		data, err := rustRuntime.ReadFile("runtime/rust/" + name)
		if err != nil {
			panic(err) // The templates are embedded at build time.
		}
		return string(data)
	}
	manifest := strings.NewReplacer("__CRATE__", g.Package, "__VERSION__", g.Version)
	const dir = "src/generated/"
	files := map[string][]byte{
		"Cargo.toml":        []byte(manifest.Replace(read("Cargo.toml.tmpl"))),
		"src/lib.rs":        []byte("mod generated;\n\npub use generated::*;\n"),
		dir + "schema.json": g.schema(),
	}
	for _, name := range []string{"mod.rs", "schema.rs", "runtime.rs", "stream.rs"} {
		files[dir+name] = []byte(TSHeader + read(name))
	}
	var models, client source
	models.WriteString(TSHeader)
	models.line("#[allow(unused_imports)]\nuse super::schema::{self, Nullable, Presence};")
	models.line("#[allow(unused_imports)]\nuse serde::{Deserialize, Serialize};")
	models.line("#[allow(unused_imports)]\nuse serde_json::Value;")
	for _, t := range g.model.Types {
		g.rustModel(&models, t)
	}
	g.rustClient(&client)
	files[dir+"models.rs"] = []byte(models.String())
	files[dir+"client.rs"] = []byte(client.String())
	return files
}

func rustString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < ' ' || r == '\u007f' || r == '\u2028' || r == '\u2029':
			fmt.Fprintf(&b, `\u{%x}`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func (g *generator) rustType(t *sdkmodel.Type) string {
	if name := g.types[t]; name != "" {
		return name
	}
	if t == nil {
		return "Value"
	}
	switch t.Kind {
	case sdkmodel.KindInteger:
		switch t.Format {
		case "int32":
			return "i32"
		case "uint32":
			return "u32"
		case "uint64":
			return "u64"
		default:
			return "i64"
		}
	case sdkmodel.KindNumber:
		return "f64"
	case sdkmodel.KindBoolean:
		return "bool"
	case sdkmodel.KindString:
		if t.Format == "binary" {
			return "Vec<u8>"
		}
		return "String"
	case sdkmodel.KindArray, sdkmodel.KindMap:
		return g.rustCollection(t)
	default:
		return "Value"
	}
}

func (g *generator) rustCollection(t *sdkmodel.Type) string {
	item := g.rustRef(t.Elem)
	if t.Kind == sdkmodel.KindArray {
		return "Vec<" + item + ">"
	}
	return "std::collections::BTreeMap<String, " + item + ">"
}

func (g *generator) rustRef(r sdkmodel.Ref) string {
	s := g.rustType(r.Type)
	if r.Nullable {
		return "Nullable<" + s + ">"
	}
	return s
}

// Containers already provide indirection, as do boxed union alternatives.
// Only a cycle of by-value object fields needs another allocation.
func reachesObject(t, target *sdkmodel.Type, seen map[*sdkmodel.Type]bool) bool {
	if t == target {
		return true
	}
	if t == nil || t.Kind != sdkmodel.KindObject || seen[t] {
		return false
	}
	seen[t] = true
	for _, f := range t.Fields {
		if reachesObject(f.Type.Type, target, seen) {
			return true
		}
	}
	return false
}

func (g *generator) rustModel(b *source, t *sdkmodel.Type) {
	name := g.types[t]
	b.line("")
	switch t.Kind {
	case sdkmodel.KindObject:
		fields := make([]rustField, 0, len(t.Fields))
		for _, f := range t.Fields {
			required := f.Required && !(f.ReadOnly && t.Input) && !(f.WriteOnly && t.Output)
			field := rustField{
				name: g.fields[f], wire: f.Name, ty: g.rustType(f.Type.Type),
				required: required, nullable: f.Type.Nullable,
			}
			if reachesObject(f.Type.Type, t, map[*sdkmodel.Type]bool{}) {
				field.ty = "Box<" + field.ty + ">"
			}
			fields = append(fields, field)
		}
		obj := rustStruct{name: name, fields: fields, closed: t.Closed}
		if t.Additional != nil {
			obj.extra = g.rustRef(*t.Additional)
		}
		obj.render(b)
	case sdkmodel.KindEnum:
		g.rustEnum(b, t)
	case sdkmodel.KindUnion:
		if scalar := t.SharedScalar(); scalar != nil {
			b.line("pub type %s = %s;", name, g.rustType(scalar))
		} else {
			g.rustUnion(b, t)
		}
	case sdkmodel.KindMap, sdkmodel.KindArray:
		b.line("#[derive(Clone, Debug, Default, Serialize, Deserialize)]")
		b.line("#[serde(transparent)]\npub struct %s(pub %s);", name, g.rustCollection(t))
	}
}

type rustField struct {
	name, wire, ty     string
	required, nullable bool
}

func (f rustField) typ() string {
	switch {
	case !f.required && f.nullable:
		return "Presence<" + f.ty + ">"
	case f.nullable:
		return "Nullable<" + f.ty + ">"
	case !f.required:
		return "Option<" + f.ty + ">"
	default:
		return f.ty
	}
}

func (f rustField) argument() (string, string) {
	if f.nullable {
		return f.typ(), f.name
	}
	if f.ty == "String" {
		return "impl Into<String>", f.name + ".into()"
	}
	return f.ty, f.name
}

type rustStruct struct {
	name, extra string
	fields      []rustField
	closed      bool
}

func (obj rustStruct) render(b *source) {
	var args, body []string
	var setters source
	for _, f := range obj.fields {
		ty, val := f.argument()
		if f.required {
			args = append(args, f.name+": "+ty)
			if val == f.name {
				body = append(body, f.name)
			} else {
				body = append(body, f.name+": "+val)
			}
			continue
		}
		body = append(body, f.name+": Default::default()")
		if !f.nullable {
			val = "Some(" + val + ")"
		}
		setters.line("")
		setters.line("    pub fn %s(mut self, %s: %s) -> Self {", f.name, f.name, ty)
		setters.line("        self.%s = %s;", f.name, val)
		setters.line("        self\n    }")
	}
	derive := "Clone, Debug, Serialize, Deserialize"
	if len(args) == 0 {
		derive += ", Default"
	}
	b.line("#[derive(%s)]", derive)
	if obj.closed {
		b.line("#[serde(deny_unknown_fields)]")
	}
	b.line("pub struct %s {", obj.name)
	for _, f := range obj.fields {
		var attrs []string
		if f.wire != f.name {
			attrs = append(attrs, "rename = "+rustString(f.wire))
		}
		switch {
		case f.required && f.nullable:
			attrs = append(attrs, `deserialize_with = "schema::required_nullable"`)
		case !f.required && f.nullable:
			attrs = append(attrs, `default, skip_serializing_if = "Presence::is_missing"`)
		case !f.required:
			attrs = append(attrs, `default, skip_serializing_if = "Option::is_none"`)
		}
		if len(attrs) > 0 {
			b.line("    #[serde(%s)]", strings.Join(attrs, ", "))
		}
		b.line("    pub %s: %s,", f.name, f.typ())
	}
	if obj.extra != "" {
		b.line("    #[serde(flatten, default)]")
		b.line("    pub additional_properties: std::collections::BTreeMap<String, %s>,", obj.extra)
		body = append(body, "additional_properties: Default::default()")
	}
	b.line("}\n\nimpl %s {", obj.name)
	if len(args) > 7 {
		b.line("    #[allow(clippy::too_many_arguments)]")
	}
	b.line("    pub fn new(%s) -> Self {", strings.Join(args, ", "))
	b.line("        Self {")
	for _, f := range body {
		b.line("            %s,", f)
	}
	b.line("        }\n    }")
	b.WriteString(setters.String())
	b.line("}")
}

func (g *generator) rustEnum(b *source, t *sdkmodel.Type) {
	name := g.types[t]
	b.line("#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]")
	b.line(`#[serde(from = "Value", into = "Value")]`)
	b.line("pub enum %s {", name)
	taken := reserve("Self Unknown")
	members := make([]string, len(t.Values))
	for i, v := range t.Values {
		members[i] = taken.claim(nativeType(fmt.Sprint(v)))
		b.line("    %s,", members[i])
	}
	b.line("    Unknown(Value),\n}")
	b.line("\nimpl From<Value> for %s {", name)
	b.line("    fn from(value: Value) -> Self {")
	b.line("        let values = &schema::types()[%s][\"enum\"];", rustString(name))
	for i, member := range members {
		b.line("        if value == values[%d] { return Self::%s; }", i, member)
	}
	b.line("        Self::Unknown(value)\n    }\n}")
	b.line("\nimpl From<%s> for Value {", name)
	b.line("    fn from(item: %s) -> Self {", name)
	b.line("        let values = &schema::types()[%s][\"enum\"];", rustString(name))
	b.line("        match item {")
	for i, member := range members {
		b.line("            %s::%s => values[%d].clone(),", name, member, i)
	}
	b.line("            %s::Unknown(raw) => raw,\n        }\n    }\n}", name)
}

func (g *generator) rustUnion(b *source, t *sdkmodel.Type) {
	name := g.types[t]
	if t.Discriminator != nil {
		b.line("#[derive(Clone, Debug, Deserialize)]")
	} else {
		b.line("#[derive(Clone, Debug, Serialize, Deserialize)]")
	}
	b.line(`#[serde(untagged, from = "Value")]`)
	b.line("pub enum %s {", name)
	taken := reserve("Self Unknown")
	members := make([]string, len(t.Variants))
	for i, v := range t.Variants {
		ty := g.rustRef(v.Type)
		base := g.types[v.Type.Type]
		if base == "" {
			base = nativeType(string(v.Type.Type.Kind))
		} else {
			ty = "Box<" + ty + ">"
		}
		members[i] = taken.claim(base)
		b.line("    %s(%s),", members[i], ty)
	}
	b.line("    Unknown(Value),\n}")
	if t.Discriminator != nil {
		b.line("\nimpl Serialize for %s {", name)
		b.line("    fn serialize<S: serde::Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {")
		b.line("        match self {")
		for i, member := range members {
			b.line("            Self::%s(v) => schema::serialize_variant(%s, %d, v, serializer),", member, rustString(name), i)
		}
		b.line("            Self::Unknown(v) => v.serialize(serializer),\n        }\n    }\n}")
	}
	b.line("\nimpl From<Value> for %s {", name)
	b.line("    fn from(value: Value) -> Self {")
	b.line("        let selected = schema::variant(%s, &value);", rustString(name))
	b.line("        let decoded = match selected {")
	for i, member := range members {
		b.line("            Some(%d) => serde_json::from_value(value.clone()).ok().map(Self::%s),", i, member)
	}
	b.line("            _ => None,\n        };")
	b.line("        decoded.unwrap_or(Self::Unknown(value))\n    }\n}")
}
