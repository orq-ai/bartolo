import Foundation
import WidgetsSdk

let client = Client(serverURL: ProcessInfo.processInfo.environment["SDK_URL"], apiKey: "secret")
let item = try await client.widgets.get(widgetId: "a b+c/d", verbose: "true", options: .init(headers: ["X-Call": "yes"]))
precondition(item.id == "w+1" && item.source == "API" && item.kind.rawValue == "new-value")
guard case .circle(let circle) = item.shape, circle.radius == 2 else { fatalError("Invalid shape") }
do {
    _ = try await client.widgets.get(widgetId: "malformed", verbose: "true")
    fatalError("Wrong enum type accepted")
} catch is ValidationError {}
do {
    _ = try await client.widgets.get(widgetId: "timeout", verbose: "true", options: .init(timeoutMs: 1000, retries: 1))
    fatalError("Ignored retry deadline")
} catch let e as URLError where e.code == .timedOut {}

var pages: [ListWidgetsResponse] = []
for try await page in try client.widgets.listPages(limit: 2, tags: ["a", "b"]) { pages.append(page) }
precondition(pages.count == 2 && !pages[1].hasMore)
do {
    for try await _ in try client.widgets.listPages(limit: 3, tags: ["a", "b"]) {}
    fatalError("Repeated cursor accepted")
} catch is ValidationError {}
let retry = WidgetInput(name: "retry")
do {
    _ = try await client.widgets.create(body: retry)
    fatalError("Replayed an unkeyed write")
} catch let e as APIError where e.status == 503 {}
let created = try await client.widgets.create(body: retry, options: .init(headers: ["Idempotency-Key": "order-1"]))
precondition(created.id == "w+1")
do {
    _ = try await client.widgets.create(body: WidgetInput(name: "bad"))
    fatalError("Missing API error")
} catch let e as APIError where e.status == 422 {
    let detail = try e.detail?.decode(CreateWidgetError422.self)
    precondition(e.headers["x-request-id"] == "request" && detail?.fields?["name"] == "invalid")
}

var events: [ServerEvent<Event>] = []
for try await event in try client.widgets.events.stream(widgetId: "42") { events.append(event) }
precondition(events.count == 1 && events[0].data.type == "café")
precondition(events[0].id == "42" && events[0].event == "update" && events[0].retryMs == 200)
let upload = UploadFileRequest(file: Data("file\0data".utf8))
var lines: [String] = []
for try await item in try client.files.upload(body: upload) { lines.append(item.type) }
let download = try await client.files.uploadDownload(body: upload)
precondition(lines == ["one", "two"] && download == Data("binary\0data".utf8))
