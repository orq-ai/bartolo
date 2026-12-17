# Rust SDK proposal

Bartolo generates [Go](go-sdk.md), [TypeScript and Python](sdk-packages.md) SDKs. The design below describes
a future Rust target. The current CLI rejects a `rust` language block.
The first milestone is a small, compilable crate that exercises the same
[widget schema](../internal/sdkmodel/testdata/fixture.yaml) as Go.

## Public API to try first

Keep construction fallible, services cheap to borrow and requests
asynchronous. A builder makes credentials and the base URL explicit.
Generate a params struct per operation with a constructor for required
arguments and setters for optional values. A request builder holds
per-call overrides until `send()`.

```rust
let client = widgets::Client::builder()
    .base_url(url)
    .bearer_token(token)
    .build()?;

let params = widgets::WidgetsListParams::default().limit(25);
let page = client.widgets().list(params).send().await?;
for widget in page.data {
    println!("{}", widget.id);
}
```

Prototype this against a small async HTTP client using `reqwest`, with
`serde` and `serde_json` for JSON. Accept a preconfigured HTTP client.
Keep request construction separate from sending so tests and custom signing
logic can inspect the final method, URL and body. Never include credentials
or raw request URLs in error displays.

## Reuse the model

1. Build on `internal/sdkmodel` for operation IDs, group paths, parameter
   styles, auth alternatives, body encodings, cursor inference, SSE envelopes
   and schema origins. Keep Rust out of the CLI parser.
2. Select operations once using `sdk.operations`. Apply each language's method
   names, ignores and pinned type names independently. Today the Go name map
   is passed to `sdkmodel.Build`. Either build separately for each set of
   pinned names or move the mapping into the renderers before enabling two
   languages together. Test that changing one has no effect on the other.
3. Add a Rust renderer beside `internal/gosdk`. Resolve collisions after
   converting names to Rust casing and escaping keywords. Preserve wire
   names with Serde attributes. Accept `x-sdk-rust` overrides for ambiguous
   methods and service names.
4. Prepare every selected output before writing. Reject overlapping
   destinations, including aliases. Keep Cargo-specific ownership rules
   separate from Go module checks.

The proposed project config leaves both package identities explicit.

```json
{
  "sdk": {
    "name": "widgets",
    "timeout_ms": 30000,
    "languages": {
      "go": { "module": "example.com/widgets-go", "output": "sdk/go" },
      "rust": { "crate": "widgets-client", "output": "sdk/rust" }
    }
  }
}
```

Create `Cargo.toml` and `src/lib.rs` once. The latter re-exports
`src/generated/mod.rs` and can include a hand-written `mod custom`.
Regenerate only marked files in `src/generated/`. Allow inherent methods
in the same crate and preserve custom modules, feature flags, dependencies
and package metadata. Report missing dependencies in an existing manifest
before writing.

## Model and transport choices

| Feature | Proposed behavior |
| --- | --- |
| Missing and null | Use `T` for required values, `Option<T>` for optional non-null values, and a three-state enum for optional nullable fields. Use a separate required-nullable wrapper to reject an omitted required field during serialization. |
| Recursion | Box recursive relationships of otherwise infinite size. Keep `Vec<T>` and maps unboxed. Recursive aliases need a named wrapper. |
| Enum and union evolution | Preserve unknown enum values and unmatched variants. Prefer explicit discriminators, then required fields. Keep ambiguous input as raw JSON so serialization is lossless. |
| API failures | Return a typed error with status, headers, a bounded body and the declared status-specific error variant. Separate transport and decoding failures. |
| Auth | Choose one complete security alternative, support scheme-specific credential callbacks, and keep public requests anonymous. |
| Retries and cancellation | Retry only replayable, idempotent requests or those with an idempotency key. Honor `Retry-After` and bound the whole operation with a deadline. Dropping the future should stop work. |
| Pagination and streams | Return `Stream<Item = Result<T, Error>>` for pages, SSE and JSON Lines. Follow cursors on demand, stop on repeated cursors, and test early drop. Preserve SSE IDs, event names and terminal markers. |
| Uploads and downloads | Stream multipart files and binary responses. Avoid buffering an upload to make it retryable. |

## Acceptance tests

- Start with `GetWidget`, `ListWidgets` and `CreateWidget`. Exercise public and
  authenticated calls, absent versus null values, pagination, a typed 422,
  and a custom method that still builds after a second generation.
- Compare requests from Rust and Go against the same local HTTP fixtures.
  Cover percent-encoded paths, repeated query keys, retries and per-call
  overrides. Add streaming and multipart fixtures before expanding scope.
- Run `cargo fmt --check`, `cargo check`, `cargo clippy --all-targets -- -D warnings`
  and `cargo test` on a fresh fixture crate. Compile the checked-in orq.ai
  schema to expose naming collisions and measure compile time and memory.
- Verify byte-stable regeneration and compare the generated CLI, MCP server
  and Go module before and after enabling Rust.

Decide the minimum Rust version, TLS backend, optional blocking client and
crate publication workflow after the prototype. Adding a Rust target should
never require Cargo to generate the existing targets.
