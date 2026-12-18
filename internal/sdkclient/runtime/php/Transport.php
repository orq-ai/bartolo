<?php

final readonly class RequestOptions
{
    /** @param array<string,string> $headers */
    public function __construct(public array $headers = [], public ?int $timeoutMs = null, public ?int $retries = null) {}
}

final class ApiException extends \RuntimeException
{
    /** @param array<string,string> $headers Lowercase response header names. */
    public function __construct(
        public readonly int $status,
        public readonly array $headers,
        public readonly string $body,
        public readonly mixed $detail,
    ) {
        parent::__construct('HTTP ' . $status, $status);
    }
}

final class ResponseState
{
    public int $status = 0;
    public array $headers = [];
    public array $chunks = [];
    public string $error = '';

    public function header(\CurlHandle $curl, string $line): int
    {
        if (preg_match('/^HTTP\/\S+ (\d{3})/', $line, $matches)) {
            $this->status = (int)$matches[1];
            $this->headers = [];
        } elseif (str_contains($line, ':')) {
            [$key, $value] = explode(':', $line, 2);
            $this->headers[strtolower(trim($key))] = trim($value);
        }
        return strlen($line);
    }

    public function write(\CurlHandle $curl, string $chunk): int
    {
        if ($this->status < 200 || $this->status >= 300) {
            $this->error .= substr($chunk, 0, 65536 - strlen($this->error));
            if (strlen($this->error) === 65536) {
                return 0;
            }
        } else {
            $this->chunks[] = $chunk;
        }
        return strlen($chunk);
    }
}

