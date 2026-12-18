# frozen_string_literal: true

require "unions-sdk"
include UnionsSDK

client = Client.new(server_url: ENV.fetch("SDK_URL"))
message = Models::Message.new(
  pet: Models::Dog.new(tag: "dog", name: "Spot"),
  values: ["seven", 7, false],
  units: Models::Hours.new(unit: "hour", amount: 2),
  implicit: Models::Dog.new(tag: "Dog", name: "Scout"),
  detail: Models::Score.new(points: 42),
  tool: Models::ProviderTool.new(kind: "openai:web_search"),
  color: "red"
)
result = client.messages.echo(body: message)
raise unless result.pet.is_a?(Models::Cat) && result.pet.tag == "kitten"
raise unless result.color == "#ff0000" && result.pet.friends[0].name == "Jo" && result.pet.friends[1]["future"]
raise unless result.implicit.is_a?(Models::Dog) && result.implicit.name == "Scout"
raise unless result.units.is_a?(Models::Hours) && result.units.amount == 2
raise unless result.detail.is_a?(Models::Score) && result.detail.points == 42
raise unless result.tool.is_a?(Models::ProviderTool) && result.tool.kind == "openai:web_search"
raise unless result.values == ["seven", 7, false]
raise unless client.messages.future["future"] == true
begin
  Models::Message.new(**message.to_h.transform_keys(&:to_sym).merge(pet: Models::Dog.new(tag: "cat", name: "Spot")))
  raise "mismatched tag accepted"
rescue ValidationError
end
