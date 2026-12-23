package sdkclient

import (
	"bytes"
	"embed"
	"fmt"
	"strings"
	"text/template"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// The two Maven projects are independent distributions. Only the HTTP and
// schema runtime is shared. Models and public methods are native to each JVM language.
//
//go:embed runtime/jvm/*
var jvmRuntime embed.FS

var pom = template.Must(template.ParseFS(jvmRuntime, "runtime/jvm/pom.xml.tmpl"))

func (g *generator) jvm() map[string][]byte {
	var manifest bytes.Buffer
	if err := pom.Execute(&manifest, g.Options); err != nil {
		panic(err)
	}
	dir := strings.ReplaceAll(g.Namespace, ".", "/") + "/"
	files := map[string][]byte{
		"pom.xml": manifest.Bytes(),
		"src/main/resources/" + dir + "schema.json": g.schema(),
	}
	prefix := TSHeader + "package " + g.Namespace + ";\n\n"
	names, err := jvmRuntime.ReadDir("runtime/jvm")
	if err != nil {
		panic(err)
	}
	for _, f := range names {
		if !strings.HasSuffix(f.Name(), ".java") {
			continue
		}
		data, err := jvmRuntime.ReadFile("runtime/jvm/" + f.Name())
		if err != nil {
			panic(err)
		}
		files["src/main/java/"+dir+f.Name()] = []byte(prefix + string(data))
	}
	var models, client source
	root := "src/main/" + g.Language + "/" + dir
	if g.Language == Java {
		models.WriteString(prefix)
		models.line("import com.fasterxml.jackson.annotation.*;\nimport com.fasterxml.jackson.core.type.TypeReference;\nimport com.fasterxml.jackson.databind.JsonNode;\nimport java.util.List;\nimport java.util.Map;\n")
		models.line("public final class Models {\n    private Models() {}")
		for _, t := range g.model.Types {
			g.javaModel(&models, t)
		}
		models.line("}")
		files[root+"Models.java"] = []byte(models.String())
		client.WriteString(prefix)
		client.line("import com.fasterxml.jackson.core.type.TypeReference;\nimport com.fasterxml.jackson.databind.JsonNode;\nimport java.io.IOException;\nimport java.util.List;\nimport java.util.Map;\nimport java.util.function.Predicate;\n")
		for _, s := range g.services {
			g.javaService(&client, s)
		}
		client.line("}")
		files[root+g.ClientName+".java"] = []byte(client.String())
	} else {
		models.WriteString(TSHeader)
		models.line("package %s.models\n\nimport %s.Codec", g.Namespace, g.Namespace)
		models.line("import com.fasterxml.jackson.annotation.*\nimport com.fasterxml.jackson.core.type.TypeReference\nimport com.fasterxml.jackson.databind.JsonNode")
		for _, t := range g.model.Types {
			g.kotlinModel(&models, t)
		}
		files[root+"models/Models.kt"] = []byte(models.String())
		client.WriteString(TSHeader)
		client.line("package %s\n", g.Namespace)
		if len(g.model.Types) > 0 {
			client.line("import %s.models.*", g.Namespace)
		}
		client.line("import com.fasterxml.jackson.core.type.TypeReference\nimport com.fasterxml.jackson.databind.JsonNode\nimport kotlinx.coroutines.Dispatchers\nimport kotlinx.coroutines.runInterruptible")
		for _, s := range g.services {
			g.kotlinService(&client, s)
		}
		files[root+g.ClientName+".kt"] = []byte(client.String())
	}
	return files
}

func (g *generator) jvmRef(ref sdkmodel.Ref, optional bool) string {
	if scalar := ref.Type.SharedScalar(); scalar != nil && g.Language == Java {
		return g.jvmType(scalar)
	}
	typ := g.types[ref.Type]
	if typ == "" {
		typ = g.jvmType(ref.Type)
	} else if g.Language == Java {
		// Fully qualify nested records even when their name is imported
		// implicitly from java.lang (for example, Thread).
		typ = "Models." + typ
	}
	if g.Language == Kotlin && (optional || ref.Nullable) {
		typ += "?"
	}
	return typ
}

func (g *generator) jvmType(t *sdkmodel.Type) string {
	if t == nil {
		return "JsonNode"
	}
	switch t.Kind {
	case sdkmodel.KindInteger:
		if t.Format == "int32" {
			if g.Language == Kotlin {
				return "Int"
			}
			return "Integer"
		}
		return "Long"
	case sdkmodel.KindBoolean:
		return "Boolean"
	case sdkmodel.KindNumber:
		return "Double"
	case sdkmodel.KindString:
		if t.Format == "binary" {
			if g.Language == Kotlin {
				return "ByteArray"
			}
			return "byte[]"
		}
		return "String"
	case sdkmodel.KindMap:
		return "Map<String, " + g.jvmRef(t.Elem, false) + ">"
	case sdkmodel.KindArray:
		return "List<" + g.jvmRef(t.Elem, false) + ">"
	default:
		return "JsonNode"
	}
}

func (g *generator) wrapperType(t *sdkmodel.Type) string {
	if t.Kind == sdkmodel.KindEnum {
		return g.jvmType(&sdkmodel.Type{Kind: t.Base})
	}
	return g.jvmType(t)
}

func (g *generator) javaModel(b *source, t *sdkmodel.Type) {
	if t.SharedScalar() != nil {
		return
	}
	name := g.types[t]
	if t.Kind == sdkmodel.KindObject {
		var fields, required, values []string
		for _, f := range orderedFields(t) {
			field := g.jvmRef(f.Type, false) + " " + g.fields[f]
			prefix := ""
			if mandatory(f) {
				required = append(required, field)
				values = append(values, g.fields[f])
			} else {
				prefix = "@JsonInclude(JsonInclude.Include.NON_NULL) "
				values = append(values, "null")
			}
			fields = append(fields, fmt.Sprintf("        %s@JsonProperty(%s) %s", prefix, literal(f.Name), field))
		}
		b.line("\n    public record %s(\n%s\n    ) {", name, strings.Join(fields, ",\n"))
		if len(required) != len(fields) {
			b.line("        public %s(%s) {\n            this(%s);\n        }", name, strings.Join(required, ", "), strings.Join(values, ", "))
		}
		b.line("    }")
		return
	}
	typ := g.wrapperType(t)
	b.line("\n    public record %s(%s value) {", name, typ)
	b.line("        @JsonCreator(mode = JsonCreator.Mode.DELEGATING) public %s {}", name)
	b.line("        @JsonValue public %s value() { return value; }", typ)
	switch t.Kind {
	case sdkmodel.KindEnum:
		for i, member := range rubyEnumMembers(t) {
			b.line("        public static final %s %s = new %s(Codec.constant(%s, %d, %s.class));", name, member, name, literal(name), i, typ)
		}
	case sdkmodel.KindUnion:
		for i, member := range g.variantNames(t) {
			arg := g.jvmRef(t.Variants[i].Type, false)
			b.line("        public static %s of%s(%s value) { return new %s(Codec.wrap(%s, %d, value)); }", name, member, arg, name, literal(name), i)
			b.line("        public boolean is%s() { return Codec.selected(%s, value) == %d; }", member, literal(name), i)
			b.line("        public %s as%s() { return Codec.variant(%s, %d, value, new TypeReference<%s>() {}); }", arg, member, literal(name), i, arg)
		}
	}
	b.line("    }")
}

func kotlinString(s string) string { return strings.ReplaceAll(literal(s), "$", `\$`) }

func (g *generator) kotlinModel(b *source, t *sdkmodel.Type) {
	name := g.types[t]
	if scalar := t.SharedScalar(); scalar != nil {
		b.line("\ntypealias %s = %s", name, g.jvmType(scalar))
		return
	}
	if t.Kind == sdkmodel.KindObject {
		if len(t.Fields) == 0 {
			b.line("\nclass %s", name)
			return
		}
		b.line("\ndata class %s @JsonCreator constructor(", name)
		for _, f := range orderedFields(t) {
			value := ""
			key := kotlinString(f.Name)
			if !mandatory(f) {
				value = " = null"
				b.line("    @get:JsonInclude(JsonInclude.Include.NON_NULL)")
			}
			b.line("    @param:JsonProperty(%s) @get:JsonProperty(%s) val %s: %s%s,", key, key, g.fields[f], g.jvmRef(f.Type, !mandatory(f)), value)
		}
		b.line(")")
		return
	}
	typ := g.wrapperType(t)
	b.line("\ndata class %s @JsonCreator(mode = JsonCreator.Mode.DELEGATING) constructor(@get:JsonValue val value: %s) {", name, typ)
	switch t.Kind {
	case sdkmodel.KindEnum:
		b.line("    companion object {")
		for i, member := range rubyEnumMembers(t) {
			b.line("        val %s = %s(Codec.constant(%s, %d, %s::class.java))", member, name, literal(name), i, typ)
		}
		b.line("    }")
	case sdkmodel.KindUnion:
		names := g.variantNames(t)
		b.line("    companion object {")
		for i, member := range names {
			arg := g.jvmRef(t.Variants[i].Type, false)
			b.line("        fun of%s(value: %s) = %s(Codec.wrap(%s, %d, value))", member, arg, name, literal(name), i)
		}
		b.line("    }")
		for i, member := range names {
			arg := g.jvmRef(t.Variants[i].Type, false)
			b.line("    fun is%s(): Boolean = Codec.selected(%s, value) == %d", member, literal(name), i)
			b.line("    fun as%s(): %s = Codec.variant(%s, %d, value, object : TypeReference<%s>() {})", member, arg, literal(name), i, arg)
		}
	}
	b.line("}")
}

func (g *generator) jvmCall(m *method, pages bool) (methodName, typ, handler string) {
	methodName = m.name
	typ = g.jvmRef(m.result(), false)
	if m.result().Type == nil {
		typ = "Void"
	}
	if m.event() {
		typ = "ServerEvent<" + typ + ">"
	}
	if pages {
		methodName, handler = m.pages, "onPage"
	} else if m.stream() {
		handler = "onEvent"
	}
	return
}

func (g *generator) javaService(b *source, s *service) {
	pad := "    "
	if s.path == "" {
		b.line("public final class %s {", s.class)
		b.line("    public %s() { this(new ClientOptions()); }", s.class)
		b.line("    public %s(String serverUrl, String apiKey) { this(new ClientOptions().serverUrl(serverUrl).apiKey(apiKey)); }", s.class)
		b.line("    public %s(ClientOptions options) { this.transport = new Transport(options); }", s.class)
	} else {
		pad += "    "
		b.line("\n    public static final class %s {", s.class)
		b.line("        private %s(Transport transport) { this.transport = transport; }", s.class)
	}
	b.line("%sprivate final Transport transport;", pad)
	for _, child := range s.children {
		b.line("%spublic %s %s() { return new %s(transport); }", pad, child.class, child.name, child.class)
	}
	for _, m := range s.methods {
		g.javaMethod(b, s, m, pad, false)
		if m.pages != "" {
			g.javaMethod(b, s, m, pad, true)
		}
	}
	if s.path != "" {
		b.line("    }")
	}
}

func (g *generator) javaMethod(b *source, s *service, m *method, pad string, pages bool) {
	name, typ, handler := g.jvmCall(m, pages)
	ret := typ
	var required, params, requiredArgs, args, pairs []string
	if handler != "" {
		ret = "void"
		params = append(params, "Predicate<"+typ+"> "+handler)
		args = append(args, handler)
		required = append(required, params[0])
		requiredArgs = append(requiredArgs, handler)
	} else if typ == "Void" {
		ret = "void"
	}
	for _, arg := range m.inputs() {
		def := g.jvmRef(arg.ref, false) + " " + arg.name
		params = append(params, def)
		args = append(args, arg.name)
		pairs = append(pairs, literal(arg.name)+", "+arg.name)
		if arg.required {
			required = append(required, def)
			requiredArgs = append(requiredArgs, arg.name)
		} else {
			requiredArgs = append(requiredArgs, "null")
		}
	}
	start := func(parameters []string) {
		b.line("\n%spublic %s %s(%s) throws IOException, InterruptedException {", pad, ret, name, strings.Join(parameters, ", "))
	}
	prefix := ""
	if ret != "void" {
		prefix = "return "
	}
	forward := func(parameters, values []string) {
		start(parameters)
		b.line("%s    %s%s(%s);\n%s}", pad, prefix, name, strings.Join(append(values, "null"), ", "), pad)
	}
	if len(required) != len(params) {
		forward(required, requiredArgs)
	}
	forward(params, args)
	start(append(params, "RequestOptions options"))
	call := fmt.Sprintf("%s, Transport.args(%s), options, new TypeReference<%s>() {}", literal(s.key(m)), strings.Join(pairs, ", "), typ)
	if handler != "" {
		b.line("%s    transport.consume(%s, %s, %t);", pad, call, handler, pages)
	} else {
		b.line("%s    %stransport.call(%s);", pad, prefix, call)
	}
	b.line("%s}", pad)
}

func (g *generator) kotlinService(b *source, s *service) {
	if s.path == "" {
		b.line("\nclass %s(options: ClientOptions = ClientOptions()) {", s.class)
		b.line("    constructor(serverUrl: String, apiKey: String? = null) : this(ClientOptions().serverUrl(serverUrl).apiKey(apiKey))")
		b.line("    private val transport = Transport(options)")
	} else {
		b.line("\nclass %s internal constructor(private val transport: Transport) {", s.class)
	}
	for _, child := range s.children {
		b.line("    val %s = %s(transport)", child.name, child.class)
	}
	for _, m := range s.methods {
		g.kotlinMethod(b, s, m, false)
		if m.pages != "" {
			g.kotlinMethod(b, s, m, true)
		}
	}
	b.line("}")
}

func (g *generator) kotlinMethod(b *source, s *service, m *method, pages bool) {
	name, typ, handler := g.jvmCall(m, pages)
	var params, pairs []string
	for _, arg := range m.inputs() {
		def := arg.name + ": " + g.jvmRef(arg.ref, !arg.required)
		if !arg.required {
			def += " = null"
		}
		params = append(params, def)
		pairs = append(pairs, literal(arg.name)+", "+arg.name)
	}
	params = append(params, "options: RequestOptions? = null")
	ret := typ
	if handler != "" {
		params = append(params, handler+": ("+typ+") -> Boolean")
		ret = "Unit"
	} else if typ == "Void" {
		ret = "Unit"
	}
	b.line("\n    suspend fun %s(%s): %s =", name, strings.Join(params, ", "), ret)
	b.line("        runInterruptible(Dispatchers.IO) {")
	call := fmt.Sprintf("%s, Transport.args(%s), options, object : TypeReference<%s>() {}", literal(s.key(m)), strings.Join(pairs, ", "), typ)
	if handler != "" {
		b.line("            transport.consume(%s, %s, %t)", call, handler, pages)
	} else {
		b.line("            transport.call(%s)", call)
		if ret == "Unit" {
			b.line("            Unit")
		}
	}
	b.line("        }")
}
