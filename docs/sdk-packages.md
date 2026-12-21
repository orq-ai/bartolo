# Generate TypeScript and Python SDKs

Bartolo turns OpenAPI into installable clients, models, runtime validators
and HTTP transports. For existing Orq consumers, [import the public
names](#migrate-a-published-sdk) once to keep their imports and method
signatures. Generation runs entirely inside the Bartolo binary.

## Start from OpenAPI

From a clean directory, with Bartolo on your path, try the
[widgets fixture](../internal/sdkmodel/testdata/fixture.yaml).

```sh
bartolo init widgets --sdk-languages typescript,python
bartolo generate /path/to/fixture.yaml
(cd sdk/typescript && npm install && npm run build && npm pack --ignore-scripts)
python3 -m pip wheel --no-deps --wheel-dir dist ./sdk/python
```

`init --sdk-languages` alone selects SDK-only generation. To include a CLI,
MCP server and Go module in the same project, use
`bartolo init widgets --targets cli,mcp,sdk --sdk-languages go,typescript,python`.
`bartolo sync` reuses the saved schema path and targets.

For a one-off client, use `sdk generate`. It leaves project settings, CLI
and MCP output alone. Specify `--language` to apply one-off flags in a
multi-language project.

```sh
bartolo sdk generate openapi.yaml --language typescript \
  --client-name Acme --package @acme/node --output ./clients/node
bartolo sdk generate openapi.yaml --language python \
  --client-name Acme --package acme_sdk --output ./clients/python
```

### TypeScript

Build with TypeScript 5.9. The CommonJS package exposes types and named
exports for Node and uses the built-in Fetch API. CI runs on Node 24.
After installing the packed widgets package in a consumer, iterate pages
with an async iterator. All SDK calls accept per-request options.

```ts
import { Client, type WidgetInput } from "widgets-sdk";

async function example(serverURL: string, apiKey: string) {
  const sdk = new Client({ serverURL, apiKey });
  const body: WidgetInput = { name: "demo", webhookUrl: "https://example.org/hook" };
  const created = await sdk.widgets.create({ body }, { timeoutMs: 5000 });
  for await (const page of sdk.widgets.listPages({ limit: 20 })) {
    console.log(page.data.map(item => item.id));
  }
  return created;
}
```

Models use TypeScript interfaces, literal types and unions. Generated
validators check requests, JSON responses and stream items. A validation
failure raises `SDKValidationError` with the failing property path.
Supply `fetch` to instrument requests or provide a transport. `APIError`
exposes `status`, `headers` and `body`.

### Python

The generated wheel requires Python 3.10+, HTTPX and Pydantic 2. Install
the wheel in a virtual environment. The client exposes both sync and async
methods, with keyword arguments, Pydantic results and `TypedDict` inputs.

```python
from widgets_sdk import Client, RequestOptions, models


def example(server_url: str, api_key: str):
    body: models.WidgetInputTypedDict = {"name": "demo"}
    with Client(server_url=server_url, api_key=api_key) as sdk:
        return sdk.widgets.create_one(body=body, options=RequestOptions(timeout_ms=5000))


async def pages(server_url: str, api_key: str):
    async with Client(server_url=server_url, api_key=api_key) as sdk:
        async for page in sdk.widgets.list_pages_async(limit=20):
            print([item.id for item in page.data])
```

Pydantic validates requests, responses and stream items. Both languages
check required fields, primitive types, enum members, string lengths and
patterns, numeric bounds, multiples, array lengths and nested values. They
support a subset of JSON Schema. For example, the generators do not enforce
every `format` or the exclusivity of overlapping `oneOf` branches.

The fixture uses `x-sdk-python` to rename the create method. Pass `client`
or `async_client` to bring your own HTTPX client. The caller retains
ownership of supplied clients. `APIError` exposes `status_code`, `response`,
`headers` and `body`.

### Configure the package

Save the following in `.bartolo.json` to customize the fixture.

```json
{
  "app_name": "widgets",
  "sdk": {
    "client_name": "Widgets",
    "timeout_ms": 15000,
    "retries": 1,
    "languages": {
      "typescript": {
        "package": "@acme/widgets",
        "version": "1.2.0",
        "type_names": {"#/components/schemas/Widget": "Item"}
      },
      "python": {
        "package": "acme_widgets",
        "distribution": "acme-widgets",
        "version": "1.2.0",
        "output": "clients/python"
      }
    }
  }
}
```

- A language block enables the target. The defaults are `sdk/typescript`
  and `sdk/python`, client `Client` and package version `0.1.0`.
  Language settings override shared `name`, `client_name`, `user_agent`,
  `timeout_ms` and `retries`. `package` sets the npm name or Python import.
  `distribution` sets the Python distribution name.
- Use `sdk.operations` for a list of operation IDs. Use
  [SDK annotations](sdk-generation.md#annotations) to change a service,
  method, parameter or field. `bartolo sdk model openapi.yaml` prints
  the origins accepted by `type_names`. Wire keys stay unchanged.
- For a single credential, pass `apiKey` or `api_key`, optionally a callback.
  For several schemes, pass `credentials` keyed by OpenAPI security scheme.
  Provide raw bearer tokens or `user:password` for Basic auth.
- Both runtimes support JSON, text, file transfers, forms, multipart,
  SSE and JSON Lines. A method returning multiple success media types
  gets named alternatives such as `statusStream` or `status_stream`.
  Where the schema describes a whole SSE frame the result contains its
  typed `data` field. Other streams yield the payload directly.
- Recognized cursor endpoints get forward page iterators. They fetch on
  demand, reject `ending_before` and stop on missing or repeated cursors.
  Idempotent requests retry transient HTTP statuses twice by default.
  Delays over one minute in `Retry-After` return the HTTP error.
- Keep custom code in separate files. Bartolo checks all destinations
  before replacing files. It preserves matching user-owned package
  manifests and `tsconfig.json` after initial creation. Update dependencies,
  scripts and version in those files as part of your release process.
  Build a release in a clean output directory to avoid obsolete files.

## Migrate a published SDK

Some historical names, method argument orders and module paths exist only
in the released package. `sdk lock` reads a trusted release once to recover
these choices. The importer supports the Speakeasy layout used by
[orq-node v4.19.18](https://github.com/orq-ai/orq-node/tree/v4.19.18)
and [orq-python v4.19.18](https://github.com/orq-ai/orq-python/tree/v4.19.18).
The tested profile uses a single bearer scheme, path and query parameters,
and JSON or multipart request bodies. The native generators cover other
OpenAPI profiles.

Use a separate working directory and the schema from the **same release**.
For import, `node` must resolve the TypeScript compiler from the working
directory or `NODE_PATH`, and `python3` must be 3.11 or newer.

```sh
git clone --depth 1 --branch v4.19.18 https://github.com/orq-ai/orq-node.git reference/node
git clone --depth 1 --branch v4.19.18 https://github.com/orq-ai/orq-python.git reference/python
cmp reference/node/openapi.yaml reference/python/openapi.yaml
cp reference/node/openapi.yaml openapi.yaml
npm install --ignore-scripts --no-save typescript@5.9.3
bartolo sdk lock reference/node/openapi.yaml --language typescript \
  --from reference/node --output locks/typescript
bartolo sdk lock reference/python/openapi.yaml --language python \
  --from reference/python --output locks/python
```

Review and version each `contract.json` in the SDK project. This is the
only file in a format 2 lock. Recreate older format 1 locks from the
matching release in a new directory. No previous SDK, interpreter or
generator is required for subsequent builds of the source tree.

- The importers inspect syntax trees and match operations by HTTP verb
  and route. They map public type names to schema locations. The profile
  records names, argument layout, response selection, aliases, helper
  names, package metadata and dependencies. It contains no executable
  source or model definitions.
- Bartolo uses the current OpenAPI document to generate the model classes,
  typed dictionaries, unions, enums, validation rules, serializers and
  HTTP calls. It emits its own Fetch and HTTPX runtimes, including hooks,
  typed errors, retries and streaming support.
- The TypeScript package exposes Zod schemas and the Python package
  exposes Pydantic models. By default Node enforces parameter patterns
  and integer types. Both clients preserve the release's more permissive
  handling of model lengths, patterns and numeric bounds. Set
  `"strict_validation": true` in either language block to enforce these
  constraints. Test existing application payloads before enabling it.
- By default a migrated client retains published version constants and
  its original user agent for compatibility. Override `user_agent` at
  the SDK or language level to identify a new release.
- Both transports encode path parameters as single segments and reject
  `.` and `..`. This tightens Python behavior for IDs containing slashes,
  query delimiters or dot segments. Pass raw IDs to methods. Debug logs
  include the operation and HTTP status and omit credentials and bodies.

Enable both locks in `.bartolo.json`.

```json
{
  "app_name": "orq",
  "sdk": {
    "languages": {
      "typescript": {"lock": "locks/typescript"},
      "python": {"lock": "locks/python"}
    }
  }
}
```

```sh
bartolo sdk generate openapi.yaml
(cd sdk/typescript && npm install --ignore-scripts && npm run build)
python3 -m pip wheel --no-deps --wheel-dir dist ./sdk/python
```

To select one lock for a single run, pass `--language typescript --lock
locks/typescript` or `--language python --lock locks/python`. The lock
pins package identity, client name and published operations. Omit
`sdk.operations` and `type_names`. Published methods retain their original
retry APIs. Set retry policy at runtime. The native `retries` setting
applies to newly generated operations.

### Keep application extensions

The commands above create standalone clients. A full Orq release also
ships Orq's own hooks and integrations. Keep these files in the SDK
repository. Bartolo creates hook registration and global hook files
once and leaves subsequent edits intact. When moving to a fresh tree,
bring over the application files after the first generation.

- Node uses `src/hooks/global.ts` and the optional `langchain/` modules.
- Under `src/orq_ai_sdk/`, Python uses `_hooks/globalhook.py`,
  `function_tools.py`, `traced/`, `integrations/`, `langchain/` and
  `openai_agents_instrumentation/`.

The [compatibility job](../sdk-tests/compatibility.sh) shows how the
release assembles these files, regenerates, packs and installs each client.

### Evolve a locked client

New routes use Bartolo's native signatures and attach at the appropriate
service path. New model types live under `additional/models.js` for Node or
`additional.models` for Python. A conflicting method or group name stops
generation. Resolve the collision with an SDK annotation on the new route.

To add a method without editing either upstream revision, set
[`sdk.extra_spec`](sdk-generation.md#additional-sdk-operations) to a local
fragment. Generate with the same lock. Keep the fragment out of the inputs
to `sdk lock` and `sdk update-lock`. Test its methods alongside the locked
client whenever you upgrade the upstream schema.

Changes to fields, constraints and nested models flow into generated
types and validators. A new field on a flattened Python request becomes
a keyword argument. Run `bartolo sdk diff release.yaml next.yaml
--fail-on-breaking` to catch incompatible schema edits before release.

A missing published route or schema, changed authentication requirements
or changes to the parameter or response layout can invalidate a public
call binding. Bartolo stops before writing in these cases.

Use `sdk update-lock` to adapt the names to a new OpenAPI revision.
It reads only the two specifications and the old profile. Run it in an
SDK project that has kept its release schema and `locks/` directories.

```sh
bartolo sdk diff release.yaml next.yaml --fail-on-breaking
for lang in typescript python; do
  bartolo sdk update-lock release.yaml next.yaml \
    --language "$lang" --lock "locks/$lang" --output "next-locks/$lang"
  bartolo sdk generate next.yaml --language "$lang" --lock "next-locks/$lang"
done
```

The command preserves the original profile and requires a new output
directory. It can add typed JSON errors and optional form-style query
parameters. For TypeScript methods with a parameter object, add new
values to the object. For positional methods, methods without arguments
and methods that take a body directly, pass new query values in
`options.query`. Python adds keyword arguments. Existing calls keep their
original argument order.

Review breaking changes before using `--allow-breaking` for a major
release. This lets Bartolo retire names for removed fields and schemas.
It still rejects changes it cannot map safely, including a missing
published route, a new required parameter, a different authentication
scheme or a different success response layout. Check consumers against
the new packages before switching `.bartolo.json` to the updated profiles.

### Verify replacement candidates

`make test-sdk-packages` builds native fixture clients and exercises them
with injected transports. The two release checks each download their own
[checksum-pinned inputs](../sdk-tests/releases.json) and install the
published packages and freshly packed candidates in separate environments.
Use Node 24, npm, Python 3.12 with venv and pip, Go and network access to
dependencies. Set `PYTHON` to select the interpreter.

| Target | Orq version | Operations | Zod validators | Python models | HTTP cases in Node / Python |
|---|---|---:|---:|---:|---:|
| `make test-sdk-compatibility` | `4.19.18` | 398 | 5,075 | 3,211 | 1,278 / 2,556 |
| `make test-sdk-preview` | `4.20.0-rc.68` (PyPI `4.20.0rc68`) | 430 | 5,509 | 3,471 | 1,433 / 2,866 |

Both jobs generate from the release schema with and without a naming
profile. They compare eager and lazy Node classes, standalone functions,
exported declarations, runtime model symbols, Python signatures, field
aliases, parameter metadata and public helper imports. TypeScript checks
assignability in both directions. Pyright compares the types of every
Python service method and exported model as seen by an application, including
lazy services. The tests probe validators and serialization, replay successes
and errors through both versions and run unchanged consumers against a
loopback HTTP server.

Each job then adds four routes and a nested model to the schema. It adds
a query parameter and a typed error using `sdk update-lock` with no
interpreters on the path. The tests check validation before sending and
during decoding, timeouts and cancellation during an idle stream. These
checks do not publish packages, contact a production API, exercise every
input combination or certify third-party integrations.

### Compare a new Orq release candidate

The Node and Python repositories can check their RCs independently using
[the RC runner](../sdk-tests/rc.py). Each repo pins Bartolo and a previous
SDK commit. Run each phase in its own empty directory with a compiled
`./bartolo`, Python 3.12 and, for Node, TypeScript available via `NODE_PATH`.

1. `generate` imports the previous SDK's names, reads the incoming
   `openapi-prerelease.yaml` and RC version, and updates the profile. It
   refuses to seed from the same or a later release. The disposable update
   permits breaking changes so the comparison can run. Review `schema.diff`
   separately. The repository stages its hooks, integrations and packaging
   metadata on top of the new sources and saves the package as an artifact.
2. After Speakeasy publishes, `reference` checks the candidate's language,
   version and schema digest and downloads that exact version from npm or
   PyPI. The new package supplies coverage counts and test inputs only.
   Each repo installs both packages separately and checks public types,
   validators, HTTP behavior and integrations. Python derives its own mock
   responses from the published wheel, so it can finish before npm publishes.

A missing release, unsupported contract or mismatch fails the comparison.
Only Speakeasy publishes. A passing run still needs review of the schema
changes, skipped live calls and intentional additions to the public API.
