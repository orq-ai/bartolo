import Foundation
import UnionsSdk

let client = Client(serverURL: ProcessInfo.processInfo.environment["SDK_URL"])
let message = Message(
    pet: .dog(Dog(tag: "dog", name: "Spot")),
    values: [.string("seven"), .integer(7), .boolean(false)],
    units: .hours(Hours(unit: .hour, amount: 2)),
    implicit: .dog(Dog(tag: "Dog", name: "Scout")),
    detail: .score(Score(points: 42)),
    tool: .providerTool(ProviderTool(kind: "openai:web_search")),
    color: "red"
)
let result = try await client.messages.echo(body: message)
guard case .cat(let cat) = result.pet, cat.tag == "kitten",
      result.color == "#ff0000", let friends = cat.friends, friends.count == 2,
      case .dog(let jo) = friends[0], jo.name == "Jo",
      case .unknown(let extra) = friends[1], extra["future"] == .bool(true),
      case .dog(let dog) = result.implicit, dog.name == "Scout",
      case .hours(let hours) = result.units, hours.amount == 2,
      case .providerTool(let tool) = result.tool, tool.kind == "openai:web_search",
      case .score(let score) = result.detail, score.points == 42,
      case .string("seven") = result.values[0], case .integer(7) = result.values[1],
      case .boolean(false) = result.values[2] else { fatalError("Incorrect variant") }
guard case .unknown(let raw) = try await client.messages.future(),
      raw["future"] == .bool(true) else { fatalError("Lost unknown variant") }
do {
    _ = try JSONEncoder().encode(Pet.dog(Dog(tag: "cat", name: "Spot")))
    fatalError("Mismatched tag accepted")
} catch is ValidationError {}
