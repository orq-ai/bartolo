---
title: "OpenAPI extensions"
description: "Give generated commands and methods names that fit your product while keeping the API routes and JSON keys intact."
group: "Customize"
order: 35
label: "OpenAPI extensions"
---

## Group commands

Open the [Shelf schema](/openapi.yaml). To move the list operation under a nested command, add or replace these keys on `GET /books`, keeping its parameters and responses.

```yaml
operationId: listBooks
x-bartolo-group: [library, books]
x-bartolo-name: list
x-bartolo-aliases: [ls]
x-bartolo-beta: true
x-bartolo-description: List books on this shelf
```

After regenerating, try `./shelf library books list --help`. A list creates a nested hierarchy. A single string such as `Library Books` produces one group called `library-books`. If you use exact command filters, update their paths when renaming groups.

## Improve CLI help

- Put `x-bartolo-help-section: Library` on the `Books` tag to group related commands in help. Order sections with `help_sections` in the project file.
- Put `x-bartolo-beta: true` on an operation, group, or flag to label it in CLI help. Use `false` on an individual operation to override a beta group.
- Use `x-bartolo-hidden` to hide a command from normal help. See [operation filters](/docs/filtering/) to exclude it from generation.
- Use `x-bartolo-list-fields` to specify the fields and order of table columns. A nonempty list also marks a collection.

```yaml
x-bartolo-list-fields:
  - id
  - path: title
    label: Book title
```

## Adjust MCP tools

By default, the tool name follows the command group and leaf. To exclude a single operation, set `x-bartolo-mcp-ignore: true`. For a destructive action exposed as a POST, add a destructive hint so clients can request confirmation.

```yaml
x-bartolo-mcp-hints:
  destructive: true
```

The hint can add a warning. A value of `false` cannot remove one. Use the actual API’s authorization controls to enforce access.

## SDK names

Set SDK names independently of the CLI. This example keeps `books.list` for TypeScript, creates `Books.ListAll` for Go, and uses `books.list_all` for Python, Rust, and Ruby.

```yaml
x-sdk-group: books
x-sdk-name: list
x-sdk-go: { name: ListAll }
x-sdk-python: { name: list_all }
x-sdk-rust: { name: list_all }
x-sdk-ruby: { name: list_all }
x-sdk-php: { name: listAll }
x-sdk-java: { name: listAll }
x-sdk-kotlin: { name: listAll }
x-sdk-csharp: { name: listAll }
x-sdk-unity: { name: listAll }
x-sdk-swift: { name: listAll }
x-sdk-dart: { name: listAll }
x-sdk-elixir: { name: list_all }
```

`x-sdk-group` accepts a dotted path or a list. Language overrides accept `group`, `name`, and `ignore`. Use `x-sdk-name` on a field or parameter to adjust the SDK name without changing the wire key. Existing Speakeasy annotations are fallbacks when a matching `x-sdk-` annotation is absent.

Use the target ID after `x-sdk-`. The C# and Unity clients append `Async`, so `listAll` becomes `ListAllAsync`. Renaming a [discriminator field](/docs/unions/) changes the SDK spelling and keeps the original wire key.

## Timeouts and streams

Set `x-sdk-timeout` on the operation in milliseconds. Put the two streaming settings under the response’s `text/event-stream` media type.

```yaml
get:
  operationId: watchBooks
  x-sdk-timeout: 60000
  responses:
    "200":
      description: Stream of books
      content:
        text/event-stream:
          x-sdk-sse-sentinel: "[DONE]"
          x-sdk-sse-envelope: false
          schema:
            $ref: "#/components/schemas/Book"
```

Here, `[DONE]` ends the stream and each `data:` payload contains a `Book`. Set `x-sdk-sse-envelope` to `true` if the schema describes the whole event frame. Omit it to let Bartolo infer the shape.

The [repository reference](https://github.com/orq-ai/bartolo#schema-shaping) also covers waiters, validation overrides, and compatibility aliases.
