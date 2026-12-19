<?php
declare(strict_types=1);
require __DIR__ . '/vendor/autoload.php';

use ShelfSdk\{Client, CreateBookRequest};

$client = new Client(serverUrl: getenv('SDK_URL'));
$book = $client->books->create(new CreateBookRequest(title: 'Dune'));
assert($client->books->featured()->id === $book->id);
assert($client->books->get($book->id)->title === 'Dune');
assert($client->books->list(limit: 5)[0]->id === $book->id);
