---
title: "Bartolo documentation"
description: "Generate a CLI, MCP server, SDKs, Terraform provider or Kubernetes operator from OpenAPI. Choose what to ship and keep the code in your own repository."
group: "Start here"
order: 1
label: "Overview"
---

## Pick a starting point

The [quickstart](/docs/quickstart/) walks through a small bookstore API named Shelf. It takes you from an OpenAPI file to a compiled CLI and a list of tools. You can try it without credentials.

| I want to… | Start here |
| --- | --- |
| Give people terminal commands | [Build a Go CLI](/docs/cli/) |
| Let an agent call my API | [Generate an MCP server](/docs/mcp/) |
| Publish a client library | [Choose an SDK language](/docs/sdks/) |
| Add a method to all SDKs | [Extend the API for SDKs](/docs/custom-code/#extend-sdks) |
| Manage resources in a plan | [Build a Terraform or OpenTofu provider](/docs/terraform/) |
| Reconcile resources from a cluster | [Generate a Kubernetes operator](/docs/operator/) |
| Model several valid payload shapes | [Unions and discriminators](/docs/unions/) |
| Generate several outputs together | [Configure a project](/docs/configuration/) |
| Keep existing customer code working | [Migrate an SDK](/docs/migration/) |

## Understand the inputs

**OpenAPI defines your API.** Supply a local YAML or JSON file with paths, operations, parameters, security schemes, and responses. Bartolo supports OpenAPI 3.0 and common 3.1 schema shapes. Give each operation a stable, unique `operationId` and describe your responses with schemas so clients can return useful types.

**[.bartolo.json](/docs/configuration/) defines the project.** This file records which surfaces you want, their names, and where to write them. One spec can drive a public SDK and a smaller CLI. Use [filters](/docs/filtering/) to make those selections explicit.

**[Extensions](/docs/extensions/) adjust individual operations.** Use them to group related commands, set a public method name, or keep an operation out of the tools an agent sees.

## Regenerate safely

Run `bartolo init` once in a new directory. Run `bartolo generate openapi.yaml` to read the schema and write code. Use [`bartolo sync`](/docs/sync/) when you want to refresh the scaffold and regenerate using the saved path.

Keep handwritten work in [custom files](/docs/custom-code/). Review the generated diff, build each output, and publish with your own release process.
