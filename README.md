# Bartolo

Bartolo generates a Go CLI, an MCP server and [13 SDK targets](https://withbartolo.dev/docs/sdks/) from one OpenAPI schema. Map resource operations to generate a [Terraform and OpenTofu provider or a Kubernetes operator](docs/infrastructure.md). Ship them together or separately.

It is designed for teams that want more than a thin REST wrapper. The generated CLIs are readable for humans, stable for agents, and practical to ship inside real product workflows.

Follow the [Shelf quickstart](website/src/docs/quickstart.md) to try a sample API, or [run the documentation website locally](website/README.md).

## Why Bartolo

- Generates grouped commands from tags or `x-bartolo-group`, so large APIs feel like product CLIs instead of flat path dumps.
- Supports `openapi.yaml`, `openapi.yml`, and `openapi.json`.
- Handles common OpenAPI 3.1 schema shapes in addition to OpenAPI 3.0.
- Infers API key and bearer auth, including predictable env vars like `MY_CLI_API_KEY`.
- Ships generated CLIs with built-in `doctor`, `request`, and `default-format` commands.
- Persists config with Viper and exposes machine-friendly JSON output by default.
- Produces per-CLI README docs so downstream consumers immediately see auth, first-run, and grouped command flows.

## Quickstart

Install Bartolo:

```sh
go install github.com/orq-ai/bartolo@latest
```

If `bartolo` is not found afterwards, Go most likely installed it into
`$(go env GOBIN)` or, when `GOBIN` is unset, `$(go env GOPATH)/bin`.

For `zsh`, add Go's bin directory to your shell config:

```sh
echo 'export PATH="$(go env GOPATH)/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
```

Create a new generated CLI:

```sh
mkdir my-cli
cd my-cli

# Interactive: asks for the CLI name and default output format
bartolo init

# Or fully scripted
bartolo init my-cli

# Generate from either YAML or JSON
bartolo generate openapi.yaml
# or
bartolo generate openapi.json

go mod tidy
go build -o my-cli
./my-cli -o json doctor
./my-cli --help
```

The default output format is `table`, for every generated CLI: list commands
render a table on a terminal, and everything else — a piped or redirected run,
a non-list command, a response that is not a collection — serializes instead. A
list that cannot be tabulated at a terminal says so on stderr rather than
quietly serializing.

`bartolo init --serialization-format` picks what that serialization is (`json`
by default, since a pipe usually feeds a script; a CLI aimed at models might
pick `toon`). It does not decide whether tables render — that is a per-machine choice, and pinning anything but
`table` turns them off:

```sh
./my-cli default-format yaml   # no tables, YAML everywhere
./my-cli default-format table  # tables back
```

## What You Get

Every generated CLI starts with a useful operator surface:

- `doctor` shows config, auth source, and selected server.
- `auth profile add --server` and `auth setup --server` bind a profile to its own API base URL, so staging, self-hosted, and local profiles resolve without repeating the flag.
- `auth profile use`, `auth profile clear`, and `auth profile current` pick, drop, and show the active profile, so `--profile` does not have to be repeated.
- `auth profile remove <name>` (aliases `rm`, `delete`) deletes a stored profile without hand-editing `credentials.json`. Removing the profile chosen with `auth profile use` also drops that stored choice; a `--profile` flag or `<PREFIX>_PROFILE` naming it is the caller's to clear. It does not prompt, unlike a generated `DELETE`: nothing server-side is destroyed.
- There is no implicit profile: credentials come from the environment until one is named or chosen, and a profile is auto-selected whenever none is currently active — including right after `auth profile clear`.
- A profile in force is authoritative for its key and takes precedence over the environment; the server is not held to the same rule — a profile saved without `--server` still falls through to `<PREFIX>_SERVER`. See the generated CLI's own README for the exact resolution order, which differs for the key and the server.
- `request` provides a raw escape hatch for unmodeled endpoints.
- `default-format` shows or persists the preferred default output format.
- `-o table` (the default) renders list commands as a table on a terminal, and falls back to the CLI's serialization format elsewhere; `-o json|yaml|toon` picks a serialization for one run, and `--columns id,name` picks the table's columns.
- `-o`/`--output-format` and `-j`/`--jmespath` make automation and projection straightforward. `--raw` is not a format: it unwraps a scalar result, printing a string unquoted and a list of scalars one per line, which is what a shell wants back from a projection — and it suppresses the table, falling back to the serialized form.
- An operation whose spec declares a non-JSON success type (CSV, JSON Lines, binary) answers with a file. The command streams it to stdout, copying binary files byte for byte and ending text types (`text/*`, JSON Lines, NDJSON) with a newline, and gets `--output-file`, which leaves no partial file if the download fails. `--jmespath` is an error on a file. The generated Go function and the MCP tool return the body as a string.
- An operation whose spec declares `text/event-stream` among its success types prints server-sent events as they arrive when the server answers with a stream: the data of each event as one line of JSON, compacted, or as a JSON string when it is not JSON, until the stream ends or sends `[DONE]`. Pipe it to `jq` to pick fields. The command exits 1 after the stream if an event that ends a run in failure came through (named or typed `error`, `response.failed`, `agents.error`, `agents.timeout` or `event.agents.errored`, or carrying a non-empty `error` field). `--jmespath` is an error on a stream. A JSON answer from the same operation is formatted as usual. The MCP tool cannot hold a stream open, so it returns an error that asks for the request without streaming.
- Generated flags never shadow a global: a body field or parameter named after one (`raw`, `profile`, `output-format`, ...) is exposed as `--body-<name>` or `--param-<name>`.
- Grouped nouns like `prompts`, `files`, or `human-evals` feel closer to a product CLI than a path translator.
- String parameters and body fields with an `enum` list their values in `--help` and complete them in the shell. A value is matched exactly first. When every value is upper-case `SCREAMING_SNAKE_CASE` and there are at least two, the `_`-delimited prefix they all share is left off in help and completion, shown lowercase, and matched next, case-insensitively: `--status completed` sends `INSIGHT_RUN_STATUS_COMPLETED`. Only then is the whole value matched case-insensitively, so every name help lists sends the value it was listed for. A `<PREFIX>UNSPECIFIED` value is left out of help and completion but is still accepted. A value that matches more than one enum value is an error, and so is one that matches none. Other enums (lowercase, mixed case, or a single value) are listed as written and only matched case-insensitively. The same rules apply to shorthand bodies (`status: completed`) and nullable enum flags, not to `--from-file` or stdin bodies. `x-bartolo-no-validate` on a parameter or body field drops its enum list and check.
- Duration fields accept `7d`, `24h`, `90m`, `2w`, `1h30m`, `604800s` or a bare number of seconds (`604800`, `1.5`, at most nine decimals), and send `<seconds>s`: `007` is sent as `7s`. Every form reaches the full protobuf range of about 10000 years. A field is a duration only when its schema carries the pattern protobuf publishes for `google.protobuf.Duration`, `^-?(?:0|[1-9][0-9]{0,11})(?:\.[0-9]{1,9})?s$`. `format: duration` is not enough, since in OpenAPI it means ISO 8601, which is not accepted. `x-bartolo-no-validate` turns the normalization off. This applies to generated flags and shorthand, not to `--from-file` or stdin bodies.

## MCP

By default, the generated CLI is also a [Model Context Protocol](https://modelcontextprotocol.io) server. Running `generate` emits an `mcp` subcommand that exposes the API's operations as MCP tools for clients such as Claude Code, Claude Desktop, and Cursor. Generated servers speak MCP **2026-07-28** (stdio and stateless Streamable HTTP) through the official Go SDK. Older clients still connect via SDK protocol negotiation.

What gets generated:

- An `mcp` subcommand on the CLI (`my-cli mcp`) that serves over stdio by default.
- One tool per eligible operation, named `<group>_<leaf>` (or just the leaf for ungrouped ops).
- A JSON Schema (2020-12) input schema per tool, derived from the operation's path/query/header params and JSON request body. Arguments are validated against it before any request is sent. `oneOf` is emitted as `anyOf`: OpenAPI unions rarely make their branches mutually exclusive, and several model providers accept only `anyOf`.
- Top-level arguments keep up to 600 characters of guidance. Nested fields keep their first sentence. After six levels the generator keeps the type and a short description. OpenAPI `int32` inputs get explicit bounds, including any tighter limits from the API.
- The first successful JSON response supplies the output schema. It keeps short field descriptions and four levels of structure, shares identical fields across alternatives and allows nested nulls. The generator omits strict response constraints so a small upstream change does not invalidate a completed operation. Operations that only return HTTP 204 or 205 report success with an empty object.
- Results returned as `structuredContent` (plus a JSON text block). A non-object response is wrapped as `{"result": ...}`. Upstream API errors surface as `isError` tool results with a structured `{status, body}` payload (body redacted like the CLI's) rather than protocol errors.
- Tool annotations derived from the HTTP method: `readOnlyHint` for GET/HEAD, `destructiveHint` for PUT/PATCH/DELETE, `idempotentHint` for GET/HEAD/PUT/DELETE, and `openWorldHint` false (closed API domain). `x-bartolo-mcp-hints` overrides any of them per operation (see [Schema Shaping](#schema-shaping)).
- Agent Skills, when `mcp.skills.dir` in `.bartolo.json` names a directory of them. `generate` validates and embeds the files, and the server offers them through the MCP Skills extension (SEP-2640). To take the skills from another git repository, set `mcp.skills.source` and run `bartolo skills fetch` before `bartolo sync`. See [Serve Agent Skills](website/src/docs/mcp.md#serve-agent-skills).
- Cancelling a tool call (or dropping its HTTP request) aborts the upstream API request.
- Outbound auth reuses the CLI's existing runtime, so the same env vars and profiles authenticate MCP tool calls.

Inspect the tool manifest without a client. Use `mcp list --skills` to list the skills.

```sh
my-cli mcp list
```

### Code mode for large APIs

Set `mcp.mode` in `.bartolo.json`, run `bartolo generate openapi.yaml` and rebuild.
Use `normal` for individual tools, `code` for `search` and `execute` or `both`
for two HTTP paths on one listener. With `both`, the default paths are
`/mcp` and `/mcp/code`. Both use the same credentials and operation filters.
Clients with their own code execution can use the normal path.

Choosing `code` or `both` includes the JavaScript interpreter. Setting
`"code_mode": true` also includes it while keeping `normal` as the default.
Override the selection at launch with `--mode`. The original `--code-mode`
flag remains an alias for `--mode code`.

```sh
my-cli mcp list --code-mode
my-cli mcp --code-mode --read-only
my-cli mcp --code-mode --groups books --http 127.0.0.1:8484 --http-auth forward
my-cli mcp --mode both --http 127.0.0.1:8484 --http-auth forward
```

Call `search` with `{}` for groups, `{"query":"books"}` for operations, or
`{"name":"books_get"}` for a schema. Pass `execute` an async JavaScript
function body such as `{"code":"return await call('books_get', {id:'42'})"}`.
The returned JSON is under `result`. The interpreter has no host filesystem,
network or module loader. Each call goes through the selected operation's
input validation, wrappers and credentials. `--tools`, `--groups` and
`--read-only` restrict both discovery and execution.

Review the whole script before approving it. List each approved operation
name once in `write_operations`. Duplicate names stop the script before any
API calls. The upstream API still checks permissions. A script can issue up to
eight calls in 15 seconds. Earlier writes persist if a later call fails.
See the [code mode guide](website/src/docs/mcp.md#code-mode-for-large-apis)
for limits and an example.

### stdio quickstart

Add the server to Claude Code:

```sh
claude mcp add my-cli -- my-cli mcp
```

Or configure Claude Desktop (`claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "my-cli": {
      "command": "my-cli",
      "args": ["mcp"],
      "env": {
        "MY_CLI_API_KEY": "your-token"
      }
    }
  }
}
```

Replace `MY_CLI_API_KEY` with the auth env var your CLI reports under `my-cli doctor`.

### HTTP mode

Serve over Streamable HTTP instead of stdio. HTTP is **stateless** (MCP 2026-07-28): each request is self-describing and there is no session, so any number of replicas can run behind a plain load balancer. `server/discover` and `tools/list` results carry a five-minute `ttlMs`, with `cacheScope: private` whenever inbound auth is on.

```sh
my-cli mcp --http 127.0.0.1:8484
```

Inbound auth for HTTP is selected with `--http-auth`:

- `none` (default) — allowed only on a loopback address unless `--http-insecure` is set.
- `bearer` — a static token read from the `<PREFIX>_MCP_TOKEN` env var, compared in constant time.
- `oauth` — an OAuth 2.1 resource server that validates JWTs against the authorization server's JWKS (`--http-oauth-issuer`, `--http-oauth-audience`, and optional `--http-oauth-jwks`/`--http-oauth-scopes`).
- `forward` — for a hosted server that fronts its own API. Every request must carry the caller's API key (`Authorization: Bearer <key>`), and each tool call reaches the API with that key instead of the server's configured credentials, so the API applies the caller's own permissions, workspace scoping, and rate limits. The server needs no API credential of its own. Use it only when the inbound token is a credential for the upstream API itself, never for tokens issued to the MCP server.

Except under `forward`, the inbound HTTP credential only authorizes the request; it is never forwarded to the upstream API.

For OAuth in dual mode, set the audience to the full public primary URL. Register both endpoint URLs with your authorization server. For example, `https://api.example.com/mcp` and `https://api.example.com/mcp/code` each have their own audience, bearer challenge and RFC 9728 metadata at `/.well-known/oauth-protected-resource/mcp` and `/.well-known/oauth-protected-resource/mcp/code`. A custom `--code-mode-endpoint` replaces the second path. The built-in JWT handler also serves the primary metadata at the origin-level URL for existing clients.

Hosted servers that exchange MCP OAuth tokens for API keys can use `mcpserver.ForwardOAuth` with `--http-auth forward`. Its callback receives each active endpoint's public resource and metadata URLs at startup. Bind the token exchange and any credential cache to that resource.

`GET /healthz` and `GET /readyz` answer `200 ok` without auth, for load balancers and orchestrator probes.

Cross-origin browser requests are refused with 403 unless their origin is listed in `--http-allowed-origins` (full origins, e.g. `https://app.example.com`). Same-origin requests and non-browser clients, which send no `Origin`, are unaffected.

### Filtering tools

Large APIs produce many tools. Narrow the set the server offers with:

- `--tools a,b,c`: offer only these tools by exact name.
- `--groups g1,g2`: offer only tools in these command groups.
- `--read-only`: offer only tools annotated `readOnlyHint` (GET and HEAD operations by default, plus any operation `x-bartolo-mcp-hints` marks read-only).

The flags compose, so `--groups files --read-only` offers the read-only tools within the `files` group. They apply to both `mcp` and `mcp list`. The API credential decides what each call may do.

### Protocol options and conformance

An optional `mcp` block in `.bartolo.json` sets the server's identity and icons, list caching, trace-context propagation, accepted protocol versions, an MCP Server Card, and Agent Skills. `x-bartolo-mcp-header` on a parameter lets gateways route on its value. Generated servers run the official MCP conformance suite in CI (`make conformance`). [docs/mcp-conformance.md](docs/mcp-conformance.md) maps every SEP to how it is supported and verified, and documents each option.

### Custom MCP tools

Generated `cli/generated/mcp_tools.go` is overwritten on every `generate`. User-owned extras live in `cli/custom/Register`, which is never overwritten:

```go
import "github.com/orq-ai/bartolo/mcpserver"

func Register(root *cobra.Command) {
    mcpserver.Use(
        mcpserver.AddTools(searchCodebase),          // extra tool
        mcpserver.RemoveTools("legacy_delete"),      // drop a generated tool
        mcpserver.PatchTool("echo_echo", func(t *mcpserver.ToolDef) {
            t.Description = "Echo with extra logging"
            next := t.Handler
            t.Handler = func(ctx context.Context, args map[string]any) (any, error) {
                return next(ctx, args)
            }
        }),
    )
}
```

More options shape the server:

- `mcpserver.KeepTools("agents_list", "agents_create", ...)` narrows the generated tools to an allow-list, for an API too large to expose whole. A listed name with no generated tool is an error, so an operation renamed in the API fails `mcp list` (and CI) instead of quietly disappearing. Tools from `AddTools` are always kept.
- `mcpserver.DiscoverTools()` keeps the tools `KeepTools` leaves out reachable instead of dropping them. Four meta-tools are listed after the kept ones: `search_operations` finds any operation, `describe_operation` returns its argument schema, `call_read_operation` runs a read-only one, and `call_operation` runs any. The whole API stays usable while the tool list — which the model reads on every turn — stays short. `--groups` and `--read-only` also bound what the meta-tools reach.
- `skills.Add(fsys)`, from `github.com/orq-ai/bartolo/mcpserver/skills`, serves the Agent Skills in an `fs.FS`, in addition to those from `mcp.skills` in `.bartolo.json`.
- `mcpserver.AddExtension(id, fsys, load)` adds another MCP protocol extension. `skills.Add` is built on it.
- `mcpserver.HTTPRoute("GET /v2/healthz", handler)` mounts an extra route next to the MCP endpoint — health-check aliases, discovery documents. These routes skip inbound auth and cross-origin protection.

`Use` is applied when the server starts (and for `mcp list`), so it works for both stdio and `--http`. Wrappers run after JSON Schema validation. An `AddTools` name collision, an invalid tool name, a missing handler, or a non-object input schema fails `mcp` and `mcp list` with an error naming the tool. A tool with no `InputSchema` takes no arguments.

### Excluded operations

Some operations are not bridged as tools and are reported (with reasons) in the generate summary:

- SSE-only operations (only `text/event-stream` responses) — operations offering JSON **and** SSE are included using the JSON media type.
- Multipart/binary request bodies (`multipart/form-data`, `application/octet-stream`).
- `deprecated: true` operations.
- Operations marked `x-bartolo-mcp-ignore` (or the legacy `x-mcp-ignore`).

Cookie parameters are not exposed as MCP tool arguments. Native SDKs support cookie parameters.

### Upgrading Bartolo in a generated project

A project without Agent Skills upgrades as usual.

A project that uses skills imports `github.com/orq-ai/bartolo/mcpserver/skills`. This is the case when `mcp.skills` is set in `.bartolo.json`, or when custom code imports the package. It needs an unreleased snapshot of the MCP Go SDK, and Go orders that snapshot below the tagged `v1.9.1`. If the project's `go.mod` already lists `github.com/modelcontextprotocol/go-sdk v1.9.1`, select the snapshot yourself after you upgrade Bartolo:

```sh
go get github.com/modelcontextprotocol/go-sdk@v1.9.1-0.20261229200759-635373be5187
go mod tidy && go build ./...
```

Without this step, the build fails with `no required module provides package github.com/modelcontextprotocol/go-sdk/extensions/skills`, or `go mod tidy` fails with `does not contain package github.com/modelcontextprotocol/go-sdk/extensions/skills`.

## Go SDK

Generate a standalone Go module in one command. The generated library uses only the Go standard library and requires Go 1.24 or newer.

```sh
bartolo sdk generate openapi.yaml --language go --module example.com/acme-go --package acme --output sdk/go
(cd sdk/go && go test ./...)
```

The client includes typed requests and responses, nested services, authentication, retries, pagination, streaming, multipart uploads and typed API errors. Add your own methods alongside generated files. See the [Go SDK guide](docs/go-sdk.md) for a working example and [the SDK plan](docs/sdk-generation.md) for model inspection and compatibility checks.

## TypeScript and Python SDKs

Generate both packages together or use `bartolo sdk generate openapi.yaml --language typescript` or `--language python` for a single target.

```sh
bartolo init acme --sdk-languages typescript,python
bartolo generate openapi.yaml
(cd sdk/typescript && npm install && npm run build)
python3 -m pip wheel --no-deps --wheel-dir dist ./sdk/python
```

The [package guide](docs/sdk-packages.md) covers typed clients, sync and async Python methods, streaming, pagination and customization. Bartolo generates models, runtime validators and HTTP transports from OpenAPI. To preserve published Orq SDK names and call signatures, [import a naming profile](docs/sdk-packages.md#migrate-a-published-sdk) once with `bartolo sdk lock`.

## Rust and Ruby SDKs

Generate an async Rust crate and a Ruby gem from the same API. These targets were added after v0.29.0. If `bartolo sdk generate --help` omits them, install this checkout with `go install .`.

```sh
bartolo init acme --sdk-languages rust,ruby
bartolo generate openapi.yaml
cargo check --manifest-path sdk/rust/Cargo.toml
(cd sdk/ruby && gem build acme-sdk.gemspec)
```

The [Rust guide](docs/rust-sdk.md) covers Serde models, request builders and async streams. The [Ruby guide](docs/ruby-sdk.md) covers keyword arguments, model validation and RBS signatures. Use `--language rust` or `--language ruby` with `bartolo sdk generate` to generate just one. Neither toolchain is required to run the generator.

## PHP, Java, Kotlin, C#, Unity, Swift, Dart and Elixir

Generate one client with `bartolo sdk generate openapi.yaml --language swift --package acme-sdk`. To maintain several, start a project with the targets you need.

```sh
bartolo init acme --sdk-languages php,java,kotlin,csharp,unity,swift,dart,elixir
bartolo generate openapi.yaml
```

| Guide | Output |
| --- | --- |
| [PHP](https://withbartolo.dev/docs/php/) | Composer package with readonly models and cURL |
| [Java](https://withbartolo.dev/docs/java/) | Maven project with Java 17 records |
| [Kotlin](https://withbartolo.dev/docs/kotlin/) | Separate JVM artifact with data classes and suspend functions |
| [C#](https://withbartolo.dev/docs/csharp/) | .NET Standard 2.1 library for NuGet |
| [Unity](https://withbartolo.dev/docs/unity/) | UPM package with an assembly definition and stable GUIDs |
| [Swift](https://withbartolo.dev/docs/swift/) | SwiftPM library with Codable models and async methods |
| [Dart](https://withbartolo.dev/docs/dart/) | Pub package with typed models and asynchronous HTTP calls |
| [Elixir](https://withbartolo.dev/docs/elixir/) | Mix library with structs, typespecs, Req and lazy streams |

Except for Dart, these targets accept `--namespace` to choose the import name independently of `--package`. See [package settings, test commands, and platform limits](docs/sdk-targets.md). All targets share the [union fixture](internal/sdkgen/testdata/unions.yaml). Inspect the tags with `bartolo sdk model` and see [unions and discriminators](https://withbartolo.dev/docs/unions/) for language-specific examples.

## Custom SDK methods

Use a local OpenAPI fragment to add a typed API method across all selected SDKs. The [example fragment](website/public/extra.yaml) adds `GET /featured` to the [Shelf API](website/public/openapi.yaml) and reuses its `Book` model.

```sh
bartolo sdk generate website/public/openapi.yaml --language dart \
  --package shelf_sdk --extra-spec website/public/extra.yaml
```

Save the fragment path in `sdk.extra_spec` for `bartolo sync`. The CLI, MCP server and resource mappings keep using the original schema. Put handwritten business logic in separate source files. See [SDK extensions](https://withbartolo.dev/docs/custom-code/#extend-sdks).

## Infrastructure generators (preview)

Map operation IDs in `x-bartolo-resources` or `.bartolo.json`. Try the [managed Shelf example](website/public/managed.yaml) in a new directory.

```sh
curl -fsSLo managed.yaml https://withbartolo.dev/managed.yaml
bartolo init shelf --targets terraform,operator
bartolo generate managed.yaml
```

The [Terraform and OpenTofu provider](https://withbartolo.dev/docs/terraform/) includes resources, data sources and import. The [Kubernetes operator](https://withbartolo.dev/docs/operator/) includes namespaced CRDs, a reconciler, RBAC and deployment manifests. Both are independent Go modules. Generation leaves your infrastructure untouched.

## Generation Targets

Choose targets in the interactive wizard or pass a comma-separated list to `init`. The default is CLI and MCP.

```sh
bartolo init my-cli --targets cli
bartolo init my-mcp --targets mcp
bartolo init my-sdk --targets sdk --module-path example.com/my-sdk
bartolo init my-app --targets cli,mcp,sdk --sdk-languages go,typescript,python,rust,ruby,php,java,kotlin,csharp,unity,swift,dart,elixir
```

The project records each enabled target as a block in `.bartolo.json`. Set `"cli": {}`, `"mcp": {}`, `"sdk": {}`, `"terraform": {}` or `"operator": {}` to use the corresponding defaults. Omit a block to disable that target.

- **cli + mcp** (default) generates CLI commands and an `mcp` subcommand.
- **cli only** omits `mcp_tools.go` and the `mcp` command. `go mod tidy` prunes the MCP SDK dependency.
- **mcp only** generates a standalone MCP server. Running the bare binary (`./my-mcp`, no arguments) serves the stdio transport directly, so it drops into an MCP client with no wrapper command. The `mcp`, `mcp list`, `doctor`, and `auth setup` subcommands stay available for inspection and credential setup.
- **sdk** generates a Go module under `sdk/go` by default. Set `--sdk-languages` or configure `sdk.languages` to select any combination of the [supported targets](docs/sdk-generation.md#configuration). SDK-only projects skip CLI scaffolding.
- **terraform** generates a provider under `terraform/`. A read-only mapping generates just a data source.
- **operator** generates a controller and manifests under `operator/` for managed resources. Both infrastructure targets require [resource mappings](docs/infrastructure.md).

The next successful `generate` or `sync` migrates a legacy `targets` list to blocks. If a block is present but its target is absent from the list, add the target or remove the block. Projects with neither a list nor any blocks get both CLI and MCP. A project with only an `mcp` block generates only MCP. Add `"cli": {}` to keep both.

### Separate CLI and MCP repos from one schema

To ship the CLI and the MCP server as independent binaries/repos from the same OpenAPI document, scaffold two projects pointed at the same schema and give each a single target:

```sh
# CLI repo
mkdir acme-cli && cd acme-cli
bartolo init acme-cli --targets cli
bartolo generate ../schema/openapi.yaml
cd ..

# MCP repo
mkdir acme-mcp && cd acme-mcp
bartolo init acme-mcp --targets mcp
bartolo generate ../schema/openapi.yaml
```

Each repo owns its own `.bartolo.json`, so re-running `bartolo sync` in either keeps that surface pinned to its recorded target.

### Generate a subset of the spec

`commands` in `.bartolo.json` picks which operations become commands, so one spec can produce a narrower CLI (a gateway-only one, say) without marking anything in the spec:

```json
{
  "commands": {
    "include": { "sections": ["AI Gateway"] },
    "exclude": { "commands": ["chat get"] },
    "mcp": "selected"
  }
}
```

- `include` and `exclude` each take `tags` (OpenAPI tag names), `sections` (the resolved help section), `groups` (the command group, e.g. `chat`) and `commands` (`group leaf`, e.g. `models list`, or the bare name of a root command).
- An operation is kept when it matches any `include` value (no `include` keeps everything), then dropped when it matches any `exclude` value.
- A value that matches no operation fails generation and lists the known values, so a renamed tag or section cannot quietly empty the CLI. So does a selection that leaves no commands.
- A dropped operation keeps its client function, like `x-bartolo-cli-ignore`, so hand-written code that calls it still compiles. Its waiters keep their client function and `--wait-*` flags too, but lose their `wait` command, and README examples no longer point at it. The same holds for `x-bartolo-cli-ignore`.
- `mcp` is `selected` (the default) to give the MCP server the same operations as the CLI, or `all` to keep it on the full spec.

The SDK has its own optional `sdk.operations` list of operation IDs. Changes to `commands` leave SDK methods intact.

## Schema Shaping

Bartolo will synthesize a decent CLI from a plain schema, but it gets significantly better when the schema carries product intent.

Bartolo's canonical extension namespace is `x-bartolo-*`. Shared extensions affect the whole generated surface (both the CLI and the MCP tools); the two surface-scoped extensions restrict a single surface.

**Shared (CLI + MCP):**

| Extension | Purpose |
| --- | --- |
| `x-bartolo-aliases` | Add command aliases for operations (rendered in the CLI). |
| `x-bartolo-beta` | Set to `true` on a group, operation, or flag to append a `(beta)` marker to its help text, so an unstable surface is discoverable but clearly flagged (CLI only). Every operation under a beta group is marked too, unless it sets `x-bartolo-beta: false` itself. Running a beta command prints no notice, so scripted output stays clean; the generated README's example says when its command is beta. |
| `x-bartolo-description` | Override generated help/description text. |
| `x-bartolo-group` | Force an operation into a higher-level noun. A string names one top-level group, however many words it has: `Human Evals` is `human-evals`. A list nests: `[insights, runs]` puts the operation under `runs`, itself under `insights`, as in `orq insights runs list`. The parent can also hold operations of its own (`x-bartolo-group: insights` gives `orq insights list`) and is created when nothing else defines it. A tag named like the parent or the child (compared by slug) supplies its description and help section. Generation fails when two groups would generate the same code (`[insights, runs]` and `insights-runs`) or when a nested group has the name of one of its parent's commands. |
| `x-bartolo-help-section` | Put a top-level command, or an operation's whole group, under a titled section in `--help` (CLI only). |
| `x-bartolo-hidden` | Hide a path or operation from normal CLI help. |
| `x-bartolo-ignore` | Exclude a path, operation, or parameter from the CLI, MCP server and SDK. |
| `x-bartolo-list` | Set to `true` to mark an operation as a collection, or `false` to suppress automatic collection detection (CLI only). |
| `x-bartolo-list-fields` | Set and order the default columns for an interactive collection response; an entry can be `{path, label}` to name its header. A non-empty list also marks the operation as a collection (CLI only). |
| `x-bartolo-name` | Override a generated name for an API, operation, or parameter. |
| `x-bartolo-no-validate` | Set to `true` to skip the client-side `enum`/`format` check for a parameter or body field, for a schema that is stricter than the API it describes. Applies to CLI flags and MCP tool arguments alike. |
| `x-bartolo-waiters` | Add polling-based waiter commands and follow-up flags. |

**Surface-scoped:**

| Extension | Purpose |
| --- | --- |
| `x-bartolo-cli-ignore` | Exclude an operation from the CLI only. The operation still becomes an MCP tool (and its client func is still generated). |
| `x-bartolo-mcp-ignore` | Exclude an operation from the generated MCP tool surface only. It still generates a CLI command. |
| `x-bartolo-mcp-hints` | Override an operation's MCP tool annotations. Accepts `readOnly`, `destructive`, `idempotent`, and `openWorld` booleans; omitted keys keep the method default. Use `{readOnly: true}` on a read-style POST so clients can auto-approve it, `{destructive: false}` on a PUT/PATCH that is safe to repeat or undo, `{destructive: true}` on a delete exposed as POST, and `{openWorld: true}` when the operation reaches beyond the API. `readOnly: true` and `destructive: true` contradict each other, and a DELETE cannot be marked `readOnly: true` or `destructive: false`. Unknown keys, nulls, and non-boolean values fail generation. |

**Legacy aliases:** the earlier `x-cli-*` names (`x-cli-aliases`, `x-cli-beta`, `x-cli-description`, `x-cli-group`, `x-cli-help-section`, `x-cli-hidden`, `x-cli-ignore`, `x-cli-list`, `x-cli-list-fields`, `x-cli-name`, `x-cli-no-validate`, `x-cli-waiters`) and `x-mcp-ignore` and `x-mcp-hints` keep working with no runtime warning. Each maps to the matching shared `x-bartolo-*` key (`x-mcp-ignore` → `x-bartolo-mcp-ignore`, `x-mcp-hints` → `x-bartolo-mcp-hints`). When both a canonical `x-bartolo-*` key and its legacy alias appear on the same element, the canonical value wins. `x-bartolo-ignore` always excludes everywhere, regardless of any surface-scoped flag also present.

Collection paths and responses are inferred automatically for GET operations.
Any method is also inferred as a collection when its 2xx JSON response is a
conventional page of rows: an array of objects under `data`, `items`, `results`,
`records`, `entries` or `servers`, next to a pagination field — `has_more`,
`next_page_token`, `total_count`, `count` and the rest of
`cli.PaginationEvidenceKeys`. A key counts as evidence only when it describes the
collection, so an echoed `limit` or `offset` does not classify an operation, even
though the table footer hides it. That covers the usual POST search and query endpoints without
annotation. Every part is required: an embeddings call returns a `data` array
with no cursor and stays serialized, and an array of plain strings is not
something a table can render. Only immediate properties are read, so an envelope
or a row schema composed with `allOf`/`oneOf` needs `x-cli-list` too.

Use `x-cli-list: true` for a collection that does not match, such as rows under a
resource-named key, or `x-cli-list-fields` to both mark it and set the columns. A
non-empty field list also marks the operation as a collection, while
`x-cli-list: false` disables all automatic inference. An empty
`x-cli-list-fields: []` marks nothing on its own, and combining `x-cli-list: false`
with declared columns is a contradiction that fails generation.

For example, a POST search can define the default interactive columns while
leaving the complete response available through `-o json` or a pipe:

```yaml
paths:
  /widgets/search:
    post:
      x-cli-list-fields:
        - id
        - name
        - status
        - path: metadata.created_at
          label: Created
```

An entry is a field path, or an object with a `path` and a `label`. The label
replaces the derived header exactly as written, and unlabeled columns only
stay distinct from each other: labeling `pricing.input.cost` leaves
`pricing.output.cost` as `COST`. A label that matches another column's header,
ignoring case, fails generation. `--columns` and `--jmespath` replace the
declared columns, so their tables keep derived headers.

Without `x-cli-list-fields` the columns are inferred from the response: nested
objects are skipped, a list shows its first three entries followed by `…`,
long values are truncated, and columns that do not fit the terminal are
dropped from the right. Declared or explicit columns can reach into nested
objects with a dotted path such as `model.id`. They can also project a field
from each object in one nested array, such as `settings.tools[].key`; elements
that are not objects or that lack the field are skipped, a field that is
present but null renders nothing while still confirming the column exists, and
the surviving values use the same three-entry list abbreviation.
A nested column is labelled by its last field, extended with parent fields
only as far as needed to keep headers distinct, so `pricing.input.cost` and
`pricing.output.cost` show as `INPUT . COST` and `OUTPUT . COST`; array
markers are not shown, and a literal key keeps its full name. An empty or
null array renders a blank cell and still validates the column, so a name is
only truly checked against a response whose arrays have elements. A selector
supports one `[]` and requires a field after it; a bracket the grammar does
not accept — an array index, a second `[]` — is reported with that rule. Use
`--jmespath` when a response needs indexing, filtering, aggregation, or other
restructuring. Because `[]` contains shell metacharacters, quote the complete
argument when selecting a projected column, for example
`--columns 'key,settings.tools[].key'`.

Bartolo also groups operations automatically from:

- the first OpenAPI tag
- `x-bartolo-group`
- the first stable path noun when tags are missing

That fallback matters for large real-world schemas where tagging is inconsistent.

### Help sections

`x-cli-help-section` on a tag sets the heading a top-level command appears under in `--help`:

```yaml
tags:
  - name: Files
    x-cli-help-section: Storage
```

On an operation it overrides the tag. For an operation inside a group it places the whole
group; the commands inside the group get no heading of their own. Every operation in a
group that sets one must agree, or generation fails. When a group's `x-cli-group` names no
declared tag, the section (and the hidden and beta flags) come from the operation's own
first tag.

Sections are created in the order they are first seen, unless `help_sections` in
`.bartolo.json` lists them:

```json
{ "help_sections": ["Get started", "AI Gateway", "Observability", "Utilities"] }
```

Listed sections are declared in that order before any command registers. `--help` hides a
section with no commands in it, whether Bartolo or the consuming CLI declared it, so one
list can serve a full CLI and a subset of it. As soon as one command has a
section, every command without one — including `doctor`, `help`, and anything the
consuming CLI registers itself — is collected under a final `Other` section, so
Cobra's `Additional Commands` block never shows up next to named sections. Because the heading travels with the spec,
a newly tagged API lands in the right section on regeneration instead of needing an
entry in a hand-maintained table downstream.

## Customization

Generated CLIs keep a normal `main.go`, so you can still add middleware, flags, or auth behavior around the generated commands.

```go
package main

import (
	"os"

	"github.com/orq-ai/bartolo/cli"
)

func main() {
	cli.Init(&cli.Config{
		AppName:             "my-cli",
		EnvPrefix:           "MY_CLI",
		SerializationFormat: "json",
		Version:             "1.0.0",
	})

	registerGeneratedCommands()
	registerCustomCommands()
	os.Exit(cli.Execute())
}
```

`cli.Execute` runs the root command and returns the process exit code: `0` on
success, `2` for usage errors (unknown command, bad flag, wrong argument count),
and `1` for anything that failed while running. Passing it to `os.Exit` is what
makes failures visible to `set -e` scripts and CI. Calling `cli.Root.Execute()`
directly discards the error and always exits `0`.

Built-in commands such as `auth profile use` and `server current` print a
sentence when stdout is a terminal and no format was requested, and the same
record as before for `-o json`, `-o yaml`, `-o toon` and pipes. Remedies that
name the setup command say `<binary> auth setup`; set `SetupHint` (for example
`"my-cli auth login"`) when your CLI adds profiles another way. A failed API
response is a `*cli.HTTPError` with `StatusCode` and the redacted `Body`, so
read it with `errors.As` rather than parsing the message.

A CLI that cancels in-flight requests on SIGINT/SIGTERM needs a context, and
calling `cli.Root.ExecuteContext(ctx)` for it loses the same contract — the
unknown-subcommand check and the usage exit code live in `cli.Execute`, not on
the root command. Use `cli.ExecuteContext(ctx)` instead, which is `cli.Execute`
with a caller-supplied context:

```go
os.Exit(cli.ExecuteContext(ctx))
```

### Suppressing prompts

Auth setup, the profile value prompts, and destructive confirmations all ask
before they act, and by default they ask whenever stdin is a terminal. A CLI
that offers a "never prompt" flag sets `cli.PromptAllowed` so the flag reaches
all three at once:

```go
func main() {
	cli.Init(&cli.Config{ /* ... */ })

	// After cli.Init: both calls need cli.Root, which Init creates.
	cli.AddGlobalFlag("no-input", "", "Never prompt; fail instead", false)
	cli.PromptAllowed = func() bool { return !viper.GetBool("no-input") }
}
```

It is a veto, not a replacement: a terminal is still required either way, so no
override can enable prompting against a pipe and hang on a question with nowhere
to appear. `cli.HasInteractiveInput` reports the terminal check if you want to
ask it yourself.

Without this, a CI job that sets such a flag still blocks on a prompt as soon as
it has a terminal — a `docker run -t` step, a self-hosted runner, or a developer
reproducing the job locally. No site hangs once it is in place: auth setup and
destructive confirmations return a usage error, and an optional profile key is
simply left unset, as pressing Enter would leave it.

## Local Development

Use the repo-level verification flow before publishing changes:

```sh
make smoke
make verify
```

- `make smoke` builds Bartolo, scaffolds a fresh temporary CLI, generates commands, and confirms the result builds.
- `make test-sdk` regenerates, tests and vets isolated Go SDK modules, including the checked-in orq.ai schema.
- `make test-sdk-packages` exercises native TypeScript and Python clients with mock transports.
- `make test-sdk-rust-ruby` compiles Rust crates, validates RBS, builds Ruby gems and exercises both clients against a local HTTP server. Requires stable Rust with rustfmt and Clippy, Ruby 3.2+ and the `rbs` gem.
- `make test-sdk-consumers SDK_LANGUAGES=java` builds an SDK and runs its consumer programs. Omit the selector for PHP, Java, Kotlin, C#, Unity, Swift, Dart and Elixir together. See [toolchain requirements](docs/sdk-targets.md#run-the-consumers).
- `make test-sdk-compatibility` compares packed candidates against the pinned npm and PyPI releases using isolated consumers and a local HTTP server.
- `make test-terraform` builds the provider and runs the same local resource lifecycle in Terraform and OpenTofu.
- `make test-operator` runs the controller against an isolated Kubernetes API server. Set [`KUBEBUILDER_ASSETS`](docs/infrastructure.md#test-locally) first.
- `make verify` runs smoke, the full Go test suite and `make test-sdk`.

## Releasing

Releases are automatic. When CI passes on `main`, the next version is derived
from the conventional-commit subjects since the last tag, that tag is pushed,
and a GitHub Release is published. Merges are squashed, so the PR title is what
counts, and CI rejects a title that is not a conventional commit:

| Subject contains | Result |
| --- | --- |
| `feat:` | minor release |
| `fix:` | patch release |
| `!:` after the type, or a `BREAKING CHANGE:` line anywhere in the body | minor release while Bartolo is 0.x (see below) |
| a `(deps)` scope — `chore(deps):`, `build(deps):` — but not `ci(deps):` | patch release |
| `docs:`, `chore:`, `ci:`, `refactor:`, `test:`, `style:`, `build:` | ships in the next release, triggers none |
| anything else, including `perf:` and a bare `revert:` | **fails the release run** |

Three things about that table are worth knowing before you write a title.

"Contains", not "starts with": svu matches `feat:` and `fix:` case-insensitively
*anywhere* in the subject. So `Revert "fix: ..."` — GitHub's own revert-button
subject — cuts a patch release, and a subject quoting another commit inherits
that commit's bump.

`(deps)` is special-cased by the release workflow, not by svu. Dependabot titles
its PRs `chore(deps): ...`, which svu would treat as release-neutral, but every
Go dependency is compiled into the binary `go install` serves — a patched
dependency that never reaches a tag is the failure govulncheck exists to catch.
So the workflow promotes a deps-scoped subject to a patch. `ci(deps):` is
excluded, because a GitHub Actions bump changes nothing a consumer installs.

The last row is the important one. Release-neutral has to mean *by intent*, not
*by accident*: `perf:` and a bare `revert:` are well-formed conventional commits
that ship user-visible change and bump nothing, which is exactly how a security
fix ends up sitting on `main` untagged. So the release run fails on any subject
whose type is not on the neutral list above. Title user-visible performance work
`fix:`, and land a revert either as `fix:` or with a forced release.

There is no version constant to bump. `bartolo version` reports the module
version recorded in the binary's build info, so a binary installed with
`go install github.com/orq-ai/bartolo@vX.Y.Z` reports `X.Y.Z`, and one built from
a checkout reports `devel`, or `devel+<commit>` when Go stamped the build with a
VCS revision (it does not in a git worktree, or under `-buildvcs=false`). The tag
is the only source of truth.

The arithmetic is [svu](https://github.com/caarlos0/svu)'s. `.svu.yml` sets
`v0: true`, which means a breaking change bumps the minor rather than cutting
v1.0.0 — correct for a pre-1.0 project, and it also caps svu's one rough edge:
it matches `BREAKING CHANGE` anywhere in a commit body, so a body that merely
quotes the phrase would otherwise release a major. Revisit both before tagging
v1.0.0.

A run of `docs:`/`chore:`/`ci:`-only merges accumulates on `main` without ever
being tagged, which is correct but invisible: GitHub Releases looks the same
whether everything is shipped or a month of maintenance is waiting. To ship
those, or to cut a major, run the `release` workflow manually with a
`force_level` — `svu major` overrides `v0: true`.

A release run that finds `main` already ahead of the commit it was fired for —
two PRs merged inside one CI cycle, so the older run finishes last — reports a
notice and exits green. Nothing is lost: the run for the newer commit releases
everything up to it, this commit included. A red release run always means a
release that should have happened did not.

Release notes are generated on the GitHub Release from the merged PRs.
`CHANGELOG.md` is frozen at the last hand-written entry and covers only the
versions that predate automation.

Preview what a merge would produce with `svu next`, which prints the next tag, or
the current one when nothing warrants a release. Install the same version the
release workflow pins — `go install github.com/caarlos0/svu/v3@v3.4.1`, matching
`SVU_VERSION` in `.github/workflows/release.yml` — so the preview and the
decision come from one binary.

## Positioning

Use the CLI for interactive work and scripts, the MCP server for tools, and SDKs for typed application code. Each target has its own naming and selection rules so they can evolve independently against the same API.
