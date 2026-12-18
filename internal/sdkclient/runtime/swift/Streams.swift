import Foundation

public struct ServerEvent<Value: Codable & Sendable>: Codable, Sendable {
    public let data: Value
    public let event: String?
    public let id: String?
    public let retryMs: Int?
}

struct StreamFrames {
    private var buffer = Data()
    private var lines: [String] = []
    private var id: String?
    private var event: String?
    private var retry: Int?

    // Keep incomplete UTF-8 bytes between network callbacks.
    mutating func feed(_ chunk: Data, _ content: JSONValue,
                       _ emit: (JSONValue) throws -> Void) throws -> Bool {
        buffer.append(chunk)
        while let split = buffer.firstIndex(of: 10) {
            var bytes = buffer[..<split]
            if bytes.last == 13 { bytes = bytes.dropLast() }
            guard let line = String(data: bytes, encoding: .utf8) else { throw ValidationError("Invalid UTF-8 in stream") }
            buffer.removeSubrange(...split)
            if content["encoding"].key == "json-lines" {
                if line.trimmingCharacters(in: .whitespaces).isEmpty { continue }
                let item = try JSONDecoder().decode(JSONValue.self, from: Data(line.utf8))
                try emit(Codec.check(item, content["type"], false, "item"))
            } else if line.isEmpty {
                if !lines.isEmpty {
                    let data = lines.joined(separator: "\n")
                    if data == content["sentinel"].text { return true }
                    try emit(frame(content, data))
                }
                event = nil
                retry = nil
                lines.removeAll(keepingCapacity: true)
            } else {
                let parts = line.split(separator: ":", maxSplits: 1, omittingEmptySubsequences: false)
                var value = parts.count > 1 ? String(parts[1]) : ""
                if value.first == " " { value.removeFirst() }
                switch parts[0] {
                case "data": lines.append(value)
                case "id": if !value.contains("\0") { id = value }
                case "event": event = value
                case "retry": if let ms = Int(value), ms >= 0 { retry = ms }
                default: break
                }
            }
        }
        return false
    }

    private func frame(_ content: JSONValue, _ data: String) throws -> JSONValue {
        let rule = content["type"]
        let value: JSONValue
        do { value = try JSONDecoder().decode(JSONValue.self, from: Data(data.utf8)) }
        catch {
            guard ["string", "any"].contains(rule["kind"].key) else { throw ValidationError("Invalid JSON in stream") }
            value = .string(data)
        }
        let envelope = content["envelope"].flag
        var fields: [String: JSONValue] = [:]
        if let id { fields["id"] = .string(id) }
        if let event { fields["event"] = .string(event) }
        if let retry { fields[envelope ? "retry" : "retryMs"] = .integer(Int64(retry)) }
        if envelope {
            fields["data"] = value
            return try Codec.check(.object(fields), rule, false, "event")
        }
        fields["data"] = try Codec.check(value, rule, false, "event")
        return .object(fields)
    }
}
