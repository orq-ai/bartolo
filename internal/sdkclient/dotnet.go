package sdkclient

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"fmt"
	"maps"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/dotnet/*.cs
var dotnetRuntime embed.FS

func (g *generator) dotnet() map[string][]byte {
	files := map[string][]byte{}
	root := "Generated/"
	if g.Language == Unity {
		root = "Runtime/"
		files["package.json"] = PackageJSON(map[string]any{
			"name": g.Package, "version": g.Version, "displayName": g.Namespace, "unity": "2022.3",
			"dependencies": map[string]string{"com.unity.nuget.newtonsoft-json": "3.2.2"},
		})
		files[root+"Bartolo.asmdef"] = PackageJSON(map[string]any{
			"name": g.Namespace, "rootNamespace": g.Namespace, "autoReferenced": true,
			"overrideReferences": true, "precompiledReferences": []string{"Newtonsoft.Json.dll"},
			"noEngineReferences": true,
		})
	} else {
		files["Sdk.csproj"] = []byte(fmt.Sprintf(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>netstandard2.1</TargetFramework>
    <LangVersion>9.0</LangVersion>
    <RootNamespace>%s</RootNamespace>
    <PackageId>%s</PackageId>
    <AssemblyName>%s</AssemblyName>
    <Version>%s</Version>
  </PropertyGroup>
  <ItemGroup>
    <PackageReference Include="Newtonsoft.Json" Version="13.0.4" />
  </ItemGroup>
</Project>
`, g.Namespace, g.Package, g.Package, g.Version))
	}
	prefix := TSHeader + "#nullable enable\n"
	for _, file := range []string{"Codec.cs", "Transport.cs", "Wire.cs", "Streams.cs"} {
		raw, err := dotnetRuntime.ReadFile("runtime/dotnet/" + file)
		if err != nil {
			panic(err)
		}
		files[root+file] = []byte(prefix + strings.Replace(string(raw), "namespace BartoloSDK", "namespace "+g.Namespace, 1))
	}
	var models, client source
	models.WriteString(prefix)
	models.line("using System.Collections.Generic;\nusing Newtonsoft.Json;\nusing Newtonsoft.Json.Linq;\n\nnamespace %s\n{", g.Namespace)
	for _, t := range g.model.Types {
		g.csModel(&models, t)
	}
	models.line("}")
	files[root+"Models.cs"] = []byte(models.String())
	client.WriteString(prefix)
	client.line("using System;\nusing System.Collections.Generic;\nusing System.Threading;\nusing System.Threading.Tasks;\nusing Newtonsoft.Json.Linq;\n\nnamespace %s\n{", g.Namespace)
	for _, s := range g.services {
		g.csService(&client, s)
	}
	client.line("}")
	files[root+"Client.cs"] = []byte(client.String())
	// An assembly has to be self contained in Unity, where a Package Manager
	// package cannot set EmbeddedResource items in the user's project.
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, _ = zw.Write(g.schema())
	_ = zw.Close()
	files[root+"Schema.cs"] = []byte(prefix + fmt.Sprintf(`namespace %s
{
    internal static class BartoloSchema
    {
        internal const string Gzip = "%s";
    }
}
`, g.Namespace, base64.StdEncoding.EncodeToString(compressed.Bytes())))
	if g.Language == Unity {
		files["Runtime.meta"] = g.unityMeta("Runtime", "DefaultImporter", true)
		for name := range maps.Clone(files) {
			importer := "MonoImporter"
			switch name {
			case "Runtime.meta":
				continue
			case "Runtime/Bartolo.asmdef":
				importer = "AssemblyDefinitionImporter"
			case "package.json":
				importer = "PackageManifestImporter"
			}
			files[name+".meta"] = g.unityMeta(name, importer, false)
		}
	}
	return files
}

// A package upgrade must not break scene and assembly references. GUIDs are
// independent of the schema revision, output path and generator version.
func (g *generator) unityMeta(path, importer string, folder bool) []byte {
	sum := sha256.Sum256([]byte("bartolo/" + g.Package + "/" + path))
	var b source
	b.line("fileFormatVersion: 2\nguid: %x", sum[:16])
	if folder {
		b.line("folderAsset: yes")
	}
	b.line("%s:\n  externalObjects: {}", importer)
	if importer == "MonoImporter" {
		b.line("  serializedVersion: 2\n  defaultReferences: []\n  executionOrder: 0\n  icon: {instanceID: 0}")
	}
	b.line("  userData:\n  assetBundleName:\n  assetBundleVariant:")
	return []byte(b.String())
}

func (g *generator) csRef(r sdkmodel.Ref, optional bool) string {
	if scalar := r.Type.SharedScalar(); scalar != nil {
		r.Type = scalar
	}
	typ := g.types[r.Type]
	if typ == "" {
		typ = g.csType(r.Type)
	}
	if optional || r.Nullable {
		typ += "?"
	}
	return typ
}

func (g *generator) csType(t *sdkmodel.Type) string {
	if t == nil {
		return "JToken"
	}
	switch t.Kind {
	case sdkmodel.KindInteger:
		if t.Format == "int32" {
			return "int"
		}
		return "long"
	case sdkmodel.KindBoolean:
		return "bool"
	case sdkmodel.KindNumber:
		return "double"
	case sdkmodel.KindString:
		if t.Format == "binary" {
			return "byte[]"
		}
		return "string"
	case sdkmodel.KindArray:
		return "List<" + g.csRef(t.Elem, false) + ">"
	case sdkmodel.KindMap:
		return "Dictionary<string, " + g.csRef(t.Elem, false) + ">"
	default:
		return "JToken"
	}
}

func (g *generator) csModel(b *source, t *sdkmodel.Type) {
	if t.SharedScalar() != nil {
		return
	}
	name := g.types[t]
	if t.Kind == sdkmodel.KindObject {
		b.line("    public sealed partial class %s\n    {", name)
		for _, f := range t.Fields {
			extra := ""
			if !mandatory(f) {
				extra = ", NullValueHandling = NullValueHandling.Ignore"
			}
			b.line("        [JsonProperty(%s%s)]", literal(f.Name), extra)
			b.line("        public %s %s { get; set; } = default!;", g.csRef(f.Type, !mandatory(f)), g.fields[f])
		}
		if !t.Closed {
			b.line("        [JsonExtensionData]\n        public IDictionary<string, JToken>? AdditionalProperties { get; set; }")
		}
		b.line("    }\n")
		return
	}
	typ := g.csType(t)
	if t.Kind == sdkmodel.KindEnum {
		typ = g.csType(&sdkmodel.Type{Kind: t.Base})
	}
	b.line("    [JsonConverter(typeof(%s.Converter))]", name)
	b.line("    public sealed partial class %s : WireValue<%s>\n    {", name, typ)
	b.line("        public %s(%s value) : base(value) {}", name, typ)
	b.line("        public sealed class Converter : WireConverter<%s, %s>\n        {", name, typ)
	b.line("            protected override %s Wrap(%s value) => new %s(value);\n        }", name, typ, name)
	switch t.Kind {
	case sdkmodel.KindEnum:
		taken := reserve("Value Converter GetType GetHashCode Equals ToString Finalize MemberwiseClone " + name)
		for i, v := range t.Values {
			member := taken.claim(nativeType(fmt.Sprint(v)))
			b.line("        public static readonly %s %s = new %s(Codec.Constant<%s>(%s, %d));", name, member, name, typ, literal(name), i)
		}
	case sdkmodel.KindUnion:
		for i, member := range g.variantNames(t) {
			arg := g.csRef(t.Variants[i].Type, false)
			b.line("        public static %s From%s(%s value) => new %s(Codec.Wrap(%s, %d, value));", name, member, arg, name, literal(name), i)
			b.line("        [JsonIgnore] public bool Is%s => Codec.Selected(%s, Value) == %d;", member, literal(name), i)
			b.line("        public %s As%s() => Codec.Variant<%s>(%s, %d, Value);", arg, member, arg, literal(name), i)
		}
	}
	b.line("    }\n")
}

func (g *generator) csService(b *source, s *service) {
	suffix := ""
	if s.path == "" {
		suffix = " : IDisposable"
	}
	b.line("    public sealed partial class %s%s\n    {", s.class, suffix)
	b.line("        private readonly Transport transport;")
	if s.path == "" {
		b.line("        public %s(string? serverUrl = null, string? apiKey = null)", s.class)
		b.line("            : this(new ClientOptions { ServerUrl = serverUrl, ApiKey = apiKey }) {}")
		b.line("        public %s(ClientOptions options) { transport = new Transport(options); }", s.class)
		b.line("        public void Dispose() => transport.Dispose();")
	} else {
		b.line("        internal %s(Transport transport) { this.transport = transport; }", s.class)
	}
	for _, child := range s.children {
		b.line("        public %s %s => new %s(transport);", child.class, child.name, child.class)
	}
	for _, m := range s.methods {
		var params, pairs []string
		for _, arg := range m.inputs() {
			param := g.csRef(arg.ref, !arg.required) + " " + arg.name
			if !arg.required {
				param += " = null"
			}
			params = append(params, param)
			pairs = append(pairs, "["+literal(arg.name)+"] = "+arg.name)
		}
		params = append(params, "RequestOptions? options = null", "CancellationToken cancellationToken = default")
		call := fmt.Sprintf("%s, new Dictionary<string, object?> { %s }, options, cancellationToken", literal(s.key(m)), strings.Join(pairs, ", "))
		result := m.result()
		typ := g.csRef(result, false)
		if m.event() {
			typ = "ServerEvent<" + typ + ">"
		}
		emit := func(name, ret, method string) {
			b.line("\n        public %s %s(%s) =>", ret, name, strings.Join(params, ", "))
			b.line("            transport.%s<%s>(%s);", method, typ, call)
		}
		if m.stream() {
			emit(m.name, "IAsyncEnumerable<"+typ+">", "Stream")
		} else if result.Type == nil {
			emit(m.name, "Task", "Call")
		} else {
			emit(m.name, "Task<"+typ+">", "Call")
		}
		if m.pages != "" {
			emit(m.pages, "IAsyncEnumerable<"+typ+">", "Pages")
		}
	}
	b.line("    }\n")
}
