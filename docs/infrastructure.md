# Infrastructure generators

This preview turns explicitly selected API operations into standalone Go
modules. Use a provider for planned changes or a Kubernetes operator for
continuous reconciliation. Give each remote object one owner.

## Generate from an existing schema

Each mapping connects operation IDs to a resource lifecycle. Use either
the [OpenAPI extension](../website/public/managed.yaml) or a `resources`
block in `.bartolo.json`. The [Orq configuration](../testdata/infra/orq.json)
maps five resources without editing the checked-in Orq schema.

The [pinned stable and preview releases](../sdk-tests/releases.json) wrap
each identity in a required `identity` object. Bartolo recognizes a single
required wrapper named after the resource when it contains the mapped ID.
For other envelopes set `response_path` explicitly. The sample uses the
plural `identities`. If a cluster already uses `identitys`, keep the old
plural until you have migrated the CRs and verified their ownership. The [compatibility suite](../sdk-tests/compatibility.sh)
generates and syncs both modules from each release.

From a new directory, run the following example.

```sh
curl -fsSLo managed.yaml https://withbartolo.dev/managed.yaml
bartolo init shelf --targets terraform,operator
bartolo generate managed.yaml
(cd terraform && go mod tidy && go build .)
(cd operator && go mod tidy && go build .)
```

Regenerate both modules with `bartolo sync`. For a one-off target use
`bartolo terraform generate managed.yaml --name shelf` or
`bartolo operator generate managed.yaml --name shelf`. Both accept
`--output` and `--module`. Build and deploy the output separately.

## Choose a resource contract

- `read` must identify a single object with GET. By itself it exposes a
  Terraform data source. Add `create` (POST) and `delete` (DELETE) for
  management. A controller needs at least one managed resource.
- `id` defaults to `id` and must be a readable string or integer on both
  create and read. An API may use a stable, client-supplied key. Set
  `id_param` if the identifier is not the final path parameter. Other path
  parameters identify the parent and must be present on all operations.
  `response_path` can select an object inside a common response envelope.
- `update` can be PUT or PATCH. Writable fields absent from its body, IDs,
  parent keys and explicit `replace` fields are immutable. Changes to
  Terraform replacement fields create a new object. In Kubernetes, review
  the change and explicitly create a replacement.
- `ignore` omits optional fields. Use `input_only` when a write and a read
  have incompatible representations, such as a model name and a full model
  object. This disables drift detection for that input. Use original API
  field names in the mapping. Mark secrets `sensitive` before generation.
- Fixed objects, arrays and maps have nested types. Terraform represents
  unions and free-form JSON as strings, so use `jsonencode`. Kubernetes
  preserves opaque values for validation by the reconciler. Both enforce
  known discriminator values, including aliases and provider patterns, on
  writes. Review generated schemas when alternatives overlap.

