package sdkclient

import (
	"embed"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/ruby/*.rb
var rubyRuntime embed.FS

func (g *generator) ruby() map[string][]byte {
	root := "lib/" + g.Package + "/generated/"
	loader := "require_relative \"" + g.Package + "/generated/client\"\n"
	files := map[string][]byte{
		g.Package + ".gemspec":      g.gemspec(),
		"lib/" + g.Package + ".rb":  []byte(loader),
		root + "schema.json":        g.schema(),
		"sig/" + g.Package + ".rbs": g.rubySignatures(),
	}
	for _, name := range []string{"codec.rb", "runtime.rb", "streams.rb"} {
		raw, err := rubyRuntime.ReadFile("runtime/ruby/" + name)
		if err != nil {
			panic(err) // All files are embedded at build time.
		}
		files[root+name] = []byte(PyHeader + strings.Replace(string(raw), "module BartoloSDK", "module "+g.ModuleName, 1))
	}
	var models, client source
	models.WriteString(PyHeader)
	models.line("require_relative \"codec\"\n\nmodule %s\n  module Models", g.ModuleName)
	for _, t := range g.model.Types {
		g.rubyModel(&models, t)
	}
	models.line("  end\nend")
	client.WriteString(PyHeader)
	client.line("require_relative \"models\"\nrequire_relative \"runtime\"\n\nmodule %s", g.ModuleName)
	for _, s := range g.services {
		g.rubyService(&client, s)
	}
	client.line("end")
	files[root+"models.rb"] = []byte(models.String())
	files[root+"client.rb"] = []byte(client.String())
	return files
}

func (g *generator) gemspec() []byte {
	var b source
	b.line("Gem::Specification.new do |spec|")
	b.line("  spec.name = %s", literal(g.Package))
	b.line("  spec.version = %s", literal(g.Version))
	b.line("  spec.summary = %s", literal("Ruby client for "+g.ModuleName))
	b.line("  spec.authors = [%s]", literal(g.Package+" maintainers"))
	b.line(`  spec.required_ruby_version = ">= 3.2"`)
	b.line(`  spec.files = Dir.chdir(__dir__) { Dir["lib/**/*.{rb,json}", "sig/**/*.rbs"] }`)
	b.line(`  spec.require_paths = ["lib"]`)
	b.line("end")
	return []byte(b.String())
}

func rubyEnumMembers(t *sdkmodel.Type) []string {
	taken := scope{}
	members := make([]string, len(t.Values))
	for i, value := range t.Values {
		raw := strings.Trim(literal(value), `"`)
		members[i] = taken.claim(strings.ToUpper(nameOf(raw, Ruby)))
	}
	return members
}

func (g *generator) rubyModel(b *source, t *sdkmodel.Type) {
	name := g.types[t]
	if t.Kind == sdkmodel.KindObject {
		b.line("    class %s < Model", name)
		for _, f := range t.Fields {
			// Readers never interpolate a wire key into Ruby source.
			b.line("      attr_reader :%s", g.fields[f])
		}
	} else {
		b.line("    module %s", name)
		if t.Kind == sdkmodel.KindEnum {
			for i, member := range rubyEnumMembers(t) {
				b.line("      %s = ::JSON.parse(%s).freeze", member, rubyString(literal(t.Values[i])))
			}
		}
	}
	b.line("      def self.parse(value)")
	b.line("        Codec.convert(value, {\"kind\" => %s}, :read)", literal(name))
	b.line("      end")
	b.line("    end\n")
}

// Single-quoted strings avoid Ruby interpolation in OpenAPI enum values.
func rubyString(value string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(value) + "'"
}

func (g *generator) rubyService(b *source, s *service) {
	b.line("  class %s", s.class)
	if s.path == "" {
		b.line("    def initialize(**options)")
		b.line("      @runtime = Runtime.new(**options)")
	} else {
		b.line("    def initialize(runtime)")
		b.line("      @runtime = runtime")
	}
	b.line("    end")
	for _, child := range s.children {
		b.line("\n    def %s", child.name)
		b.line("      @%s ||= %s.new(@runtime)", child.name, child.class)
		b.line("    end")
	}
	for _, m := range s.methods {
		var params, args []string
		add := func(name string, required bool) {
			def := name + ":"
			if !required {
				def += " UNSET"
			}
			params = append(params, def)
			args = append(args, literal(name)+" => "+name)
		}
		for _, arg := range m.params {
			add(arg.name, arg.p.Required)
		}
		if m.body != nil {
			add(m.bodyName, m.op.Body.Required)
		}
		addMethod := func(name, call string) {
			b.line("\n    # %s", summary(m.op))
			b.line("    def %s(%s)", name, strings.Join(append(params, "options: {}"), ", "))
			b.line("      @runtime.%s(%s, {%s}, options)", call, literal(s.key(m)), strings.Join(args, ", "))
			b.line("    end")
		}
		addMethod(m.name, "call")
		if m.page != nil {
			addMethod(m.pages, "pages")
		}
	}
	b.line("  end\n")
}
