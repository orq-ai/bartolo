import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

public struct RequestOptions: Sendable {
    public var headers: [String: String]
    public var timeoutMs: Int?
    public var retries: Int?
    public init(headers: [String: String] = [:], timeoutMs: Int? = nil, retries: Int? = nil) {
        self.headers = headers
        self.timeoutMs = timeoutMs
        self.retries = retries
    }
}

public struct APIError: Error, Sendable, CustomStringConvertible {
    public let status: Int
    public let headers: [String: String]
    public let body: Data
    public let detail: JSONValue?
    public var description: String { "HTTP \(status)" }
}

public struct Pages<Element: Decodable & Sendable>: AsyncSequence, Sendable {
    let transport: Transport
    let key: String
    let args: [String: JSONValue]
    let options: RequestOptions
    let page: JSONValue

    public func makeAsyncIterator() -> Iterator {
        Iterator(pages: self, args: args, seen: Set([args[page["cursor"].key]?.text].compactMap { $0 }))
    }

    public struct Iterator: AsyncIteratorProtocol {
        let pages: Pages
        var args: [String: JSONValue]
        var seen: Set<String>
        var last: JSONValue?

        public mutating func next() async throws -> Element? {
            let rule = pages.page
            if let last {
                let more = rule["more"].text.map { last[$0] } ?? .null
                if more == .bool(false) { return nil }
                let next: String?
                if let field = rule["next"].text { next = last[field].text }
                else if more.flag { next = last[rule["items"].key].items.last?[rule["id"].key].text }
                else { return nil }
                guard let next, !next.isEmpty else {
                    if more.flag { throw ValidationError("Missing cursor") }
                    return nil
                }
                guard seen.insert(next).inserted else { throw ValidationError("Repeated cursor") }
                args[rule["cursor"].key] = .string(next)
            }
            let result = try await pages.transport.call(pages.key, args, pages.options)
            last = result
            return try result.decode(Element.self)
        }
    }
}

final class Transport: Sendable {
    let serverURL: String?
    let apiKey: String?
    let credentials: [String: String]
    let headers: [String: String]
    let timeoutMs: Int?
    let retries: Int?
    private let delegate = SessionDelegate()
    private let session: URLSession

    init(serverURL: String?, apiKey: String?, credentials: [String: String], headers: [String: String],
         timeoutMs: Int?, retries: Int?, configuration: URLSessionConfiguration) {
        self.serverURL = serverURL
        self.apiKey = apiKey
        self.credentials = credentials
        self.headers = headers
        self.timeoutMs = timeoutMs
        self.retries = retries
        session = URLSession(configuration: configuration, delegate: delegate, delegateQueue: nil)
    }

    deinit { session.invalidateAndCancel() }

    func pages<T>(_ key: String, _ args: [String: JSONValue], _ options: RequestOptions) throws -> Pages<T> {
        let page = try Codec.schema["operations"][key]["page"]
        if let before = page["before"].text, args[before] != nil {
            throw ValidationError("Forward pagination cannot use ending_before")
        }
        return Pages(transport: self, key: key, args: args, options: options, page: page)
    }

    func call(_ key: String, _ args: [String: JSONValue], _ options: RequestOptions) async throws -> JSONValue {
        try await execute(key, args, options, nil)
    }

    func stream<T: Decodable & Sendable>(_ key: String, _ args: [String: JSONValue],
                                         _ options: RequestOptions) -> AsyncThrowingStream<T, Error> {
        AsyncThrowingStream { stream in
            let worker = Task {
                do {
                    _ = try await self.execute(key, args, options) { item in
                        if case .terminated = stream.yield(try item.decode(T.self)) { throw CancellationError() }
                    }
                    stream.finish()
                } catch { stream.finish(throwing: error) }
            }
            stream.onTermination = { _ in worker.cancel() }
        }
    }

