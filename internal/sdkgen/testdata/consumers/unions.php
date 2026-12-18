<?php
declare(strict_types=1);
require __DIR__ . '/vendor/autoload.php';

use UnionsSdk\{Client, Message, Pet, Dog, Scalar, Units, Hours, HoursUnit, ByName, Detail, Score, Tool, ProviderTool, ValidationException};

$client = new Client(serverUrl: getenv('SDK_URL'));
$message = new Message(
    Pet::fromDog(new Dog('dog', 'Spot')),
    [Scalar::fromString('seven'), Scalar::fromInteger(7), Scalar::fromBoolean(false)],
    Units::fromHours(new Hours(HoursUnit::hour(), 2)),
    ByName::fromDog(new Dog('Dog', 'Scout')),
    Detail::fromScore(new Score(42)),
    Tool::fromProviderTool(new ProviderTool("openai:web_search")),
    'red',
);
$result = $client->messages->echo($message);
assert($result->pet->isCat() && !$result->pet->isDog() && $result->pet->asCat()->tag === 'kitten');
$friends = $result->pet->asCat()->friends;
assert($result->color === '#ff0000' && $friends[0]->asDog()->name === 'Jo');
assert(!$friends[1]->isDog() && !$friends[1]->isCat() && $friends[1]->value->future);
assert($result->implicit->asDog()->name === 'Scout');
assert($result->values[0]->asString() === 'seven' && $result->values[1]->asInteger() === 7 && !$result->values[2]->asBoolean());
assert($result->units->asHours()->amount === 2 && $result->detail->asScore()->points === 42);
assert($result->tool->asProviderTool()->kind === 'openai:web_search');
$future = $client->messages->future();
assert(!$future->isCat() && !$future->isDog() && $future->value->future);
try {
    Pet::fromDog(new Dog('cat', 'Spot'));
    throw new Exception('Mismatched tag accepted');
} catch (ValidationException) {}
