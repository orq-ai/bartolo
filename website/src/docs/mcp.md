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

## Tune the tool catalog

Use the [MCP configuration fields](/docs/configuration/#mcp-options) to set the server title, metadata, advertised protocols, or tool list cache lifetime. Register [custom MCP tools and patches](/docs/custom-code/#modify-an-mcp-tool) in Go when annotations are insufficient.
