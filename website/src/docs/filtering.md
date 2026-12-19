---
title: "Select operations"
description: "Generate a smaller CLI, give agents a different tool catalog, or publish a client with only selected methods."
group: "Customize"
order: 34
label: "Filter operations"
---

## Filter commands

Put `commands` in [.bartolo.json](/docs/configuration/). This fragment keeps operations tagged `Books` except for the create command.

```json
{
  "commands": {
    "include": { "tags": ["Books"] },
    "exclude": { "commands": ["books create"] },
    "mcp": "selected"
  }
}
```

Include matches are combined with **or**. Omitting `include` starts with every eligible command. Exclusions run last and win over inclusions. A selector value that matches nothing fails generation, as does a selection that leaves no commands.

| Selector | Match against | Shelf example |
| --- | --- | --- |
| `tags` | Names in the OpenAPI document | `Books` |
| `sections` | Resolved help sections | `Library` |
| `groups` | Resolved command groups | `books` |
| `commands` | Full command paths without the binary or arguments | `books get` |

A filtered command keeps its underlying Go client function available to handwritten code.

## Choose MCP tools

The default `commands.mcp` value, `selected`, makes the server follow the CLI selection. Set it to `all` to consider the whole schema for MCP, including commands dropped by the selectors. Operations excluded by `x-bartolo-mcp-ignore` or unsupported shapes remain unavailable.

To narrow the catalog only at startup, use [MCP runtime filters](/docs/mcp/#limit-available-tools).

## Select SDK methods

CLI filters do not affect SDKs. To generate only the two reads for every enabled SDK, use exact `operationId` values in the `sdk` block.

```json
{
  "sdk": {
    "operations": ["getBook", "listBooks"],
    "languages": { "go": {}, "python": {} }
  }
}
```

Keep the block with any other project targets you need. Model declarations remain available. Omit `operations` for a client with a published naming lock.

## Exclude at the source

Use [OpenAPI extensions](/docs/extensions/) when an exclusion belongs to the schema and should travel with it.

| Operation annotation | Excludes the operation from |
| --- | --- |
| `x-bartolo-ignore: true` | CLI, MCP, and SDKs |
| `x-bartolo-cli-ignore: true` | CLI commands only |
| `x-bartolo-mcp-ignore: true` | MCP tools only |
| `x-sdk-ignore: true` | SDKs only |

To undo a shared Bartolo ignore flag, remove the key. Its presence is what matters. The SDK-specific `x-sdk-ignore` flag reads the boolean value.
