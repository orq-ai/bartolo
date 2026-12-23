import Foundation
import FormsSdk

let client = Client(serverURL: ProcessInfo.processInfo.environment["SDK_URL"], apiKey: "optional")
let valid = Input(meta: [:], list: ["abc"])
for attempts: Int64 in [1, 3, 8] {
    do {
        try await client.forms.submit(body: valid, attempts: attempts)
        fatalError("Invalid attempts accepted")
    } catch is ValidationError {}
}
do {
    try await client.forms.submit(body: Input(meta: [:], list: ["123"]), attempts: 4)
    fatalError("Invalid array member accepted")
} catch is ValidationError {}
try await client.forms.submit(body: valid, attempts: 4)
