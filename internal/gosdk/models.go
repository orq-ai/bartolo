package gosdk

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

func (g *generator) models(s *source) error {
	for _, t := range g.model.Types {
		name := g.types[t]
		s.doc(name, cmp.Or(t.Description, t.Title), t.Deprecated)
		switch t.Kind {
		case sdkmodel.KindObject:
			if err := g.object(s, t); err != nil {
				return err
			}
		case sdkmodel.KindEnum:
			g.enum(s, t)
		case sdkmodel.KindUnion:
			g.union(s, t)
		case sdkmodel.KindArray, sdkmodel.KindMap:
			s.line("type %s %s", name, g.underlying(s, t, false))
		default:
			return fmt.Errorf("%s: unsupported declaration %s", t.Origin, t.Kind)
		}
		s.line("")
	}
	return nil
}

func (g *generator) ref(s *source, r sdkmodel.Ref, optional bool) string {
	return g.fieldType(s, r, optional, false)
}

func (g *generator) fieldType(s *source, r sdkmodel.Ref, optional, multipart bool) string {
	t := r.Type
	name := g.types[t]
	if name == "" {
		name = g.underlying(s, t, multipart)
	}
	switch {
	case r.Nullable:
		return "Nullable[" + name + "]"
	case optional && t.Kind != sdkmodel.KindArray && t.Kind != sdkmodel.KindMap && name != "any" && name != "[]byte":
		return "*" + name
	default:
		return name
	}
}

func (g *generator) underlying(s *source, t *sdkmodel.Type, multipart bool) string {
	switch t.Kind {
	case sdkmodel.KindString:
		switch t.Format {
		case "date-time":
			s.imports["time"] = true
			return "time.Time"
		case "binary":
			if multipart {
				return "File"
			}
			return "[]byte"
		case "byte":
			return "[]byte"
		}
		return "string"
	case sdkmodel.KindBoolean:
		return "bool"
	case sdkmodel.KindInteger:
		switch t.Format {
		case "int32", "int64", "uint32", "uint64":
			return t.Format
		}
		return "int"
	case sdkmodel.KindNumber:
		if t.Format == "float" {
			return "float32"
		}
		return "float64"
	case sdkmodel.KindArray:
		return "[]" + g.fieldType(s, t.Elem, false, multipart)
	case sdkmodel.KindMap:
		return "map[string]" + g.fieldType(s, t.Elem, false, multipart)
	default:
		return "any"
	}
}

// A cycle of required, by-value objects needs a pointer to have a finite
// size. Slices, nullable values and optional fields already break such cycles.
func byValuePath(t, target *sdkmodel.Type, seen map[*sdkmodel.Type]bool) bool {
	if t == target {
		return true
	}
	if t.Kind != sdkmodel.KindObject || seen[t] {
		return false
	}
	seen[t] = true
	for _, f := range t.Fields {
		if f.Required && !f.Type.Nullable && byValuePath(f.Type.Type, target, seen) {
			return true
		}
	}
	return false
}

func (g *generator) object(s *source, t *sdkmodel.Type) error {
	name := g.types[t]
	fields := scope{}
	if t.Additional != nil {
		fields["AdditionalProperties"] = true
		fields["MarshalJSON"] = true
		fields["UnmarshalJSON"] = true
	}
	keys := make([]string, 0, len(t.Fields))
	s.line("type %s struct {", name)
	for _, f := range t.Fields {
		field := fields.claim(exported(cmp.Or(f.SDKName, f.Name)))
		g.fields[f] = field
		typ := g.fieldType(s, f.Type, !f.Required, g.multipart[t])
		if f.Required && !f.Type.Nullable && byValuePath(f.Type.Type, t, map[*sdkmodel.Type]bool{}) {
			typ = "*" + typ
		}
		tag := f.Name
		if tag == "" || strings.ContainsAny(tag, ",\"\\\r\n") {
			return fmt.Errorf("%s: property %q cannot be represented by a Go JSON tag", t.Origin, tag)
		}
		if !f.Required {
			tag += ",omitzero"
		} else if tag == "-" {
			tag += ","
		}
		keys = append(keys, f.Name)
		s.doc("", f.Description, f.Deprecated)
		s.line("%s %s %s", field, typ, jsonTag(tag))
	}
	if t.Additional == nil {
		s.line("}")
		return nil
	}
	s.line("AdditionalProperties map[string]%s %s", g.ref(s, *t.Additional, false), jsonTag("-"))
	s.line("}")
	s.line("func (v %s) MarshalJSON() ([]byte,error) {", name)
	s.line("type plain %s", name)
	s.line("return encodeObject(plain(v),v.AdditionalProperties,%s)", stringSlice(keys))
	s.line("}")
	s.line("func (v *%s) UnmarshalJSON(data []byte) error {", name)
	s.line("type plain %s", name)
	s.line("return decodeObject(data,(*plain)(v),&v.AdditionalProperties,%s)", stringSlice(keys))
	s.line("}")
	return nil
}

