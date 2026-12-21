# Generate a Rust SDK

Bartolo writes an async Rust crate from OpenAPI. Cargo is only needed to
build the output. Use a current stable Rust toolchain. The scaffold uses
Rust 2021, Tokio, reqwest with rustls, and Serde.

## Run the sample

From the repository root, build this checkout and start the [Shelf
server](../website/public/shelf.mjs) with Node.js 20 or newer.

```sh
go install .
node website/public/shelf.mjs
```

In a second terminal at the repository root, generate a fresh crate.

```sh
bartolo sdk generate website/public/openapi.yaml --language rust \
  --package shelf-sdk --output sdk/rust
cd sdk/rust
mkdir -p examples
```

Save the following as `examples/read.rs`. The scaffold includes Tokio’s
macros and runtime for examples.

```rust
use shelf_sdk::{BooksGetParams, BooksListParams, Client, Error};
use std::time::Duration;

#[tokio::main]
async fn main() -> Result<(), Error> {
    let client = Client::builder()
        .timeout(Duration::from_secs(5))
        .retries(1)
        .build()?;
    let book = client.books().get(BooksGetParams::new("42")).send().await?;
    println!("{}", book.title);
    let params = BooksListParams::default().limit(2);
    let books = client.books().list(params).send().await?;
    println!("{} books", books.len());
    Ok(())
}
```

Run `cargo run --example read`. The first line is `The Left Hand of Darkness`.
To consume the SDK from another crate, add `shelf-sdk = { path = "../sdk/rust" }`
to its `[dependencies]` and adjust the path to your checkout.

## Configure and extend

For repeated generation, put this block in [`.bartolo.json`](sdk-generation.md#configuration).
Run `bartolo generate openapi.yaml` once, then `bartolo sync` when the schema changes.

```json
{
  "app_name": "shelf",
  "sdk": {
    "languages": {
      "rust": {
        "crate": "shelf-sdk",
        "client_name": "Client",
        "version": "0.1.0",
        "output": "sdk/rust",
        "type_names": { "#/components/schemas/Book": "Book" }
      }
    }
  }
}
```

- `crate` is an alias for `package`. Hyphens in a Cargo name become
  underscores in a Rust import. `--package` overrides the configured name.
- Use `x-sdk-rust: { group: [library, books], name: find }` on an operation
  to expose `client.library().books().find(...)`. Use `ignore: true` to
  leave an operation out of this crate.
- Bartolo creates `Cargo.toml` and `src/lib.rs` once. Keep your own modules
  alongside `src/generated/` and declare them in `src/lib.rs`. You can add
  inherent methods to generated models in this crate. Bartolo checks the
  package name and required dependency names before replacing marked files.
  You own dependency versions, features, package metadata and licensing.

## Use the client

Call `new` with required arguments. Optional values have chainable setters.
`Option<T>` represents an optional non-null value. `Nullable<T>` represents
a required nullable value. For a nullable patch field, choose
`Presence::Missing`, `Presence::Null` or `Presence::Value(value)`.
Serde renames fields back to their wire keys. New response enum values and
unrecognized or ambiguous union variants retain the JSON in `Unknown`.

Set `.base_url(...)` to override the first OpenAPI server. Use `.api_key(...)`
for a single scheme, or `.credential("schemeName", value)` and
`.credential_fn("schemeName", || token())` for named credentials. Basic auth
takes the unencoded `user:password`. A public operation skips schema auth.
Explicit client and per-call headers apply even to public operations.

Use `.http_client(...)` to inject a reqwest client. The default transport
disables redirects. Configure your own redirect policy when supplying a
client. Use `.header(...)`, `.timeout(...)` and `.retries(...)` on a request to
override defaults. `.build()?` returns a reqwest request without sending it.
Avoid logging its URL or headers. `.send().await` applies the retry policy
within one timeout budget. Only replayable idempotent requests and those
with an `Idempotency-Key` qualify.

Match `Error::Api(error)` for a non-success response. Inspect `error.status`,
`headers`, up to 64 KiB of `body` and `detail: Option<ApiErrorBody>`. Other
variants distinguish validation, decoding, timeouts and transport errors.

## Pages, streams and files

For an inferred cursor operation, the generated `*_pages` method returns
a lazy stream. With the [widgets fixture](../internal/sdkmodel/testdata/fixture.yaml),
the following loop requests one page at a time.

```rust
use futures_util::StreamExt;
use widgets_sdk::WidgetsListParams;

let mut pages = client.widgets().list_pages(WidgetsListParams::default().limit(2));
while let Some(page) = pages.next().await {
    for widget in page?.data {
        println!("{}", widget.id);
    }
}
```

SSE and JSON Lines methods return a stream after `.send().await?`. SSE
items expose `data`, `event`, `id` and `retry_ms` unless the schema models the
whole frame. Drop the stream to stop reading. Binary downloads support
`.send().await?` for chunks and `.bytes().await?` for a buffered result.
For a streaming multipart field, set its byte vector to `Vec::new()` and
override the wire field with `.part("file", part)` using a reqwest multipart
part. Streaming uploads are never replayed.

See the [consumer](../internal/sdkgen/testdata/consumers/widgets.rs) for
executable examples. Run `make test-sdk-rust-ruby` from the repository root
with Rust, rustfmt, Clippy, Ruby and RBS installed. This target generates
new clients. Published naming profiles are specific to TypeScript and Python.
