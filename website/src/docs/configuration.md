---
title: "The .bartolo.json file"
description: "Use the project file to select outputs, configure command behavior, and give each SDK its own names, paths, and transport defaults."
group: "Customize"
order: 33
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
| `"terraform": {}` | A Terraform and OpenTofu provider |
| `"operator": {}` | A Kubernetes operator and CRDs |

Combine blocks to ship several targets. Without any blocks or a legacy `targets` list, Bartolo defaults to CLI and MCP. If you have an older project with only an `mcp` metadata block, add `"cli": {}` to retain CLI commands.

Try the [target picker](/#configuration) to see the equivalent init command.

## Complete example

Start with `bartolo init shelf` and the [Shelf schema](/openapi.yaml). Replace `.bartolo.json` in this new project with the example below. It keeps read operations in the CLI and MCP server while generating all 13 SDK targets with every eligible operation.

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
      "swift": { "package": "shelf-sdk", "namespace": "ShelfSdk" },
      "dart": { "package": "shelf_sdk" },
      "elixir": { "package": "shelf_sdk", "namespace": "ShelfSdk" }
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
| `mode` | Default tool interface. Choose `normal` (default), `code` or `both` for [two HTTP endpoints](/docs/mcp/#code-mode-for-large-apis). The last two include the JavaScript interpreter. |
| `code_mode` | Set to `true` to include the interpreter even with `mode` set to `normal`. The binary then accepts `--mode` and `--code-mode`. |
| `code_mode_endpoint` | Alternate HTTP path in `both` mode. Defaults to the primary endpoint followed by `/code`. |
| `setup_page` | Serve a public HTML connection guide with a copyable client configuration. Requires `server_card`. Defaults to `false`. |
| `icons` | Array of icons with `src` and optional `mime_type` and `sizes`. |
| `list_ttl_seconds` | How long clients can cache discovery results, tool and resource listings, and resource reads. Defaults to 300 seconds. |
| `trace_context` | Forward W3C trace context to the API. Defaults to true. |
| `protocol_versions` | Restrict negotiation to a list of supported revisions. Omit for the normal supported set. |
| `server_card` | Publish an HTTP server card. Set a reverse-DNS `name` and a server `description` in the parent block. Optional keys are `endpoint`, `public_url`, and `repository`. |
| `apps` | Array of [MCP Apps](#mcp-apps), HTML views linked to tools. |

## MCP Apps

Each entry in `mcp.apps` describes one HTML view. `uri`, `name` and `html` are required. See [how to attach an app](/docs/mcp/#attach-an-mcp-app).

```json
{
  "mcp": {
    "apps": [
      {
        "uri": "ui://shelf/books",
        "name": "books",
        "html": "apps/books.html",
        "tools": ["books_list"],
        "app_tools": ["books_get"],
        "csp": { "resource_domains": ["https://covers.example"] },
        "permissions": ["clipboardWrite"],
        "prefers_border": true
      }
    ]
  }
}
```

| Key | Meaning |
| --- | --- |
| `uri` | Resource URI. It must start with `ui://`, name a host or a path, like `ui://shelf/books`, and be unique. |
| `name` | Resource name. |
| `title`, `description` | Display name and summary of the view. |
| `html` | Path to the HTML file, relative to the directory of `.bartolo.json`. The file must be UTF-8. A missing, empty or non-UTF-8 file stops generation. The server can also [read it from disk](/docs/mcp/#develop-a-view) while you work on it. |
| `tools` | Exact names of the tools whose results the view renders. A tool can link to only one app, which generation checks. A name with no tool stops the server and `mcp list`, not generation, because the name can belong to a tool added in Go. Without `tools` the app is served as a resource, but no tool opens it. |
| `app_tools` | Exact names of the [app-only tools](/docs/mcp/#app-only-tools), which the view can call and the model is not offered. Several apps can name the same tool. Names are checked like those under `tools`. |
| `csp` | Origins the view needs. `connect_domains` covers network requests, `resource_domains` covers scripts, styles, images, fonts and media, `frame_domains` covers nested frames and `base_uri_domains` covers the document base URI. Each entry is one source, such as `https://api.acme.example`, without spaces, `;` or `,`. Wildcard subdomains such as `https://*.acme.example` are passed through as written. |
| `permissions` | Browser features the view asks for. Use `camera`, `microphone`, `geolocation` or `clipboardWrite`, each at most once. |
| `domain` | Dedicated sandbox origin to ask the host for. The format depends on the host. |
| `prefers_border` | Ask the host to draw (`true`) or omit (`false`) a border. Omit the key to let the host decide. |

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
| `extra_spec` | Path to a local YAML or JSON fragment with [extra SDK calls](/docs/custom-code/#extend-sdks). Relative paths start at the project directory. |

The first five settings can be overridden inside a language block. Each language also accepts `package`, `output`, and `type_names`. The default output is `sdk/<language>`. Map schema origins to public names in `type_names`.

- **Go** accepts `module` for the Go import path.
- **TypeScript** uses `package` for the npm name. **Python** uses it for the import name and `distribution` for the package index.
- [Rust](/docs/rust/) accepts `crate` as an alias for `package`. [Ruby](/docs/ruby/) accepts `gem` as an alias and `module` for the top-level Ruby constant. Pick one spelling for the package name.
- [PHP](/docs/php/) separates its Composer `package` from its PHP `namespace`. In JSON, write nested namespaces with escaped backslashes, such as `"Example\\Shelf"`.
- [Java](/docs/java/) and [Kotlin](/docs/kotlin/) use `package` for the Maven artifact ID and `namespace` for the Maven group and source package. Keep their coordinates distinct.
- [C#](/docs/csharp/) and [Unity](/docs/unity/) use `namespace` for the C# namespace. Unity uses it for the assembly name too. [Swift](/docs/swift/) uses it for the module and product.
- [Dart](/docs/dart/) uses a lowercase Pub package name. [Elixir](/docs/elixir/) uses a lowercase Mix app name and a PascalCase `namespace`. Use underscores to separate package name words.
- All targets except Go use `version` when creating package manifests. Manage subsequent version changes in those files.
- Only TypeScript and Python support `lock` and `strict_validation` for [SDK migrations](/docs/migration/). A lock pins published names. Omit `sdk.operations` and `type_names` when you use one. You can add new methods with `sdk.extra_spec`.

## Infrastructure targets

Use the [managed Shelf schema](/managed.yaml) in a fresh directory. It already contains a resource mapping. Save this project as `.bartolo.json` and run `bartolo generate managed.yaml`. Each target has its own Go module.

```json
{
  "app_name": "shelf",
  "terraform": {
    "name": "shelf",
    "address": "registry.terraform.io/local/shelf",
    "module": "example.com/terraform-provider-shelf",
    "output": "terraform"
  },
  "operator": {
    "group": "shelf.example.com",
    "version": "v1alpha1",
    "module": "example.com/shelf-operator",
    "output": "operator",
    "resync_seconds": 60,
    "image": "registry.example.com/shelf/operator:v1.0.0"
  }
}
```

The provider address ends with the provider name. Change the namespace and module before distributing it. The operator group defaults to `<app>.example.com`. Choose a domain you control. A positive `resync_seconds` sets the drift check interval up to 86,400 seconds. Zero uses the 60-second default. Set `image` to a registry reference with an explicit tag or sha256 digest. The local development image is the default. Keep all output directories separate.

## Resource mappings

Set `x-bartolo-resources` in OpenAPI or add a top-level `resources` block to `.bartolo.json`. Use a unique snake_case key for each resource. Defining the same key in both places fails. For a schema without the extension, this mapping would match the managed Shelf operations.

```json
{
  "resources": {
    "book": {
      "create": "createBook",
      "read": "getBook",
      "update": "updateBook",
      "delete": "deleteBook",
      "replace": ["edition"],
      "kind": "Book",
      "plural": "books"
    }
  }
}
```

| Setting | Meaning |
| --- | --- |
| `read` | Required GET operation ID. The path must identify one resource. On its own it generates a Terraform data source. |
| `create`, `delete` | Supply both POST and DELETE operation IDs for a managed resource. |
| `update` | Optional PATCH or PUT operation ID. Fields absent from the update body require replacement. |
| `id` | String or integer field in the read and create responses. Defaults to `id`. A natural key such as `key` must remain stable. |
| `id_param` | Resource ID parameter in the GET path. Defaults to the last path parameter. Other path parameters identify parents. |
| `idempotent_create` | Defaults to `false`. Enable only if replaying the same POST with the same `Idempotency-Key` returns one stable ID. A keyed provider requires `idempotency_key` on the resource. |
| `response_path` | Dot-separated path to the resource object in both create and read responses, such as `data.book`. |
| `replace` | Input field names whose changes require replacement. |
| `input_only` | Inputs with no comparable response, such as a model name that GET expands to an object. Drift cannot be detected for those values. |
| `sensitive` | Mark attributes sensitive in Terraform. Sensitive inputs are rejected for Kubernetes. |
| `ignore` | Omit optional fields. Required inputs cannot be omitted. |
| `kind`, `plural` | Kubernetes names. Defaults use the resource key in PascalCase and the lowercased kind followed by `s`. |

If POST and GET both return `{"identity":{"_id":"42","display_name":"Ada"}}`, set `"response_path": "identity"` and `"id": "_id"` in the resource mapping. Omit `response_path` for a flat object. Bartolo also recognizes a single required wrapper named after the resource when it contains the mapped ID. For `identity` resources use `"plural": "identities"` before installing the CRD.

Use the API's wire names in the field lists. Parent path parameters must match across operations. The create path omits only the resource ID. Both targets use JSON objects, bearer tokens or API keys in headers. Required query parameters, recursive shapes and multi-step workflows need custom code.

See the [Terraform and OpenTofu provider](/docs/terraform/) and [Kubernetes operator](/docs/operator/) guides for build and lifecycle examples.

## Upgrade an older file

A legacy `targets` array is converted to blocks on the next successful `generate` or `sync`. If a target has a block but is missing from the list, add it to the list or remove its block before generating. The legacy `default_output_format` key is read as `serialization_format`.
