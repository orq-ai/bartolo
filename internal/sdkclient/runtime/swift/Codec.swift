import Foundation

public struct ValidationError: Error, Sendable, CustomStringConvertible {
    public let description: String
    init(_ message: String) { description = message }
}

/// Open enums and named collections encode as their wire value.
public protocol WireValue: Codable, Sendable {
    associatedtype Value: Codable & Sendable
    var rawValue: Value { get }
    init(rawValue: Value)
}

public extension WireValue {
    init(from decoder: Decoder) throws {
        self.init(rawValue: try decoder.singleValueContainer().decode(Value.self))
    }
    func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(rawValue)
    }
}

public enum JSONValue: Codable, Sendable, Equatable {
    case null, string(String), integer(Int64), number(Double), bool(Bool)
    case array([JSONValue]), object([String: JSONValue])

    public init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let b = try? c.decode(Bool.self) { self = .bool(b) }
        else if let n = try? c.decode(Int64.self) { self = .integer(n) }
        else if let n = try? c.decode(Double.self) { self = .number(n) }
        else if let s = try? c.decode(String.self) { self = .string(s) }
        else if let a = try? c.decode([JSONValue].self) { self = .array(a) }
        else { self = .object(try c.decode([String: JSONValue].self)) }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .null: try c.encodeNil()
        case .bool(let v): try c.encode(v)
        case .integer(let v): try c.encode(v)
        case .number(let v): try c.encode(v)
        case .string(let v): try c.encode(v)
        case .array(let v): try c.encode(v)
        case .object(let v): try c.encode(v)
        }
    }

    public func decode<T: Decodable>(_ type: T.Type) throws -> T {
        try JSONDecoder().decode(type, from: JSONEncoder().encode(self))
    }

    static func from<T: Encodable>(_ value: T) throws -> JSONValue {
        try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(value))
    }

    public subscript(_ name: String) -> JSONValue { fields[name] ?? .null }
    var fields: [String: JSONValue] { if case let .object(v) = self { return v }; return [:] }
    var items: [JSONValue] { if case let .array(v) = self { return v }; return [] }
    var text: String? { if case let .string(v) = self { return v }; return nil }
    var key: String { text ?? "" }
    var flag: Bool { self == .bool(true) }
    var int: Int? { if case let .integer(v) = self { return Int(exactly: v) }; return nil }
    var double: Double? {
        switch self {
        case .number(let v): return v
        case .integer(let v): return Double(v)
        default: return nil
        }
    }
    func scalar() throws -> String {
        if let text { return text }
        return String(decoding: try JSONEncoder().encode(self), as: UTF8.self)
    }
}

enum Codec {
    private static let resource = Result<JSONValue, Error> {
        guard let url = Bundle.module.url(forResource: "schema", withExtension: "json") else {
            throw ValidationError("Missing SDK schema resource")
        }
        return try JSONDecoder().decode(JSONValue.self, from: Data(contentsOf: url))
    }
    static var schema: JSONValue { get throws { try resource.get() } }

    static func selected(_ name: String, _ value: JSONValue) throws -> Int {
        try select(value, schema["types"][name], false, name, 0).index
    }

    static func encode<T: Encodable>(_ name: String, _ index: Int, _ value: T, to encoder: Encoder) throws {
        let def = try schema["types"][name]
        let raw = try JSONValue.from(value)
        // Validate the actual case even if a different branch has the same fields.
        if let property = def["property"].text, !def["tags"].fields.isEmpty || !def["tagPatterns"].items.isEmpty {
            let rule = try taggedRule(raw[property], def)
            guard rule == def["variants"].items[index] else { throw ValidationError(name + ": wrong discriminator") }
        }
        try raw.encode(to: encoder)
    }

