---
title: "Regenerate a project"
description: "Refresh generated files after a schema change, a configuration edit, or a Bartolo upgrade."
group: "Customize"
order: 37
label: "Regeneration"
---

## Choose a command

| Change | Command |
| --- | --- |
| New schema at a known path | `bartolo generate openapi.yaml` |
| Regenerate from the saved path and refresh scaffolding | `bartolo sync` |
| Move the schema and refresh scaffolding | `bartolo sync specs/api.yaml` |
| Update Agent Skills from their git repository | `bartolo skills fetch`, then `bartolo sync` |
| Regenerate one SDK only | `bartolo sdk generate openapi.yaml --language go` |
| Regenerate only a provider | `bartolo terraform generate managed.yaml --name shelf` |
| Regenerate only an operator | `bartolo operator generate managed.yaml --name shelf` |

`sync` requires a project file. If no schema has been recorded and you supply no path, it refreshes the scaffold only. After a successful project generation, `last_spec_path` points to the selected schema.

`sync` and `generate` do not fetch [Agent Skills](/docs/mcp/#fetch-skills-from-another-repository). They read the local skills directory and warn if it does not match `mcp.skills.source`.

## Keep your changes

> **Keep handwritten files out of `cli/generated/`.** When Bartolo generates CLI commands or MCP tools, it deletes this entire directory and recreates it. This includes any files you added yourself. Move custom commands and hooks to [cli/custom/](/docs/custom-code/) before running `generate` or `sync`.

- **Project documentation** goes to `README.md` on first generation if the file is absent. If it already exists, Bartolo writes `README.generated.md` and leaves `README.md` intact. It also rewrites `examples/README.md`.
- **The scaffold** includes `cmd/<app_name>/main.go`. A sync can replace this entry point. Register handwritten code in [cli/custom/register.go](/docs/custom-code/) instead.
- **SDK code** goes into each configured output directory. Put handwritten helpers in separate files. Bartolo preserves compatible user-owned package manifests and `tsconfig.json` after initial creation. Manage their versions and dependencies in your release process.

- **Extra SDK calls** live in the file referenced by `sdk.extra_spec`. Commit it alongside your schema. Keep handwritten functions in separate files. The [Dart](/docs/dart/) and [Elixir](/docs/elixir/) package entry points are preserved.
- **Infrastructure** uses standalone modules. Keep extensions in `custom.go`, dependencies in `go.mod` and operator image changes in `Dockerfile`. Treat the generated CRDs, Deployment and RBAC as generated output. Maintain environment-specific patches separately. Review obsolete files and plan state or CRD migrations before removing a resource.

## Review a change

Commit or inspect your current work first. For a CLI and MCP project like Shelf, generate, inspect the diff, and build the binary again.

```sh
bartolo sync
git status --short
git diff
go build -o shelf ./cmd/shelf
./shelf mcp list
```

If the change affects published SDKs, compare the old and new schemas with [sdk diff](/docs/commands/#sdk-inspection). Build release artifacts from a clean output directory to avoid packaging obsolete files.

## Troubleshoot a module mismatch

If Go cannot find `<module>/cli/generated` or `<module>/cli/custom`, compare `module_path` in `.bartolo.json` with the module declared in `go.mod`.

```sh
go list -m
```

Set `module_path` to the displayed module name, then run `bartolo sync` and rebuild. Bartolo creates `go.mod` when it is missing. Changing the project field alone leaves the existing module declaration in place.

## Upgrade the generator

Install the version you want, then run `bartolo version` and `bartolo sync`. Check the generated project’s own Go module requirements separately. Updating the generator executable does not automatically pin every consumer to that version.

`bartolo sync` does not change the Bartolo version in the project's `go.mod`. If the project uses Agent Skills and that file lists `github.com/modelcontextprotocol/go-sdk v1.9.1`, you also have to select another SDK version, as described in [Upgrading Bartolo in a generated project](https://github.com/orq-ai/bartolo#upgrading-bartolo-in-a-generated-project).
