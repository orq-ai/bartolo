---
title: "Dart SDK"
description: "Generate a Dart package, add a handwritten extension, and call a typed endpoint from Dart or Flutter."
group: "SDK guides"
order: 31
label: "Dart"
---

## Build the package

Start in a new directory with [Bartolo v0.32.0 or newer](/docs/sdks/#check-your-version), the Dart SDK and [openapi.yaml](/openapi.yaml). Use a lowercase package name with underscores.

```sh
bartolo sdk generate openapi.yaml --language dart --package shelf_sdk
cd sdk/dart
dart pub get
dart analyze --fatal-infos
```

Bartolo writes the public entry point `lib/shelf_sdk.dart` and the implementation under `lib/src/`. To use it from another Dart or Flutter project, add `shelf_sdk` as a path dependency pointing to this directory.

## Call the Shelf API

Run the [local server](/docs/quickstart/#make-a-local-request) in another terminal. Save this example as `example.dart` next to `pubspec.yaml`.

```dart
import 'package:shelf_sdk/shelf_sdk.dart';

extension ReadingList on Client {
  Future<Book> add(String title) =>
      books.create(body: CreateBookRequest(title: title));
}

Future<void> main() async {
  final client = Client(serverUrl: 'http://127.0.0.1:8080');
  try {
    final book = await client.books.get(id: '42');
    print(book.title);
    final added = await client.add('Dune');
    print(added.title);
  } finally {
    client.close();
  }
}
```

Run `dart run example.dart`. You should see `The Left Hand of Darkness` and `Dune`. In a mobile app, use an endpoint reachable from the device. Loopback refers to the device itself.

## Extend the client

Move `ReadingList` into `lib/reading_list.dart` with its import, then add `export 'reading_list.dart';` to `lib/shelf_sdk.dart`. Bartolo preserves that entry point and `pubspec.yaml`. Use [an SDK-only OpenAPI fragment](/docs/custom-code/#extend-sdks) when a new endpoint belongs in multiple packages.

## Configure requests

- Pass `apiKey` for a single credential, `credentials` for named security schemes, or `credential` for a lookup callback. Avoid embedding private credentials in distributed apps.
- Supply a `package:http` client with `httpClient` to plug in a test adapter or custom transport. You own its lifetime. `close()` closes only the default client.
- Set `timeout` and `retries` on the client or pass `options: RequestOptions(...)` to one call. Complete `abortTrigger` to cancel an active request.
- Paginated methods return a `Stream` of pages. SSE methods expose `ServerEvent<T>` values, including the decoded `data`. Cancel the subscription when you have enough events.
- Handle `ApiException` for an HTTP error and `ValidationException` for invalid input or output. For [unions](/docs/unions/), match the generated sealed variants and keep a case for future server tags.

Set the package, `client_name` or `type_names` under [`sdk.languages.dart`](/docs/configuration/#sdk-options) for repeatable builds.
