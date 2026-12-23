<?php
declare(strict_types=1);
require __DIR__ . '/vendor/autoload.php';

use OrqSdk\{Client, CreateResponseRequest, CreateResponseRequestInput};

$client = new Client(getenv('SDK_URL'), 'local');
$keys = [];
foreach ($client->agents->listPages(limit: 1) as $page) {
    $keys[] = $page->data[0]->key;
}
assert($keys === ['alpha', 'beta']);
$body = new CreateResponseRequest(model: 'example', input: CreateResponseRequestInput::fromString('hello'));
$events = iterator_to_array($client->router->responses->createStream($body));
assert(count($events) === 1 && $events[0]->data->type === 'response.output_text.delta');
assert($client->router->responses->create($body)->id === 'r1');
