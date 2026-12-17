# SDK generation plan

Phases 1 and 2 are implemented. Start with the [Go SDK guide](go-sdk.md)
to generate a standalone client, configure an existing project or add a custom
method. The [Rust SDK design](rust-sdk.md) is a proposal.

```sh
bartolo sdk model openapi.yaml
bartolo sdk diff old.yaml new.yaml --fail-on-breaking
bartolo sdk generate openapi.yaml --module example.com/acme-go --package acme
```

The same OpenAPI schema drives the CLI, MCP server and SDK. The first SDK
consumer is the orq.ai API. Replacing the existing TypeScript and Python
libraries depends on a later compatibility check against their public APIs.

## Goals

- Replace Speakeasy for the orq.ai SDKs without breaking their users.
- Keep the schema portable with canonical `x-sdk-*` annotations and support
  existing Speakeasy extensions.
- One generator for the CLI, the MCP server, and the SDKs.

## Decisions

| Decision | Choice |
| --- | --- |
| Languages | Go is available. TypeScript and Python are planned. Rust is under consideration. All use the shared model. |
| Speakeasy compatibility | Target matching method names, groups, parameters and exported type names for TypeScript and Python. |
| Response validation | Types only, with tolerant parsing. A strict mode (zod, strict pydantic) comes later, opt-in. |
| Annotations | `x-sdk-*` first, `x-speakeasy-*` as fallback. |
| Hand-written code | Keep custom methods and libraries inside the SDK, in user-owned files. |
| Prerelease SDKs | Same flow as the MCP repository's `staging` branch. |
| Config | Enable each target with a block in `.bartolo.json`. Use `sdk.languages.go` for Go settings. |
| `sdk-factory` | Superseded prototype. |

## Configuration

Each block enables a target. An empty block uses its defaults. Only Go is
available for SDK generation. Unknown language keys fail validation.

```json
{
  "app_name": "orq",
  "env_prefix": "ORQ",
  "cli": {},
  "mcp": { "title": "orq.ai" },
  "sdk": {
    "name": "orq",
    "languages": {
      "go": { "module": "github.com/orq-ai/orq-go", "output": "../orq-go" }
    }
  }
}
```

Use `bartolo init --targets cli,mcp,sdk` to enable all three. Each successful
`generate` or `sync` migrates a legacy `targets` list to blocks and preserves
the settings of enabled targets. If the list omits a configured block,
Bartolo stops before writing. Add the target to the list or remove the block.
Without a list or any blocks, the default is CLI and MCP. An `mcp` block by
itself now means MCP only. Add `"cli": {}` to generate both.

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
| `x-sdk-name` | `x-speakeasy-name-override` | SDK name for a method or field |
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

`orq-node` exports about 6,500 types and `orq-python` about 3,000 pydantic
models with a `TypedDict` twin each. Many names come from Speakeasy's collision
handling, for example
`CreatePromptResponseFormatPromptsResponse200ApplicationJSONResponseBodyType`.
Those names depend on the order Speakeasy met the schemas in, so no clean
algorithm reproduces them. A proposed lock file would preserve these names.

1. `bartolo sdk lock --from <existing sdk>` reads the current SDK's exports and
   records, per schema location, the name each type has today.
2. The generator uses the locked name for every schema location in the file,
   and its own readable naming for new ones.
3. The lock file is committed in the SDK repository. A name in it never changes
   unless someone edits it.

The lock command and compatibility gate are planned. Go already accepts
explicit `type_names` overrides keyed by the origins in `bartolo sdk model`.

The proposed Python client keeps Pydantic models because callers use them by
name. By default it accepts unknown fields and enum values. Strict mode turns
that tolerance off. The TypeScript proposal keeps types by default and
exports Zod schemas such as `Foo$inboundSchema` only in strict mode. The
compatibility gate must account for these exports before release.

## Hand-written code

For Go, Bartolo owns a fixed set of `*.gen.go` files, each marked with a
header. It creates a module when necessary and preserves a matching `go.mod`.
Keep methods on the generated client or service types in ordinary Go files.
Subpackages and dependencies remain under the user's control. The
[example custom method](../internal/sdkgen/testdata/custom.go) is compiled
and tested again after regeneration.

Future compatibility checks should include exports from hand-written
integrations, such as the ones in `orq-node`.

## Phases

1. **Typed model layer** (implemented). `internal/sdkmodel` builds named
   types, operations and authentication requirements, and compares schemas.
2. **Go SDK** (implemented). `internal/sdkgen` resolves settings and writes
   output. `internal/gosdk` renders a standalone module from the model and
   includes the tested HTTP runtime from `internal/gosdk/runtime`.
3. **TypeScript SDK.** Replaces `orq-node`.
4. **Python SDK.** Replaces `orq-python` with Pydantic models, sync and async
   clients.
5. **Compatibility gate.** A tool diffs a generated SDK's public surface
   (methods, parameters, exported types) against the current Speakeasy SDK.
   Unexplained differences fail CI.
6. **Release.** Each SDK repository gets the schema-sync workflow the MCP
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
  schema's location, which is the key the lock file uses.
- **Nullability and presence.** Each use of a type records its nullability.
  Each field also records whether it is required. `type: [X, "null"]`, `nullable: true`,
  a null enum member, and `anyOf: [X, null]` all mean a nullable `X`.
- **Unions.** `oneOf` and `anyOf` are the same to an SDK. A declared
  discriminator takes priority. Bartolo infers one when every variant requires
  the same property with a different constant.
- **`allOf`** flattens into one object. An object whose `oneOf` branches only
  constrain it ("`emails` is required when `type` is email") stays one object
  with every property.
- **Usage.** Each type records whether requests, responses, or both use it,
  which strict mode and the breaking-change rules need.

The checked-in `testdata/orq/openapi.json` produces 142 operations and 4,620
declarations (2,359 objects, 1,661 enums and 600 unions, including 223 with
discriminators). `TestOrqSchema` checks this snapshot. To inspect another
revision, run `bartolo sdk model path/to/openapi.json`. The 379-operation
snapshot used in planning produced 4,838 declarations (2,705 objects, 1,599
enums and 534 unions, including 180 with discriminators). Counts depend on
the input schema.

`bartolo sdk diff old.yaml new.yaml --fail-on-breaking` exits nonzero for
breaking changes and invalid input. It checks all response statuses, parameter
locations, authentication alternatives and scopes, and language-specific
method names. Adding an enum value is compatible in the default tolerant
mode, including on responses. Removing a named value breaks callers that use
the exported constant.

## Runtime features, every language

Auth, retries with backoff, timeouts, pagination, SSE streaming, multipart
upload, typed errors, per-request options, server selection, and request hooks.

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
- Review golden changes with `go test ./internal/sdkgen -update` and
  `git diff`. TypeScript and Python will also need the compatibility gate.