func (g *generator) enum(s *source, t *sdkmodel.Type) {
	name := g.types[t]
	kind := map[sdkmodel.Kind]string{
		sdkmodel.KindString: "string", sdkmodel.KindInteger: "int64",
		sdkmodel.KindNumber: "float64", sdkmodel.KindBoolean: "bool",
	}[t.Base]
	// A mixed enum cannot be represented by a single Go constant type.
	// Keep its numbers, booleans and strings on the wire without coercion.
	for _, v := range t.Values {
		switch v.(type) {
		case string:
			if kind != "string" {
				kind = ""
			}
		case bool:
			if kind != "bool" {
				kind = ""
			}
		case int, int64, uint64, float64, json.Number:
			if kind != "int64" && kind != "float64" {
				kind = ""
			}
		default:
			kind = ""
		}
	}
	if kind == "" {
		s.line("type %s = any", name)
		return
	}
	s.line("type %s %s", name, kind)
	s.line("const (")
	for _, v := range t.Values {
		value := fmt.Sprint(v)
		part := exported(value)
		if strings.HasPrefix(value, "-") {
			part = "Negative" + part
		}
		if kind == "string" {
			value = strconv.Quote(value)
		}
		s.line("%s %s = %s", g.names.claim(name+part), name, value)
	}
	s.line(")")
}

func (g *generator) union(s *source, t *sdkmodel.Type) {
	name := g.types[t]
	s.imports["encoding/json"] = true
	s.line("type %s struct {", name)
	names := scope{}
	cases := []string{}
	values := []string{}
	for _, variant := range t.Variants {
		v := variant.Type.Type
		// A direct union cycle would ask the decoder to process the same
		// bytes indefinitely. It contributes no new shape on the wire.
		if unionReaches(v, t, map[*sdkmodel.Type]bool{}) {
			continue
		}
		typ := g.ref(s, variant.Type, false)
		field := names.claim("As" + exported(typ))
		s.line("%s *%s", field, typ)
		value := "{target: v." + field
		opts := []string{"target: &v." + field}
		if len(variant.Tags) > 0 {
			opts = append(opts, "tags:"+stringSlice(variant.Tags))
			value += ", tags:" + stringSlice(variant.Tags)
		} else if variant.TagPattern != "" {
			pattern := "pattern:" + strconv.Quote(variant.TagPattern)
			opts = append(opts, pattern)
			value += ", " + pattern
		}
		values = append(values, value+"}")
		if len(v.Values) > 0 {
			literals := make([]string, len(v.Values))
			for i, value := range v.Values {
				data, _ := json.Marshal(value)
				literals[i] = string(data)
			}
			opts = append(opts, "values:"+stringSlice(literals))
		}
		if len(v.Fields) > 0 {
			required, fields := []string{}, []string{}
			for _, f := range v.Fields {
				fields = append(fields, f.Name)
				if f.Required && !f.WriteOnly {
					required = append(required, f.Name)
				}
			}
			opts = append(opts, "fields:"+stringSlice(fields), "required:"+stringSlice(required))
		}
		cases = append(cases, "{"+strings.Join(opts, ",")+"},")
	}
	s.line("// Raw retains an unrecognized variant for forward compatibility.")
	s.line("Raw json.RawMessage")
	s.line("}")
	disc := ""
	if t.Discriminator != nil {
		disc = t.Discriminator.Property
	}
	s.line("func (v %s) MarshalJSON() ([]byte, error) {", name)
	s.line("return encodeUnion(v.Raw, %q, []unionCase{%s})", disc, strings.Join(values, ","))
	s.line("}")
	s.line("func (v *%s) UnmarshalJSON(data []byte) error {", name)
	s.line("*v = %s{}", name)
	s.line("return decodeUnion(data,&v.Raw,%q,[]unionCase{", disc)
	for _, c := range cases {
		s.line("%s", c)
	}
	s.line("})")
	s.line("}")
}

func unionReaches(t, target *sdkmodel.Type, seen map[*sdkmodel.Type]bool) bool {
	if t == target {
		return true
	}
	if t.Kind != sdkmodel.KindUnion || seen[t] {
		return false
	}
	seen[t] = true
	for _, v := range t.Variants {
		if unionReaches(v.Type.Type, target, seen) {
			return true
		}
	}
	return false
}

func jsonTag(value string) string {
	tag := "json:" + strconv.Quote(value)
	if strings.ContainsRune(tag, '`') {
		return strconv.Quote(tag)
	}
	return "`" + tag + "`"
}
