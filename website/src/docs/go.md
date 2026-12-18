---
title: "Go SDK"
description: "Generate a standalone Go module with typed request parameters, models, and context-aware methods."
group: "SDK guides"
order: 20
label: "Go"
---

## Generate the module

Use [openapi.yaml](/openapi.yaml). Set `--module` to the import path future callers should use. Set `--package` to the Go identifier.

```sh
bartolo sdk generate openapi.yaml --language go \
  --module example.com/shelf-go --package shelf
cd sdk/go
go build ./...
```

The module contains `client.gen.go`, `models.gen.go`, and transport helpers. For local development, create an example inside this module so the import resolves without publishing it.

## Fetch a book

From `sdk/go` run `mkdir -p cmd/read`. Save this as `cmd/read/main.go`.

```go
package main

import (
    "context"
    "fmt"
    "log"
    "time"

    shelf "example.com/shelf-go"
)

func main() {
    client, err := shelf.New(shelf.WithTimeout(5 * time.Second))
    if err != nil {
        log.Fatal(err)
    }
    book, err := client.Books.Get(
        context.Background(), shelf.BooksGetParams{ID: "42"},
    )
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(book.Title)
}
```

Start the [local API](/docs/quickstart/#make-a-local-request) in another terminal. Then run the program.

```sh
go run ./cmd/read
```

You should see `The Left Hand of Darkness`. Reuse the client between calls. Use a request context with a deadline to cancel work.

## Configure requests

Pass options to `New` for client defaults or to one method to change only that call. For example, `shelf.WithRetries(0)` disables retries. `WithBaseURL` changes the API origin, and `WithHTTPClient` supplies your own HTTP client. For authentication, match `WithBearerToken`, `WithAPIKey`, or `WithBasicAuth` to a scheme declared in the schema.

For optional values, `shelf.Ptr(false)` explicitly sends false. For nullable fields, `shelf.Some(value)` and `shelf.Null[T]()` distinguish a value from a JSON null. Leave the field unset to omit it.

## Handle responses

Use `errors.As(err, &apiErr)` with `var apiErr *shelf.APIError` to inspect HTTP failures. Read `StatusCode`, `Header`, and `Value` for the status, response headers, and declared error model.

For recognized cursor pagination, a generated `Pages` iterator fetches pages on demand. Streaming responses expose a reader or iterator according to the response schema. See the [Go SDK guide on GitHub](https://github.com/orq-ai/bartolo/blob/main/docs/go-sdk.md) for examples of streaming, uploads, and hooks.
