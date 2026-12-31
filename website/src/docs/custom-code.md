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

## Add an MCP App

You can [attach an app in `.bartolo.json`](/docs/mcp/#attach-an-mcp-app) without writing Go. Use `AddApp` when you build the HTML in code. An app in `.bartolo.json` can already name a tool you add in Go. This example assumes `booksHTML` is a string holding the HTML document.

```go
mcpserver.Use(
    mcpserver.AddApp(mcpserver.App{
        URI:   "ui://shelf/books",
        Name:  "books",
        HTML:  booksHTML,
        Tools: []string{"books_list"},
    }),
)
```

`AddApp` adds to the apps in the config. Each app needs its own URI. `CSP`, `Permissions`, `Domain` and `PrefersBorder` match the [configuration fields](/docs/configuration/#mcp-apps). `Permissions` takes the constants `PermissionCamera`, `PermissionMicrophone`, `PermissionGeolocation` and `PermissionClipboardWrite`.

`AppOnlyTools` names the [app-only tools](/docs/mcp/#app-only-tools) of the view, like `app_tools` in the config. `File` is the path [`--apps-dir`](/docs/mcp/#develop-a-view) reads the view from, relative to that directory, such as `apps/books.html`. It must stay inside the directory. An app without `File` always uses `HTML`. `HTML` is required even with `File`. It is the copy served without `--apps-dir`.

You can also set `ToolDef.Visibility` with `PatchTool`. This marks `books_get` as app-only without naming it in an app.

```go
mcpserver.Use(
    mcpserver.PatchTool("books_get", func(t *mcpserver.ToolDef) {
        t.Visibility = []mcpserver.Visibility{mcpserver.VisibleToApp}
    }),
)
```

The server needs at least one app for an app-only tool. It also fails to start if a tool is named in `AppOnlyTools` while its `Visibility` includes `VisibleToModel`.

`App.Tools` is how a tool is linked to a view, and a tool can be linked to one app only. Visibility is separate from the link and defaults to both `VisibleToModel` and `VisibleToApp`.

### Send data only to the view

Return a `mcpserver.ToolResult`, or a pointer to one, to attach `_meta` to a result. `Value` is handled like a bare return value and `Meta` is sent as the result's `_meta`. The view reads it from `params._meta` of `ui/notifications/tool-result`. The specification says `_meta` is not meant for the model's context, but the host decides, and the client always receives it, so do not put secrets there.

Error results carry no `Meta`. `DiscoverTools` and code mode pass on `Value` only. A wrapper added with `WrapAll` receives the `ToolResult` as the handler returned it, so a wrapper that inspects results must expect one.

This example adds a timestamp to each `books_list` result. Add `context` and `time` to the imports.

```go
mcpserver.Use(
    mcpserver.PatchTool("books_list", func(t *mcpserver.ToolDef) {
        next := t.Handler
        t.Handler = func(ctx context.Context, args map[string]any) (any, error) {
            value, err := next(ctx, args)
            if err != nil {
                return nil, err
            }
            return mcpserver.ToolResult{
                Value: value,
                Meta:  map[string]any{"example.library/fetchedAt": time.Now().Format(time.RFC3339)},
            }, nil
        }
    }),
)
```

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
