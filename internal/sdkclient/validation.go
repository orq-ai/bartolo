package sdkclient

import (
	"fmt"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// ZodChecks renders the constraints of a primitive or collection after the
// base parser, before nullable, optional and default wrappers.
func ZodChecks(t *sdkmodel.Type) string {
	var b strings.Builder
	check := func(method string, value any) {
		fmt.Fprintf(&b, ".%s(%s)", method, literal(value))
	}
	c := t.Constraints
	switch t.Kind {
	case sdkmodel.KindInteger, sdkmodel.KindNumber:
		if t.Kind == sdkmodel.KindInteger {
			b.WriteString(".int()")
		}
		if c.Minimum != nil {
			m := "min"
			if c.ExclusiveMin {
				m = "gt"
			}
			check(m, *c.Minimum)
		}
		if c.Maximum != nil {
			m := "max"
			if c.ExclusiveMax {
				m = "lt"
			}
			check(m, *c.Maximum)
		}
		if c.MultipleOf != nil && *c.MultipleOf > 0 {
			check("multipleOf", *c.MultipleOf)
		}
	case sdkmodel.KindString:
		if c.MinLength > 0 {
			check("min", c.MinLength)
		}
		if c.MaxLength != nil {
			check("max", *c.MaxLength)
		}
		if c.Pattern != "" {
			fmt.Fprintf(&b, ".regex(new RegExp(%s))", literal(c.Pattern))
		}
	case sdkmodel.KindArray:
		if c.MinItems > 0 {
			check("min", c.MinItems)
		}
		if c.MaxItems != nil {
			check("max", *c.MaxItems)
		}
	}
	return b.String()
}

// A named reference makes recursion finite. Inline constraints travel with
// the value they apply to, even inside arrays and maps.
type rule struct {
	Kind         string   `json:"kind"`
	Branch       *int     `json:"branch,omitempty"`
	Item         *rule    `json:"item,omitempty"`
	Nullable     bool     `json:"nullable,omitempty"`
	Min          *float64 `json:"min,omitempty"`
	Max          *float64 `json:"max,omitempty"`
	ExclusiveMin bool     `json:"exclusiveMin,omitempty"`
	ExclusiveMax bool     `json:"exclusiveMax,omitempty"`
	MultipleOf   *float64 `json:"multipleOf,omitempty"`
	MinLength    uint64   `json:"minLength,omitempty"`
	MaxLength    *uint64  `json:"maxLength,omitempty"`
	Pattern      string   `json:"pattern,omitempty"`
}

type fieldRule struct {
	Name      string `json:"name"`
	Wire      string `json:"wire"`
	Type      *rule  `json:"type"`
	Required  bool   `json:"required,omitempty"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
	WriteOnly bool   `json:"writeOnly,omitempty"`
}

// Only generate a closed dispatch table when every branch can be selected.
// The same type can participate in two unions under different tag values.
func discriminatorFields(t *sdkmodel.Type) []*sdkmodel.Field {
	if t.Discriminator == nil || len(t.Variants) < 2 {
		return nil
	}
	var fields []*sdkmodel.Field
	for _, v := range t.Variants {
		if len(v.Tags) == 0 && v.TagPattern == "" {
			return nil
		}
		var tag *sdkmodel.Field
		for _, f := range v.Type.Type.Fields {
			if f.Name == t.Discriminator.Property {
				tag = f
				break
			}
		}
		if tag == nil {
			return nil
		}
		fields = append(fields, tag)
	}
	return fields
}

func (g *generator) codec(ref sdkmodel.Ref) *rule {
	t := ref.Type
	if g.Language == Python || t == nil {
		return nil
	}
	if t.Declared() {
		return &rule{Kind: g.types[t], Nullable: ref.Nullable}
	}
	v := g.inlineRule(t)
	v.Nullable = ref.Nullable
	return v
}

func (g *generator) inlineRule(t *sdkmodel.Type) *rule {
	v := &rule{Kind: string(t.Kind)}
	c := t.Constraints
	switch t.Kind {
	case sdkmodel.KindInteger, sdkmodel.KindNumber:
		v.Min, v.Max, v.MultipleOf = c.Minimum, c.Maximum, c.MultipleOf
		v.ExclusiveMin, v.ExclusiveMax = c.ExclusiveMin, c.ExclusiveMax
	case sdkmodel.KindString:
		if t.Format == "binary" {
			v.Kind = "binary"
		}
		v.MinLength, v.MaxLength, v.Pattern = c.MinLength, c.MaxLength, c.Pattern
	case sdkmodel.KindArray, sdkmodel.KindMap:
		v.Item = g.codec(t.Elem)
		v.MinLength, v.MaxLength = c.MinItems, c.MaxItems
	}
	return v
}

// PydanticChecks returns the Field arguments for a primitive or collection.
func PydanticChecks(t *sdkmodel.Type) []string {
	var args []string
	add := func(key string, value any) { args = append(args, key+"="+literal(value)) }
	c := t.Constraints
	switch t.Kind {
	case sdkmodel.KindInteger, sdkmodel.KindNumber:
		if c.Minimum != nil {
			if c.ExclusiveMin {
				add("gt", *c.Minimum)
			} else {
				add("ge", *c.Minimum)
			}
		}
		if c.Maximum != nil {
			if c.ExclusiveMax {
				add("lt", *c.Maximum)
			} else {
				add("le", *c.Maximum)
			}
		}
		if c.MultipleOf != nil && *c.MultipleOf > 0 {
			add("multiple_of", *c.MultipleOf)
		}
	case sdkmodel.KindString:
		if c.MinLength > 0 {
			add("min_length", c.MinLength)
		}
		if c.MaxLength != nil {
			add("max_length", *c.MaxLength)
		}
		if c.Pattern != "" {
			add("pattern", c.Pattern)
		}
	case sdkmodel.KindArray:
		if c.MinItems > 0 {
			add("min_length", c.MinItems)
		}
		if c.MaxItems != nil {
			add("max_length", *c.MaxItems)
		}
	}
	return args
}

// typeCodec is shared by schema-based validators. Use the
// same resolved field names as the generated model declarations.
func (g *generator) typeCodec(t *sdkmodel.Type) map[string]any {
	switch t.Kind {
	case sdkmodel.KindObject:
		fields := make([]fieldRule, 0, len(t.Fields))
		for _, f := range t.Fields {
			fields = append(fields, fieldRule{
				Name: g.fields[f], Wire: f.Name, Type: g.codec(f.Type), Required: f.Required,
				ReadOnly: f.ReadOnly, WriteOnly: f.WriteOnly,
			})
		}
		obj := map[string]any{"fields": fields, "closed": t.Closed}
		if t.Additional != nil {
			obj["extra"] = g.codec(*t.Additional)
		}
		return obj
	case sdkmodel.KindUnion:
		variants := make([]*rule, 0, len(t.Variants))
		tags := map[string]*rule{}
		var patterns []map[string]any
		for i, v := range t.Variants {
			ref := g.codec(v.Type)
			if g.Language == Dart || g.Language == Elixir {
				ref.Branch = &i
			}
			variants = append(variants, ref)
			for _, tag := range v.Tags {
				tags[tag] = ref
			}
			if v.TagPattern != "" {
				patterns = append(patterns, map[string]any{"pattern": v.TagPattern, "rule": ref})
			}
		}
		union := map[string]any{"variants": variants}
		if (g.Language == PHP || g.Language == Dart || g.Language == Elixir) && t.SharedScalar() != nil {
			union["scalar"] = true
		}
		if t.OneOf {
			union["oneOf"] = true
		}
		if t.Discriminator != nil {
			union["property"] = t.Discriminator.Property
			union["tags"] = tags
			if len(patterns) > 0 {
				union["tagPatterns"] = patterns
			}
			if discriminatorFields(t) != nil {
				union["tagged"] = true
			}
		}
		return union
	case sdkmodel.KindEnum:
		values := map[string]any{"enum": t.Values}
		if UsesSchema(g.Language) {
			values["base"] = t.Base
		}
		return values
	default:
		return map[string]any{"collection": g.inlineRule(t)}
	}
}
