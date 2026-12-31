# AGENTS.md

Guidance for coding agents working in this repository. `CLAUDE.md` is a symlink to this file.

Bartolo is a Go code generator: one OpenAPI schema in, a Go CLI, an MCP server, 13 SDK targets, a Terraform/OpenTofu provider and a Kubernetes operator out. This repository holds both the generator and the runtime libraries the generated Go code imports.

## Commands

```sh
make verify                                # smoke + go test ./... + test-sdk; what CI's verify job runs
make test TEST_ARGS='-run TestName'        # full Go suite with extra go test flags
go test -run '^TestName$' .                # one generator test (root package)
go test -run '^TestName$' ./cli            # one runtime-library test
go test -run TestGeneratedOutputMatchesGolden . -update # rewrite testdata/golden after a template change
go vet ./...                               # the lint CI runs; there is no golangci config
make smoke                                 # build bartolo, init + generate + sync a throwaway CLI, build and run it
make conformance                           # official MCP conformance suite against a generated server
```

Slow suites are behind the `integration` build tag and run only through their Makefile targets (`test-sdk`, `test-sdk-packages`, `test-sdk-rust-ruby`, `test-sdk-consumers`, `test-sdk-compatibility`, `test-terraform`, `test-operator`). Toolchains and what each covers: "Local Development" in `README.md`. Run the one that matches the target you changed; `make verify` covers only Go.

The website is a separate Astro project: `cd website && npm ci && npm run check && npm run build`.

## Architecture

**Generator (root `package main`).** `main.go` defines the `bartolo` commands (`init`, `generate`, `sync`, plus `sdk`, `terraform` and `operator` subcommands) and the CLI/MCP pipeline: `internal/spec` loads the document, `ProcessAPI` builds the intermediate representation (`OpenAPI`, `CommandGroup`, `Operation`, `Param`, `BodyField`, `Waiter`), and the embedded `templates/*.tmpl` render it into the user's project. Supporting root files: `extensions.go` (the `x-bartolo-*` namespace and its legacy `x-cli-*` / `x-mcp-*` aliases), `selection.go` (`commands` include/exclude in `.bartolo.json`), `mcpschema.go` and `mcpconfig.go` (MCP tool schemas), `sdk.go` and `infra.go` (hand-off to the other pipelines).

**Runtime libraries.** `cli/`, `mcpserver/` (and `mcpserver/codemode`), `apikey/`, `oauth/` and `shorthand/` are imported by every generated CLI and MCP server at run time. Their exported API is public: a change here reaches already-generated projects on their next dependency bump, with no regeneration. Keep it backward compatible. Generated commands are thin: flag parsing, output formatting (`-o`, `--jmespath`, tables), auth profiles, HTTP and streaming all live in `cli/`.

**SDK pipeline (`internal/`).** `sdkmodel` turns the OpenAPI document into a language-neutral model; `sdkgen` resolves config and dispatches per language; `gosdk` renders Go; `sdkclient` renders the other languages; `sdkcompat` preserves the public names of the published orq.ai TypeScript and Python SDKs across the migration from Speakeasy. SDK output is self-contained: each renderer embeds its own runtime files and the result does not import this repository.

**Infrastructure pipeline.** `internal/infra` builds resource contracts from explicit operation-to-lifecycle mappings and renders the Terraform provider and the operator from its own embedded templates.

**Project config.** Each generated project carries a `.bartolo.json`; a target is enabled by the presence of its block (`cli`, `mcp`, `sdk`, `terraform`, `operator`). `sync` regenerates from that file.

**Fixtures.** `example-cli/` is the sample project `make smoke` generates from. `testdata/golden/` pins rendered template output, `testdata/orq/` is the checked-in orq.ai schema, `conformance/` holds the MCP conformance fixture and its expected failures, `sdk-tests/` holds the TypeScript and Python consumer and compatibility harness.

## Docs ship with the code

Every code change updates the docs in the same PR. A PR is complete when every doc that describes the changed behaviour matches the new behaviour.

- **New feature**: write new docs for it. Add a guide or section where a user would look for it, and link it from the pages that list features (README, `website/src/docs/overview.md`, the relevant target guide).
- **Changed behaviour** (flag, config key, extension, default, output, generated API): update every place that describes the old behaviour. Search the doc locations below for the flag, key or command name to find them all.
- **No user-visible change** (refactor, test, CI): say "no doc change needed" in the PR description.

| Location | Holds |
| --- | --- |
| `README.md` | Feature overview, quickstart, targets, schema shaping, customization |
| `website/src/docs/` | Public guides on withbartolo.dev, one per target or topic. Authoring rules: `website/README.md` |
| `docs/` | SDK design, implementation details, extended examples |
| `--help` text and `templates/readme.tmpl` | What users of a generated CLI read |

Take examples from real generator output: run the command and paste what it prints.

`CHANGELOG.md` is frozen. Release notes come from the PR title, so describe the change there.

## Releases and PR titles

Releases are automatic on every green `main`. Merges are squashed, so the PR title is the release input: it must be a conventional commit, CI rejects anything else, and `feat:` / `fix:` matched anywhere in the title cut a release. Read "Releasing" in `README.md` before choosing the type.