See the [complete configuration reference](https://withbartolo.dev/docs/configuration/#resource-mappings).
CLI selectors, SDK language annotations and `sdk.extra_spec` do not add
resources. The generator rejects incomplete mappings, unsupported required
parameters, recursive shapes and incompatible field types. It does not infer
ownership from verbs or generate arbitrary workflows.

## Customize the output

The [Terraform and OpenTofu guide](https://withbartolo.dev/docs/terraform/)
shows local provider installation, a resource, a data source and import.
The module uses the Terraform Plugin Framework. Set `terraform.address` to
the registry coordinate and `terraform.module` to its Go import path. Register
handwritten factories or an HTTP RoundTripper in `custom.go`. The
[test extension](../testdata/infra/provider_custom.go) adds a data source and
marks outgoing requests. Configure receives the module's `*remote.Client`.

The [operator guide](https://withbartolo.dev/docs/operator/) covers CRDs,
a controller-runtime manager, namespaced RBAC, readiness probes, leader
election and the generated Deployment. Set `operator.group` and `version`
before installation. Use `custom.go` for extra controllers and health checks.
Keep environment-specific changes to generated manifests as separate patches.
The manager watches the namespace in `WATCH_NAMESPACE`.

Both generators preserve `custom.go`, compatible `go.mod` files and a
handwritten operator `Dockerfile`. Rebuild from clean staging directories
when removing resources. Plan Terraform state and CRD migrations yourself.

## Recover an interrupted create

`idempotent_create` defaults to false on each resource. Enable it only
after verifying that repeating the same POST and `Idempotency-Key` returns
one stable ID, including across simultaneous requests and process restarts.
Check that a different payload conflicts, that deleted resources cannot be
silently recreated by a late retry and that the server remembers the key
for the whole recovery window. An optional header in a schema alone gives
no such guarantee.

```json
{
  "resources": {
    "book": {
      "create": "createBook",
      "read": "getBook",
      "update": "updateBook",
      "delete": "deleteBook",
      "idempotent_create": true
    }
  }
}
```

- In a keyed provider, set `idempotency_key` to a stable, unique value per
  creation. Use 1–255 visible ASCII characters without commas. Recover
  with the same credentials, key and input. Rotate the key when replacing
  or recreating a deliberately deleted object. Never use a fresh timestamp
  or a new UUID on each plan. The provider refuses to reuse the known key when a
  configuration change or `-replace` plans a replacement. For a tainted
  resource the check runs during apply, after the old object is deleted. It
  cannot check a resource imported without `idempotency_key`, or a tainted one
  with `create_before_destroy`. Rotate the key yourself in those cases.
- Without this guarantee a lost response leaves a blocked state entry.
  Verify the object using the API or audit log. Back up state, remove the
  blocked entry with `terraform state rm` and import the verified ID. Reapply
  without an import only after confirming the first create did not commit.
  A failed read after a known ID keeps ownership. Refresh before continuing.
- Import can include the creation key and URL-encoded, non-sensitive
  input-only fields. Use plain strings and JSON for other shapes, including
  unions. Never pass secrets in an import ID. For example, `terraform import orq_prompt.sample '42?path=%2F'`
  preserves a root path. For a keyed resource append `&idempotency_key=prompt-42-v1`.
  Omitted non-nullable PATCH fields with readable defaults stay server-managed.
  When importing a partially configured object, the provider compares only
  the nested fields you set. Empty lists and maps on optional, nullable PATCH
  fields stay unmanaged on import until configured. Removing a previously
  managed nullable field still sends a clear request.
- The operator persists `status.requestId` before POST. An interrupted create
  reuses that ID only with a replay contract. Otherwise `CreateUnknown` blocks
  retries until you check the API. If the object exists, set the annotation
  `<group>/adopt` to `<status.requestId>:<ID>`. The operator reads that ID and
  takes ownership. If no object exists and the request can no longer arrive,
  set `<group>/confirm-absent` to `<status.requestId>` to allow a new create.
  Both also release a blocked deletion. An annotation for an older request
  has no effect.
- A definite quota or validation rejection records `CreateRejected`, so
  deleting the custom resource can release the finalizer. After fixing the
  underlying problem, change the spec or the `<group>/retry` annotation.
  Missing credentials and HTTP 401 or 403 responses keep retrying with backoff,
  so a rotated credential recovers without editing each resource. The exception
  is a 401 or 403 while replaying a create, which records `CreateUnknown`.

## Deployment boundaries

- Set `<PREFIX>_BASE_URL` and `<PREFIX>_API_KEY` or use the configured
  `api_key_env_var`. Bearer tokens and header API keys are supported.
  Credentials require HTTPS outside loopback. Redirects are disabled.
  Clients bound transient GET and replay-safe create retries and back off
  after throttling. Diagnostics expose recognized error codes and opaque
  request IDs. Server messages and arbitrary response bodies stay private.
- Terraform stores sensitive data in state. Protect the backend and plan
  files. The Deployment mounts the Secret as a
  file and re-reads it on each operation. Set `<KEY_ENV>_FILE` to use this
  mechanism outside Kubernetes. Sensitive input fields in CRs are rejected.
- Set `operator.image` to a registry image tag or an immutable sha256 digest.
  Verify its signature, keep the previous digest for rollback, and verify
  the new controller can resume the existing status before retiring it.
  The readiness probe checks cache synchronization, required credentials
  and list access to each resource. The manager serves metrics on
  `127.0.0.1:8080` by default. Override `METRICS_ADDRESS` or set it to `0`
  to disable it. Restrict access when binding to a network interface.
- `Delete` waits for an external 404. `DeletionBlocked` needs manual
  verification. Use the `adopt` or `confirm-absent` annotation, or `Retain`
  to leave any remote object in place.
- The operator honors `Retry-After` up to one hour.
- Verify API semantics on staging before production. Long-running operations
  requiring a separate job endpoint, non-JSON writes, custom authentication,
  API-specific state transitions, publication and data migrations need
  integration code.

## Test locally

The provider suite needs Go 1.25+, Terraform and OpenTofu. The operator suite
needs Go 1.26+ and matching envtest binaries. Run the following commands from the repository root.

```sh
make test-terraform
go install sigs.k8s.io/controller-runtime/tools/setup-envtest@v0.25.3
export KUBEBUILDER_ASSETS="$(setup-envtest use -p path 1.37.0)"
make test-operator
```

The tests use disposable state and HTTP servers. Both CLIs exercise
validation, create, read, update, import, drift, replacement and deletion.
The operator test installs CRDs and checks the generated controller against
an isolated Kubernetes API server with etcd and restricted credentials.
It exercises retries, status, drift, deletion, retention and finalizers.
Neither suite uses your cloud API or an existing Kubernetes cluster.
