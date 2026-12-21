# Generate a Go SDK

Bartolo writes a standalone module using only the Go standard library.
The generated library requires Go 1.24 or newer. From a Bartolo checkout,
try the [widgets fixture](../internal/sdkmodel/testdata/fixture.yaml).

```sh
go run . sdk generate internal/sdkmodel/testdata/fixture.yaml --language go \
  --module example.com/fixture --package demo --output ./widgets-go
(cd widgets-go && go test ./... && go doc WidgetsService)
```

With Bartolo installed, use `bartolo sdk generate openapi.yaml --language go`.
For multi-language projects, see the [package guide](sdk-packages.md).
This command reads the current project's SDK settings when present. Its
flags apply to this run only. It leaves the project config, CLI and MCP
output alone.

## Use the client

Save this example as `widgets-go/cmd/list/main.go` and build it with
`go build ./cmd/list` from inside `widgets-go`. The fixture describes an
example API. To run it against a compatible service, set `API_URL` to its
base URL and `API_TOKEN` to a bearer token.

```go
package main

import (
    "context"
    "fmt"
    "log"
    "os"

    "example.com/fixture"
)

func main() {
    client, err := demo.New(
        demo.WithBaseURL(os.Getenv("API_URL")),
        demo.WithBearerToken(os.Getenv("API_TOKEN")),
    )
    if err != nil {
        log.Fatal(err)
    }
    params := demo.WidgetsListParams{Limit: demo.Ptr(int32(25))}
    for page, err := range client.Widgets.ListPages(context.Background(), params) {
        if err != nil {
            log.Fatal(err)
        }
        for _, widget := range page.Data {
            fmt.Println(widget.ID)
        }
    }
}
```

Use `client.Widgets.List(ctx, params)` for a single page. Bartolo adds a
`Pages` iterator when it recognizes a forward cursor, such as
`starting_after` with `has_more` and a last ID, `cursor` with `next_cursor`,
or `page_token` with `next_page_token`. Breaking the loop stops requests.
The iterator rejects repeated cursors and incompatible `ending_before`
values. It leaves the caller's parameters unchanged.

## Configure a project

Run `bartolo init widgets --targets cli,mcp,sdk` to generate all three
targets, or `bartolo init widgets --targets sdk` for the library alone.
Edit `.bartolo.json`, run `bartolo generate openapi.yaml` and use
`bartolo sync` to regenerate from the saved path.

Here is an SDK-only config for the fixture. The example limits the client
to two methods and renames the `Widget` model.

```json
{
  "app_name": "widgets",
  "sdk": {
    "name": "widgets",
    "client_name": "WidgetsClient",
    "user_agent": "widgets/1",
    "timeout_ms": 20000,
    "retries": 2,
    "operations": ["GetWidget", "ListWidgets"],
    "languages": {
      "go": {
        "module": "example.com/widgets-go",
        "package": "widgets",
        "output": "../custom-widgets-go",
        "retries": 0,
        "type_names": { "#/components/schemas/Widget": "Item" }
      }
    }
  }
}
```

- `"sdk": {}` enables Go with defaults. Output defaults to `sdk/go` relative
  to the working directory. Pick a separate directory for the SDK when
  generating multiple targets. Set a published module path before release.
- `name` supplies default package and module names. `client_name` changes the
  exported client type, keeping the constructor `New`. Settings under
  `languages.go` override shared settings.
- `operations` selects methods by exact OpenAPI operation ID. Omit it for
  all eligible operations. Model declarations remain available to custom
  code. The CLI's `commands` filter and beta markers have no effect here.
- Use `bartolo sdk model openapi.yaml` to find type origins for `type_names`.
  Each override must be a unique, exported Go identifier.
