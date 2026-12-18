import Foundation
import PreviewSdk

let tool = AgentToolInputCrud.providerToolInput(ProviderToolInput(type: "openai:web_search"))
let encoded = try JSONEncoder().encode(tool)
let decoded = try JSONDecoder().decode(AgentToolInputCrud.self, from: encoded)
guard case .providerToolInput(let t) = decoded, t.type == "openai:web_search" else {
    fatalError("Wrong provider tool")
}
