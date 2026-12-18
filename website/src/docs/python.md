---
title: "Python SDK"
description: "Generate a Python package with Pydantic models, an HTTPX transport, and synchronous and asynchronous methods."
group: "SDK guides"
order: 22
label: "Python"
---

## Install the package

Start in the directory containing [openapi.yaml](/openapi.yaml). Use Python 3.10 or newer. The example uses a virtual environment on macOS or Linux.

```sh
bartolo sdk generate openapi.yaml --language python \
  --package shelf_sdk
python3 -m venv .venv
source .venv/bin/activate
python -m pip install ./sdk/python
```

The Python import is `shelf_sdk`. Use `sdk.languages.python.distribution` in the [project file](/docs/configuration/#sdk-options) to set the distribution name separately from the import.

## Fetch a book

With the [local API](/docs/quickstart/#make-a-local-request) running, save this as `read.py` and run `python read.py`.

```python
from shelf_sdk import Client

with Client(timeout_ms=5000) as client:
    book = client.books.get(id="42")
    print(book.title)
```

Methods take keyword arguments. The returned `Book` is a Pydantic model. Use `book.model_dump(by_alias=True)` to serialize it with the original field names.

## Make an async call

Use the async context manager and the `_async` method in an event loop.

```python
import asyncio
from shelf_sdk import Client

async def main():
    async with Client() as client:
        book = await client.books.get_async(id="42")
        print(book.title)

asyncio.run(main())
```

Both examples print `The Left Hand of Darkness`. A context manager closes the transports that the SDK owns. If you supply an HTTPX `client` or `async_client`, close it yourself.

## Tune the transport

Use `server_url` to change the server. Pass `api_key` as a value or callback for a single credential, or use `credentials` keyed by OpenAPI security scheme for several schemes. Set `timeout_ms` and `retries` at construction or use a `RequestOptions` object per call.

Catch `shelf_sdk.APIError` to inspect `status_code`, `response`, `headers`, and `body`.

## Build a wheel

```sh
python -m pip wheel --no-deps --wheel-dir dist ./sdk/python
```

Install the wheel in a separate environment to check that the imports and package data you rely on are present. For existing packages, follow the [migration guide](/docs/migration/).
