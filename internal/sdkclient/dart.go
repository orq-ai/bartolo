package sdkclient

import (
	"embed"
	"fmt"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/dart/*.dart
var dartRuntime embed.FS

func dartLiteral(v any) string { return strings.ReplaceAll(literal(v), "$", `\$`) }

func (g *generator) dart() map[string][]byte {
	files := map[string][]byte{
		"pubspec.yaml": []byte(fmt.Sprintf(`name: %s
description: A typed Dart client generated from OpenAPI with Bartolo.
version: %s
environment:
  sdk: ^3.5.0
dependencies:
  http: ^1.7.0
  http_parser: ^4.1.0
`, g.Package, g.Version)),
		"lib/" + g.Package + ".dart": []byte("// Add exports for your own extensions here. This file is preserved.\nexport 'src/client.dart';\n"),
	}
	for _, file := range []string{"codec.dart", "transport.dart", "streams.dart"} {
		src, err := dartRuntime.ReadFile("runtime/dart/" + file)
		if err != nil {
			panic(err)
		}
		files["lib/src/"+file] = []byte(TSHeader + string(src))
	}
	var models, build, client source
	client.WriteString(TSHeader + `import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:http/http.dart' as http;
import 'package:http_parser/http_parser.dart' as parser;

part 'codec.dart';
part 'models.dart';
part 'schema.dart';
part 'streams.dart';
part 'transport.dart';
`)
	models.WriteString(TSHeader + "part of 'client.dart';\n")
	build.WriteString("\nfinal Map<String, Object? Function(dynamic, int)> _builders = {\n")
	hasUnion, hasObject, hasModel := false, false, false
	for _, t := range g.model.Types {
		g.dartModel(&models, &build, t)
		hasUnion = hasUnion || t.Kind == sdkmodel.KindUnion && t.SharedScalar() == nil
		hasObject = hasObject || t.Kind == sdkmodel.KindObject
		hasModel = hasModel || t.Kind == sdkmodel.KindEnum
	}
	if hasUnion {
		models.WriteString(`
  Object? _variant(String name, int index, Object? value) {
    final raw = _wire(value);
    final spec = _schema['types'][name];
    final selected = _tagged(spec, raw);
    if ((selected != null && selected['branch'] != index) ||
        (selected == null && spec['tagged'] == true)) {
      _invalid(name, 'discriminator does not match the selected variant');
    }
    return raw;
  }
`)
	}
	if hasObject {
		models.WriteString(`
_Json _extra(_Json map, Set<String> names) => {
  for (final e in map.entries)
    if (!names.contains(e.key)) e.key: e.value,
};

`)
	}
	if hasModel || hasObject || hasUnion {
		models.WriteString(`
dynamic _model(String name, dynamic value) =>
    _decode({'kind': name}, value, name);

`)
	}
	build.WriteString("};\n")
	models.WriteString(build.String())
	for _, s := range g.services {
		g.dartService(&client, s)
	}
	files["lib/src/models.dart"] = []byte(models.String())
	files["lib/src/client.dart"] = []byte(client.String())
	// A library part works in a browser and in Flutter without dart:io or
	// build-time asset registration.
	files["lib/src/schema.dart"] = []byte(TSHeader + "part of 'client.dart';\n\nfinal Map<String, dynamic> _schema = jsonDecode(" + dartLiteral(string(g.schema())) + ");\n")
	return files
}

func (g *generator) dartType(r sdkmodel.Ref, optional bool) string {
	t := r.Type
	if t == nil {
		return "Object?"
	}
	name := g.types[t]
	if shared := t.SharedScalar(); shared != nil {
		t = shared
		name = ""
	}
	if name == "" {
		switch t.Kind {
		case sdkmodel.KindString:
			name = "String"
			if t.Format == "binary" {
				name = "Uint8List"
			}
		case sdkmodel.KindBoolean:
			name = "bool"
		case sdkmodel.KindInteger:
			name = "int"
		case sdkmodel.KindNumber:
			name = "num"
		case sdkmodel.KindArray:
			name = "List<" + g.dartType(t.Elem, false) + ">"
		case sdkmodel.KindMap:
			name = "Map<String, " + g.dartType(t.Elem, false) + ">"
		default:
			return "Object?"
		}
	}
	if optional || r.Nullable {
		return name + "?"
	}
	return name
}

// Runtime collections contain decoded elements but must be rebuilt with the
// correct reified Dart element type, including for nested lists and maps.
func (g *generator) dartCast(ref sdkmodel.Ref, expr string, optional bool) string {
	t := ref.Type
	if t != nil && g.types[t] == "" && (t.Kind == sdkmodel.KindArray || t.Kind == sdkmodel.KindMap) {
		prefix := ""
		if optional || ref.Nullable {
			prefix = expr + " == null ? null : "
		}
		child := g.dartCast(t.Elem, "item", false)
		if t.Kind == sdkmodel.KindArray {
			return prefix + "(" + expr + " as List).map((item) => " + child + ").toList()"
		}
		return prefix + "(" + expr + " as Map<String, dynamic>).map((key, item) => MapEntry(key, " + child + "))"
	}
	return expr + " as " + g.dartType(ref, optional)
}

func (g *generator) dartModel(b, builders *source, t *sdkmodel.Type) {
	name := g.types[t]
	if t.SharedScalar() != nil {
		return
	}
	switch t.Kind {
	case sdkmodel.KindObject:
		b.line("\nfinal class %s implements WireValue {", name)
		for _, f := range t.Fields {
			b.line("  final %s %s;", g.dartType(f.Type, !mandatory(f)), g.fields[f])
		}
		b.line("  final Map<String, Object?> additionalProperties;\n\n  const %s({", name)
		for _, f := range orderedFields(t) {
			req := ""
			if mandatory(f) {
				req = "required "
			}
			b.line("    %sthis.%s,", req, g.fields[f])
		}
		b.line("    this.additionalProperties = const {},\n  });")
		b.line("\n  factory %s.fromJson(Map<String, dynamic> json) => _model('%s', json) as %s;", name, name, name)
		b.line("  @override\n  Map<String, dynamic> toJson() => {\n    ..._wireMap(additionalProperties),")
		builders.line("  '%s': (m, _) => %s(", name, name)
		fields := []string{}
		for _, f := range t.Fields {
			key := dartLiteral(f.Name)
			prop := g.fields[f]
			fields = append(fields, key)
			prefix := ""
			if !mandatory(f) {
				prefix = "if (" + prop + " != null) "
			}
			b.line("    %s%s: _wire(%s),", prefix, key, prop)
			builders.line("    %s: %s,", prop, g.dartCast(f.Type, "m["+key+"]", !mandatory(f)))
		}
		builders.line("    additionalProperties: _extra(m, {%s}),\n  ),", strings.Join(fields, ", "))
		b.line("  };\n}")
	case sdkmodel.KindUnion:
		// Keep the variant type in the public API so exhaustive pattern matching
		// covers both known cases and forward-compatible response data.
		b.line("\nsealed class %s implements WireValue {\n  const %s();", name, name)
		b.line("  factory %s.fromJson(Object? json) => _model('%s', json) as %s;", name, name, name)
		variants := g.variantNames(t)
		used := reserve("unknown value toJson fromJson raw")
		factories := make([]string, len(variants))
		for i, v := range variants {
			factories[i] = used.claim(nameOf(v, Dart))
			variants[i] = g.names.claim(name + v)
			b.line("  const factory %s.%s(%s value) = %s;", name, factories[i], g.dartType(t.Variants[i].Type, false), variants[i])
		}
		b.line("}")
		builders.line("  '%s': (v, i) => switch (i) {", name)
		for i, v := range variants {
			typ := g.dartType(t.Variants[i].Type, false)
			b.line("\nfinal class %s extends %s {\n  final %s value;\n  const %s(this.value);\n  @override\n  Object? toJson() => _variant('%s', %d, value);\n}", v, name, typ, v, name, i)
			builders.line("    %d => %s(%s),", i, v, g.dartCast(t.Variants[i].Type, "v", false))
		}
		unknown := g.names.claim(name + "Unknown")
		b.line("\nfinal class %s extends %s {\n  final Object? value;\n  const %s(this.value);\n  @override\n  Object? toJson() => value;\n}", unknown, name, unknown)
		builders.line("    _ => %s(v),\n  },", unknown)
	case sdkmodel.KindEnum:
		base := g.dartType(sdkmodel.Ref{Type: &sdkmodel.Type{Kind: t.Base}}, false)
		b.line("\nfinal class %s implements WireValue {\n  final %s value;\n  const %s(this.value);", name, base, name)
		used := reserve("value fromJson toJson")
		for _, v := range t.Values {
			b.line("  static const %s = %s(%s);", used.claim(nameOf(fmt.Sprint(v), Dart)), name, dartLiteral(v))
		}
		b.line("  factory %s.fromJson(Object? json) => _model('%s', json) as %s;", name, name, name)
		b.line("  @override\n  %s toJson() => value;\n  @override\n  bool operator ==(Object other) => other is %s && other.value == value;\n  @override\n  int get hashCode => value.hashCode;\n}", base, name)
		builders.line("  '%s': (v, _) => %s(v),", name, name)
	default:
		inline := *t
		inline.Name = ""
		ref := sdkmodel.Ref{Type: &inline}
		b.line("\nfinal class %s implements WireValue {\n  final %s value;\n  const %s(this.value);\n  @override\n  Object? toJson() => _wire(value);\n}", name, g.dartType(ref, false), name)
		builders.line("  '%s': (v, _) => %s(%s),", name, name, g.dartCast(ref, "v", false))
	}
}

func (g *generator) dartService(b *source, s *service) {
	b.line("\nfinal class %s {", s.class)
	if len(s.children) > 0 || len(s.methods) > 0 || s == g.services[0] {
		b.line("  final _Transport _transport;")
	}
	if s == g.services[0] {
		b.line(`  %s({
    String? serverUrl,
    String? apiKey,
    Map<String, String> credentials = const {},
    FutureOr<String?> Function(String)? credential,
    Map<String, String> headers = const {},
    http.Client? httpClient,
    Duration? timeout,
    int? retries,
  }) : _transport = _Transport(serverUrl, apiKey, credentials, credential, headers, httpClient, timeout, retries);

  void close() => _transport.close();`, s.class)
	} else {
		b.line("  %s._(this._transport);", s.class)
	}
	for _, child := range s.children {
		b.line("  late final %s %s = %s._(_transport);", child.class, child.name, child.class)
	}
	for _, m := range s.methods {
		g.dartMethod(b, s, m, false)
		if m.page != nil {
			g.dartMethod(b, s, m, true)
		}
	}
	b.line("}")
}

func (g *generator) dartMethod(b *source, s *service, m *method, pages bool) {
	name := m.name
	ref := m.result()
	result := g.dartType(ref, false)
	if ref.Type == nil {
		result = "void"
	}
	async, wrapper, call := "async", "Future", "call"
	if pages {
		name, async, wrapper, call = m.pages, "async*", "Stream", "pages"
	} else if m.stream() {
		async, wrapper, call = "async*", "Stream", "stream"
		if m.event() {
			result = "ServerEvent<" + result + ">"
		}
	}
	b.line("\n  %s<%s> %s({", wrapper, result, name)
	for _, arg := range m.inputs() {
		required := ""
		if arg.required {
			required = "required "
		}
		b.line("    %s%s %s,", required, g.dartType(arg.ref, !arg.required), arg.name)
	}
	b.line("    RequestOptions options = const RequestOptions(),\n  }) %s {", async)
	b.line("    final args = <String, dynamic>{")
	for _, arg := range m.inputs() {
		prefix := ""
		if !arg.required {
			prefix = "if (" + arg.name + " != null) "
		}
		b.line("      %s'%s': %s,", prefix, arg.name, arg.name)
	}
	b.line("    };")
	expr := "_transport." + call + "('" + s.key(m) + "', args, options)"
	if wrapper == "Future" {
		if result == "void" {
			b.line("    await %s;", expr)
		} else {
			b.line("    final result = await %s;\n    return %s;", expr, g.dartCast(ref, "result", false))
		}
	} else {
		b.line("    await for (final result in %s) {", expr)
		if m.event() {
			b.line("      yield ServerEvent(%s, result.id, result.event, result.retryMs);", g.dartCast(ref, "result.data", false))
		} else {
			b.line("      yield %s;", g.dartCast(ref, "result", false))
		}
		b.line("    }")
	}
	b.line("  }")
}
