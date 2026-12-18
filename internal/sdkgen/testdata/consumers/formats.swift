import Foundation
import FormatsSdk

let url = ProcessInfo.processInfo.environment["SDK_URL"]
let client = Client(serverURL: url, credentials: ["project": "project", "token": "token", "session": "session"])
let result = try await client.legacy.submit(id: "a/b", body: Input(name: "demo", silent: false),
    id2: 7, id3: "header", stage: "blue", parts: ["a", "b"], filter: ["part": 42])
let job = try result!.decode(Job.self)
precondition(job.apiKey == "a" && job.apiKey2 == "b" && job.jobKind == "batch")
let search = try await client.search()
precondition(search.data?.isEmpty == true)
try await Client(serverURL: url, credentials: ["basic": "user:pass"]).private_()
let saved = try await client.save(body: Data("file\0data".utf8))
let text = try await client.saveText(body: "café")
precondition(saved == "ok" && text == "ok")
let input = WatchRequest(stream: false, channel: "logs")
var ids: [String] = []
for try await e in try client.watchStream(body: input) { ids.append(e.data.id); break }
let snapshot = try await client.watch(body: input)
precondition(input.stream == false && snapshot.id == "snapshot")
for try await e in try client.framesStream() { ids.append(e.data.id) }
for try await e in try client.payloadsStream() { ids.append(e.data.data.id) }
precondition(ids == ["stream", "job", "nested"])
