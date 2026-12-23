package sdkclient

import (
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// Ruby ships signatures beside the executable sources. RBS is only needed by
// consuming editors and type checkers, never by the generated client.
func (g *generator) rubySignatures() []byte {
	var b source
	b.WriteString(PyHeader)
	b.line("module %s", g.ModuleName)
	b.line("  type options = { ?headers: ::Hash[::String, ::String], ?timeout_ms: ::Numeric, ?retries: ::Integer }")
	b.line("  type credential = ::String | ^() -> ::String")
	b.line("  interface _Readable\n    def read: (*untyped) -> ::String?\n  end")
	b.line("  class Error < ::StandardError\n  end")
	b.line("  class TransportError < Error\n  end")
	b.line("  class ValidationError < Error\n  end")
	b.line("  class APIError < Error")
	b.line("    attr_reader status: ::Integer")
	b.line("    attr_reader headers: ::Hash[::String, ::Array[::String]]")
	b.line("    attr_reader body: ::String")
	b.line("    attr_reader detail: untyped\n  end")
	b.line("  class ServerEvent[A]\n    attr_reader data: A")
	b.line("    attr_reader event: ::String?\n    attr_reader id: ::String?\n    attr_reader retry_ms: ::Integer?\n  end")
	b.line("  class Model\n    def to_h: () -> ::Hash[::String, untyped]\n    def to_json: (*untyped) -> ::String\n  end")
	b.line("  module Models")
	for _, t := range g.model.Types {
		g.rbsModel(&b, t)
	}
	b.line("  end")
	for _, s := range g.services {
		g.rbsService(&b, s)
	}
	b.line("end")
	return []byte(b.String())
}

func rbsUnion(items []string) string {
	slices.Sort(items)
	items = slices.Compact(items)
	if len(items) == 0 || slices.Contains(items, "untyped") {
		return "untyped"
	}
	if len(items) == 1 {
		return items[0]
	}
	return "(" + strings.Join(items, " | ") + ")"
}

func (g *generator) rbsRef(ref sdkmodel.Ref, input bool) string {
	t := ref.Type
	if t == nil {
		return "untyped"
	}
	var ty string
	if name := g.types[t]; name != "" {
		ty = "::" + g.ModuleName + "::Models::" + name
		if t.Kind != sdkmodel.KindObject {
			ty += "::value"
		} else if input {
			ty = "(" + ty + " | ::Hash[untyped, untyped])"
		}
	} else {
		ty = g.rbsType(t, input)
	}
	if ref.Nullable && ty != "untyped" {
		ty += "?"
	}
	return ty
}

func (g *generator) rbsType(t *sdkmodel.Type, input bool) string {
	kind := t.Kind
	if kind == sdkmodel.KindEnum {
		kind = t.Base
	}
	switch kind {
	case sdkmodel.KindString:
		if input && t.Format == "binary" {
			return "(::String | ::" + g.ModuleName + "::_Readable)"
		}
		return "::String"
	case sdkmodel.KindNumber:
		return "::Numeric"
	case sdkmodel.KindInteger:
		return "::Integer"
	case sdkmodel.KindBoolean:
		return "bool"
	case sdkmodel.KindArray:
		return "::Array[" + g.rbsRef(t.Elem, input) + "]"
	case sdkmodel.KindMap:
		return "::Hash[::String, " + g.rbsRef(t.Elem, input) + "]"
	case sdkmodel.KindUnion:
		var types []string
		for _, v := range t.Variants {
			types = append(types, g.rbsRef(v.Type, input))
		}
		return rbsUnion(types)
	default:
		return "untyped"
	}
}

func rbsKeyword(name string, required bool, ty string) string {
	if !required {
		name = "?" + name
	}
	return name + ": " + ty
}

func (g *generator) rbsModel(b *source, t *sdkmodel.Type) {
	name := g.types[t]
	if t.Kind == sdkmodel.KindObject {
		b.line("    class %s < ::%s::Model", name, g.ModuleName)
		var args []string
		for _, f := range t.Fields {
			field := g.fields[f]
			ty := g.rbsRef(f.Type, false)
			if (!f.Required || f.ReadOnly || f.WriteOnly) && !f.Type.Nullable && ty != "untyped" {
				ty += "?"
			}
			b.line("      attr_reader %s: %s", field, ty)
			if !f.ReadOnly {
				args = append(args, rbsKeyword(field, f.Required, g.rbsRef(f.Type, true)))
			}
		}
		if !t.Closed {
			args = append(args, "**untyped")
		}
		b.line("      def initialize: (%s) -> void", strings.Join(args, ", "))
		b.line("      def self.parse: (untyped) -> instance")
	} else {
		b.line("    module %s", name)
		b.line("      type value = %s", g.rbsType(t, false))
		if t.Kind == sdkmodel.KindEnum {
			for _, member := range rubyEnumMembers(t) {
				b.line("      %s: value", member)
			}
		}
		b.line("      def self.parse: (untyped) -> value")
	}
	b.line("    end")
}

func (g *generator) rbsService(b *source, s *service) {
	b.line("  class %s", s.class)
	if s.path == "" {
		b.line("    def initialize: (?server_url: ::String, ?api_key: credential?, ?credentials: ::Hash[(::String | ::Symbol), credential], ?headers: ::Hash[::String, ::String], ?timeout_ms: ::Numeric?, ?retries: ::Integer, ?user_agent: ::String, ?http_factory: untyped) -> void")
	}
	for _, child := range s.children {
		b.line("    def %s: () -> %s", child.name, child.class)
	}
	for _, m := range s.methods {
		var params, results []string
		for _, param := range m.params {
			params = append(params, rbsKeyword(param.name, param.p.Required, g.rbsRef(param.p.Type, true)))
		}
		if m.body != nil {
			params = append(params, rbsKeyword(m.bodyName, m.op.Body.Required, g.rbsRef(m.body.Type, true)))
		}
		args := strings.Join(append(params, "?options: options"), ", ")
		for _, code := range slices.Sorted(maps.Keys(m.results)) {
			c := m.results[code]
			if c == nil {
				results = append(results, "nil")
				continue
			}
			ty := g.rbsRef(c.Type, false)
			if c.Encoding == sdkmodel.EncodingEventStream && !c.Envelope {
				ty = "ServerEvent[" + ty + "]"
			}
			if streaming(c) || c.Encoding == sdkmodel.EncodingBinary {
				ty = "::Enumerator[" + ty + ", untyped]"
			}
			results = append(results, ty)
		}
		result := rbsUnion(results)
		b.line("    def %s: (%s) -> %s", m.name, args, result)
		if m.pages != "" {
			b.line("    def %s: (%s) -> ::Enumerator[%s, untyped]", m.pages, args, result)
		}
	}
	b.line("  end")
}
