---
title: "PHP SDK"
description: "Build a Composer library with readonly PHP models, named arguments, and a cURL transport."
group: "SDK guides"
order: 25
label: "PHP"
---

## Generate a Composer package

Use [Bartolo v0.31.0 or newer](/docs/sdks/#check-your-version) with [openapi.yaml](/openapi.yaml). To run the client you need PHP 8.2 or newer, the cURL extension, and Composer 2.

```sh
bartolo sdk generate openapi.yaml --language php \
  --package shelf/shelf-sdk --namespace ShelfSdk
cd sdk/php
composer install
```

`--package` names the Composer package. `--namespace` controls the PHP imports. For nested namespaces, quote the shell value, for example `--namespace 'Acme\Shelf'`.

## Fetch and create a book

Start the [local API](/docs/quickstart/#make-a-local-request) in another terminal. Save this as `read.php` in `sdk/php`.

```php
<?php
declare(strict_types=1);
require __DIR__ . '/vendor/autoload.php';

use ShelfSdk\{Client, CreateBookRequest, RequestOptions};

$client = new Client(timeoutMs: 5000);
$book = $client->books->get('42');
echo $book->title, PHP_EOL;

$created = $client->books->create(new CreateBookRequest(title: 'Dune'));
echo $created->id, PHP_EOL;
$books = $client->books->list(limit: 2, options: new RequestOptions(retries: 0));
foreach ($books as $item) {
    echo $item->title, PHP_EOL;
}
```

Run `php read.php`. The first line is `The Left Hand of Darkness`. The response is a `ShelfSdk\Book`. Omit an optional constructor argument to leave its key out of the request. Pass `null` to send JSON null when the schema permits it.

## Handle responses

Catch `ShelfSdk\ApiException` for an HTTP error. It includes `status`, `headers`, `body`, and any decoded `detail`. Use `ValidationException` for invalid input and `TransportException` for network errors. Paginated and streaming operations return generators so you can stop with `break`.

For a [union](/docs/unions/), use the matching factory such as `Pet::fromDog($dog)`. Check `isDog()` before calling `asDog()`. A future response variant keeps its original value in `$pet->value`.

## Configure and publish

Set `serverUrl`, `apiKey`, `credentials`, or `headers` on the client. Named credentials accept strings or closures. Keep long-lived keys outside source control.

For repeated builds, configure `sdk.languages.php` in [the project file](/docs/configuration/#sdk-options). Bartolo preserves a compatible `composer.json`. Keep your wrappers in separate files, remove the demo script before packaging, and run `composer validate --no-check-publish` and `composer dump-autoload` after regeneration.
