---
title: "Kubernetes operator"
description: "Generate namespaced custom resource definitions and a Go controller with finalizers, status conditions, drift correction and a custom registration hook."
group: "Generators"
order: 15
label: "Kubernetes operator"
---

## Generate the controller

This preview uses the same [resource mappings](/docs/configuration/#resource-mappings) as the [Terraform provider](/docs/terraform/). It emits a separate Go module using controller-runtime. A managed resource needs create, read and delete operations. A read-only mapping produces no controller.

Use [Bartolo v0.32.0 or newer](/docs/sdks/#check-your-version) and Go 1.26 or newer. In an empty directory, run the following commands.

```sh
curl -fsSLo managed.yaml https://withbartolo.dev/managed.yaml
bartolo operator generate managed.yaml --name shelf
cd operator
go mod tidy
go build -o manager .
```

Inspect `deploy/crds.yaml`, `deploy/controller.yaml`, `Dockerfile` and `custom.go`. The build leaves your cluster untouched. The Shelf example uses `shelf.example.com/v1alpha1`. Choose your own group before first deployment.

## Describe the desired state

Save this example as `book.yaml`. Use the API's original field names inside `spec.parameters`.

```yaml
apiVersion: shelf.example.com/v1alpha1
kind: Book
metadata:
  name: reading
spec:
  deletionPolicy: Retain
  parameters:
    title: The Dispossessed
    edition: paperback
    details:
      pageCount: 381
    access:
      kind: member
      memberId: b13
```

The API server checks structural fields and immutable values. The controller validates [unions](/docs/unions/) and other constraints before writing to the external API. A missing `memberId` in this example yields a `Ready=False` condition with reason `InvalidSpec`.

## Test without a cluster

The Bartolo repository includes a lifecycle test using an isolated Kubernetes API server, etcd and a local HTTP service. From the root of a Bartolo checkout with Go 1.26 or newer, run the same suite as CI.

```sh
go install sigs.k8s.io/controller-runtime/tools/setup-envtest@v0.25.3
export KUBEBUILDER_ASSETS="$(setup-envtest use -p path 1.37.0)"
make test-operator
```

The test starts the generated binary with a dedicated kubeconfig, exercises its Role, and checks create retries, updates, drift repair, immutable fields, external deletion, both deletion policies and finalizer cleanup.

## Prepare a staging installation

1. Build an image from the generated directory and set the Deployment image to one your cluster can pull. Replace `localhost/shelf-operator:dev` before deploying.
2. Set `SHELF_BASE_URL` in the Deployment to a reachable HTTPS API. The sample address `127.0.0.1` belongs to the pod when the controller runs in Kubernetes. Reserve it for local tests.
3. For an authenticated API, supply the `api-key` key in the `shelf-operator-credentials` Secret in the controller namespace. The Deployment injects the value into `SHELF_API_KEY`. The generated Role does not grant access to Secrets.
4. Review the cluster-scoped CRDs and namespace-scoped Role, ServiceAccount, RoleBinding and Deployment. Install the CRDs first. Run the operator and its custom resources in the same dedicated namespace. `WATCH_NAMESPACE` defaults to the pod’s namespace in the manifest.

After installing in a test namespace named `shelf`, inspect the desired resource and its status.

```sh
kubectl -n shelf apply --dry-run=server -f book.yaml
kubectl -n shelf apply -f book.yaml
kubectl -n shelf wait --for=condition=Ready book/reading --timeout=90s
kubectl -n shelf get book reading -o yaml
```

## Evaluate the lifecycle

- **Creation.** The controller adds a finalizer and records a request ID before POST. The external API must honor `Idempotency-Key` for a replay after a lost response to be safe. Confirm this before enabling writes.
- **Updates.** Check `status.id`, `status.observedGeneration` and the `Ready` condition. The controller verifies configured values after a write and checks drift every 60 seconds by default. Omitted optional fields are unmanaged. A confirmed external 404 after a previously observed object triggers recreation.
- **Replacement.** A parent or replacement field is immutable. Create a new custom resource after reviewing the external state. The controller will not delete the original just to reconcile a changed immutable field.
- **Deletion.** `Delete` is the default. The finalizer waits until the external API confirms absence. `Retain` leaves the remote object in place. If creation had an uncertain outcome, `DeletionBlocked` asks you to verify the API and clean up manually before switching to `Retain`.

Avoid putting credentials in a custom resource. Bartolo rejects sensitive input fields for this target. Use `operator/custom.go` to register your own controller or health checks. Keep additional RBAC in separately managed manifests. Use a single owner for each external resource to avoid conflicts with Terraform.
