---
title: "Command reference"
description: "These commands belong to the Bartolo generator. A generated executable such as shelf has its own commands and flags."
group: "Reference"
order: 40
label: "Command reference"
---

## Project initialization

```sh
bartolo init [app-name]
```

Run without a name to use the wizard or supply a name for scripted generation. `init` writes to the current directory and refuses to overwrite an existing project file.

| Flag | Purpose |
| --- | --- |
| `--targets` | Comma-separated `cli`, `mcp`, `sdk`, `terraform`, `operator`. Defaults to `cli,mcp`. |
| `--sdk-languages` | Comma-separated [SDK target IDs](/docs/sdks/#generate-one-package). Implies `--targets sdk` if you omit targets. |
| `--module-path` | Set the Go module path for the generated application. |
| `--serialization-format` | Set `json`, `yaml`, or `toon`. |
| `--api-key-env-var` | Set the variable name for the generated application’s API key. |
| `--interactive` | Prompt even when you supply an app name. |
| `--bartolo-path` | Use a local Bartolo checkout via a Go module replacement. |

## Project generation

```sh
bartolo generate openapi.yaml
bartolo sync
bartolo sync other.yaml
```

`generate` takes exactly one spec path. `sync` (alias `upgrade`) optionally takes a path and otherwise reads `last_spec_path`. It refreshes scaffold files too. See [regeneration](/docs/sync/).

## Fetch Agent Skills

```sh
bartolo skills fetch
```

`skills fetch` copies skills from the git repository set as [`mcp.skills.source`](/docs/configuration/#skills-source) into `mcp.skills.dir`. It uses the installed `git` with your git configuration and credentials. It validates the fetched skills first, so an invalid skill leaves the project unchanged. Then it replaces the whole directory and writes `.bartolo-lock.json` into it, with the repository, ref, path, commit SHA and a digest of the files.

It does not regenerate the project. Run `bartolo sync` or `bartolo generate` afterwards. See [Fetch skills from another repository](/docs/mcp/#fetch-skills-from-another-repository).

| Flag | Purpose |
| --- | --- |
| `--force` | Replace the directory even if it holds files that the last fetch did not write. Without it, the command stops when the directory has files but no lock, or when the files changed after the last fetch. |

## SDK generation

```sh
bartolo sdk generate openapi.yaml --language go \
  --module example.com/shelf-go --package shelf --output sdk/go
```

| Flag | Purpose |
| --- | --- |
| `--language` | Generate one language. Select it before overriding one target in a multi-language project. |
| `--module` | Go module path. |
| `--package` | Package name for the target. PHP uses `vendor/name`, Unity uses a reverse-domain ID, and Python uses the import name. |
| `--namespace` | PHP or .NET namespace, Java or Kotlin package and Maven group, Swift module name or Elixir root module. |
| `--client-name` | Public client type or class. |
| `--output` | Output directory for the chosen SDK. |
| `--lock` | Existing TypeScript or Python naming contract directory. |
| `--extra-spec` | Local [SDK-only fragment](/docs/custom-code/#extend-sdks) with extra routes and optional components. |

## SDK inspection

```sh
bartolo sdk model openapi.yaml
bartolo sdk diff release.yaml next.yaml --fail-on-breaking
```

`model` prints types and operations. `diff` reports consumer-facing changes. Add `--fail-on-breaking` to make a breaking change fail a build.

The inspection commands accept `--extra-spec extra.yaml` explicitly. The diff applies the same fragment to both documents. Use `sdk model` on each revision separately to compare changes to the fragment itself.

## Infrastructure generators

```sh
bartolo terraform generate managed.yaml --name shelf
bartolo operator generate managed.yaml --name shelf
```

Both commands require [resource mappings](/docs/configuration/#resource-mappings). `--name` supplies the app name for defaults, `--module` sets the Go module path and `--output` selects a standalone directory. The defaults are `terraform/` and `operator/`. The commands generate source code locally. See [Terraform and OpenTofu](/docs/terraform/) and [Kubernetes](/docs/operator/) for testing and deployment.

## SDK compatibility

```sh
bartolo sdk lock release.yaml --language python \
  --from reference/python --output locks/python
bartolo sdk update-lock release.yaml next.yaml --language python \
  --lock locks/python --output next-locks/python
```

Both commands require a new output directory. `update-lock` accepts `--allow-breaking` for reviewed breaking model changes. See [SDK migration](/docs/migration/).

## Help and version

```sh
bartolo version
bartolo --help
bartolo sdk generate --help
bartolo completion --help
```

For flags on a generated command, use the generated binary, such as `./shelf books get --help`.
