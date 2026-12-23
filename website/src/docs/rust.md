---
title: "Rust SDK"
description: "Build an async Rust crate with Serde models, request builders, and a reqwest transport."
group: "SDK guides"
order: 23
label: "Rust"
---

## Generate a crate

[Check your Bartolo version](/docs/sdks/#check-your-version) and start in the directory containing [openapi.yaml](/openapi.yaml). Use stable Rust with Cargo to build the crate.

```sh
bartolo sdk generate openapi.yaml --language rust \
  --package shelf-sdk
cd sdk/rust
cargo check
mkdir -p examples
```

Cargo names the package `shelf-sdk`. Rust code imports it as `shelf_sdk`. To keep the name in your project file, set [`sdk.languages.rust.crate`](/docs/configuration/#sdk-options).

## Fetch a book

With the [local API](/docs/quickstart/#make-a-local-request) running, save this as `examples/read.rs`.

```rust
use shelf_sdk::{BooksGetParams, Client, Error};

#[tokio::main]
async fn main() -> Result<(), Error> {
    let client = Client::builder().build()?;
    let book = client.books().get(BooksGetParams::new("42")).send().await?;
    println!("{}", book.title);
    Ok(())
}
```

Run `cargo run --example read`. It prints `The Left Hand of Darkness`. The scaffold includes Tokio for examples. In a separate app, add the crate as a path dependency and use your app’s Tokio runtime.

## Build a request

Pass required fields to `new`. For an operation with only optional arguments, start with `default()` and chain setters. Inside the same async function, you can inspect a request before sending it.

```rust
use shelf_sdk::BooksListParams;
use std::time::Duration;

let request = client.books()
    .list(BooksListParams::default().limit(2))
    .timeout(Duration::from_secs(5))
    .retries(1);
let books = request.send().await?;
println!("{} books", books.len());
```

Use `.build()?` in place of `.send().await?` to get a `reqwest::Request` for inspection or signing. It may contain credentials. Optional nullable fields use `Presence::Missing`, `Presence::Null`, and `Presence::Value(value)` to preserve all three states.

## Tune the transport

Set `base_url`, `api_key`, `timeout`, or `retries` on `Client::builder()`. Use `credential` or `credential_fn` with OpenAPI security scheme names for multi-key authentication. To reuse a connection pool, pass your own client with `http_client`.

Match `Error::Api(error)` to inspect `status`, `headers`, the first 64 KiB of the response body, and any typed `detail`. Validation, timeout, transport, and decode errors have separate variants.

## Extend the crate

Keep custom modules in `src/` beside `generated/`. Declare them from `src/lib.rs`. Bartolo creates `Cargo.toml` and `src/lib.rs` once. It checks dependency names on later runs and keeps your changes. See the [Rust guide on GitHub](https://github.com/orq-ai/bartolo/blob/main/docs/rust-sdk.md) for streams, pagination, and uploads.
