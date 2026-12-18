---
title: "Ruby SDK"
description: "Generate a Ruby gem with keyword arguments, validated models, RBS signatures, and a Net::HTTP client."
group: "SDK guides"
order: 24
label: "Ruby"
---

## Generate a gem

[Check your Bartolo version](/docs/sdks/#check-your-version) and start in the directory containing [openapi.yaml](/openapi.yaml). Use Ruby 3.2 or newer to run the client.

```sh
bartolo sdk generate openapi.yaml --language ruby \
  --package shelf-sdk
cd sdk/ruby
```

The gem name is `shelf-sdk` and its default module is `ShelfSDK`. In the [project file](/docs/configuration/#sdk-options), use `sdk.languages.ruby.gem` and `sdk.languages.ruby.module` to set them independently.

## Fetch a book

With the [local API](/docs/quickstart/#make-a-local-request) running, save this as `read.rb`.

```ruby
require "shelf-sdk"

client = ShelfSDK::Client.new(timeout_ms: 5_000)
book = client.books.get(id: "42")
puts book.title
```

Run `ruby -Ilib read.rb`. It prints `The Left Hand of Darkness`. The result is a `ShelfSDK::Models::Book`. Use `book.to_h` to get a hash with the API’s original keys.

## Create and list books

Append these calls to `read.rb` and run it again. The local server keeps new books until it stops.

```ruby
input = ShelfSDK::Models::CreateBookRequest.new(title: "Dune")
created = client.books.create(body: input)
puts created.title

books = client.books.list(limit: 2, options: {retries: 0})
puts books.map(&:title)
```

You can also pass a hash as `body:`. Use symbol keys for SDK field names and string keys for the original JSON names. Omit a keyword to leave a field out. Pass `nil` to send an explicit null when the schema allows it.

## Tune the transport

Configure `server_url`, `api_key`, `headers`, `timeout_ms`, or `retries` when creating the client. Pass `credentials` keyed by OpenAPI security scheme for multiple keys. Values can be strings or callbacks. Supply `http_factory` to customize the Net::HTTP instance for each connection.

Rescue `ShelfSDK::ValidationError` for invalid input or responses, `ShelfSDK::TransportError` for network failures, and `ShelfSDK::APIError` for HTTP failures. An API error includes `status`, `headers`, the first 64 KiB of the body, and any decoded `detail`.

## Build and extend the gem

```sh
gem build shelf-sdk.gemspec
```

The gem includes [RBS](https://github.com/ruby/rbs) signatures in `sig/` for editors and type checkers. With RBS installed, run `rbs -I sig validate`. The SDK runs without RBS.

Keep custom code in separate files and load it from `lib/shelf-sdk.rb`. Bartolo preserves that file and the gemspec when you regenerate. See the [Ruby guide on GitHub](https://github.com/orq-ai/bartolo/blob/main/docs/ruby-sdk.md) for pagination and streaming.
