<?php

/** @template T */
final readonly class ServerEvent
{
    /** @param T $data */
    public function __construct(public mixed $data, public ?string $event, public ?string $id, public ?int $retryMs) {}
}

final class Streams
{
    public bool $done = false;
    private string $buffer = '';
    private array $lines = [];
    private ?string $id = null;
    private ?string $event = null;
    private ?int $retry = null;

    public function feed(array $format, string $chunk): \Generator
    {
        $this->buffer .= $chunk;
        while (($end = strpos($this->buffer, "\n")) !== false) {
            $line = rtrim(substr($this->buffer, 0, $end), "\r");
            $this->buffer = substr($this->buffer, $end + 1);
            if ($format['encoding'] === 'json-lines') {
                if (trim($line) !== '') {
                    yield Codec::convert(Codec::parse($line), $format['type'], false, 'item');
                }
                continue;
            }
            if ($line === '') {
                if ($this->lines) {
                    $payload = implode("\n", $this->lines);
                    if ($payload === ($format['sentinel'] ?? null)) {
                        $this->done = true;
                        return;
                    }
                    yield $this->event($format, $payload);
                }
                $this->lines = [];
                $this->event = $this->retry = null;
                continue;
            }
            [$key, $value] = array_pad(explode(':', $line, 2), 2, '');
            if (str_starts_with($value, ' ')) {
                $value = substr($value, 1);
            }
            switch ($key) {
                case 'id': if (!str_contains($value, "\0")) $this->id = $value; break;
                case 'event': $this->event = $value; break;
                case 'retry': if (preg_match('/^[0-9]+$/D', $value)) $this->retry = (int)$value; break;
                case 'data': $this->lines[] = $value; break;
            }
        }
    }

    private function event(array $content, string $data): mixed
    {
        $rule = $content['type'];
        try {
            $payload = Codec::parse($data);
        } catch (ValidationException $error) {
            if (!in_array($rule['kind'], ['any', 'string'], true)) {
                throw $error;
            }
            $payload = $data;
        }
        if ($content['envelope'] ?? false) {
            $frame = array_filter(['event' => $this->event, 'id' => $this->id, 'retry' => $this->retry],
                static fn($value) => $value !== null);
            $frame['data'] = $payload;
            return Codec::convert((object)$frame, $rule, false, 'event');
        }
        return new ServerEvent(Codec::convert($payload, $rule, false, 'event'), $this->event, $this->id, $this->retry);
    }
}
