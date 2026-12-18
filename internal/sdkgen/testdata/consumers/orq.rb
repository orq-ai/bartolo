# frozen_string_literal: true

require "orq-sdk"
client = OrqSDK::Client.new(server_url: ENV.fetch("SDK_URL"), api_key: "local")
agents = client.agents.list_pages(limit: 1).flat_map(&:data)
raise unless agents.map(&:key) == %w[alpha beta]

input = OrqSDK::Models::CreateResponseRequest.new(model: "example", input: "hello")
events = client.router.responses.create_stream(body: input).to_a
raise unless events.size == 1 && events.first.event == "response.output_text.delta"
raise unless events.first.data.to_h.fetch("delta") == "hi"
response = client.router.responses.create(body: input)
raise unless response.id == "r1" && response.incomplete_details.nil?
