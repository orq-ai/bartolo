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

## Attach an MCP App

An [MCP App](https://modelcontextprotocol.io/extensions/apps/overview) is an HTML view that a host shows with a tool's result. The host is the application the user chats in, such as VS Code. It contains the MCP client that connects to your server. A host without MCP Apps shows the tool's normal result and no view, so keep that result useful on its own.

### How an app works

An app is two things in the server: a `ui://` resource that holds the HTML, and a link to that resource on each tool the app names under `tools`.

1. `bartolo generate` checks the app's fields and copies the HTML file into the generated Go code. The binary does not need the file at runtime.
2. When the server starts, it links each tool under `tools` to the app. A server that serves an app declares the MCP Apps extension, `io.modelcontextprotocol/ui`, in its capabilities.
3. The host lists the tools. A linked tool carries the app's URI in `_meta.ui.resourceUri`.
4. When the model calls a linked tool, the host reads the `ui://` resource, renders the HTML in a sandboxed iframe and passes the tool's arguments and result to the view.
5. The view can call tools itself. It sends `tools/call` to the host, and the host forwards the call to the server over its own connection. The server handles it like any other tool call, with the same credentials and validation.

The server serves the HTML and runs tool calls. It never talks to the view, and it keeps no session for it. State such as the current page of a table lives in the view. The server gives the view no API credentials, so the view reaches your API through tool calls.

The HTML is the same for every user and every request. Data reaches the view through tool results.

### Add an app

Write the view as one HTML5 document and save it in your project, for example as `apps/books.html`. Link it to one or more tools in the `mcp` block of `.bartolo.json`.

```json
{
  "mcp": {
    "apps": [
      {
        "uri": "ui://shelf/books",
        "name": "books",
        "title": "Books",
        "description": "A table of books.",
        "html": "apps/books.html",
        "tools": ["books_list"]
      }
    ]
  }
}
```

```sh
bartolo generate openapi.yaml
go build -o shelf ./cmd/shelf
./shelf mcp list
```

The manifest shows `_meta.ui.resourceUri` on `books_list`. To ship a change to the HTML, run `bartolo generate` or `bartolo sync` again and rebuild. While you work on a view, [read it from disk](#develop-a-view) instead.

A name under `tools` that matches no tool stops `./shelf mcp` and `./shelf mcp list` with an error that names the app and the missing tools. Generation cannot check it, because the name can belong to a tool you add in Go. Run `mcp list` in CI to catch a renamed operation.

See the [app fields](/docs/configuration/#mcp-apps) for every key.

### Write the view

Your HTML handles the messages between the view and the host. Bartolo does not add a script to it. Write the messages by hand, as in this example, or bundle the official [`@modelcontextprotocol/ext-apps`](https://github.com/modelcontextprotocol/ext-apps) library into the HTML file. This minimal `apps/books.html` shows the text of each tool result:

```html
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Books</title>
</head>
<body>
<pre id="result">Waiting for a result.</pre>
<script>
const send = (message) => parent.postMessage({ jsonrpc: "2.0", ...message }, "*");
const reportSize = () => send({
  method: "ui/notifications/size-changed",
  params: {
    width: document.documentElement.scrollWidth,
    height: document.documentElement.scrollHeight,
  },
});
window.addEventListener("message", ({ source, data }) => {
  if (source !== parent || !data) return;
  if (data.id === 1 && data.result) {
    send({ method: "ui/notifications/initialized" });
    new ResizeObserver(reportSize).observe(document.documentElement);
  } else if (data.method === "ui/notifications/tool-result") {
    const content = data.params.content || [];
    document.getElementById("result").textContent = content.map((c) => c.text || "").join("\n");
  } else if (data.method === "ping" || data.method === "ui/resource-teardown") {
    send({ id: data.id, result: {} });
  }
});
send({
  id: 1,
  method: "ui/initialize",
  params: {
    protocolVersion: "2026-01-26",
    appInfo: { name: "books", version: "1.0.0" },
    appCapabilities: {},
  },
});
</script>
</body>
</html>
```

The view sends `ui/initialize` and completes the handshake with `ui/notifications/initialized`. The host then sends the tool's arguments in `ui/notifications/tool-input` and its result in `ui/notifications/tool-result`. When the view calls a tool itself, the result is the response to its `tools/call` request.

The view reports its size with `ui/notifications/size-changed`, because a host can size the iframe from it. It also answers the host's `ping` and `ui/resource-teardown` requests. See the [MCP Apps specification](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx) for the full protocol.

By default the host lets the view reach no external origins. List the origins it needs under `csp` and browser features under `permissions`. These are requests. The host enforces the content security policy and decides which permissions to grant.

### App-only tools

A view often needs helpers that the model has no use for, such as one that loads the next page of a table. List them under `app_tools`.

```json
{
  "mcp": {
    "apps": [
      {
        "uri": "ui://shelf/books",
        "name": "books",
        "html": "apps/books.html",
        "tools": ["books_list"],
        "app_tools": ["books_get"]
      }
    ]
  }
}
```

This example takes `books_get` away from the model. In a real project, name a helper the model does not need.

Each tool under `app_tools` is listed with `_meta.ui.visibility` set to `["app"]`, which asks the host to offer it to the view and keep it from the model. It is not searchable or callable through discovery or code mode. Several apps can name the same helper. To show a view for a helper's results too, also name it under the `tools` of one app. Names under `app_tools` are checked like those under `tools`.

Visibility is a request to hosts that support MCP Apps, not access control. The server never refuses a tool call because of visibility, so an app-only tool must still be safe for the model to call.

### When an app is served

An app follows the tools it names under `tools`. A server serves the app when it lists at least one of them. An app that names no tools is always served, but no tool opens it. An app that is not served is missing from `resources/list` and cannot be read, and a server that serves no app does not declare the MCP Apps extension. In `both` mode each HTTP path counts on its own.

Leaving out linked tools that the model may call, with `KeepTools` or the [filter flags](#limit-available-tools), is therefore not an error. Their app is not served once none is left. [Code mode](#code-mode-for-large-apis) lists no linked tools, so it serves only apps that name no tools.

`RemoveTools` is different. A removed tool no longer exists, so an app that names it stops the server with `no tool named ...`. The same holds for an operation left out at generation with [`commands.mcp`](/docs/filtering/#choose-mcp-tools) or `x-bartolo-mcp-ignore`.

`KeepTools` can also leave out an app-only tool. Nothing can call a tool that is left out, so `./shelf mcp` and `./shelf mcp list` stop with an error when an app still needs it.

- `KeepTools` drops an app when the app names tools under `tools` and none of them is kept. A dropped app needs nothing.
- Every other app needs each app-only tool it names under `tools` or `app_tools`.
- An app-only tool that no app names, [made app-only in Go](/docs/custom-code/#add-an-mcp-app), is needed by every app that is not dropped.

Add the tool to `KeepTools` to fix the error. The filter flags never cause it.

### Clients without MCP Apps

A client supports MCP Apps when its capabilities carry the `io.modelcontextprotocol/ui` extension with `text/html;profile=mcp-app` in `mimeTypes`. A client that declares its capabilities without that does not get app-only tools in `tools/list` or apps in `resources/list`. It can still read an app by its URI, and linked tools keep their `_meta.ui` link. A client whose capabilities the server cannot see, such as one using HTTP with a protocol version before 2026-07-28, gets everything.

These lists differ per client. `tools/list` therefore has `cacheScope` `private` when the server lists an app-only tool, and `resources/list` has it when the server serves an app.

### Develop a view

Start the server with `--apps-dir` to edit a view without generating or rebuilding. The flag works over stdio and HTTP. Point it at the directory that holds `.bartolo.json`.

```sh
./shelf mcp --apps-dir .
```

With the flag, the server reads `apps/books.html` from that directory on every read of `ui://shelf/books`. In an MCP client configuration, use an absolute path, such as `"args": ["mcp", "--apps-dir", "/absolute/path/to/shelf-project"]`.

- The server fails to start if the directory does not exist.
- A missing, empty or non-UTF-8 file fails the read with an error that names the path. The server does not fall back to the built-in copy.
- An app whose `html` path is absolute or leaves the project directory always uses the built-in copy.
- Only the HTML is read again. Run `bartolo generate` and rebuild after changing `.bartolo.json`.

A read served from `--apps-dir` is marked as not cacheable, so a client that follows the cache lifetime fetches the file again each time. If your host still shows an old copy, reconnect to the server.

### What is supported

The server covers the server side of the [MCP Apps specification](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx), revision 2026-01-26, over stdio and HTTP.

| Part of MCP Apps | Support |
| --- | --- |
| HTML views as `ui://` resources with the MIME type `text/html;profile=mcp-app` | Yes. A server can have any number of apps. |
| Linking a view to tools | Yes, with `tools`. Several tools can share one app. |
| Tools offered to the view and not to the model | Yes, with [`app_tools`](#app-only-tools). |
| Content security policy for the view | Yes, with `csp`: connect, resource, frame and base URI origins. |
| Browser permissions | Yes, with `permissions`: `camera`, `microphone`, `geolocation` and `clipboardWrite`. |
| Dedicated sandbox origin and border preference | Yes, with `domain` and `prefers_border`. |
| The older `_meta["ui/resourceUri"]` link key | Yes. A linked tool carries it next to `_meta.ui.resourceUri`, for hosts that read the older key. |
| Result metadata for the view | In custom Go code, by [returning a `ToolResult`](/docs/custom-code/#send-data-only-to-the-view). |
| Apps and tools added in Go | Yes, with [`AddApp`](/docs/custom-code/#add-an-mcp-app). |
| Messages between the view and the host, such as `ui/initialize`, `ui/notifications/tool-input`, `ui/message`, `ui/open-link` and `ui/request-display-mode` | [Your HTML](#write-the-view) sends and handles these. The server takes no part in them. |

Whether a view appears depends on the host. The MCP site keeps a [list of clients and the extensions they support](https://modelcontextprotocol.io/extensions/client-matrix). To check a view, add the server to a host on that list, such as VS Code, and ask it to call a linked tool.

### Limits

- An app is one HTML document. Bartolo does not build or bundle it. Put scripts and styles inline, or load them from origins you list under `csp.resource_domains`.
- There is no HTML per user or per request. `--apps-dir` is for development.
- A read of the built-in HTML carries the cache lifetime from [`list_ttl_seconds`](/docs/configuration/#mcp-options), 300 seconds by default. A client that follows it can show the old view for that long after you deploy a new binary.
- A tool links to one app. Two apps that name the same tool under `tools` stop generation, or stop the server when one of them is added in Go.
- Views do not open in [code mode](#code-mode-for-large-apis) or through the meta-tools of `DiscoverTools`. The model reaches an operation through another tool there, and that tool carries no link.
- The host decides how a view is shown: its size and display mode, which permissions it grants, and whether it honours `domain` and `prefers_border`.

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