    static func check(_ value: JSONValue, _ rule: JSONValue, _ write: Bool, _ path: String, _ depth: Int = 0) throws -> JSONValue {
        guard depth < 128 else { throw ValidationError(path + ": excessive nesting") }
        let kind = rule["kind"].key
        if rule == .null || kind == "any" || (value == .null && rule["nullable"].flag) { return value }
        guard value != .null else { throw ValidationError(path + ": unexpected null") }
        let def = try schema["types"][kind]
        if def["fields"] != .null {
            guard case .object(var out) = value else { throw ValidationError(path + ": expected an object") }
            var known = Set<String>()
            for field in def["fields"].items {
                let wire = field["wire"].key
                known.insert(wire)
                if field[write ? "readOnly" : "writeOnly"].flag {
                    out.removeValue(forKey: wire)
                } else if let item = out[wire] {
                    out[wire] = try check(item, field["type"], write, path + "." + wire, depth + 1)
                } else if field["required"].flag {
                    if write && field["type"]["nullable"].flag { out[wire] = .null }
                    else { throw ValidationError(path + "." + wire + ": required") }
                }
            }
            for (key, item) in out where !known.contains(key) {
                guard !def["closed"].flag else { throw ValidationError(path + "." + key + ": unexpected field") }
                out[key] = try check(item, def["extra"], write, path + "." + key, depth + 1)
            }
            return .object(out)
        }
        if def["enum"] != .null {
            if def["enum"].items.contains(value) { return value }
            guard !write else { throw ValidationError(path + ": unknown " + kind + " value") }
            return try check(value, .object(["kind": def["base"]]), false, path, depth + 1)
        }
        if def["collection"] != .null { return try check(value, def["collection"], write, path, depth + 1) }
        if def["variants"] != .null { return try select(value, def, write, path, depth + 1).value }

        switch (kind, value) {
        case ("string", .string(let s)):
            try length(s.unicodeScalars.count, rule, path)
            if let pattern = rule["pattern"].text {
                let regex = try NSRegularExpression(pattern: pattern)
                if regex.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) == nil {
                    throw ValidationError(path + ": pattern mismatch")
                }
            }
        case ("binary", .string(let s)) where Data(base64Encoded: s) != nil: break
        case ("boolean", .bool): break
        case ("integer", .integer), ("number", .integer), ("number", .number):
            guard let n = value.double, n.isFinite else { throw ValidationError(path + ": invalid number") }
            if let min = rule["min"].double, n < min || (rule["exclusiveMin"].flag && n == min) {
                throw ValidationError(path + ": below minimum")
            }
            if let max = rule["max"].double, n > max || (rule["exclusiveMax"].flag && n == max) {
                throw ValidationError(path + ": above maximum")
            }
            if let step = rule["multipleOf"].double, step > 0 {
                let ratio = n / step
                guard ratio.isFinite && abs(ratio - ratio.rounded()) <= Double.ulpOfOne * max(1, abs(ratio)) else {
                    throw ValidationError(path + ": invalid multiple")
                }
            }
        case ("array", .array(let items)):
            try length(items.count, rule, path)
            return .array(try items.enumerated().map { i, item in
                try check(item, rule["item"], write, "\(path)[\(i)]", depth + 1)
            })
        case ("map", .object(let fields)):
            var out: [String: JSONValue] = [:]
            for (key, item) in fields { out[key] = try check(item, rule["item"], write, path + "." + key, depth + 1) }
            return .object(out)
        default: throw ValidationError(path + ": expected " + kind)
        }
        return value
    }

    private static func taggedRule(_ value: JSONValue, _ def: JSONValue) throws -> JSONValue {
        guard value != .null else { return .null }
        let rule = try def["tags"][value.scalar()]
        if rule == .null, let tag = value.text {
            for entry in def["tagPatterns"].items {
                let regex = try NSRegularExpression(pattern: entry["pattern"].key)
                if regex.firstMatch(in: tag, range: NSRange(tag.startIndex..., in: tag)) != nil {
                    return entry["rule"]
                }
            }
        }
        return rule
    }

    private static func select(_ value: JSONValue, _ def: JSONValue, _ write: Bool, _ path: String,
                               _ depth: Int) throws -> (index: Int, value: JSONValue) {
        let variants = def["variants"].items
        if let property = def["property"].text, !def["tags"].fields.isEmpty || !def["tagPatterns"].items.isEmpty {
            let rule = try taggedRule(value[property], def)
            guard let i = variants.firstIndex(of: rule) else {
                if write { throw ValidationError(path + ": missing or unknown discriminator") }
                return (-1, value)
            }
            return (i, try check(value, rule, write, path, depth + 1))
        }
        var best = -1, score = -1
        var winner = value
        for (i, rule) in variants.enumerated() {
            let shape = try schema["types"][rule["kind"].key]
            let isEnum = shape["enum"] != .null
            guard let candidate = try? check(value, rule, write || isEnum, path, depth + 1) else { continue }
            if best != -1 && def["oneOf"].flag {
                if write { throw ValidationError(path + ": ambiguous oneOf") }
                return (-1, value)
            }
            let matches = isEnum ? Int.max : shape["fields"].items.filter { value.fields[$0["wire"].key] != nil }.count
            if matches > score { score = matches; best = i; winner = candidate }
        }
        if write && best == -1 { throw ValidationError(path + ": no matching variant") }
        return (best, winner)
    }

    private static func length(_ count: Int, _ rule: JSONValue, _ path: String) throws {
        if let min = rule["minLength"].int, count < min { throw ValidationError(path + ": too short") }
        if let max = rule["maxLength"].int, count > max { throw ValidationError(path + ": too long") }
    }
}
