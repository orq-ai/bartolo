---
title: "Keep custom code"
description: "Extend a generated CLI or MCP server in Go and keep your own SDK helpers separate from the files Bartolo rewrites."
group: "Customize"
order: 34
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

## Extend SDKs

Keep handwritten files separate from the generated client. In Go, add methods in another file in the same package or wrap the client. In TypeScript, pass your own `fetch` function. In Python, supply an HTTPX client. In [Rust](/docs/rust/), declare a custom module in `src/lib.rs`. In [Ruby](/docs/ruby/), require custom files from `lib/<gem>.rb`. The transport options in the [SDK guides](/docs/sdks/) work without editing generated files.

Use a wrapper or extension method for platform-specific behavior. Java and Kotlin accept a JDK HTTP client. C# and Unity accept an `HttpClient`. Swift accepts a `URLSessionConfiguration`. For PHP, pass headers, timeouts, and credential callbacks to the generated client.

If you already maintain integrations alongside a published SDK, see [preserving hooks during migration](/docs/migration/#keep-integrations).
