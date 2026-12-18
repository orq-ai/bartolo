---
title: "Quickstart"
description: "Build the Shelf CLI and inspect its MCP tools. Then make a real request against a local API or generate a client library."
group: "Start here"
order: 2
---

## Install Bartolo

Use [Go](https://go.dev/dl/) 1.25 or newer. The generator is a Go binary. You only need each target language’s toolchain to build or use its SDK.

```sh
go install github.com/orq-ai/bartolo@latest
bartolo version
```

If the shell cannot find `bartolo`, add `go env GOBIN` to your `PATH`. If that value is empty, Go installs executables in `$(go env GOPATH)/bin`. Use `@v0.29.0` in place of `@latest` to reproduce the CLI and MCP examples. For Rust and Ruby, [check your version](/docs/sdks/#check-your-version).

## Create a project

Start in an empty directory. Download the [Shelf schema](/openapi.yaml), or copy your own file to `openapi.yaml`. These shell commands use the sample throughout.

```sh
mkdir shelf
cd shelf
curl -fsSLo openapi.yaml https://withbartolo.dev/openapi.yaml
bartolo init shelf
bartolo generate openapi.yaml
```

`init` writes [.bartolo.json](/docs/configuration/) and the Go project scaffold in the current directory. With no target flags you get a CLI and MCP server. `generate` reads the schema, writes commands and tools, and records the schema path.

## Build and inspect

```sh
go build -o shelf ./cmd/shelf
./shelf books --help
./shelf mcp list
```

The `books` group contains `create`, `get`, and `list`. The MCP manifest lists `books_create`, `books_get`, and `books_list`, including the input schema for each. These commands work offline once the Go dependencies are installed.

## Make a local request

The OpenAPI file describes an API. To serve it, download the optional [Shelf example server](/shelf.mjs) and run it in a second terminal with Node.js 20 or newer. It binds to `127.0.0.1:8080` and stores changes in memory until you stop the process.

```sh
curl -fsSLo shelf.mjs https://withbartolo.dev/shelf.mjs
node shelf.mjs
```

Back in the project directory, request book 42.

```sh
./shelf books get 42 -o json
```

```json
{
  "id": "42",
  "title": "The Left Hand of Darkness"
}
```

## Generate a client

Add a standalone SDK without changing the saved project targets.

```sh
bartolo sdk generate openapi.yaml --language python --package shelf_sdk
```

Next, call the same endpoint from [Python](/docs/python/), [TypeScript](/docs/typescript/), [Go](/docs/go/), [Rust](/docs/rust/), or [Ruby](/docs/ruby/). For a repeatable multi-language build, [enable the SDK target](/docs/configuration/#enable-targets) in the project file.
