---
title: "Elixir SDK"
description: "Build a Mix library with typed structs, Req transport, lazy pagination and streams. Compose your own functions around the generated calls."
group: "SDK guides"
order: 32
label: "Elixir"
---

## Build the package

Use [Bartolo v0.32.0 or newer](/docs/sdks/#check-your-version), Elixir with Mix, Hex and Rebar, and [openapi.yaml](/openapi.yaml). The consumer tests run with Elixir 1.20 and OTP 28.

```sh
bartolo sdk generate openapi.yaml --language elixir \
  --package shelf_sdk --namespace ShelfSdk
cd sdk/elixir
mix deps.get
mix compile --warnings-as-errors
```

`shelf_sdk` is the Mix application name. `ShelfSdk` is the root module. In another Mix project, include `{:shelf_sdk, path: "../sdk/elixir"}` in `deps`, adjusting the path to the generated package.

## Call the Shelf API

Start the [local API](/docs/quickstart/#make-a-local-request) separately. Save `example.exs` beside `mix.exs`.

```elixir
defmodule ReadingList do
  alias ShelfSdk.{Books, Models.CreateBookRequest}

  def add(client, title) do
    Books.create(client, body: %CreateBookRequest{title: title})
  end
end

alias ShelfSdk.{Books, Client, Models.Book}

client = Client.new(server_url: "http://127.0.0.1:8080")
{:ok, %Book{title: title}} = Books.get(client, id: "42")
IO.puts(title)
{:ok, added} = ReadingList.add(client, "Dune")
IO.puts(added.title)
```

Run `mix run example.exs`. Expect `The Left Hand of Darkness` followed by `Dune`. Keep `ReadingList` in `lib/reading_list.ex` to ship it with your package. Bartolo preserves `lib/shelf_sdk.ex` and `mix.exs`. Leave the generated modules and `priv/schema.json` together.

## Configure requests

Pass `api_key:` for one credential or `credentials:` with a map keyed by security scheme. Use `credential:` for a function that resolves a scheme name. Set `req_options:` on `Client.new/1` to customize the underlying Req client. Per-call options follow the parameter list.

```elixir
Books.get(client, [id: "42"], timeout_ms: 5_000, retries: 0)
```

Calls return `{:ok, value}` or `{:error, exception}`. Match `%ShelfSdk.ApiError{status: status, detail: detail}` for HTTP errors, `%ShelfSdk.ValidationError{}` for validation errors and `%ShelfSdk.TransportError{}` for transport failures.

## Consume streams and unions

A generated `list_pages` function returns a lazy stream. Streaming requests return `{:ok, events}`. Enumerate the stream in the calling process and use `Enum.take/2` to stop early. Handle errors during enumeration as exceptions. SSE events carry `data`, `event`, `id` and `retry_ms`.

Pattern match [discriminated unions](/docs/unions/) on `variant` and `value`. An unrecognized response tag yields `:unknown` and the original decoded value. Use [`sdk.extra_spec`](/docs/custom-code/#extend-sdks) to add a typed API method across packages, or [`sdk.languages.elixir`](/docs/configuration/#sdk-options) to change Elixir names.
