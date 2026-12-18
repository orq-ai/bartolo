# Generate a Ruby SDK

Bartolo writes a Ruby gem with Net::HTTP, generated models, runtime validation
and RBS signatures. Generation needs only Bartolo. Use Ruby 3.2 or newer to
run the gem. RBS is optional at runtime.

## Run the sample

From the repository root, install the current checkout and start the
[Shelf server](../website/public/shelf.mjs) with Node.js 20 or newer.

```sh
go install .
node website/public/shelf.mjs
```

In another terminal at the repository root, generate and build the gem.

```sh
bartolo sdk generate website/public/openapi.yaml --language ruby \
  --package shelf-sdk --output sdk/ruby
cd sdk/ruby
gem build shelf-sdk.gemspec
```

Save this as `read.rb`, then run `ruby -Ilib read.rb`.

```ruby
require "shelf-sdk"

client = ShelfSDK::Client.new(timeout_ms: 5_000, retries: 1)
book = client.books.get(id: "42")
puts book.title

input = ShelfSDK::Models::CreateBookRequest.new(title: "Dune")
created = client.books.create(body: input, options: {retries: 0})
puts created.title
```

The output is `The Left Hand of Darkness` followed by `Dune`. In a separate
application, add `gem "shelf-sdk", path: "../sdk/ruby"` to your Gemfile,
adjust the path, and run `bundle install`.

## Configure and extend

In an existing [`.bartolo.json`](sdk-generation.md#configuration), add
`ruby` to `sdk.languages`. A standalone configuration looks like this.

```json
{
  "app_name": "shelf",
  "sdk": {
    "languages": {
      "ruby": {
        "gem": "shelf-sdk",
        "module": "ShelfSDK",
        "client_name": "Client",
        "version": "0.1.0",
        "output": "sdk/ruby"
      }
    }
  }
}
```

- `gem` is an alias for `package` and sets the require path. `module` is a
  single top-level Ruby constant. Pin model names with `type_names`.
- `x-sdk-ruby: { group: [library, books], name: find }` on an operation
  produces `client.library.books.find(...)`. Use `ignore: true` to skip it.
- Run `bartolo generate openapi.yaml` once, then `bartolo sync`. Bartolo
  preserves the gemspec and `lib/shelf-sdk.rb`, and refreshes marked sources
  in `lib/shelf-sdk/generated/` and `sig/shelf-sdk.rbs`. Require your own files
  from the entry point. Keep the gem name as a literal in the gemspec so
  Bartolo can check it without executing Ruby.
- Set author, license, project URL and release metadata before distributing
  the gem. Use `rbs -I sig validate` to check the packaged signatures.

## Use the client

A request body can be a model or a hash. Use symbols for keyword names and
strings for the original JSON names. Omit a key to leave it out or use `nil`
for an explicit null on a nullable field. `model.to_h` restores the wire
keys. `Models::Book.parse(hash)` validates a response outside the transport.
Open response enums accept new members of the same primitive type. Unknown
or ambiguous union alternatives retain their JSON.

Pass `server_url:` to override the OpenAPI server. Use `api_key:` for one
credential or `credentials: {key: -> { token }}` keyed by the security
scheme name. Basic auth accepts the unencoded `user:password`. Schema
credentials are omitted on public operations. Explicit headers are sent
on all matching requests.

Set `headers:`, `timeout_ms:` and `retries:` on the client or pass them in
`options:` per call. `http_factory: ->(uri) { Net::HTTP.new(uri.hostname, uri.port) }`
lets you configure connections. The runtime sets TLS from the URI, applies
the timeout and closes the session. Retries honor `Retry-After` and require a
replayable idempotent request or an idempotency key. Streamed request bodies
and multipart uploads are never retried.

Rescue `ShelfSDK::ValidationError` for validation failures or
`ShelfSDK::TransportError` for timeouts and network errors. An HTTP failure
raises `ShelfSDK::APIError` with `status`, `headers`, up to 64 KiB of `body`
and a decoded `detail` when its schema matches.

## Pages, streams and files

For the [widgets fixture](../internal/sdkmodel/testdata/fixture.yaml),
cursor pages and events are lazy enumerators.

```ruby
client.widgets.list_pages(limit: 2).each do |page|
  puts page.data.map(&:id)
end

client.widgets.events.stream(widget_id: "42").each do |event|
  puts event.data.type
end
```

SSE yields `ServerEvent` objects with `data`, `event`, `id` and `retry_ms`
or the schema’s own frame. JSON Lines yields one decoded item at a time.
Binary downloads yield chunks. Uploads accept binary strings and readable
IO objects. Keep the file open until the enumerator finishes.

See the [consumer](../internal/sdkgen/testdata/consumers/widgets.rb) for
runnable examples. `make test-sdk-rust-ruby` builds, unpacks and loads real
gems against a loopback server. Published naming profiles are specific to
TypeScript and Python.
