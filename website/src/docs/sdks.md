---
title: "Generate SDKs"
description: "Build a single client library or generate several packages from the same OpenAPI file. Each package includes models, validation, and an HTTP client."
group: "Generators"
order: 12
label: "Client SDKs"
---

## Check your version

Run `bartolo sdk generate --help` to see which targets your binary supports. [Bartolo v0.32.0](https://github.com/orq-ai/bartolo/releases/tag/v0.32.0) includes all 13 SDK targets and the [union handling](/docs/unions/) used in these guides.

```sh
go install github.com/orq-ai/bartolo@v0.32.0
bartolo version
```

## Generate one package

Start in a directory with the [Shelf schema](/openapi.yaml). Choose a target below and pass its ID to `--language`. This command builds only the PHP client and leaves your saved project settings alone.

```sh
bartolo sdk generate openapi.yaml --language php --package shelf/shelf-sdk
```

| Guide | Target ID | Generated package |
| --- | --- | --- |
| [Go](/docs/go/) | `go` | Go module with typed parameters and context-aware requests |
| [TypeScript](/docs/typescript/) | `typescript` | npm package with Fetch, validation and declarations |
| [Python](/docs/python/) | `python` | Pydantic models and sync and async HTTPX clients |
| [Rust](/docs/rust/) | `rust` | Cargo crate with Serde models and async reqwest calls |
| [Ruby](/docs/ruby/) | `ruby` | Gem with Net::HTTP, keyword arguments and RBS signatures |
| [PHP](/docs/php/) | `php` | Composer library with readonly models and cURL |
| [Java](/docs/java/) | `java` | Maven project with Java 17 records and HttpClient |
| [Kotlin](/docs/kotlin/) | `kotlin` | Maven project with data classes and suspend functions for the JVM |
| [C#](/docs/csharp/) | `csharp` | .NET Standard 2.1 library that builds into a NuGet package |
| [Unity](/docs/unity/) | `unity` | Unity Package Manager package with a C# runtime assembly |
| [Swift](/docs/swift/) | `swift` | Swift package with Codable models and async URLSession requests |
| [Dart](/docs/dart/) | `dart` | Pub package with typed models, Futures and Streams |
| [Elixir](/docs/elixir/) | `elixir` | Mix library with structs, typespecs, Req and lazy streams |

The default output is `sdk/<target ID>`. Use `--output` to select another directory. Give each package its own directory. With no `--language`, Bartolo uses the project's configured SDKs, or Go by default.

## Generate several targets

Run this once in a new directory containing your schema. Install each target’s toolchain only when you want to build or run that package.

```sh
bartolo init shelf --sdk-languages go,typescript,python,rust,ruby,php,java,kotlin,csharp,unity,swift,dart,elixir
bartolo generate openapi.yaml
```

When you omit `--targets`, this creates an SDK-only project. To add the CLI and MCP server, pass `--targets cli,mcp,sdk` during initialization. In an existing project, edit the [SDK settings](/docs/configuration/#sdk-options) and run `bartolo sync`.

Java and Kotlin have separate Maven coordinates by default. Choose `csharp` for a .NET application or `unity` for a Unity project. Both generate C# with the same method names.

## Add your own methods

For a shared API call, supply an [SDK-only fragment](/docs/custom-code/#extend-sdks). Bartolo generates the method, request and response types, validation and transport for each selected language. For application logic that combines several calls, keep the code in a separate method, wrapper or extension in your package.

The [Terraform provider](/docs/terraform/) and [Kubernetes operator](/docs/operator/) use explicit resource mappings. Enable them as top-level targets.

## Inspect the model

```sh
bartolo sdk model openapi.yaml
```

Look for operation IDs and type origins before overriding a generated name. For example, `#/components/schemas/Book` identifies the book model. Use `type_names` to rename it per target or [SDK annotations](/docs/extensions/#sdk-names) to change a service, method, or field name.

For `oneOf` and `anyOf`, inspect the alternatives and which discriminator values select them. The [union guide](/docs/unions/) shows how to test the wire format and handle new server-side variants.

## Review a schema change

```sh
bartolo sdk diff release.yaml next.yaml --fail-on-breaking
```

The flag makes a breaking change return a nonzero exit code for CI. Compile a consumer against the new package. When replacing an existing TypeScript or Python generator, [capture the published naming contract](/docs/migration/) before regenerating.
