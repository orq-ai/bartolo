<?php
declare(strict_types=1);
require __DIR__ . '/vendor/autoload.php';

use PreviewSdk\{AgentToolInputCrud, ProviderToolInput};
$tool = AgentToolInputCrud::fromProviderToolInput(new ProviderToolInput('openai:web_search'));
assert($tool->asProviderToolInput()->type === 'openai:web_search');
assert(json_decode(json_encode($tool, JSON_THROW_ON_ERROR), true) === ['type' => 'openai:web_search']);
