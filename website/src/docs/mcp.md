---
title: "Generate an MCP server"
description: "Expose API operations as Model Context Protocol tools. Run the server as a CLI subcommand or build a dedicated executable."
group: "Generators"
order: 11
label: "MCP server"
---

## Choose a server

The [quickstart](/docs/quickstart/) creates a combined binary. Run `./shelf mcp` to serve over standard input and output (stdio). Run `./shelf mcp list` to inspect tools without opening a session.

For a **standalone server**, start in a new directory with the [Shelf schema](/openapi.yaml).

```sh
bartolo init shelf --targets mcp
bartolo generate openapi.yaml
go build -o shelf ./cmd/shelf
./shelf mcp list
```

Running `./shelf` without arguments now starts the stdio server. The inspection subcommand remains available.

## Connect over stdio

Start the [local API](/docs/quickstart/#make-a-local-request) for the example. Give your MCP client the absolute path to the combined binary. Replace the example path with the path on your machine.

```json
{
  "mcpServers": {
    "shelf": {
      "command": "/absolute/path/to/shelf",
      "args": ["mcp"]
    }
  }
}
```

For a standalone server you can omit `args`. Ask the client to call `books_get` with `{"id":"42"}`. Bartolo validates the tool input before calling the API and returns the book as structured content.

## Limit available tools

```sh
./shelf mcp list --read-only
./shelf mcp list --tools books_get,books_list
./shelf mcp --groups books --read-only
```

`--tools` takes exact tool names. `--groups` selects command groups. `--read-only` selects tools with a read-only hint. The flags combine and work for both serving and listing tools. Shelf’s create operation drops out of the read-only list.

> Tool selection controls discovery. The API credential determines which actions the upstream API permits.

For a permanent filter, use [commands.mcp](/docs/filtering/#choose-mcp-tools) or `x-bartolo-mcp-ignore`. The generator omits operations it cannot represent as tools, including unsupported upload shapes. Always inspect the generated list.

## Code mode for large APIs

Choose a default in the `mcp` block of `.bartolo.json`. Run `bartolo generate openapi.yaml` and rebuild after changing it.

| Mode | Default tool list | HTTP endpoints |
| --- | --- | --- |
| `normal` | Individual tools | Primary path |
| `code` | `search` and `execute` | Primary path |
| `both` | Individual tools over stdio and in `mcp list` | Primary path for individual tools and a separate path for `search` and `execute` |

Use `both` when some clients already run code locally and others benefit from server-side execution. Give each client one URL. This configuration serves normal tools at `/mcp` and code mode at `/mcp/code`.

```json
{
  "mcp": {
    "mode": "both",
    "title": "Shelf",
    "description": "Search the library and manage books.",
    "setup_page": true,
    "server_card": {
      "name": "example.library/shelf",
      "endpoint": "/mcp",
      "public_url": "https://library.example/mcp"
    }
  }
}
```

Both paths share HTTP authentication, origin checks, middleware, resources and operation filters. Forward both paths and their `/server-card` routes at the proxy. The paths must be distinct, literal paths without a trailing slash. Override the second path with `mcp.code_mode_endpoint` or `--code-mode-endpoint /compact`. A custom path is relative to the public origin. Without a card, the primary path is `/mcp`.

With `setup_page` enabled, a browser GET that accepts HTML shows that endpoint's connection URL and a copyable `mcpServers` entry. Set `server_card.public_url` to the canonical primary URL behind a proxy. Without it, the page uses the request host. Authenticated requests, event streams and JSON requests stay on the MCP transport.

`code` and `both` include the JavaScript runtime. To keep normal tools by default and choose at launch, set `"code_mode": true`. Use `--mode normal`, `--mode code` or `--mode both --http 127.0.0.1:8484`. The existing `--code-mode` flag means `--mode code`. Inspect the two manifests with `mcp list --mode normal` and `mcp list --mode code`.

```sh
bartolo generate openapi.yaml
go build -o shelf ./cmd/shelf
./shelf mcp list --code-mode
./shelf mcp --code-mode --read-only
```

1. Call `search` with `{}` to list groups. Pass `{"query":"books"}` to find operations. Continue with `offset` set to the returned `next_offset`.
2. Call `search` with `{"name":"books_list"}` to see the argument schema and side effects.
3. Give `execute` an async JavaScript function body. Only the returned JSON value goes back to the model, under `result`.

```json
{
  "code": "const page = await call('books_list', {limit: 5}); return page.result.map(book => book.title)"
}
```

The same flag works over HTTP. Each script starts in a fresh interpreter with no filesystem, network API or module loader. The only host function, `call(name, arguments)`, runs one operation at a time using the request's credentials and normal schema validation. Filters apply to the underlying operation names. `WrapAll` runs on the outer tool and each nested operation. MCP receiving middleware sees the outer request only. With `KeepTools`, hidden operations are available only when the server also enables `DiscoverTools`.

Use `--read-only` to exclude writes. Otherwise list each approved operation name once in `write_operations`, for example `["books_create"]`. The server rejects duplicate names before starting the script. Review every action, including loop iterations. A script can run the same write more than once, and earlier writes persist after errors or timeouts. The API still checks permissions.

Each execution has a 15-second deadline including API calls, eight calls, a 16 KiB source limit, a 16 MiB interpreter heap budget and a 256 KiB limit per JSON argument object, operation result and returned value. At most four scripts run concurrently per server. The interpreter runs in the server process. Use process-level resource limits and isolation for untrusted tenants.

## Run over HTTP

Use stateless Streamable HTTP when a client connects over the network. Start with a loopback listener for local development.

```sh
./shelf mcp --http 127.0.0.1:8484 --read-only
```

Point your MCP client at `http://127.0.0.1:8484/mcp`. With the [local API](/docs/quickstart/#make-a-local-request) running, you can also check readiness and call `books_get` from a second terminal.

```sh
curl -fsS http://127.0.0.1:8484/readyz
curl -fsS http://127.0.0.1:8484/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{
    "jsonrpc": "2.0",
    "id": 1,
    "method": "tools/call",
    "params": { "name": "books_get", "arguments": { "id": "42" } }
  }'
```

The readiness endpoint returns `ok`. The response to `tools/call` includes the title `The Left Hand of Darkness` in `result.structuredContent`.

## Authenticate HTTP clients

Before exposing the server, choose how it authenticates inbound calls with `--http-auth`.

| Mode | Behavior |
| --- | --- |
| `none` | Default on loopback. Keep this local. |
| `bearer` | Checks a static token from `SHELF_MCP_TOKEN` for this project. |
| `oauth` | Validates inbound JWTs. Set the issuer and audience with `--http-oauth-issuer` and `--http-oauth-audience`. |
| `forward` | Passes the caller’s bearer credential through to the upstream API. Use only if that API issued the credential for this purpose. |

With `bearer` or `oauth`, the upstream API receives the server’s own credentials. Use `--http-allowed-origins` to list trusted browser origins when the client and server run on different origins.

## Publish events

A tool answers when the model asks. An event tells the client that something happened, so the model runs only then. Generated servers support the [MCP Events extension](https://modelcontextprotocol.io/seps/3415-events-extension) with poll delivery: the client calls `events/poll` on a timer, and the server answers with what is new.

Declare an event type on a list operation. Every item that appears in the list is one event.

```yaml
paths:
  /books:
    get:
      operationId: listBooks
      x-bartolo-events:
        name: book.added
        description: Fires when a book is added to the shelf.
        limit_param: limit
        page_size: 50
```

Run `bartolo generate openapi.yaml`, rebuild, and inspect the result.

```sh
./shelf mcp events
```

The operation must return its newest items first. If your API needs a parameter for that, send it with `params`. The [extension reference](/docs/extensions/#publish-mcp-events) lists every setting, including filters a subscriber may set and the fields to keep in the payload.

Each poll reads one page of the list and reports the items above the ones the previous poll saw. The server stores nothing: the position travels in the cursor the client sends back. A first poll without a cursor starts from now and reports no history. When the server cannot place a cursor, for example because every item it remembered was deleted, it reports a gap (`truncated`) and continues from the current head.

The client polls the API with the same credential as a tool call. Under `--http-auth forward` that is the caller's own key, so a caller only sees events for what they can list.

```sh
./shelf mcp --events book.added
./shelf mcp --no-events
```

`--events` takes exact event names and `--groups` applies to events too. `--tools` narrows the server to the tools you name, so it also turns events off unless you pass `--events`.

> Events need a client that speaks MCP `2026-07-28` and implements the extension. Push and webhook delivery are not available yet. A gateway that only relays push delivery will not carry these events.

For an event that is not a list, register your own in Go with [`mcpserver.AddEvents`](/docs/custom-code/#add-an-mcp-event).

## Tune the tool catalog

Use the [MCP configuration fields](/docs/configuration/#mcp-options) to set the server title, metadata, advertised protocols, or tool list cache lifetime. Register [custom MCP tools and patches](/docs/custom-code/#modify-an-mcp-tool) in Go when annotations are insufficient.
