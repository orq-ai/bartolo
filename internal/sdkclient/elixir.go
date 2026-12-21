package sdkclient

import (
	"embed"
	"fmt"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/elixir/*.ex
var elixirRuntime embed.FS

func (g *generator) elixir() map[string][]byte {
	dir := "lib/" + g.Package + "/"
	files := map[string][]byte{
		"mix.exs": []byte(fmt.Sprintf(`defmodule %s.MixProject do
  use Mix.Project

  def project do
    [
      app: :%s,
      version: %q,
      elixir: "~> 1.15",
      deps: [{:req, "~> 0.7.5"}, {:jason, "~> 1.4"}]
    ]
  end

  def application, do: [extra_applications: [:logger, :inets]]
end
`, g.Namespace, g.Package, g.Version)),
		"lib/" + g.Package + ".ex": []byte(fmt.Sprintf(`defmodule %s do
  @moduledoc "Client helpers and handwritten workflows."
  # This file is preserved on regeneration.
end
`, g.Namespace)),
		"priv/schema.json": g.schema(),
	}
	replacer := strings.NewReplacer("SDK_ROOT", g.Namespace, "SDK_APP", g.Package)
	for _, file := range []string{"codec.ex", "transport.ex", "streams.ex"} {
		src, err := elixirRuntime.ReadFile("runtime/elixir/" + file)
		if err != nil {
			panic(err)
		}
		files[dir+file] = []byte(PyHeader + replacer.Replace(string(src)))
	}
	var models, serviceCode source
	models.WriteString(PyHeader)
	for _, t := range g.model.Types {
		g.elixirModel(&models, t)
	}
	serviceCode.WriteString(PyHeader)
	g.elixirService(&serviceCode, g.services[0], g.Namespace+"."+g.ClientName)
	files[dir+"models.ex"] = []byte(models.String())
	files[dir+"services.ex"] = []byte(serviceCode.String())
	return files
}

func (g *generator) elixirType(ref sdkmodel.Ref) string {
	t := ref.Type
	if t == nil {
		return "nil"
	}
	if shared := t.SharedScalar(); shared != nil {
		t = shared
	}
	var name string
	if t.Declared() && t.Kind != sdkmodel.KindEnum {
		name = g.Namespace + ".Models." + g.types[t] + ".t()"
	} else {
		k := t.Kind
		if k == sdkmodel.KindEnum {
			k = t.Base
		}
		switch k {
		case sdkmodel.KindInteger:
			name = "integer()"
		case sdkmodel.KindBoolean:
			name = "boolean()"
		case sdkmodel.KindNumber:
			name = "number()"
		case sdkmodel.KindString:
			name = "String.t()"
			if t.Format == "binary" {
				name = "binary()"
			}
		case sdkmodel.KindArray:
			name = "[" + g.elixirType(t.Elem) + "]"
		case sdkmodel.KindMap:
			name = "%{optional(String.t()) => " + g.elixirType(t.Elem) + "}"
		default:
			name = "term()"
		}
	}
	if ref.Nullable {
		name += " | nil"
	}
	return name
}

func (g *generator) elixirModel(b *source, t *sdkmodel.Type) {
	if t.SharedScalar() != nil {
		return
	}
	name := g.types[t]
	b.line("\ndefmodule %s.Models.%s do", g.Namespace, name)
	if t.Kind != sdkmodel.KindEnum {
		b.line("  alias %s.Codec", g.Namespace)
	}
	switch t.Kind {
	case sdkmodel.KindObject:
		var fields, required, types []string
		for _, f := range t.Fields {
			key := g.fields[f]
			fields = append(fields, ":"+key)
			typ := g.elixirType(f.Type)
			if mandatory(f) {
				required = append(required, ":"+key)
			} else if !f.Type.Nullable {
				typ += " | nil"
			}
			types = append(types, key+": "+typ)
		}
		if len(required) > 0 {
			b.line("  @enforce_keys [%s]", strings.Join(required, ", "))
		}
		fields = append(fields, "additional_properties: %{}")
		types = append(types, "additional_properties: map()")
		b.line("  defstruct [%s]\n  @type t :: %%__MODULE__{\n    %s\n  }", strings.Join(fields, ", "), strings.Join(types, ",\n    "))
	case sdkmodel.KindUnion:
		b.line("  @enforce_keys [:variant, :value]\n  defstruct [:variant, :value]")
		cases, types := []string{}, []string{}
		names := g.variantNames(t)
		used := reserve("unknown from_map to_map tags variants")
		for i, v := range t.Variants {
			key := used.claim(nameOf(names[i], Elixir))
			cases = append(cases, ":"+key)
			types = append(types, fmt.Sprintf("%%__MODULE__{variant: :%s, value: %s}", key, g.elixirType(v.Type)))
		}
		types = append(types, "%__MODULE__{variant: :unknown, value: term()}")
		b.line("  @type t :: %s", strings.Join(types, "\n          | "))
		b.line("  @doc false\n  def variants, do: [%s]", strings.Join(cases, ", "))
		for i, v := range t.Variants {
			key := strings.TrimPrefix(cases[i], ":")
			b.line("  @spec %s(%s) :: t()\n  def %s(value), do: %%__MODULE__{variant: :%s, value: value}", key, g.elixirType(v.Type), key, key)
		}
	case sdkmodel.KindEnum:
		b.line("  @type t :: %s", g.elixirType(sdkmodel.Ref{Type: t}))
		b.line("  def values, do: %s.Codec.definition()[\"types\"][\"%s\"][\"enum\"]", g.Namespace, name)
	default:
		copy := *t
		copy.Name = ""
		b.line("  @enforce_keys [:value]\n  defstruct [:value]\n  @type t :: %%__MODULE__{value: %s}", g.elixirType(sdkmodel.Ref{Type: &copy}))
	}
	if t.Kind != sdkmodel.KindEnum {
		b.line("  @spec from_wire(term()) :: t()\n  def from_wire(value), do: Codec.decode(%%{\"kind\" => %q}, value)", name)
		b.line("  @spec to_wire(t()) :: term()\n  def to_wire(%%__MODULE__{} = value), do: Codec.encode(value)")
	}
	b.line("end")
}

func (g *generator) elixirService(b *source, s *service, namespace string) {
	b.line("\ndefmodule %s do", namespace)
	client := g.Namespace + "." + g.ClientName
	if s == g.services[0] {
		b.line(`  @enforce_keys [:options]
  defstruct [:options]
  @type t :: %%__MODULE__{options: keyword()}
  @spec new(keyword()) :: t()
  def new(options \\ []), do: %%__MODULE__{options: options}`)
	}
	for _, m := range s.methods {
		ret := g.elixirType(m.result())
		if m.event() {
			ret = g.Namespace + ".ServerEvent.t(" + ret + ")"
		}
		if m.stream() {
			ret = "Enumerable.t(" + ret + ")"
		}
		var args []string
		for _, arg := range m.inputs() {
			args = append(args, arg.name+": "+g.elixirType(arg.ref))
		}
		params := "[" + strings.Join(args, ", ") + "] | map()"
		doc := "Calls " + m.op.Method + "."
		if len(args) > 0 {
			doc += " Accepts " + strings.Join(args, ", ") + "."
		}
		b.line("\n  @doc %q", doc)
		b.line("  @spec %s(%s.t(), %s, keyword()) :: {:ok, %s} | {:error, Exception.t()}", m.name, client, params, ret)
		b.line(`  def %s(client, params \\ [], options \\ []) do
    %s.Transport.call(client.options, %q, params, options)
  end`, m.name, g.Namespace, s.key(m))
		if m.page != nil {
			b.line("\n  @spec %s(%s.t(), %s, keyword()) :: Enumerable.t(%s)", m.pages, client, params, ret)
			b.line(`  def %s(client, params \\ [], options \\ []) do
    %s.Transport.pages(client.options, %q, params, options)
  end`, m.pages, g.Namespace, s.key(m))
		}
	}
	b.line("end")
	prefix := namespace
	if s == g.services[0] {
		prefix = g.Namespace
	}
	taken := reserve(strings.ToLower("MixProject Codec Runtime Error Transport TransportError ServerEvent ApiError ValidationError Streams Models " + g.ClientName))
	for _, child := range s.children {
		name := taken.claimSymbol(nativeType(child.name), Elixir)
		g.elixirService(b, child, prefix+"."+name)
	}
}
