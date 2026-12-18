---
title: "TypeScript SDK"
description: "Build a typed npm package that uses Fetch. The generated client includes request encoding, response validation, and model exports."
group: "SDK guides"
order: 21
label: "TypeScript"
---

## Build the package

Start with the [Shelf schema](/openapi.yaml), Node.js 20 or newer, and npm. Set the import name with `--package`.

```sh
bartolo sdk generate openapi.yaml --language typescript \
  --package shelf-sdk
cd sdk/typescript
npm install
npm run build
```

The build writes JavaScript and type declarations to `dist/`. The package exports the client at `shelf-sdk` and models at `shelf-sdk/models`.

## Fetch a book

Start the [local API](/docs/quickstart/#make-a-local-request). In `sdk/typescript` save this as `read.mjs`. Node resolves the package’s own name through its exports, so you can run the built package before publishing it.

```js
import { Client } from "shelf-sdk";

const client = new Client({ timeoutMs: 5000 });
const book = await client.books.get({ id: "42" });
console.log(book.title);
```

```sh
node read.mjs
```

In a TypeScript application, the response type comes from the `Book` schema. To create a resource, put the request model under `body`.

```ts
import type { Book } from "shelf-sdk/models";

const created: Book = await client.books.create({
  body: { title: "Piranesi" },
});
```

## Tune the transport

Set `serverURL` to override the first server in OpenAPI. Set `apiKey` to a value or a function that returns credentials when the schema requires them. Use `credentials` keyed by security scheme for multiple schemes.

Pass `timeoutMs`, `retries`, `headers`, or an abort `signal` to a single call. Set `fetch` on the client to supply your own transport.

```ts
const books = await client.books.list(
  { limit: 10 },
  { retries: 0, signal: AbortSignal.timeout(3000) },
);
```

An `APIError` exposes `status`, `headers`, and `body`. Inspect the validation error separately when a payload does not match the model.

## Inspect the package

Run `npm pack --dry-run` from `sdk/typescript` to check what npm would include. Review the manifest and exports before shipping. To preserve an existing package’s public names and integrations, see [migrating a published SDK](/docs/migration/).
