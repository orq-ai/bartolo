---
title: "The .bartolo.json file"
description: "Use the project file to select outputs, configure command behavior, and give each SDK its own names, paths, and transport defaults."
group: "Customize"
order: 31
label: "Configuration"
---

## Enable targets

Run `bartolo init` in the project directory to create `.bartolo.json`. Commit this file alongside your schema. Edit the existing file when you change targets, then run `bartolo sync` to refresh the scaffold and regenerate.

A top-level block enables each output. An empty object accepts its defaults.

| Blocks | What Bartolo builds |
| --- | --- |
| `"cli": {}` | A Go CLI |
| `"mcp": {}` | A standalone MCP server |
| `"cli": {}, "mcp": {}` | A CLI with an `mcp` subcommand |
| `"sdk": {}` | A Go SDK |
| `"sdk": { "languages": { "python": {} } }` | A Python SDK |

Combine blocks to ship several targets. Without any blocks or a legacy `targets` list, Bartolo defaults to CLI and MCP. If you have an older project with only an `mcp` metadata block, add `"cli": {}` to retain CLI commands.

Try the [target picker](/#configuration) to see the equivalent init command.

## Complete example

Start with `bartolo init shelf` and the [Shelf schema](/openapi.yaml). Replace `.bartolo.json` in this new project with the example below. It keeps read operations in the CLI and MCP server while generating all eleven SDK targets with every eligible operation.

```json
{
  "app_name": "shelf",
  "app_version": "0.1.0",
  "module_path": "shelf",
  "env_prefix": "SHELF",
  "serialization_format": "json",
  "api_key_env_var": "SHELF_API_KEY",
  "last_spec_path": "openapi.yaml",
  "cli": {},
  "commands": {
    "include": { "tags": ["Books"] },
    "exclude": { "commands": ["books create"] },
    "mcp": "selected"
  },
  "help_sections": ["Library"],
  "mcp": {
    "title": "Shelf",
    "description": "Find books in the library.",
    "list_ttl_seconds": 300
  },
  "sdk": {
    "name": "shelf",
    "client_name": "Client",
    "timeout_ms": 15000,
    "retries": 1,
    "languages": {
      "go": {
        "module": "example.com/shelf-go",
        "package": "shelf"
      },
      "typescript": {
        "package": "shelf-sdk",
        "output": "sdk/typescript"
      },
      "python": {
        "package": "shelf_sdk",
        "distribution": "shelf-sdk",
        "retries": 0
      },
      "rust": {
        "crate": "shelf-sdk"
      },
      "ruby": {
        "gem": "shelf-sdk",
        "module": "ShelfSDK"
      },
      "php": { "package": "shelf/shelf-sdk", "namespace": "ShelfSdk" },
      "java": { "package": "shelf-sdk", "namespace": "shelf.sdk" },
      "kotlin": { "package": "shelf-sdk-kotlin", "namespace": "shelf.sdk.kotlin" },
      "csharp": { "package": "Shelf.Sdk", "namespace": "ShelfSdk" },
      "unity": { "package": "com.shelf.sdk", "namespace": "ShelfSdk" },
      "swift": { "package": "shelf-sdk", "namespace": "ShelfSdk" }
    }
  }
}
```

Run `bartolo sync`, rebuild with `go build -o shelf ./cmd/shelf`, then inspect `./shelf books --help` and `./shelf mcp list`. The Python SDK disables retries. The other SDKs inherit one retry.

## Project fields

| Key | Meaning |
| --- | --- |
| `app_name` | Project name and generated command name. |
| `app_version` | Version of the generated application. Starts at `0.1.0`. |
| `module_path` | Go module path of the CLI or MCP project. Match the `module` line in `go.mod`. Configure the Go SDK module separately. |
| `env_prefix` | Prefix for runtime environment variables, such as `SHELF`. |
| `api_key_env_var` | Name of the environment variable holding the API key. Keep secrets out of the config. |
| `serialization_format` | Default serialization format. Use `json`, `yaml`, or `toon`. Interactive table output is separate. |
| `last_spec_path` | Path recorded by generation. Use a relative path to keep it portable. |
| `bartolo_version` | Generator version written by Bartolo. Pin the installer separately for repeatable builds. |
| `bartolo_replace_path` | Local Go module replacement for developing Bartolo itself. Avoid committing a machine-specific path. |
| `commands` | Include and exclude selectors plus the [MCP selection policy](/docs/filtering/). |
| `help_sections` | Ordered titles for top-level help. Unlisted sections follow the configured ones. |

## MCP options

Configure these inside `mcp`. Transport and authentication are selected at [runtime](/docs/mcp/#run-over-http).

| Key | Meaning |
| --- | --- |
| `title`, `description`, `website_url` | Metadata presented to MCP clients. |
| `icons` | Array of icons with `src` and optional `mime_type` and `sizes`. |
| `list_ttl_seconds` | How long clients can cache discovery and tool listings. Defaults to 300 seconds. |
| `trace_context` | Forward W3C trace context to the API. Defaults to true. |
| `protocol_versions` | Restrict negotiation to a list of supported revisions. Omit for the normal supported set. |
| `server_card` | Publish an HTTP server card. Set a reverse-DNS `name` and a server `description` in the parent block. Optional keys are `endpoint`, `public_url`, and `repository`. |

## SDK options

Use `sdk.languages` to enable one or more [SDK targets](/docs/sdks/#generate-one-package). An empty map is invalid. If you omit the entire map, Bartolo generates Go.

| Key | Meaning |
| --- | --- |
| `name` | Base name for package and module defaults. |
| `client_name` | Public client class or type. Defaults to `Client`. |
| `user_agent` | User-Agent string for outgoing requests. |
| `timeout_ms` | Request timeout in milliseconds. Use `0` to disable the default timeout. |
| `retries` | Retry budget for eligible requests. Defaults to two. Use `0` to disable retries. |
| `operations` | Allowlist of exact OpenAPI operation IDs for all languages. Omit for all eligible methods. |

The first five settings can be overridden inside a language block. Each language also accepts `package`, `output`, and `type_names`. The default output is `sdk/<language>`. Map schema origins to public names in `type_names`.

- **Go** accepts `module` for the Go import path.
- **TypeScript** uses `package` for the npm name. **Python** uses it for the import name and `distribution` for the package index.
- [Rust](/docs/rust/) accepts `crate` as an alias for `package`. [Ruby](/docs/ruby/) accepts `gem` as an alias and `module` for the top-level Ruby constant. Pick one spelling for the package name.
- [PHP](/docs/php/) separates its Composer `package` from its PHP `namespace`. In JSON, write nested namespaces with escaped backslashes, such as `"Example\\Shelf"`.
- [Java](/docs/java/) and [Kotlin](/docs/kotlin/) use `package` for the Maven artifact ID and `namespace` for the Maven group and source package. Keep their coordinates distinct.
- [C#](/docs/csharp/) and [Unity](/docs/unity/) use `namespace` for the C# namespace. Unity uses it for the assembly name too. [Swift](/docs/swift/) uses it for the module and product.
- All targets except Go use `version` when creating package manifests. Manage subsequent version changes in those files.
- Only TypeScript and Python support `lock` and `strict_validation` for [SDK migrations](/docs/migration/). A lock pins published names. Omit `sdk.operations` and `type_names` when you use one.

## Upgrade an older file

A legacy `targets` array is converted to blocks on the next successful `generate` or `sync`. If a target has a block but is missing from the list, add it to the list or remove its block before generating. The legacy `default_output_format` key is read as `serialization_format`.
