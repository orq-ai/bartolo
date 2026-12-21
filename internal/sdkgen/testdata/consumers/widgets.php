<?php
declare(strict_types=1);
require __DIR__ . '/vendor/autoload.php';

use WidgetsSdk\{ApiException, Client, CreateWidgetError422, Missing, RequestOptions, TransportException, UploadFileRequest, ValidationException, WidgetInput};

$client = new Client(serverUrl: getenv('SDK_URL'), apiKey: fn() => 'secret');
$options = new RequestOptions(headers: ['X-Call' => 'yes']);
$item = $client->widgets->get('a b+c/d', 'true', $options);
assert($item->id === 'w+1' && $item->source === 'API');
assert($item->label === null && $item->note === Missing::Value);
assert($item->kind->value === 'new-value' && $item->shape->asCircle()->radius === 2.0);
try {
    $client->widgets->get('malformed', 'true');
    throw new Exception('Wrong enum type accepted');
} catch (ValidationException) {}
try {
    $client->widgets->get('timeout', 'true', new RequestOptions(timeoutMs: 1000, retries: 1));
    throw new Exception('Ignored retry deadline');
} catch (TransportException) {}
$pages = iterator_to_array($client->widgets->listPages(limit: 2, tags: ['a', 'b']));
assert(count($pages) === 2 && !$pages[1]->hasMore);
try {
    iterator_to_array($client->widgets->listPages(limit: 3, tags: ['a', 'b']));
    throw new Exception('Repeated cursor accepted');
} catch (ValidationException) {}

$retry = new WidgetInput('retry');
try {
    $client->widgets->create($retry);
    throw new Exception('Replayed an unkeyed write');
} catch (ApiException $error) { assert($error->status === 503); }
$keyed = new RequestOptions(headers: ['Idempotency-Key' => 'order-1']);
assert($client->widgets->create($retry, $keyed)->id === 'w+1');
try {
    $client->widgets->create(new WidgetInput('bad'));
    throw new Exception('Missing API error');
} catch (ApiException $error) {
    assert($error->status === 422 && $error->headers['x-request-id'] === 'request');
    assert($error->detail instanceof CreateWidgetError422 && $error->detail->fields['name'] === 'invalid');
}

$events = iterator_to_array($client->widgets->events->stream('42'));
assert(count($events) === 1 && $events[0]->data->type === 'café');
assert($events[0]->id === '42' && $events[0]->event === 'update' && $events[0]->retryMs === 200);
$file = new UploadFileRequest("file\0data");
$lines = iterator_to_array($client->files->upload($file));
assert(count($lines) === 2 && $lines[1]->type === 'two');
assert($client->files->uploadDownload($file) === "binary\0data");
