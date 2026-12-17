# Generate TypeScript and Python SDKs

For a new package, Bartolo builds a client and its models directly from
OpenAPI. To replace a published Orq package while keeping its imports,
method signatures and model classes, [capture the release contract](#migrate-a-published-sdk)
first. Both workflows produce installable packages in separate directories.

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

Models use TypeScript interfaces, literal types and unions. The runtime
converts known field names and preserves unknown keys. It does no general
runtime schema validation. Supply `fetch` to instrument requests or provide
a transport. `APIError` exposes `status`, `headers` and `body`.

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

An OpenAPI document does not record every historical model name, overload,
validator, integration or positional argument. `sdk lock` imports the
public bindings and support modules from a trusted source tree once. The
importers target the Speakeasy layout used by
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
npm install --ignore-scripts --no-save typescript@5.9.3
bartolo sdk lock reference/node/openapi.yaml --language typescript \
  --from reference/node --output locks/typescript
bartolo sdk lock reference/python/openapi.yaml --language python \
  --from reference/python --output locks/python
```

Each new lock directory contains `contract.json` and `assets/`. Review
and version both as source code in the SDK project. Only use sources you
trust and have permission to redistribute. The lock includes code that
will execute in the generated package. Checksums detect asset changes
relative to the contract. They do not authenticate its origin.

- Import reads the source AST, captures signatures, model bindings,
  request argument mappings and response codecs, and matches each
  operation by HTTP verb and route.
- The lock keeps existing model modules, Zod and Pydantic codecs, errors,
  low-level transport, hooks and supported integrations. Keeping those
  definitions preserves names and behavior that applications already use.
- Bartolo generates the service classes, endpoint implementations and
  standalone TypeScript functions. Subsequent generation only needs
  Bartolo, the schema and the lock. The package has no dependency on the
  previous SDK package or the Speakeasy generator.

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
bartolo sdk generate reference/node/openapi.yaml
(cd sdk/typescript && npm install --ignore-scripts && npm run build)
python3 -m pip wheel --no-deps --wheel-dir dist ./sdk/python
```

To select one lock for a single run, pass `--language typescript --lock
locks/typescript` or `--language python --lock locks/python`. The lock
pins package identity, client name and published operations. Omit
`sdk.operations` and `type_names`. Published methods retain their original
retry APIs and use the locked transport. Set retry policy at runtime.
The native `retries` setting applies to newly generated operations.

### Evolve a locked client

New routes use Bartolo's native signatures and attach at the appropriate
service path. New model types live under `additional/models.js` for Node or
`additional.models` for Python. A conflicting method or group name stops
generation. Resolve the collision with an SDK annotation on the new route.

A removed route or a changed fingerprint of an existing operation, including
nested model changes, stops generation before writing. Run
`bartolo sdk diff release.yaml next.yaml --fail-on-breaking`, review affected
bindings and codecs, and regenerate in a fresh directory. Even an additive
field in a locked model needs review. Reimport a matching baseline when
adopting a new published contract. Updating a fingerprint alone cannot make
an old codec understand a new wire format.

### Verify replacement candidates

`make test-sdk-packages` builds native fixture clients and exercises them
with injected transports. `make test-sdk-compatibility` downloads
checksum-pinned release inputs and installs the published packages and
freshly packed candidates in separate environments. Both targets need
Node, npm, Python with venv and pip, Go and network access to dependencies.
Set `PYTHON` to select the interpreter.

The compatibility job checks all 398 operations from version `4.19.18`.
It compares the eager and lazy Node classes, standalone functions, exported
declarations, runtime model symbols, Python signatures, field aliases and
model exports. It replays success and error responses through both versions,
runs unchanged consumers against a loopback HTTP server, and then generates
four extra routes. The checks cover the stable SDK surface. They do not
publish packages, contact a production API, exercise every input combination
or certify the behavior of third-party integrations.
