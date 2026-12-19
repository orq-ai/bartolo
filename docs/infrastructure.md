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
each identity in an `identity` object. For those schemas, set
`resources.identity.response_path` to `"identity"` and leave `id` as
`"_id"`. The [compatibility suite](../sdk-tests/compatibility.sh)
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

## Deployment boundaries

- Set `<PREFIX>_BASE_URL` and `<PREFIX>_API_KEY` or use the configured
  `api_key_env_var`. Bearer tokens and header API keys are supported.
  Credentials require HTTPS outside loopback. Redirects are disabled.
  Clients retry bounded transient GET failures and redact response details.
- Terraform stores sensitive data in state. Protect the backend and plan
  files. Operator API credentials come from a Secret via an environment
  variable. Sensitive input fields in custom resources are rejected.
- The operator persists a creation key before calling POST. The upstream
  API must honor `Idempotency-Key` for safe recovery after uncertain creates.
  A resource in `DeletionBlocked` needs manual verification before `Retain`.
  `Delete` is the default policy and waits for an external 404.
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
