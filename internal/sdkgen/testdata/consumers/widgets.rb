# frozen_string_literal: true

require "widgets-sdk"
include WidgetsSDK

raise unless Models::PayloadKind::JSON == "json" && Models::PayloadKind::TEXT == "text"
raise unless Models::Patch.new(name: nil).to_h == {"name" => nil}
raise unless Models::Patch.new(name: nil, title: nil).to_h == {"name" => nil, "title" => nil}
begin
  Models::Patch.new
  raise "accepted missing name"
rescue ValidationError
end
unknown = {"type" => "future", "v" => 1}
raise unless Models::Shape.parse(unknown) == unknown
raise unless Models::NestedList.parse([[[]]]) == [[[]]]

server = ENV.fetch("SDK_URL")
client = Client.new(server_url: server, credentials: {ApiKey: -> { "secret" }})
item = client.widgets.get(widget_id: "a b+c/d", verbose: "true", options: {headers: {"X-Call" => "yes"}})
raise unless item.custom == "w+1" && item.kind == "new-value" && item.source == "API"
raise unless item.shape.is_a?(Models::Circle) && item.shape.radius == 2
raise unless item.to_h.key?("label") && item.label.nil? && !item.to_h.key?("note")

args = {limit: 2, tags: %w[a b]}
begin
  Client.new(server_url: server).widgets.list(**args)
  raise "sent request without credentials"
rescue ValidationError
end
pages = client.widgets.list_pages(**args)
raise unless pages.map(&:has_more) == [true, false]
begin
  client.widgets.list_pages(**args, starting_after: "loop", limit: 3).take(3)
  raise "accepted a repeated cursor"
rescue ValidationError => e
  raise unless e.message.include?("cursor")
end

begin
  client.widgets.get(widget_id: "malformed", verbose: "yes")
  raise "accepted a malformed response"
rescue ValidationError
end
begin
  client.widgets.get(widget_id: "timeout", verbose: "yes", options: {timeout_ms: 2_000})
  raise "exceeded the retry budget"
rescue TransportError => e
  raise unless e.message.include?("timed out")
end
begin
  client.widgets.create(body: {name: "retry"})
  raise "replayed a POST"
rescue APIError => e
  raise unless e.status == 503
end
created = client.widgets.create(body: {name: "retry"}, options: {headers: {"Idempotency-Key" => "once"}})
raise unless created.id == "w+1"

begin
  client.widgets.create(body: Models::WidgetInput.new(name: "bad"))
  raise "expected a typed error"
rescue APIError => e
  raise unless e.status == 422 && e.headers["x-request-id"] == ["request"]
  raise unless e.detail.is_a?(Models::CreateWidgetError422) && e.detail.fields["name"] == "invalid"
  raise if e.message.include?("secret")
end

events = client.widgets.events.stream(widget_id: "42").to_a
raise unless events.size == 1
event = events.first
raise unless event.event == "update" && event.id == "42" && event.retry_ms == 200
raise unless event.data.type == "café"

file = Models::UploadFileRequest.new(file: "file\0data".b)
raise unless client.files.upload(body: file).map(&:type) == %w[one two]
bytes = client.files.upload_download(body: {file: StringIO.new("file\0data".b)}).to_a.join
raise unless bytes == "binary\0data".b