- Use [SDK annotations](sdk-generation.md#annotations) to change a method,
  service path or field name. For example, `x-sdk-group: [widgets, events]`
  creates a nested service, and `x-sdk-go: {name: Watch}` renames a method
  for Go. Bartolo reports service and method collisions during generation.

## Requests and responses

Every operation accepts a context and optional per-call options.
Operations with parameters or a request body have a typed params argument.
For instance, `client.Widgets.Create(ctx, demo.WidgetsCreateParams{Body:
demo.WidgetInput{Name: "new"}}, demo.WithRetries(0))` sends JSON.

- Use `Ptr(false)`, `Ptr(0)` or `Ptr("")` with the appropriate Go type to
  send an optional zero value. A nil slice or map omits an optional field.
  An empty slice or map sends an empty collection.
- For `Nullable[T]`, use `Some(value)` to send a value or `Null[T]()` to
  send JSON null. Leave optional fields unset to omit them. Read the result
  with `IsSet`, `IsNull` and `Get`.
- Union types expose one pointer per alternative, such as
  `Shape.AsCircle`. Unknown alternatives can round-trip through `Raw`.
  Named enums accept new server values. Response parsing tolerates unknown
  object fields. Typed `additionalProperties` are available in
  `AdditionalProperties`.
- A JSON method usually returns `(*T, error)`. A method with no declared
  success body returns `error`. If different success statuses use different
  JSON models, inspect the result's `StatusCode` and `Status200`, `Status201`,
  or other status field.
- For HTTP failures, use `errors.As(err, &apiErr)` with
  `var apiErr *demo.APIError`. Inspect `StatusCode`, `Header` and `Value`.
  The latter holds a pointer to a matching declared error model, such as
  `*demo.CreateWidgetError422`. `Body` retains up to 1 MiB for diagnostics.

## Authentication and transport

Pass options to `New` or to a single operation. Per-call options leave
the shared client unchanged. Supply concurrency-safe hooks when sharing it.

| Option | Behavior |
| --- | --- |
| `WithBaseURL(url)`, `WithServer(index)` | Use an absolute HTTP(S) URL or a zero-based server index. The first declared server is the default. Supply a URL if the spec lacks an absolute one. |
| `WithBearerToken(token)`, `WithBasicAuth(user, password)`, `WithAPIKey(scheme, key)` | Supply credentials for the security schemes the operation declares. OAuth2 and OpenID Connect take an existing token. The SDK does not perform login. |
| `WithAuthenticator(scheme, hook)` | Fetch a token or sign the request on every attempt that selects this scheme. For the widget fixture the scheme name is `ApiKey`. |
| `WithTimeout(d)` | Bound the full call, including retries and stream reads. The default comes from the operation, then client config, then API timeout, then 30 seconds. Set zero for context and HTTP client deadlines alone. |
| `WithRetries(n)` | Allow up to `n` extra attempts, two by default, with backoff. Only replayable, idempotent requests or replayable requests with an `Idempotency-Key` qualify. A `Retry-After` delay over one minute returns the original `APIError` immediately. |
| `WithHeader(name, value)`, `WithUserAgent(value)` | Set a header or change the default user agent. Headers also apply to public operations. Use a scheme for credentials. |
| `WithRequestHook(hook)` | Modify a request after authentication on each attempt. Returning an error stops the request. |
| `WithResponseHook(hook)` | Inspect the final response before decoding, including error responses. Leave the body unread. |
| `WithHTTPClient(client)` | Provide a transport, cookie jar or custom redirect policy. The SDK declines redirects by default to avoid forwarding credentials. |

## Streaming and uploads

When an operation has more than one success media type, Bartolo generates
a method for each. Examples include `Create` and `CreateStream` for JSON
and SSE, or `Upload` and `UploadDownload` for JSON Lines and binary data.
For a matching boolean `stream` request field, a streaming method sets it
on a copy of the input.

```go
stream, err := client.Widgets.Events.Stream(ctx,
    demo.WidgetsEventsStreamParams{WidgetID: "abc"}, demo.WithTimeout(0))
if err != nil {
    return err
}
for event, err := range stream.All() {
    if err != nil {
        return err
    }
    fmt.Println(stream.ID(), stream.Event(), event.Type)
}
```

`All` closes the stream on exit. With `Next` and `Value`, defer `Close`
and check `Err` after the loop. Each SSE event or JSON line is limited
to 16 MiB. SSE payloads may model the entire frame, including a schema
with only `data`, or just the JSON inside it. Set `x-sdk-sse-envelope` on
the `text/event-stream` media type to override inference. See the
[Speakeasy SSE conventions](https://www.speakeasy.com/docs/sdks/customize/runtime/server-sent-events).

Use `File{Name: "data.txt", Reader: reader, ContentType: "text/plain"}` in
a multipart body. The caller owns the input reader. Close any returned
binary download with `defer body.Close()`.

## Keep custom code across generations

Add methods in ordinary Go files in the SDK package. For example, place
[this FirstID helper](../internal/sdkgen/testdata/custom.go) beside
`client.gen.go`. Bartolo creates `go.mod` if needed. If one already exists,
its module path must match and its Go directive must specify 1.24 or newer.
Bartolo leaves that manifest and its dependencies intact. It only replaces
its own fixed set of `*.gen.go` files after checking all destinations for
the generator header and refusing symlinks. Keep edits in separate files.

Run `make test-sdk` in Bartolo for runnable [widget client tests](../internal/sdkgen/testdata/client_test.go),
the [orq.ai client](../internal/sdkgen/testdata/orq_test.go) and
[additional wire formats](../internal/sdkgen/testdata/formats_test.go).
The [generation plan](sdk-generation.md#verification) explains how to include
another local schema.
