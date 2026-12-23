import Foundation
import OrqSdk

let client = Client(serverURL: ProcessInfo.processInfo.environment["SDK_URL"], apiKey: "local")
var keys: [String] = []
for try await page in try client.agents.listPages(limit: 1) { keys.append(page.data[0].key) }
precondition(keys == ["alpha", "beta"])
let body = CreateResponseRequest(model: "example", input: .string("hello"))
var events: [String] = []
for try await item in try client.router.responses.createStream(body: body) { events.append(item.data.type) }
precondition(events == ["response.output_text.delta"])
let result = try await client.router.responses.create(body: body)
precondition(result.id == "r1")
