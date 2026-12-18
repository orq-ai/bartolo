<?php
declare(strict_types=1);
require __DIR__ . '/vendor/autoload.php';

use FormsSdk\{Client, Input, ValidationException};

$client = new Client(getenv('SDK_URL'), 'optional');
$valid = new Input([], ['abc']);
foreach ([1, 3, 8] as $attempts) {
    try {
        $client->forms->submit($valid, $attempts);
        throw new Exception('Invalid attempts accepted');
    } catch (ValidationException) {}
}
try {
    $client->forms->submit(new Input([], ['123']), 4);
    throw new Exception('Invalid array member accepted');
} catch (ValidationException) {}
$client->forms->submit($valid, 4);
