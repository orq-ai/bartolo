import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

struct Wire {
    private var path = ""
    private var query: [String] = []
    private var cookies: [String] = []
    private var headers: [String: String] = [:]
    private static let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")

    mutating func prepare(_ client: Transport, _ op: JSONValue, _ args: [String: JSONValue],
                          _ options: RequestOptions) throws -> URLRequest {
        let schema = try Codec.schema
        var server = client.serverURL ?? schema["server"].key
        guard let base = URLComponents(string: server), ["https", "http"].contains(base.scheme ?? ""),
              base.host?.isEmpty == false, base.user == nil, base.password == nil, base.query == nil, base.fragment == nil else {
            throw ValidationError("Set serverURL to an HTTP(S) base URL")
        }
        while server.hasSuffix("/") { server.removeLast() }
        path = op["path"].key
        headers["user-agent"] = schema["userAgent"].key
        for (key, value) in client.headers { headers[key.lowercased()] = value }
        if let accept = op["accept"].text { headers["accept"] = accept }
        for param in op["params"].items {
            guard let arg = args[param["key"].key] else {
                if param["required"].flag { throw ValidationError("Missing " + param["name"].key) }
                continue
            }
            try parameter(param, Codec.check(arg, param["type"], true, param["name"].key))
        }
        try authorize(client, op["security"].items)
        if !cookies.isEmpty { headers["cookie"] = cookies.joined(separator: "; ") }
        let suffix = query.isEmpty ? "" : "?" + query.joined(separator: "&")
        guard let url = URL(string: server + path + suffix), url.host == base.host else {
            throw ValidationError("Invalid request URL")
        }
        var request = URLRequest(url: url)
        request.httpMethod = op["method"].key
        request.httpShouldHandleCookies = false
        let body = op["body"]
        var input = args["body"]
        if op["stream"].flag {
            var fields = input?.fields ?? [:]
            fields["stream"] = .bool(true)
            input = .object(fields)
        }
        if let input, body != .null {
            let value = try Codec.check(input, body["type"], true, "body")
            headers["content-type"] = body["media"].key
            switch body["encoding"].key {
            case "binary": request.httpBody = try value.decode(Data.self)
            case "text": request.httpBody = Data(try value.scalar().utf8)
            case "form", "multipart": request.httpBody = try form(body, value)
            default: request.httpBody = try JSONEncoder().encode(value)
            }
        } else if op["required"].flag { throw ValidationError("Missing body") }
        for (key, value) in options.headers { headers[key.lowercased()] = value }
        for (key, value) in headers {
            guard !key.isEmpty, !key.contains(":"), key.rangeOfCharacter(from: .whitespacesAndNewlines) == nil,
                  (key + value).rangeOfCharacter(from: .controlCharacters) == nil else {
                throw ValidationError("Invalid header")
            }
            request.setValue(value, forHTTPHeaderField: key)
        }
        return request
    }

    private mutating func authorize(_ client: Transport, _ groups: [JSONValue]) throws {
        choices: for group in groups where !group.items.isEmpty {
            var tokens: [(JSONValue, String)] = []
            for cred in group.items {
                let key = client.credentials[cred["id"].key] ?? (group.items.count == 1 ? client.apiKey : nil)
                guard var token = key, !token.isEmpty, cred["in"].text != nil else { continue choices }
                if let scheme = cred["scheme"].text {
                    if scheme == "Basic" { token = Data(token.utf8).base64EncodedString() }
                    token = scheme + " " + token
                }
                tokens.append((cred, token))
            }
            for (cred, token) in tokens { try put(cred["in"].key, cred["name"].key, token) }
            return
        }
        if !groups.isEmpty && !groups.contains(where: { $0.items.isEmpty }) {
            throw ValidationError("Missing required credentials")
        }
    }

    private func escape(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: Self.unreserved) ?? ""
    }

    private mutating func put(_ location: String, _ key: String, _ value: String) throws {
        switch location {
        case "path":
            guard value != "." && value != ".." else { throw ValidationError("Invalid path segment") }
            path = path.replacingOccurrences(of: "{\(key)}", with: escape(value))
        case "header": headers[key.lowercased()] = value
        case "query": query.append(escape(key) + "=" + escape(value))
        case "cookie": cookies.append(escape(key) + "=" + escape(value))
        default: throw ValidationError("Invalid parameter location")
        }
    }

    private mutating func parameter(_ p: JSONValue, _ value: JSONValue) throws {
        let key = p["name"].key, location = p["in"].key, style = p["style"].key
        let expand = p["explode"].flag && ["query", "cookie"].contains(location)
        switch value {
        case .array(let items):
            if expand {
                for item in items { try put(location, key, item.scalar()) }
            } else {
                let sep = ["pipeDelimited": "|", "spaceDelimited": " "][style] ?? ","
                try put(location, key, items.map { try $0.scalar() }.joined(separator: sep))
            }
        case .object(let fields):
            let sep = p["explode"].flag ? "=" : ","
            var parts: [String] = []
            for (name, item) in fields.sorted(by: { $0.key < $1.key }) {
                if style == "deepObject" { try put(location, "\(key)[\(name)]", item.scalar()) }
                else if expand { try put(location, name, item.scalar()) }
                else { parts.append(name + sep + (try item.scalar())) }
            }
            if !expand && style != "deepObject" { try put(location, key, parts.joined(separator: ",")) }
        default: try put(location, key, value.scalar())
        }
    }

    private mutating func form(_ body: JSONValue, _ value: JSONValue) throws -> Data {
        let boundary = UUID().uuidString
        let multipart = body["encoding"].key == "multipart"
        let fields = try Codec.schema["types"][body["type"]["kind"].key]["fields"].items
        var files = Set<String>()
        for f in fields where f["type"]["kind"].key == "binary" || f["type"]["item"]["kind"].key == "binary" {
            files.insert(f["wire"].key)
        }
        var parts: [String] = []
        var data = Data()
        for (key, item) in value.fields.sorted(by: { $0.key < $1.key }) {
            let values: [JSONValue]
            if case let .array(array) = item { values = array } else { values = [item] }
            for field in values {
                if !multipart { parts.append(escape(key) + "=" + escape(try field.scalar())); continue }
                let name = key.replacingOccurrences(of: "\"", with: "%22")
                    .replacingOccurrences(of: "\r", with: "%0D").replacingOccurrences(of: "\n", with: "%0A")
                var prefix = "--\(boundary)\r\nContent-Disposition: form-data; name=\"\(name)\""
                if files.contains(key) { prefix += "; filename=\"upload\"\r\nContent-Type: application/octet-stream" }
                data.append(Data((prefix + "\r\n\r\n").utf8))
                if files.contains(key) { data.append(try field.decode(Data.self)) }
                else { data.append(Data(try field.scalar().utf8)) }
                data.append(Data("\r\n".utf8))
            }
        }
        if !multipart { return Data(parts.joined(separator: "&").utf8) }
        headers["content-type"] = "multipart/form-data; boundary=" + boundary
        data.append(Data("--\(boundary)--\r\n".utf8))
        return data
    }
}
