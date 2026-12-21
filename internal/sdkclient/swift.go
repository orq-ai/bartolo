package sdkclient

import (
	"embed"
	"fmt"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/swift/*.swift
var swiftRuntime embed.FS

func (g *generator) swift() map[string][]byte {
	root := "Sources/" + g.Namespace + "/"
	files := map[string][]byte{
		"Package.swift": []byte(fmt.Sprintf(`// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: %s,
    platforms: [.macOS(.v12), .iOS(.v15), .tvOS(.v15), .watchOS(.v8)],
    products: [.library(name: %s, targets: [%s])],
    targets: [.target(name: %s, resources: [.process("schema.json")])]
)
`, literal(g.Package), literal(g.Namespace), literal(g.Namespace), literal(g.Namespace))),
		root + "schema.json": g.schema(),
	}
	for _, file := range []string{"Codec.swift", "Transport.swift", "HTTP.swift", "Wire.swift", "Streams.swift"} {
		raw, err := swiftRuntime.ReadFile("runtime/swift/" + file)
		if err != nil {
			panic(err)
		}
		files[root+file] = []byte(TSHeader + string(raw))
	}
	var models, client source
	models.WriteString(TSHeader + "import Foundation\n")
	for _, t := range g.model.Types {
		g.swiftModel(&models, t)
	}
	client.WriteString(TSHeader + "import Foundation\n#if canImport(FoundationNetworking)\nimport FoundationNetworking\n#endif\n")
	for _, s := range g.services {
		g.swiftService(&client, s)
	}
	files[root+"Models.swift"] = []byte(models.String())
	files[root+"Client.swift"] = []byte(client.String())
	return files
}

func (g *generator) swiftRef(r sdkmodel.Ref, optional bool) string {
	typ := g.types[r.Type]
	if typ == "" {
		typ = g.swiftType(r.Type)
	}
	if optional || r.Nullable {
		typ += "?"
	}
	return typ
}

func (g *generator) swiftType(t *sdkmodel.Type) string {
	if t == nil {
		return "JSONValue"
	}
	switch t.Kind {
	case sdkmodel.KindInteger:
		if t.Format == "int32" {
			return "Int32"
		}
		return "Int64"
	case sdkmodel.KindNumber:
		return "Double"
	case sdkmodel.KindBoolean:
		return "Bool"
	case sdkmodel.KindString:
		if t.Format == "binary" {
			return "Data"
		}
		return "String"
	case sdkmodel.KindArray:
		return "[" + g.swiftRef(t.Elem, false) + "]"
	case sdkmodel.KindMap:
		return "[String: " + g.swiftRef(t.Elem, false) + "]"
	default:
		return "JSONValue"
	}
}

func (g *generator) swiftModel(b *source, t *sdkmodel.Type) {
	name := g.types[t]
	if scalar := t.SharedScalar(); scalar != nil {
		b.line("\npublic typealias %s = %s", name, g.swiftType(scalar))
		return
	}
	switch t.Kind {
	case sdkmodel.KindObject:
		// Classes allow a schema to contain itself without an infinite-size
		// struct. Immutable properties make these models safe to share.
		b.line("\npublic final class %s: Codable, Sendable {", name)
		var params []string
		aliases := false
		for _, f := range orderedFields(t) {
			field := g.fields[f]
			typ := g.swiftRef(f.Type, !mandatory(f))
			b.line("    public let %s: %s", field, typ)
			def := ""
			if !mandatory(f) {
				def = " = nil"
			}
			params = append(params, field+": "+typ+def)
			aliases = aliases || field != f.Name
		}
		b.line("\n    public init(%s) {", strings.Join(params, ", "))
		for _, f := range t.Fields {
			b.line("        self.%s = %s", g.fields[f], g.fields[f])
		}
		b.line("    }")
		if aliases {
			b.line("\n    private enum CodingKeys: String, CodingKey {")
			for _, f := range t.Fields {
				b.line("        case %s = %s", g.fields[f], rustString(f.Name))
			}
			b.line("    }")
		}
		b.line("}")
	case sdkmodel.KindUnion:
		names := g.variantNames(t)
		taken := reserve("unknown")
		b.line("\npublic indirect enum %s: Codable, Sendable {", name)
		for i, v := range t.Variants {
			names[i] = taken.claim(nameOf(names[i], Swift))
			b.line("    case %s(%s)", names[i], g.swiftRef(v.Type, false))
		}
		b.line("    case unknown(JSONValue)")
		b.line("\n    public init(from decoder: Decoder) throws {")
		b.line("        let raw = try JSONValue(from: decoder)")
		b.line("        switch try Codec.selected(%s, raw) {", literal(name))
		for i, member := range names {
			b.line("        case %d: self = .%s(try raw.decode(%s.self))", i, member, g.swiftRef(t.Variants[i].Type, false))
		}
		b.line("        default: self = .unknown(raw)\n        }\n    }")
		b.line("\n    public func encode(to encoder: Encoder) throws {\n        switch self {")
		for i, member := range names {
			b.line("        case .%s(let value): try Codec.encode(%s, %d, value, to: encoder)", member, literal(name), i)
		}
		b.line("        case .unknown(let value): try value.encode(to: encoder)\n        }\n    }\n}")
	default:
		typ := g.swiftType(t)
		traits := "WireValue"
		if t.Kind == sdkmodel.KindEnum {
			typ = g.swiftType(&sdkmodel.Type{Kind: t.Base})
			if typ != "JSONValue" {
				traits += ", Hashable"
			}
		}
		b.line("\npublic struct %s: %s {", name, traits)
		b.line("    public let rawValue: %s\n    public init(rawValue: %s) { self.rawValue = rawValue }", typ, typ)
		if t.Kind == sdkmodel.KindEnum {
			taken := reserve("rawValue hashValue init decode encode")
			for _, v := range t.Values {
				member := taken.claim(nameOf(fmt.Sprint(v), Swift))
				value := literal(v)
				if str, ok := v.(string); ok {
					value = rustString(str)
				}
				if typ == "JSONValue" {
					value = swiftLiteral(v)
				}
				b.line("    public static let %s = %s(rawValue: %s)", member, name, value)
			}
		}
		b.line("}")
	}
}

func swiftLiteral(v any) string {
	switch v := v.(type) {
	case string:
		return ".string(" + rustString(v) + ")"
	case bool:
		return ".bool(" + literal(v) + ")"
	case nil:
		return ".null"
	default:
		return ".number(" + literal(v) + ")"
	}
}

func (g *generator) swiftService(b *source, s *service) {
	b.line("\npublic struct %s: Sendable {", s.class)
	b.line("    private let transport: Transport")
	if s.path == "" {
		b.line(`
    public init(
        serverURL: String? = nil, apiKey: String? = nil,
        credentials: [String: String] = [:], headers: [String: String] = [:],
        timeoutMs: Int? = nil, retries: Int? = nil,
        configuration: URLSessionConfiguration = .ephemeral
    ) {
        transport = Transport(serverURL: serverURL, apiKey: apiKey, credentials: credentials,
                              headers: headers, timeoutMs: timeoutMs, retries: retries, configuration: configuration)
    }`)
	} else {
		b.line("    fileprivate init(transport: Transport) { self.transport = transport }")
	}
	for _, child := range s.children {
		b.line("    public var %s: %s { %s(transport: transport) }", child.name, child.class, child.class)
	}
	for _, m := range s.methods {
		var params []string
		args := m.inputs()
		for _, arg := range args {
			param := arg.name + ": " + g.swiftRef(arg.ref, !arg.required)
			if !arg.required {
				param += " = nil"
			}
			params = append(params, param)
		}
		params = append(params, "options: RequestOptions = .init()")
		result := m.result()
		typ := g.swiftRef(result, false)
		if m.event() {
			typ = "ServerEvent<" + typ + ">"
		}
		emit := func(name, signature, expression string) {
			b.line("\n    public func %s(%s) %s {", name, strings.Join(params, ", "), signature)
			binding := "let"
			if len(args) != 0 {
				binding = "var"
			}
			b.line("        %s args: [String: JSONValue] = [:]", binding)
			for _, arg := range args {
				assignment := fmt.Sprintf("args[%s] = try JSONValue.from(%s)", literal(arg.name), arg.name)
				if !arg.required {
					assignment = "if let " + arg.name + " { " + assignment + " }"
				}
				b.line("        %s", assignment)
			}
			b.line("        %s\n    }", expression)
		}
		call := "(" + literal(s.key(m)) + ", args, options)"
		if m.stream() {
			emit(m.name, "throws -> AsyncThrowingStream<"+typ+", Error>", "return transport.stream"+call)
		} else if result.Type == nil {
			emit(m.name, "async throws", "_ = try await transport.call"+call)
		} else {
			emit(m.name, "async throws -> "+typ, "return try await transport.call"+call+".decode("+typ+".self)")
		}
		if m.pages != "" {
			emit(m.pages, "throws -> Pages<"+typ+">", "return try transport.pages"+call)
		}
	}
	b.line("}")
}
