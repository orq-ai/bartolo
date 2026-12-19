alias WidgetsSdk.{ApiError, Client, Files, Models, TransportError, ValidationError, Widgets}
client = Client.new(server_url: System.fetch_env!("SDK_URL"), api_key: "secret")

{:ok, %Models.Widget{id: "w+1", source: "API", kind: "new-value", shape: shape}} =
  Widgets.get(client, [widget_id: "a b+c/d", verbose: "true"], headers: %{"X-Call" => "yes"})

%Models.Shape{variant: :circle, value: %Models.Circle{radius: 2}} = shape
{:error, %ValidationError{}} = Widgets.get(client, widget_id: "malformed", verbose: "true")

{:error, %TransportError{}} =
  Widgets.get(client, [widget_id: "timeout", verbose: "true"], timeout_ms: 1000, retries: 1)

[_, %{has_more: false}] = Widgets.list_pages(client, limit: 2, tags: ["a", "b"]) |> Enum.to_list()

try do
  Widgets.list_pages(client, limit: 3, tags: ["a", "b"]) |> Enum.to_list()
  raise "cursor loop accepted"
rescue
  ValidationError -> :ok
end

input = %Models.WidgetInput{name: "retry"}
{:error, %ApiError{status: 503}} = Widgets.create(client, body: input)

{:ok, %{id: "w+1"}} =
  Widgets.create(client, [body: input], headers: %{"Idempotency-Key" => "order-1"})

{:error,
 %ApiError{
   status: 422,
   headers: %{"x-request-id" => ["request"]},
   detail: %Models.CreateWidgetError422{fields: %{"name" => "invalid"}}
 }} =
  Widgets.create(client, body: %Models.WidgetInput{name: "bad"})

{:ok, events} = Widgets.Events.stream(client, widget_id: "42")

[
  %WidgetsSdk.ServerEvent{
    data: %Models.Event{type: "café"},
    id: "42",
    event: "update",
    retry_ms: 200
  }
] = Enum.to_list(events)

file = %Models.UploadFileRequest{file: "file\0data"}
{:ok, items} = Files.upload(client, body: file)
["one", "two"] = Enum.map(items, & &1.type)
{:ok, "binary\0data"} = Files.upload_download(client, body: file)
