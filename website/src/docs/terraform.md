---
title: "Terraform and OpenTofu provider"
description: "Build a provider from your OpenAPI operations, validate a plan and test import, drift and replacement against a local API."
group: "Generators"
order: 14
label: "Terraform and OpenTofu"
---

## Map one resource

This preview generates a Go provider using the Terraform Plugin Framework. Map OpenAPI operation IDs explicitly so a read-only endpoint can never become a managed resource by accident. The [managed Shelf schema](/managed.yaml) contains this mapping.

```yaml
x-bartolo-resources:
  book:
    create: createBook
    read: getBook
    update: updateBook
    delete: deleteBook
    replace: [edition]
```

`read` alone produces a data source. Add `create` and `delete` for a managed resource. With no `update`, a changed input requires replacement. See [resource mappings](/docs/configuration/#resource-mappings) for parent paths, custom IDs, response envelopes, sensitive fields and other settings.

## Build a local provider

Use [Bartolo v0.32.0 or newer](/docs/sdks/#check-your-version), Go 1.25 or newer, and Terraform or OpenTofu. Start in an empty directory.

```sh
curl -fsSLo managed.yaml https://withbartolo.dev/managed.yaml
bartolo terraform generate managed.yaml --name shelf
cd terraform
go mod tidy
go build -o "$PWD/bin/terraform-provider-shelf" .
cd ..
```

Bartolo writes the provider, resource and data source implementations, a shared API client, and reference pages in `terraform/docs/`. The following development override points both CLIs at the local binary. Keep it scoped to this shell.

```sh
cat > dev.tfrc <<EOF
provider_installation {
  dev_overrides {
    "registry.terraform.io/local/shelf" = "$PWD/terraform/bin"
  }
  direct {}
}
EOF
export TF_CLI_CONFIG_FILE="$PWD/dev.tfrc"
```

## Try a plan

Start the [local API](/docs/quickstart/#make-a-local-request) in another terminal. Save this as `main.tf` beside `dev.tfrc`.

```hcl
terraform {
  required_providers {
    shelf = { source = "registry.terraform.io/local/shelf" }
  }
}

provider "shelf" {
  base_url = "http://127.0.0.1:8080"
}

resource "shelf_book" "reading" {
  title   = "The Dispossessed"
  edition = "paperback"
  details = { page_count = 381, illustrated = false }
  access  = jsonencode({ kind = "member", memberId = "b13" })
}

data "shelf_book" "current" {
  id = shelf_book.reading.id
}

output "title" {
  value = data.shelf_book.current.title
}
```

Choose one CLI per working directory. For OpenTofu substitute `tofu` for `terraform` in the shell commands. With this local override you can skip `init`. An unregistered provider has no version to fetch from a registry.

```sh
terraform validate
terraform plan
terraform apply
terraform plan -detailed-exitcode
```

Confirm the proposed change to create a book in the in-memory server. The output shows `The Dispossessed`. The second plan should exit with code 0. Change `title` to see an update or `edition` to see a replacement. A member without `memberId` fails validation before any write. Fixed objects use nested HCL attributes. [Unions](/docs/unions/) and free-form JSON use `jsonencode` with the original API keys.

## Import and clean up

Use `terraform import shelf_book.reading 42` in a **fresh state** to adopt the sample book with ID 42 instead of creating one. Align the configuration with its existing values before applying. For nested resources, join parent IDs in path order and the resource ID with `/`. URL-escape each segment separately.

If the API omits an input from its response, include the non-sensitive value as a URL-encoded import option. For example, `terraform import orq_prompt.sample '42?path=%2F'` sets the root path. For a keyed resource, append `&idempotency_key=prompt-42-v1`. Pass strings directly. Encode other types as JSON first, including unions such as `model=%22provider%2Fmodel%22`. Never include secrets in import commands.

Run `terraform plan -detailed-exitcode` and check for exit code 0. Readable server defaults on non-nullable PATCH fields remain unmanaged until you configure them. If you set only `details.page_count`, an API default for `details.illustrated` won’t cause an update. Import also leaves empty lists and maps unmanaged on optional, nullable PATCH fields. Removing a collection you configured still clears it when the API allows null.

A refresh checks a missing resource several times before proposing another create. When finished with your local test, review `terraform destroy` to remove the test book and run `unset TF_CLI_CONFIG_FILE`. Destroying an imported resource deletes the remote object too.

## Recover a create

Only set `idempotent_create` in [the mapping](/docs/configuration/#resource-mappings) after verifying the API replays a create by key. Try two simultaneous requests in a disposable project and check that both return the same ID. Changing the body with the same key should produce a conflict.

With that setting enabled, add a stable `idempotency_key` to each HCL resource. Use 1–255 printable ASCII characters without spaces or commas. Keep the same key, credentials and inputs when recovering from a timeout. Use a fresh key for a replacement or recreation after deletion. Keys are visible in state.

The provider rejects a reused key when a changed input or `-replace` plans a replacement. Terraform does not tell the provider about a tainted resource, so that check runs during apply, after the old object is deleted. Choose a fresh key and apply again. The provider cannot check a resource imported without `idempotency_key`, or a tainted one with `create_before_destroy`. Change the key yourself before replacing those.

Without a replay guarantee, the provider blocks a second create after an uncertain result. Verify the remote ID through the API or audit log. Back up state, remove the blocked entry with `terraform state rm` and import that ID. Apply without importing only if the remote object is confirmed absent. When the API returned an ID but the first read failed, run a refresh plan. The provider keeps the ID and waits for verification.

## Ship your own provider

- Set `terraform.name`, `address` and `module` in [the project file](/docs/configuration/#infrastructure-targets). Keep the provider name and state addresses stable. Set the release version with `go build -ldflags="-X main.version=1.0.0"`.
- Pass credentials via `SHELF_API_KEY` and override the server with `SHELF_BASE_URL`. The generated client requires HTTPS outside loopback and accepts a bearer token or header API key. Keep state files private. A sensitive attribute can still be stored in state.
- Register additional resources, data sources and an HTTP transport in `terraform/custom.go`. Bartolo preserves that file and existing module dependencies on regeneration.
- In the Bartolo repository, `make test-terraform` builds the plugin and exercises Terraform and OpenTofu against a local service. Run acceptance tests against your own staging API before publishing. Registry distribution and state migrations remain yours to manage.

For a controller that reconciles changes continuously, see [Kubernetes operators](/docs/operator/). Give each external object one owner.