final readonly class Transport
{
    public function __construct(
        private ?string $serverUrl,
        #[\SensitiveParameter] private string|\Closure|null $apiKey,
        #[\SensitiveParameter] private array $credentials,
        private array $headers,
        private ?int $timeoutMs,
        private ?int $retries,
    ) {}

    public function __debugInfo(): array { return []; }

    public function call(string $key, array $args, ?RequestOptions $options): mixed
    {
        $chunks = $this->send($key, $args, $options);
        $data = '';
        foreach ($chunks as [, $chunk]) {
            $data .= $chunk;
        }
        return self::decode($chunks->getReturn(), $data);
    }

    public function stream(string $key, array $args, ?RequestOptions $options): \Generator
    {
        $parser = new Streams();
        foreach ($this->send($key, $args, $options) as [$content, $chunk]) {
            foreach ($parser->feed($content, $chunk) as $item) {
                yield $item;
            }
            if ($parser->done) {
                return;
            }
        }
        if (isset($content)) {
            foreach ($parser->feed($content, "\n\n") as $item) {
                yield $item;
            }
        }
    }

    public function pages(string $key, array $args, ?RequestOptions $options): \Generator
    {
        $page = Codec::schema()['operations'][$key]['page'];
        if (isset($page['before']) && $args[$page['before']] !== Missing::Value) {
            throw new ValidationException('Forward pagination cannot use ending_before');
        }
        $cursor = $page['cursor'];
        $seen = [];
        if (is_string($args[$cursor])) {
            $seen[$args[$cursor]] = true;
        }
        while (true) {
            $value = $this->call($key, $args, $options);
            yield $value;
            $wire = $value->jsonSerialize();
            $more = isset($page['more']) ? ($wire->{$page['more']} ?? null) : null;
            if ($more === false) {
                return;
            }
            $next = null;
            if (isset($page['next'])) {
                $next = $wire->{$page['next']} ?? null;
            } elseif ($more) {
                $items = $wire->{$page['items']} ?? [];
                $next = $items ? end($items)->jsonSerialize()->{$page['id']} ?? null : null;
            }
            if ($next === null || $next === '') {
                if (!$more) {
                    return;
                }
                throw new ValidationException('Missing cursor');
            }
            if (isset($seen[$next])) {
                throw new ValidationException('Repeated cursor');
            }
            $seen[$next] = true;
            $args[$cursor] = $next;
        }
    }

    private static function decode(?array $format, string $data): mixed
    {
        if ($format === null) {
            return null;
        }
        $value = match ($format['encoding']) {
            'text', 'binary' => $data,
            default => Codec::parse($data),
        };
        return Codec::convert($value, $format['type'] ?? null, false, 'response');
    }

    private static function format(array $choices, int $status, bool $error = false): ?array
    {
        foreach ([$status, intdiv($status, 100) . 'XX', 'default'] as $name) {
            if (array_key_exists($name, $choices)) {
                return $choices[$name];
            }
        }
        if (!$error && $choices) {
            throw new ValidationException('Unexpected HTTP status ' . $status);
        }
        return null;
    }

    private function send(string $key, array $args, ?RequestOptions $options): \Generator
    {
        $schema = Codec::schema();
        $op = $schema['operations'][$key];
        $timeout = $options?->timeoutMs ?? $this->timeoutMs ?? $op['timeout'] ?? $schema['timeout'];
        $retries = $options?->retries ?? $this->retries ?? $schema['retries'];
        if ($timeout < 0 || $retries < 0) {
            throw new \InvalidArgumentException('Negative timeout or retries');
        }
        $deadline = $timeout ? hrtime(true) / 1e6 + $timeout : null;
        $wire = new Wire($this->serverUrl ?? $schema['server'], $op, $args, $this->headers, $options, $this->credentials, $this->apiKey);
        $limit = $wire->replayable($op['method']) ? $retries : 0;
        for ($attempt = 0; ; $attempt++) {
            $left = $deadline === null ? 0 : (int)ceil($deadline - hrtime(true) / 1e6);
            if ($deadline !== null && $left <= 0) {
                throw new TransportException('Request timed out');
            }
            $state = new ResponseState();
            $transfer = self::transfer($wire, $op['method'], $left, $state);
            foreach ($transfer as $chunk) {
                yield [self::format($op['results'], $state->status), $chunk];
            }
            $status = $state->status;
            $error = $transfer->getReturn();
            $retry = in_array($status, [408, 429, 500, 502, 503, 504], true) || (!$status && $error !== CURLE_OK);
            if ($attempt < $limit && $retry) {
                $delay = 100 << min($attempt, 6);
                if (isset($state->headers['retry-after'])) {
                    $hint = $state->headers['retry-after'];
                    if (preg_match('/^[0-9]+$/D', $hint)) {
                        $delay = (float)$hint * 1000;
                    } elseif (($stamp = strtotime($hint)) !== false) {
                        $delay = max(0, $stamp - time()) * 1000;
                    }
                }
                if (($deadline !== null && $delay >= $deadline - hrtime(true) / 1e6) || $delay > PHP_INT_MAX / 1000) {
                    throw new TransportException('Retry exceeds request timeout');
                }
                usleep((int)($delay * 1000));
                continue;
            }
            if ($status && ($status < 200 || $status >= 300)) {
                $detail = null;
                try {
                    $detail = self::decode(self::format($op['errors'] ?? [], $status, true), $state->error);
                } catch (ValidationException) {}
                throw new ApiException($status, $state->headers, $state->error, $detail);
            }
            if ($error !== CURLE_OK || !$status) {
                throw new TransportException('HTTP transfer failed', $error);
            }
            return self::format($op['results'], $status);
        }
    }

    // cURL callbacks only enqueue bytes. Yield outside the callback so a
    // consumer can stop early, including while the server is still connected.
    private static function transfer(Wire $wire, string $method, int $timeout, ResponseState $state): \Generator
    {
        $curl = curl_init($wire->url);
        $options = [
            CURLOPT_CUSTOMREQUEST => $method,
            CURLOPT_HTTPHEADER => $wire->lines(),
            CURLOPT_FOLLOWLOCATION => false,
            CURLOPT_TIMEOUT_MS => $timeout,
            CURLOPT_NOBODY => $method === 'HEAD',
            CURLOPT_HEADERFUNCTION => $state->header(...),
            CURLOPT_WRITEFUNCTION => $state->write(...),
        ];
        if ($wire->body !== null) {
            $options[CURLOPT_POSTFIELDS] = $wire->body;
        }
        if (!curl_setopt_array($curl, $options)) {
            throw new TransportException('Invalid HTTP configuration');
        }
        $multi = curl_multi_init();
        curl_multi_add_handle($multi, $curl);
        try {
            do {
                if (curl_multi_exec($multi, $running) !== CURLM_OK) {
                    throw new TransportException('HTTP transfer failed');
                }
                foreach ($state->chunks as $chunk) {
                    yield $chunk;
                }
                $state->chunks = [];
                if ($running && curl_multi_select($multi, 0.1) === -1) {
                    usleep(1000);
                }
            } while ($running);
            $info = curl_multi_info_read($multi);
            return $info['result'] ?? CURLE_FAILED_INIT;
        } finally {
            curl_multi_remove_handle($multi, $curl);
        }
    }
}
