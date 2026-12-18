<?php
declare(strict_types=1);
require __DIR__ . '/vendor/autoload.php';

use FormatsSdk\{Client, Input, Job, WatchRequest};

$url = getenv('SDK_URL');
$client = new Client(serverUrl: $url, credentials: ['project' => 'project', 'token' => 'token', 'session' => 'session']);
$job = $client->legacy->submit('a/b', new Input('demo', false), 7, 'header', 'blue', ['a', 'b'], ['part' => 42]);
assert($job instanceof Job && $job->apiKey === 'a' && $job->apiKey2 === 'b' && $job->jobKind === 'batch');
assert($client->search()->data === []);
(new Client($url, credentials: ['basic' => 'user:pass']))->private();
assert($client->save("file\0data") === 'ok' && $client->saveText('café') === 'ok');
$input = new WatchRequest(stream: false, channel: 'logs');
$ids = [];
foreach ($client->watchStream($input) as $event) {
    $ids[] = $event->data->id;
    break;
}
assert($input->stream === false && $client->watch($input)->id === 'snapshot');
foreach ($client->framesStream() as $event) $ids[] = $event->data->id;
foreach ($client->payloadsStream() as $event) $ids[] = $event->data->data->id;
assert($ids === ['stream', 'job', 'nested']);
