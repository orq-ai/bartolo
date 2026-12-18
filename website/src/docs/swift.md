---
title: "Swift SDK"
description: "Build a Swift package with Codable models, async URLSession requests, and typed streams."
group: "SDK guides"
order: 30
label: "Swift"
---

## Build a Swift package

Start with [openapi.yaml](/openapi.yaml), [Bartolo v0.31.0 or newer](/docs/sdks/#check-your-version), and Swift 5.9 or newer. The example uses Swift Package Manager on macOS 12 or later. The library also declares iOS 15, tvOS 15, and watchOS 8 as minimum deployment targets.

```sh
bartolo sdk generate openapi.yaml --language swift \
  --package shelf-sdk --namespace ShelfSdk
swift build --package-path sdk/swift
```

In Xcode, add `sdk/swift` as a local package and select the `ShelfSdk` product. The package name and import name are independent. `--namespace` sets both the module and product.

## Run a command-line example

Start the [local API](/docs/quickstart/#make-a-local-request) in another terminal. Beside `sdk/`, create the directory `Reader/Sources/App`. Save the following manifest as `Reader/Package.swift`.

```swift
// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "Reader",
    platforms: [.macOS(.v12)],
    dependencies: [.package(name: "shelf", path: "../sdk/swift")],
    targets: [.executableTarget(
        name: "App",
        dependencies: [.product(name: "ShelfSdk", package: "shelf")]
    )]
)
```

Save the client code as `Reader/Sources/App/main.swift`.

```swift
import ShelfSdk

let client = Client(timeoutMs: 5000)
let book = try await client.books.get(id: "42")
print(book.title)

let created = try await client.books.create(body: CreateBookRequest(title: "Dune"))
print(created.id)
for item in try await client.books.list(limit: 2) {
    print(item.title)
}
```

Run `swift run --package-path Reader App`. The first line is `The Left Hand of Darkness`.

## Handle responses and errors

Requests are `async throws`. Use `for try await` for pages and streaming methods. Catch `APIError` to inspect `status`, `headers`, `body`, and `detail`. A `ValidationError` reports a schema mismatch.

[Unions](/docs/unions/) become enums with associated values. Pattern-match a known case such as `.dog(let dog)` and retain `.unknown(let json)` when the server adds a branch. Models and enums conform to `Codable`.

## Configure and ship

Set `serverURL`, `apiKey`, named credentials, headers, retries, or a `URLSessionConfiguration` when you create the client. Use `RequestOptions` for per-call overrides.

For repeated builds, configure `sdk.languages.swift` in [the project file](/docs/configuration/#sdk-options). Put extensions in separate files. Keep the `schema.json` resource in the SwiftPM target and bundle it with the module. Bartolo preserves a compatible `Package.swift` on later runs.
