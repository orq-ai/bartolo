# SDK generation plan

Bartolo generates [Go](go-sdk.md), [TypeScript and Python](sdk-packages.md),
[Rust](rust-sdk.md), [Ruby](ruby-sdk.md), [PHP, Java, Kotlin, C#, Unity, Swift, Dart and Elixir](sdk-targets.md) clients. For the Orq replacement workflow, start with
[migrating a published SDK](sdk-packages.md#migrate-a-published-sdk).

```sh
bartolo sdk model openapi.yaml
bartolo sdk diff old.yaml new.yaml --fail-on-breaking
bartolo sdk generate openapi.yaml --language go --module example.com/acme-go --package acme
bartolo sdk generate openapi.yaml --language typescript
bartolo sdk generate openapi.yaml --language python
bartolo sdk generate openapi.yaml --language rust --package acme-sdk
bartolo sdk generate openapi.yaml --language ruby --package acme-sdk
bartolo sdk generate openapi.yaml --language php --package acme/acme-sdk --namespace AcmeSdk
bartolo sdk generate openapi.yaml --language java --package acme-sdk --namespace dev.acme.sdk
bartolo sdk generate openapi.yaml --language kotlin --package acme-sdk-kotlin --namespace dev.acme.sdk.kotlin
bartolo sdk generate openapi.yaml --language csharp --package Acme.Sdk --namespace AcmeSdk
bartolo sdk generate openapi.yaml --language unity --package com.acme.sdk --namespace AcmeSdk
bartolo sdk generate openapi.yaml --language swift --package acme-sdk --namespace AcmeSdk
bartolo sdk generate openapi.yaml --language dart --package acme_sdk
bartolo sdk generate openapi.yaml --language elixir --package acme_sdk --namespace AcmeSdk
```

The same OpenAPI schema drives the CLI, MCP server and SDK. The first SDK
consumer is the orq.ai API. CI compares newly packed TypeScript and Python
clients with `@orq-ai/node` and `orq-ai-sdk` version `4.19.18`.

## Goals

- Replace Speakeasy for the orq.ai SDKs without breaking their users.
- Keep the schema portable with canonical `x-sdk-*` annotations and support
  existing Speakeasy extensions.
- One generator for the CLI, the MCP server, and the SDKs.

## Decisions

| Decision | Choice |
| --- | --- |
| Targets | All 13 SDK targets use the shared model. [Infrastructure generators](infrastructure.md) use the same operations with explicit resource mappings. |
| Speakeasy compatibility | An optional TypeScript or Python naming profile preserves imports, public names and argument layouts. |
| Response validation | TypeScript uses built-in checks or Zod for migrated clients. Python uses Pydantic. Go generates JSON codecs. The other targets validate against a schema packaged with the client. |
| Annotations | `x-sdk-*` first, `x-speakeasy-*` as fallback. |
| Hand-written code | Keep custom methods and libraries inside the SDK, in user-owned files. |
| Prerelease SDKs | Same flow as the MCP repository's `staging` branch. |
| Config | Enable each target with a block in `.bartolo.json`. Language settings live under `sdk.languages`. |
| `sdk-factory` | Superseded prototype. |

## Configuration

Each block enables a target. An empty `sdk` block selects Go. Unknown
language keys fail validation.

```json
{
  "app_name": "orq",
  "env_prefix": "ORQ",
  "cli": {},
  "mcp": { "title": "orq.ai" },
  "sdk": {
    "name": "orq",
    "languages": {
      "go": { "module": "github.com/orq-ai/orq-go", "output": "../orq-go" },
      "typescript": { "package": "@orq-ai/node" },
      "python": { "package": "orq_ai_sdk", "distribution": "orq-ai-sdk" },
      "rust": { "crate": "orq-sdk" },
      "ruby": { "gem": "orq-sdk", "module": "OrqSDK" },
      "php": { "package": "orq/orq-sdk", "namespace": "OrqSdk" },
      "java": { "package": "orq-sdk", "namespace": "ai.orq.sdk" },
      "kotlin": { "package": "orq-sdk-kotlin", "namespace": "ai.orq.sdk.kotlin" },
      "csharp": { "package": "Orq.Sdk", "namespace": "OrqSdk" },
      "unity": { "package": "com.orq.sdk", "namespace": "OrqSdk" },
      "swift": { "package": "orq-sdk", "namespace": "OrqSdk" },
      "dart": { "package": "orq_sdk" },
      "elixir": { "package": "orq_sdk", "namespace": "OrqSdk" }
    }
  }
}
```

This example generates new clients with native signatures. Use
`bartolo init orq --targets cli,mcp,sdk --sdk-languages go,typescript,python,rust,ruby,php,java,kotlin,csharp,unity,swift,dart,elixir`
to enable CLI, MCP and all SDKs. Each successful
`generate` or `sync` migrates a legacy `targets` list to blocks and preserves
the settings of enabled targets. If the list omits a configured block,
Bartolo stops before writing. Add the target to the list or remove the block.
Without a list or any blocks, the default is CLI and MCP. An `mcp` block by
itself now means MCP only. Bartolo warns before removing previously generated
CLI commands in that migration. Add `"cli": {}` to generate both.

The `commands` filter, `x-bartolo-group` nesting and `x-bartolo-beta` markers
remain specific to command generation and help. For SDKs, use `sdk.operations`
to select operation IDs and `x-sdk-group` to define a nested service path.
Changing CLI help or command organization then leaves client code intact.

## Annotations

The generator resolves each setting from `x-sdk-*` first, then from its
Speakeasy equivalent.

| Annotation | Falls back to | Purpose |
| --- | --- | --- |
| `x-sdk-group` | `x-speakeasy-group` | Service path as a dotted string or list |
| `x-sdk-name` | `x-speakeasy-name-override` | SDK name for a method, parameter or field |
| `x-sdk-type` | `x-speakeasy-type-override` | Use `any` for an untyped schema. Other overrides produce a warning and fall back to `any`. |
| `x-sdk-ignore` | `x-speakeasy-ignore` | Omit from the SDK |
| `x-sdk-sse-sentinel` | `x-speakeasy-sse-sentinel` | Payload that ends an event stream |
| `x-sdk-sse-envelope` | — | Decode the SSE frame (`true`) or its payload (`false`) |
| `x-sdk-timeout` | `x-speakeasy-timeout` | Default or operation timeout |

`x-sdk-timeout` is in milliseconds. `x-sdk-ignore` is read by value, because
Speakeasy documents can set `x-speakeasy-ignore: false`. Bartolo's shared
ignore flags count as set when present.

Operations can override `group`, `name` and `ignore` under `x-sdk-<language>`.

```yaml
x-sdk-go: { name: ListAll }
x-sdk-rust: { group: [catalog, widgets], name: list_all }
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

Two schema conversion commands are proposed for a later phase.

- `bartolo spec migrate` rewrites vendor annotations to `x-sdk-*`.
- `bartolo spec export --for speakeasy|stainless` writes the vendor form back
  out as annotations for Speakeasy or a `stainless.yml` for Stainless.

The SDK keys are separate from the ones the CLI and the MCP server share
(`x-bartolo-name` and `x-bartolo-group`, with their `x-cli-*` aliases). A
command (`agents list`) and a method (`agents.list`) are named independently.
The shared key `x-bartolo-ignore` (or `x-cli-ignore`) removes an element
from every surface, the SDK included.

## Type-name compatibility

For new clients, pin individual type names with `type_names` keyed by the
origins printed by `bartolo sdk model`. To preserve an existing Orq SDK,
`bartolo sdk lock` matches the published names and call layouts to
OpenAPI once. Store the resulting `contract.json` with the SDK. It
contains no source files, model definitions or executable fragments.

`internal/sdkcompat` renders services, models, validators, serializers
and HTTP calls from the current schema. It embeds Bartolo's Fetch and
HTTPX runtimes. The naming profile lets the renderer preserve the
historical public surface while deriving new fields and constraints from
OpenAPI. Route fingerprints protect the layout of published calls. New
operations use the native renderer. `bartolo sdk update-lock` reads the
old and new specifications to adapt existing method bindings without
access to a previous SDK or generator.
The [migration guide](sdk-packages.md#migrate-a-published-sdk) describes
the supported profile and the release comparison.

## Additional SDK operations

Set `sdk.extra_spec` to a local YAML or JSON file that adds `paths` and
optional `components` before resolving SDK references. See [extra.yaml](../website/public/extra.yaml)
and the [Shelf schema](../website/public/openapi.yaml). Existing operations,
path parameters and components cannot be overridden. The same generator
handles new and existing methods, including transport, authentication,
types and validation. Include the extra operation IDs in `sdk.operations`
when using that allowlist.

For a [locked TypeScript or Python package](sdk-packages.md#evolve-a-locked-client),
keep the upstream schema and naming profile together. Generation adds the
fragment's methods alongside the published ones. Run `sdk update-lock` on
the upstream revisions alone.

For one-off builds use `bartolo sdk generate openapi.yaml --extra-spec extra.yaml`.
Pass the flag explicitly to `sdk model` or `sdk diff` for inspection. A diff
applies a single fragment to both documents. CLI, MCP, Terraform and Kubernetes
continue to read only the base document.

## Hand-written code

Dart extensions and Elixir helper modules can live next to generated code.
The Dart library entry point and the root Elixir module are preserved.
See [tested examples](https://withbartolo.dev/docs/custom-code/#extend-sdks).


For Go, Bartolo owns a fixed set of `*.gen.go` files, each marked with a
header. It creates a module when necessary and preserves a matching `go.mod`.
Keep methods on the generated client or service types in ordinary Go files.
Subpackages and dependencies remain under the user's control. The
[example custom method](../internal/sdkgen/testdata/custom.go) is compiled
and tested again after regeneration.

For TypeScript and Python, keep custom modules beside generated sources.
The compatibility check compares Node's LangChain exports and verifies
that Python integration modules are preserved in the candidate wheel.

In Rust, add modules through `src/lib.rs`. In Ruby, require your own files
from `lib/<gem>.rb`. Bartolo scaffolds those entry points and the manifests
once. Generated sources and the JSON schema live under `src/generated/`
and `lib/<gem>/generated/` respectively. Ruby signatures live in `sig/`.

## Phases

1. **Typed model layer** (implemented). `internal/sdkmodel` builds named
   types, operations and authentication requirements, and compares schemas.
2. **Go SDK** (implemented). `internal/sdkgen` resolves settings and writes
   output. `internal/gosdk` renders a standalone module from the model and
   includes the tested HTTP runtime from `internal/gosdk/runtime`.
3. **TypeScript SDK** (implemented). `internal/sdkclient` renders models,
   nested services, a Fetch runtime and an npm package.
4. **Python SDK** (implemented). The same package renders a Python distribution
   with Pydantic models, `TypedDict` inputs and sync and async HTTPX clients.
5. **Compatibility gate** (implemented for Orq 4.19.18). CI builds isolated
   packages and checks declarations, requests, errors and unchanged consumers.
6. **Rust and Ruby SDKs** (implemented). `internal/sdkclient` emits Cargo
   and RubyGems packages. Both clients validate against a schema generated
   from the same model as their service methods and public types.
7. **PHP, Java, Kotlin, C#, Unity and Swift** (implemented). Java and Kotlin
   share transport code and ship independently. The .NET and Unity packages
   share C# sources. PHP and Swift use native libraries for HTTP and JSON.
8. **Dart and Elixir** (implemented). Pub and Mix packages share the
   schema and support tagged unions, streams and SDK-only methods.
9. **Release** (planned). Each SDK repository gets the schema-sync workflow the MCP
   repository uses, plus the breaking-change diff as a version guard.
   Prereleases use a `staging` branch regenerated from the prerelease schema.

## The model

`internal/sdkmodel` defines the following rules for every renderer.

- **Declared and structural types.** Objects, enums, and unions get a name and
  a definition. Primitives, arrays, and maps are written inline, except for
  recursive arrays and maps, which need a name to refer to themselves. A component
  that is only a primitive, or only wraps another schema, is used as what it
  is.
- **Names.** A component keeps its key. An inline type is named after where
  it sits. Typical names include `<Operation>Request`, `<Operation>Response`, `<Parent><Property>`,
  `<Union><value that selects the variant>`. Each name is recorded under the
  schema's location, which is the key used in `type_names`.
- **Nullability and presence.** Each use of a type records its nullability.
  Each field also records whether it is required. `type: [X, "null"]`, `nullable: true`,
  a null enum member, and `anyOf: [X, null]` all mean a nullable `X`.
- **Unions.** The model records `oneOf` exclusivity and `anyOf` alternatives.
  An explicit mapping has precedence. A branch can use the original component
  name, a constrained string pattern, or literal tags. Without a declaration,
  Bartolo infers a discriminator when every branch requires the same property
  with distinct constants. Alternatives with the same scalar type and
  different constraints keep their validation rules and share one public
  scalar type. See [dispatch and limitations](sdk-targets.md#union-behavior).
- **`allOf`** flattens into one object. An object whose `oneOf` branches only
  constrain it ("`emails` is required when `type` is email") stays one object
  with every property.
- **Usage.** Each type records whether requests, responses, or both use it,
  which strict mode and the breaking-change rules need.

The checked-in `testdata/orq/openapi.json` produces 142 operations and 4,697
declarations (2,359 objects, 1,661 enums and 677 unions, including 223 with
discriminators). `TestOrqSchema` checks this snapshot. To inspect another
revision, run `bartolo sdk model path/to/openapi.json`. The 379-operation
snapshot used in planning produced 4,838 declarations (2,705 objects, 1,599
enums and 534 unions, including 180 with discriminators). Counts depend on
the input schema. CI checks the stable release with 398 operations and
the preview with 430. The pinned preview contains 660 unions, including
214 with discriminators. Each job verifies the checksum of its schema.

`bartolo sdk diff old.yaml new.yaml --fail-on-breaking` exits nonzero for
breaking changes and invalid input. It checks all response statuses, parameter
locations, authentication alternatives and scopes, and language-specific
method names. Changed field and parameter defaults require review because
they can change the behavior of an unchanged call. The report lists the
affected fields without printing their values. Adding an enum value is compatible in the default tolerant
mode, including on responses. Removing a named value breaks callers that use
the exported constant. A tag removal or reassignment, a change to the
discriminator property, or a switch between `oneOf` and `anyOf` is breaking.

## Runtime features

Native clients support authentication, retries with backoff, timeouts, cursor
pagination, SSE, JSON Lines, multipart upload, API errors, per-request
options and a base URL override. Go exposes hooks. TypeScript and Python
accept injected transports. Rust accepts a reqwest client. Ruby accepts a
Net::HTTP factory. The JVM and .NET clients accept an HTTP client. Swift
accepts a URLSession configuration. Migrated operations retain their published APIs.

The checked-in orq.ai example includes seven SSE endpoints and five multipart
uploads.

## Verification

- `make verify` runs the CLI and MCP smoke tests, Go unit tests and `make test-sdk`.
- `make test-sdk` generates each test module twice and checks byte stability,
  compiles and vets it outside the Bartolo module, and runs fixture consumers
  against local HTTP servers. The [orq.ai consumer](../internal/sdkgen/testdata/orq_test.go)
  exercises bearer authentication, cursor pagination, JSON and SSE with the
  checked-in schema.
- `BARTOLO_SDK_SPEC=/absolute/path/to/openapi.yaml make test-sdk` adds a
  local schema without copying it into the repository. Set `BARTOLO_SDK_RACE=1`
  to enable the race detector in the fixture consumers.
- `make test-sdk-packages` exercises native TypeScript and Python clients.
- `make test-sdk-rust-ruby` runs Rust and Ruby consumers against a shared
  loopback HTTP contract, builds and unpacks gems, and checks RBS. Clients
  generated from the checked-in Orq schema exercise agent pagination and
  both JSON and streamed Responses requests. Use stable Rust with Clippy and rustfmt, Ruby
  3.2+ and `gem install rbs`. Set `BARTOLO_SDK_SPEC` to an absolute path
  to compile a second schema without committing it.
- `make test-sdk-consumers` runs the [six package suites](sdk-targets.md#run-the-consumers),
  including the same Orq preview schema used by the migration checks.
- `make test-sdk-compatibility` builds the full release schema with and
  without locks. It compares 398 Node methods and standalone functions,
  5,008 exported TypeScript declarations, 1,920 outbound wire types,
  796 Python methods and 9,140 Python model exports.
- `make test-sdk-preview` repeats the checks with the 430-operation
  release candidate. Both jobs check validation, HTTP behavior and schema
  changes as described in the [package guide](sdk-packages.md#verify-replacement-candidates).
- Review golden changes with `go test ./internal/sdkgen -update` and `git diff`.
