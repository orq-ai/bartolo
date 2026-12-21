# PHP, Java, Kotlin, C#, Unity, Swift, Dart and Elixir SDKs

Each target consumes the same OpenAPI model. Bartolo writes the public
types, operation signatures, validation rules and HTTP implementation
into each standalone package. Building a client needs only its toolchain
and declared dependencies. Consumers never need to install Bartolo.

## Choose a package

Use `bartolo sdk generate <spec> --language <id>` for a standalone SDK.
Use `bartolo init` once for a project that owns multiple packages. From
the root of this checkout, try the [Shelf API](../website/public/openapi.yaml)
in a clean directory.

```sh
go install .
mkdir shelf-example
cd shelf-example
cp ../website/public/openapi.yaml .
bartolo init shelf --sdk-languages php,java,kotlin,csharp,unity,swift,dart,elixir
bartolo generate openapi.yaml
```

Run `node website/public/shelf.mjs` from the repository root in another
terminal. The following guides use this local server. Their links include
a complete consumer and the build steps for that platform.

| Guide | Target | Default package for `shelf` | Default namespace | Output |
| --- | --- | --- | --- | --- |
| [PHP](https://withbartolo.dev/docs/php/) | `php` | `shelf/shelf-sdk` | `ShelfSdk` | Composer classmap under `src/` |
| [Java](https://withbartolo.dev/docs/java/) | `java` | `shelf-sdk` | `shelf.sdk` | Java 17 records and services in a Maven project |
| [Kotlin](https://withbartolo.dev/docs/kotlin/) | `kotlin` | `shelf-sdk-kotlin` | `shelf.sdk.kotlin` | Kotlin/JVM data classes, suspend methods and a JVM runtime |
| [C#](https://withbartolo.dev/docs/csharp/) | `csharp` | `shelf-sdk` | `ShelfSdk` | `Sdk.csproj` and `Generated/*.cs` for NuGet |
| [Unity](https://withbartolo.dev/docs/unity/) | `unity` | `com.shelf.sdk` | `ShelfSdk` | UPM package, runtime assembly and stable `.meta` files |
| [Swift](https://withbartolo.dev/docs/swift/) | `swift` | `shelf-sdk` | `ShelfSdk` | SwiftPM library with a bundled schema resource |
| [Dart](https://withbartolo.dev/docs/dart/) | `dart` | `shelf_sdk` | Package name | Pub library with `package:http` |
| [Elixir](https://withbartolo.dev/docs/elixir/) | `elixir` | `shelf_sdk` | `ShelfSdk` | Mix library with Req and Jason |

Each target defaults to `sdk/<id>`. Use a separate directory for each.
For a project with an existing `.bartolo.json`, edit `sdk.languages`
and run `bartolo sync`. For example, a project can use a vendor name
different from its import name and expose just two operations.

```json
{
  "app_name": "shelf",
  "last_spec_path": "openapi.yaml",
  "sdk": {
    "timeout_ms": 15000,
    "retries": 1,
    "operations": ["getBook", "listBooks"],
    "languages": {
      "php": {
        "package": "example/shelf",
        "namespace": "Example\\Shelf",
        "client_name": "Library"
      },
      "java": { "package": "shelf-api", "namespace": "dev.example.shelf" },
      "kotlin": { "package": "shelf-api-kotlin", "namespace": "dev.example.shelf.kotlin" },
      "csharp": {
        "package": "Example.Shelf",
        "namespace": "Example.Shelf",
        "type_names": { "#/components/schemas/Book": "BookRecord" }
      },
      "unity": { "package": "com.example.shelf", "namespace": "Example.Shelf" },
      "swift": { "package": "shelf", "namespace": "ShelfKit", "retries": 0 },
      "dart": { "package": "shelf_api" },
      "elixir": { "package": "shelf_api", "namespace": "Example.Shelf" }
    }
  }
}
```

Use `--package`, `--namespace`, `--client-name` and `--output` with one
selected language for a one-off override. Omit `--namespace` for Dart. The project file stays unchanged.
Pin the SDK name of a type using the origin printed by `bartolo sdk model`.
A target-specific operation extension such as `x-sdk-swift: { name: find }`
wins over the shared `x-sdk-name`. Use `group` for nested services and
`ignore: true` to omit one operation from a particular target.

## Packaging and customization

- **PHP** requires Composer and PHP 8.2+ with cURL. Run `composer install`
  from `sdk/php`. Configure the client with named arguments. Optional
  arguments default to `Missing::Value`, distinct from an explicit null.
- **Java and Kotlin** use separate Maven artifacts and namespaces. The group
  ID is the namespace. Each embeds the shared Java HTTP runtime, Jackson
  dependency and schema resource. Build either with `mvn package`. Use
  `ClientOptions` for credentials, headers, timeouts and an optional JDK
  HTTP client. Kotlin dispatches interruptible HTTP work to `Dispatchers.IO`.
  This is a JVM target and depends on JDK 17 APIs.
- **C#** uses `dotnet pack sdk/csharp/Sdk.csproj`. Write partial classes
  outside `Generated/`. An injected `HttpClient` remains caller-owned.
- **Unity** uses the same C# API and packages it for Unity 2022.3+ with
  Unity's Newtonsoft.Json dependency. Add `sdk/unity/package.json` through
  Package Manager. Use just one of the C# and Unity clients in a given
  application. Review [managed stripping and device checks](https://withbartolo.dev/docs/unity/#prepare-a-player-build)
  for IL2CPP. The transport requires `HttpClient`. WebGL is unsupported.
- **Swift** uses `swift build --package-path sdk/swift`. Add separate Swift
  extensions and pass a URLSession configuration to the client. Keep
  `schema.json` in the target resources. The generated package requires
  Swift 5.9+ and declares macOS 12, iOS 15, tvOS 15 and watchOS 8.

- **Dart** uses `dart pub get` and `dart analyze` from the package root.
  Keep extensions in separate files and export them from `lib/<package>.dart`.
  Clients accept an injected `http.Client`, credential callback, per-call
  timeout and abort signal. Unions have sealed variants.
- **Elixir** uses `mix deps.get` and `mix compile --warnings-as-errors`.
  Keep helpers in `lib/<package>.ex` or their own modules. Requests return
  result tuples. Enumerate streams on the process that initiated the call.
  Unions have a `variant` atom and typed `value`.

The initial package version is `0.1.0` unless `version` is configured.
Later changes to package metadata and dependencies belong in your manifest.
Bartolo checks the literal package identity and preserves compatible
manifests. Unity also keeps editor-assigned GUIDs. A file without the
generated header blocks a conflicting write before any SDK source files
are replaced. Use a clean staging directory when renaming a class, changing
a namespace or building a release. Regeneration leaves unrelated files in place.

## Union behavior

All 13 SDK targets exercise [the same fixture](../internal/sdkgen/testdata/unions.yaml)
and [HTTP contract](../internal/sdkgen/packages_integration_test.go).
Each consumer sends a dog, decodes a cat returned under a second tag, and
receives a future tag that it must keep as raw data. The test also covers
an implicit component tag, inferred constants, a provider-prefixed pattern,
a structural object union, an array containing a string, integer and
boolean, and two patterns for the same scalar type. The response includes
both known and unknown tags inside a recursive array of pets.
See the [usage table](https://withbartolo.dev/docs/unions/) and
[consumer sources](../internal/sdkgen/testdata/consumers).

An explicit discriminator mapping is checked before a pattern. Model and
field renames keep the original wire keys. The discriminator belongs to
the union, so one component can participate in several mappings. For
untagged alternatives, prefer mutually exclusive required properties or
literal values. When shapes overlap, SDKs differ in their use of structural
matching, raw JSON and ambiguity errors. A native SDK is not a general
JSON Schema validator. Go's JSON codec and Pydantic's native union matching
in particular do not enforce every exclusive match. Compatibility profiles
for TypeScript and Python retain the original published branch set.
The Go client uses native scalar types and does not check scalar patterns.
Recursion through fields, arrays and maps is supported. A direct cycle
of union alternatives would decode the same bytes indefinitely, so
Bartolo reports the offending schema location before writing SDK files.

## Run the consumers

Use `make test-sdk-consumers SDK_LANGUAGES=java` for one target or
`make test-sdk-consumers 'SDK_LANGUAGES=csharp|unity'` for a subset.
Omit `SDK_LANGUAGES` to run the eight suites together. CI runs them as separate
jobs. Install PHP 8.2+ with cURL and Composer 2, JDK 17 with Maven 3.9+,
the .NET 10 SDK for the test applications, Swift 5.9+, Dart, and Elixir with Hex and Rebar as needed.

Each job compiles or loads a package, runs the Shelf sample with its
[extra operation](../website/public/extra.yaml), exercises
loopback HTTP requests and builds the checksum-pinned Orq preview from
[releases.json](../sdk-tests/releases.json). Unity tests download and verify
the actual UPM Newtonsoft.Json assembly and compile the generated sources
under .NET Standard 2.1 and C# 9. They run a .NET consumer. Test the Unity
Editor and target players separately before releasing a game.

The other targets run the shared union contract with
`make test-sdk-packages` (TypeScript and Python) and
`make test-sdk-rust-ruby` (Go, Rust and Ruby). The stable and preview
compatibility jobs also generate native TypeScript and Python packages
and verify the published naming profiles.