    private func execute(_ key: String, _ args: [String: JSONValue], _ options: RequestOptions,
                         _ emit: ((JSONValue) throws -> Void)?) async throws -> JSONValue {
        let schema = try Codec.schema
        let op = schema["operations"][key]
        let timeout = options.timeoutMs ?? timeoutMs ?? op["timeout"].int ?? schema["timeout"].int ?? 0
        let limit = options.retries ?? retries ?? schema["retries"].int ?? 0
        guard limit >= 0, timeout >= 0 else { throw ValidationError("Negative timeout or retries") }
        var wire = Wire()
        var request = try wire.prepare(self, op, args, options)
        let safe = ["GET", "HEAD", "OPTIONS", "PUT", "DELETE"].contains(op["method"].key)
        let keyed = request.value(forHTTPHeaderField: "Idempotency-Key")?.trimmingCharacters(in: .whitespaces).isEmpty == false
        let deadline = timeout > 0 ? Date().addingTimeInterval(Double(timeout) / 1000) : nil
        var attempt = 0
        while true {
            try Task.checkCancellation()
            let retry = (safe || keyed) && attempt < limit
            var delay = 0.1 * Double(1 << min(attempt, 6))
            let remaining = deadline?.timeIntervalSinceNow
            if let remaining, remaining <= 0 { throw URLError(.timedOut) }
            request.timeoutInterval = remaining ?? .greatestFiniteMagnitude
            let task = session.dataTask(with: request)
            let timer = remaining.map { seconds in
                Task {
                    try await Task.sleep(nanoseconds: UInt64(min(seconds, 1e10) * 1e9))
                    task.cancel()
                }
            }
            defer { timer?.cancel(); task.cancel() }
            var response: HTTPURLResponse?
            var data = Data()
            var format = JSONValue.null
            var frames = StreamFrames()
            var replay = false
            do {
                incoming: for try await part in delegate.parts(for: task) {
                    switch part {
                    case .response(let http):
                        response = http
                        let status = http.statusCode
                        if retry && [408, 429, 500, 502, 503, 504].contains(status) {
                            delay = retryAfter(http) ?? delay
                            replay = true
                            task.cancel()
                            break incoming
                        }
                        let success = (200..<300).contains(status)
                        let choices = op[success ? "results" : "errors"].fields
                        let chosen = choices[String(status)] ?? choices["\(status / 100)XX"] ?? choices["default"]
                        if success && chosen == nil && !choices.isEmpty {
                            throw ValidationError("Unexpected HTTP status \(status)")
                        }
                        format = chosen ?? .null
                    case .bytes(let bytes):
                        guard let status = response?.statusCode else { throw URLError(.badServerResponse) }
                        if !(200..<300).contains(status) {
                            data.append(bytes.prefix(65536 - data.count))
                            if data.count >= 65536 { break incoming }
                        } else if let emit {
                            if try frames.feed(bytes, format, emit) { return .null }
                        } else { data.append(bytes) }
                    }
                }
            } catch let error as URLError {
                try Task.checkCancellation()
                if let deadline, deadline.timeIntervalSinceNow <= 0 { throw URLError(.timedOut) }
                guard response == nil && retry else { throw error }
                replay = true
            }
            try Task.checkCancellation()
            if replay {
                if let deadline, delay >= deadline.timeIntervalSinceNow { throw URLError(.timedOut) }
                try await Task.sleep(nanoseconds: UInt64(min(delay, 1e10) * 1e9))
                attempt += 1
                continue
            }
            guard let http = response else { throw URLError(.badServerResponse) }
            if !(200..<300).contains(http.statusCode) {
                var fields: [String: String] = [:]
                for (k, v) in http.allHeaderFields { fields[String(describing: k).lowercased()] = String(describing: v) }
                let detail = format == .null ? nil : try? decode(data, format)
                throw APIError(status: http.statusCode, headers: fields, body: data, detail: detail)
            }
            if let emit {
                _ = try frames.feed(Data("\n\n".utf8), format, emit)
                return .null
            }
            return try decode(data, format)
        }
    }

    private func decode(_ data: Data, _ content: JSONValue) throws -> JSONValue {
        if content == .null { return .null }
        let value: JSONValue
        switch content["encoding"].key {
        case "binary": value = .string(data.base64EncodedString())
        case "text": value = .string(String(decoding: data, as: UTF8.self))
        default: value = try JSONDecoder().decode(JSONValue.self, from: data)
        }
        return try Codec.check(value, content["type"], false, "response")
    }

    private func retryAfter(_ http: HTTPURLResponse) -> TimeInterval? {
        guard let header = http.value(forHTTPHeaderField: "Retry-After") else { return nil }
        if let seconds = Int(header), seconds >= 0 { return TimeInterval(seconds) }
        let parser = DateFormatter()
        parser.locale = Locale(identifier: "en_US_POSIX")
        parser.dateFormat = "EEE, dd MMM yyyy HH:mm:ss zzz"
        return parser.date(from: header).map { max(0, $0.timeIntervalSinceNow) }
    }
}
