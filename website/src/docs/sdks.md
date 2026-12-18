---
title: "Generate SDKs"
description: "Generate Go, TypeScript, Python, Rust, and Ruby clients on their own or alongside your CLI and MCP server."
group: "Generators"
order: 12
label: "Client SDKs"
---

## Check your version

Rust and Ruby require [Bartolo v0.30.0](https://github.com/orq-ai/bartolo/releases/tag/v0.30.0) or newer. Run `bartolo sdk generate --help` to see which languages your binary supports. If Rust or Ruby is missing, install the first release that includes both.

```sh
go install github.com/orq-ai/bartolo@v0.30.0
bartolo version
```

## Generate one package

Start in a directory with the [Shelf schema](/openapi.yaml). Choose one of these independent commands. `bartolo sdk generate` writes just the selected SDK without setting up a CLI project.

```sh
bartolo sdk generate openapi.yaml --language go \
  --module example.com/shelf-go --package shelf

bartolo sdk generate openapi.yaml --language typescript \
  --package shelf-sdk

bartolo sdk generate openapi.yaml --language python \
  --package shelf_sdk

bartolo sdk generate openapi.yaml --language rust \
  --package shelf-sdk

bartolo sdk generate openapi.yaml --language ruby \
  --package shelf-sdk
```

| Guide | Output | Client |
| --- | --- | --- |
| [Go](/docs/go/) | `sdk/go` | Typed parameters, contexts, and a standard HTTP transport |
| [TypeScript](/docs/typescript/) | `sdk/typescript` | Fetch, typed models, runtime validation, and declarations |
| [Python](/docs/python/) | `sdk/python` | Pydantic models and HTTPX clients for sync and async calls |
| [Rust](/docs/rust/) | `sdk/rust` | Async reqwest client, Serde types, and fallible streams |
| [Ruby](/docs/ruby/) | `sdk/ruby` | Net::HTTP client, keyword arguments, models, and RBS signatures |

Pass `--output` to select another directory. Use one directory per language. With no `--language`, Bartolo uses the project’s configured SDK languages, or Go by default.

## Generate several targets

For a repeatable SDK-only project, run this once in a new directory containing your schema.

```sh
bartolo init shelf --sdk-languages go,typescript,python,rust,ruby
bartolo generate openapi.yaml
```

`--sdk-languages` implies an SDK-only build when you omit `--targets`. To add the CLI and MCP server to a new project, pass `--targets cli,mcp,sdk` as well. In an existing project, edit the [SDK settings](/docs/configuration/#sdk-options) and run `bartolo sync`.

## Inspect the model

```sh
bartolo sdk model openapi.yaml
```

Look for operation IDs and type origins before overriding a generated name. For example, `#/components/schemas/Book` identifies the book model. Use `type_names` to rename it per language. Use [SDK annotations](/docs/extensions/#sdk-names) to change a service, method, or field name.

## Review a schema change

```sh
bartolo sdk diff release.yaml next.yaml --fail-on-breaking
```

The flag makes a breaking change return a nonzero exit code for CI. Inspect the reported changes and compile a consumer against the new package. When replacing a supported TypeScript or Python generator, [capture the published naming contract](/docs/migration/) before regenerating.
