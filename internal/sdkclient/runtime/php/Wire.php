<?php

final class Wire
{
    private string $path;
    private array $headers = [];
    private array $cookies = [];
    private array $query = [];
    public string $url;
    public ?string $body = null;

    public function __construct(
        string $server, array $op, array $args, array $defaults, ?RequestOptions $options,
        #[\SensitiveParameter] array $credentials, #[\SensitiveParameter] string|\Closure|null $apiKey,
    ) {
        $parts = parse_url($server);
        if (!is_array($parts) || !in_array($parts['scheme'] ?? '', ['https', 'http'], true)
            || empty($parts['host']) || str_contains($server, '\\') || preg_match('/[\x00-\x20]/', $server)
            || array_intersect(['user', 'pass', 'query', 'fragment'], array_keys($parts))) {
            throw new \InvalidArgumentException('Set serverUrl to an HTTP(S) base URL');
        }
        $this->path = $op['path'];
        $this->header('User-Agent', Codec::schema()['userAgent']);
        foreach ($defaults as $key => $value) {
            $this->header($key, $value);
        }
        if (isset($op['accept'])) {
            $this->header('Accept', $op['accept']);
        }
        foreach ($op['params'] ?? [] as $param) {
            $arg = $args[$param['key']];
            if ($arg === Missing::Value && !($param['required'] ?? false)) {
                continue;
            }
            $value = Codec::convert($arg, $param['type'], true, $param['name']);
            $this->parameter($param, $value);
        }
        $this->authorize($op['security'] ?? [], $credentials, $apiKey);
        if ($this->cookies) {
            $this->header('Cookie', implode('; ', $this->cookies));
        }
        $this->url = rtrim($server, '/') . $this->path . ($this->query ? '?' . implode('&', $this->query) : '');
        if (isset($op['body'])) {
            $input = $args['body'];
            if ($op['stream'] ?? false) {
                $input = $input instanceof Model ? $input->jsonSerialize() : new \stdClass();
                $input->stream = true;
            }
            if ($input !== Missing::Value) {
                $content = $op['body'];
                $value = Codec::convert($input, $content['type'], true, 'body');
                $this->header('Content-Type', $content['media']);
                $this->body = match ($content['encoding']) {
                    'text', 'binary' => $value,
                    'form', 'multipart' => $this->form($value, $content),
                    default => Codec::json($value),
                };
            } elseif ($op['required'] ?? false) {
                throw new ValidationException('Missing request body');
            }
        }
        foreach ($options?->headers ?? [] as $key => $value) {
            $this->header($key, $value);
        }
    }

    private function header(string $key, string $value): void
    {
        if ($key === '' || preg_match('/[:\x00-\x20\x7f]/', $key) || preg_match('/[\r\n\x00]/', $value)) {
            throw new ValidationException('Invalid HTTP header');
        }
        $this->headers[strtolower($key)] = $value;
    }

    public function lines(): array
    {
        $lines = [];
        foreach ($this->headers as $key => $value) {
            $lines[] = $key . ': ' . $value;
        }
        return $lines;
    }

    public function replayable(string $method): bool
    {
        return in_array($method, ['GET', 'PUT', 'DELETE', 'HEAD', 'OPTIONS'], true) ||
            trim($this->headers['idempotency-key'] ?? '') !== '';
    }

    private function authorize(array $groups, array $credentials, string|\Closure|null $apiKey): void
    {
        foreach ($groups as $group) {
            if (!$group) {
                continue;
            }
            $tokens = [];
            foreach ($group as $cred) {
                $token = $credentials[$cred['id']] ?? (count($group) === 1 ? $apiKey : null);
                if ($token instanceof \Closure) {
                    $token = $token();
                }
                if (!isset($cred['in']) || !is_string($token) || $token === '') {
                    continue 2;
                }
                $tokens[] = match ($cred['scheme'] ?? '') {
                    'Basic' => 'Basic ' . base64_encode($token),
                    'Bearer' => 'Bearer ' . $token,
                    default => $token,
                };
            }
            foreach ($group as $i => $cred) {
                $this->put($cred['in'], $cred['name'], $tokens[$i]);
            }
            return;
        }
        if ($groups && !in_array([], $groups, true)) {
            throw new ValidationException('Missing required credentials');
        }
    }

    private static function scalar(mixed $value): string
    {
        return is_string($value) ? $value : Codec::json($value);
    }

    private function put(string $where, string $name, string $value): void
    {
        switch ($where) {
            case 'path':
                if ($value === '.' || $value === '..') {
                    throw new ValidationException('Invalid path segment');
                }
                $this->path = str_replace('{' . $name . '}', rawurlencode($value), $this->path);
                break;
            case 'header': $this->header($name, $value); break;
            case 'query': $this->query[] = rawurlencode($name) . '=' . rawurlencode($value); break;
            case 'cookie': $this->cookies[] = rawurlencode($name) . '=' . rawurlencode($value); break;
            default: throw new ValidationException('Invalid parameter location');
        }
    }

    private function parameter(array $param, mixed $value): void
    {
        $name = $param['name'];
        $where = $param['in'];
        $style = $param['style'] ?? '';
        $expand = $param['explode'] && in_array($where, ['query', 'cookie'], true);
        if (is_array($value)) {
            if ($expand) {
                foreach ($value as $item) {
                    $this->put($where, $name, self::scalar($item));
                }
                return;
            }
            $sep = match ($style) {
                'pipeDelimited' => '|', 'spaceDelimited' => ' ', default => ',',
            };
            $this->put($where, $name, implode($sep, array_map(self::scalar(...), $value)));
        } elseif (is_object($value)) {
            $pairs = [];
            foreach ($value as $key => $item) {
                if ($style === 'deepObject') {
                    $this->put($where, $name . '[' . $key . ']', self::scalar($item));
                } elseif ($expand) {
                    $this->put($where, $key, self::scalar($item));
                } else {
                    $pairs[] = $key . ($param['explode'] ? '=' : ',') . self::scalar($item);
                }
            }
            if (!$expand && $style !== 'deepObject') {
                $this->put($where, $name, implode(',', $pairs));
            }
        } else {
            $this->put($where, $name, self::scalar($value));
        }
    }

    private function form(object $value, array $content): string
    {
        $binary = [];
        $boundary = $content['encoding'] === 'multipart' ? bin2hex(random_bytes(24)) : null;
        if ($boundary !== null) {
            $this->header('Content-Type', 'multipart/form-data; boundary=' . $boundary);
            foreach (Codec::schema()['types'][$content['type']['kind']]['fields'] ?? [] as $field) {
                if (($field['type']['item'] ?? $field['type'])['kind'] === 'binary') {
                    $binary[$field['wire']] = true;
                }
            }
        }
        $parts = [];
        foreach ($value as $key => $items) {
            foreach (is_array($items) ? $items : [$items] as $item) {
                $text = self::scalar($item);
                if ($boundary === null) {
                    $parts[] = urlencode($key) . '=' . urlencode($text);
                } else {
                    $name = str_replace(['"', "\r", "\n"], ['%22', '%0D', '%0A'], $key);
                    $head = "--$boundary\r\nContent-Disposition: form-data; name=\"$name\"";
                    if (isset($binary[$key])) {
                        $head .= "; filename=\"upload\"\r\nContent-Type: application/octet-stream";
                    }
                    $parts[] = $head . "\r\n\r\n" . $text . "\r\n";
                }
            }
        }
        return $boundary === null ? implode('&', $parts) : implode('', $parts) . "--$boundary--\r\n";
    }
}
