---
title: "Generate a CLI"
description: "Turn operations into grouped commands, parameters into flags, and path variables into positional arguments."
group: "Generators"
order: 10
label: "CLI"
---

## Create the CLI

In a fresh directory with [openapi.yaml](/openapi.yaml), choose `cli` to build just the command-line interface. If you already followed the [quickstart](/docs/quickstart/), the CLI is ready.

```sh
bartolo init shelf --targets cli --module-path example.com/shelf
bartolo generate openapi.yaml
go build -o shelf ./cmd/shelf
./shelf --help
```

Set `--module-path` to the Go import path for your project. Omit `--targets cli` to include an MCP server in the same binary.

## Run a command

Start the [local example server](/docs/quickstart/#make-a-local-request). In Shelf, the tag `Books` creates the group `books`. The `id` in `GET /books/{id}` becomes a positional argument. The `limit` query parameter on `GET /books` becomes a flag.

```sh
./shelf books get 42
./shelf books list --limit 5 -o json
./shelf books create --title "Piranesi"
```

Use `./shelf books create --help` to see supported fields. For nested request bodies, pipe JSON to stdin or use a file.

```sh
printf '%s' '{"title":"Invisible Cities"}' | ./shelf books create
```

## Control output

Use `-o table` for rows or `-o json`, `-o yaml`, and `-o toon` for serialized data. The project’s `serialization_format` controls the default when the CLI serializes output. To return a single value without JSON quotes, combine `--jmespath` and `--raw`.

```sh
./shelf books get 42 -o json --jmespath title --raw
```

For endpoints that serve files, use `--output-file` when the command offers it. For event streams the CLI prints server-sent events as they arrive. Check the generated help for the flags supported by each operation.

## Set the server and credentials

```sh
./shelf doctor
./shelf books get 42 --server http://127.0.0.1:8080
```

Shelf needs no credentials. For an authenticated API, define the security schemes and requirements in OpenAPI. The generated `doctor` command and project README describe the expected variables. Set `api_key_env_var` in [.bartolo.json](/docs/configuration/#project-fields) to choose the variable name. Keep the actual credential outside the file.

## Customize the interface

Use [OpenAPI extensions](/docs/extensions/) for names, aliases, help sections, beta labels, and table columns. Use [command selection](/docs/filtering/) to limit the interface without changing the source schema. Add handwritten commands in [cli/custom](/docs/custom-code/).
