alias OrqSdk.{Agents, Client, Models, Router.Responses}
client = Client.new(server_url: System.fetch_env!("SDK_URL"), api_key: "local")
["alpha", "beta"] = Agents.list_pages(client, limit: 1) |> Enum.map(&hd(&1.data).key)

body = %Models.CreateResponseRequest{
  model: "example",
  input: Models.CreateResponseRequestInput.string("hello")
}

{:ok, events} = Responses.create_stream(client, body: body)
[%{data: %{type: "response.output_text.delta"}}] = Enum.to_list(events)
{:ok, %{id: "r1"}} = Responses.create(client, body: body)
