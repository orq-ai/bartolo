---
title: "Keep custom code"
description: "Extend a generated CLI or MCP server in Go and keep your own SDK helpers separate from the files Bartolo rewrites."
group: "Customize"
order: 36
label: "Custom code"
---

## Add a CLI command

Follow the [quickstart](/docs/quickstart/) to generate the combined Shelf binary. Open `cli/custom/register.go`. In a new project you can replace the starter function and imports with this file. In an existing project, merge the registration into your current function.

```go
package custom

import (
    "fmt"

    "github.com/spf13/cobra"
)

func Register(root *cobra.Command) {
    root.AddCommand(&cobra.Command{
        Use:   "about",
        Short: "Describe this library",
        Args:  cobra.NoArgs,
        Run: func(cmd *cobra.Command, args []string) {
            fmt.Fprintln(cmd.OutOrStdout(), "Shelf library")
        },
    })
}
```

```sh
bartolo sync
go build -o shelf ./cmd/shelf
./shelf about
```

The command prints `Shelf library`. Bartolo calls `custom.Register` after registering the generated commands, so you can also attach your own flags and middleware there.

## Modify an MCP tool

In the same file, import `github.com/orq-ai/bartolo/mcpserver`. Add the following inside `Register` to change what an MCP client sees.

```go
mcpserver.Use(
    mcpserver.PatchTool("books_get", func(t *mcpserver.ToolDef) {
        t.Description = "Look up a book by its catalog ID."
    }),
)
```

Rebuild and run `./shelf mcp list` to check the description. Use `AddTools` for your own tools, `RemoveTools` to drop named tools, and `KeepTools` for a fixed list. An unknown name in `KeepTools` fails startup so a renamed operation is visible.

## Add an MCP event

Use `AddEvents` for an event that is not a new item in a list. `Poll` answers one `events/poll` request. It gets the cursor of the previous poll, or an empty one to start from now, and must not depend on an earlier poll having reached this process.

```go
mcpserver.Use(
    mcpserver.AddEvents(mcpserver.EventDef{
        Name:        "stock.low",
        Description: "Fires when a book has fewer than five copies left.",
        Poll: func(ctx context.Context, poll *mcpserver.EventPoll) (*mcpserver.EventBatch, error) {
            events, next, err := lowStockSince(ctx, poll.Cursor, poll.MaxEvents)
            if err != nil {
                return nil, err
            }
            return &mcpserver.EventBatch{Events: events, Cursor: next}, nil
        },
    }),
)
```

Always return a cursor, including when there are no events. Set `Truncated` when delivery starts later than the cursor asked for, and `HasMore` when more events are waiting. Return an `*mcpserver.EventError` to refuse a poll with one of the extension's error codes. `RemoveEvents`, `PatchEvent` and `WrapEvents` adjust generated event types. Run `./shelf mcp events` to check the result.

## Extend SDKs

To add an API method across all 13 SDKs, keep the upstream schema and a second local file. Download [openapi.yaml](/openapi.yaml) and [extra.yaml](/extra.yaml) into the same directory. The extra file declares `GET /featured` and reuses the upstream `Book` schema.

```yaml
paths:
  /featured:
    get:
      operationId: featuredBook
      x-sdk-group: books
      x-sdk-name: featured
      responses:
        "200":
          description: The featured book
          content:
            application/json:
              schema: { $ref: "#/components/schemas/Book" }
```

Test the method on its own.

```sh
bartolo sdk generate openapi.yaml --language dart \
  --package shelf_sdk --extra-spec extra.yaml
```

For repeatable builds, add `extra_spec` to your project's `sdk` block. This example enables two packages.

```json
{
  "app_name": "shelf",
  "sdk": {
    "extra_spec": "extra.yaml",
    "languages": { "dart": {}, "elixir": {} }
  }
}
```

Run `bartolo generate openapi.yaml` once and `bartolo sync` on subsequent edits. With the [local server](/docs/quickstart/#make-a-local-request) running, try `final Book book = await client.books.featured();` in [Dart](/docs/dart/) or `{:ok, %Book{} = book} = Books.featured(client)` in [Elixir](/docs/elixir/).

The fragment can add paths, methods on existing paths and components. Every new operation needs a unique `operationId` and responses. Bartolo rejects attempts to replace existing methods or components. Put additional parameters on the new operation when the path already exists. Include the new ID if you use `sdk.operations`.

For [locked TypeScript and Python clients](/docs/migration/), use the same `extra_spec` setting alongside your existing lock. New methods use Bartolo’s native signatures. A name collision stops generation. You can rename the new method with `x-sdk-name`.

Only SDKs receive the extra calls. The upstream file, CLI, MCP tools and infrastructure mappings stay unchanged. For explicit inspection, run `bartolo sdk model openapi.yaml --extra-spec extra.yaml`.

## Keep handwritten SDK logic

Use a native wrapper or extension for business logic, like the `ReadingList.add` examples in [Dart](/docs/dart/) and [Elixir](/docs/elixir/). Regeneration replaces generated methods, so keep your own code in separate files.

In Go, add methods in another file in the same package or wrap the client. In TypeScript, pass your own `fetch` function. In Python, supply an HTTPX client. In [Rust](/docs/rust/), declare a custom module in `src/lib.rs`. In [Ruby](/docs/ruby/), require custom files from `lib/<gem>.rb`. The transport options in the [SDK guides](/docs/sdks/) work without editing generated files.

Use a wrapper or extension method for platform-specific behavior. Java and Kotlin accept a JDK HTTP client. C# and Unity accept an `HttpClient`. Swift accepts a `URLSessionConfiguration`. For PHP, pass headers, timeouts, and credential callbacks to the generated client.

If you already maintain integrations alongside a published SDK, see [preserving hooks during migration](/docs/migration/#keep-integrations).
