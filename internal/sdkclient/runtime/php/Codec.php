<?php

enum Missing { case Value; }

final class ValidationException extends \InvalidArgumentException {}
final class TransportException extends \RuntimeException {}

abstract readonly class Model implements \JsonSerializable
{
    final public function jsonSerialize(): object
    {
        $fields = Codec::definition(Codec::name(static::class))['fields'];
        $out = new \stdClass();
        foreach ($fields as $field) {
            $value = $this->{$field['name']};
            if ($value !== Missing::Value) {
                $out->{$field['wire']} = $value;
            }
        }
        foreach ($this->additionalProperties ?? [] as $name => $value) {
            if (property_exists($out, (string)$name)) {
                throw new ValidationException('Duplicate property ' . $name);
            }
            $out->{$name} = $value;
        }
        return $out;
    }
}

abstract readonly class WireValue implements \JsonSerializable
{
    final public function jsonSerialize(): mixed { return $this->value; }
}

abstract readonly class Choice extends WireValue
{
    final public function __construct(public mixed $value, public int $index) {}

    final protected static function select(int $index, mixed $value): static
    {
        $choice = new static($value, $index);
        Codec::convert($choice, ['kind' => Codec::name(static::class)], true);
        return $choice;
    }

    final protected function variant(int $index): mixed
    {
        if ($this->index !== $index) {
            throw new ValidationException('Wrong union variant');
        }
        return $this->value;
    }
}

final class Codec
{
    public static function schema(): array
    {
        static $schema;
        return $schema ??= json_decode(file_get_contents(__DIR__ . '/schema.json'), true, 512, JSON_THROW_ON_ERROR);
    }

    public static function definition(string $name): array { return self::schema()['types'][$name]; }
    public static function name(string $class): string { return substr($class, strlen(__NAMESPACE__) + 1); }

    public static function json(mixed $value): string
    {
        try {
            return json_encode($value, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
        } catch (\JsonException $error) {
            throw new ValidationException('Value is not JSON encodable', 0, $error);
        }
    }

    public static function parse(string $value): mixed
    {
        try {
            return json_decode($value, false, 512, JSON_THROW_ON_ERROR);
        } catch (\JsonException $error) {
            throw new ValidationException('Invalid JSON response', 0, $error);
        }
    }

    public static function convert(mixed $value, ?array $rule, bool $write, string $path = '$', int $depth = 0): mixed
    {
        if ($depth > 128) {
            throw new ValidationException($path . ': excessive nesting');
        }
        if ($rule === null || $rule['kind'] === 'any' || ($value === null && ($rule['nullable'] ?? false))) {
            return $value;
        }
        $kind = $rule['kind'];
        $shape = self::schema()['types'][$kind] ?? null;
        if ($shape !== null) {
            $class = __NAMESPACE__ . '\\' . $kind;
            if ($value instanceof Model || $value instanceof WireValue) {
                self::check($value instanceof $class, $path, 'expected ' . $kind);
            }
            if (isset($shape['variants'])) {
                return self::choice($class, $value, $shape, $write, $path, $depth);
            }
            if ($value instanceof WireValue) {
                $value = $value->value;
            }
            if (isset($shape['enum'])) {
                $value = self::convert($value, ['kind' => $shape['base']], $write, $path, $depth + 1);
                if ($write) {
                    $members = $shape['enum'];
                    if ($shape['base'] === 'number') {
                        $members = array_map('floatval', $members);
                        $value = (float)$value;
                    }
                    self::check(in_array($value, $members, true), $path, 'unknown ' . $kind . ' value');
                }
                return $write ? $value : new $class($value);
            }
            if (isset($shape['collection'])) {
                $value = self::convert($value, $shape['collection'], $write, $path, $depth + 1);
                return $write ? $value : new $class($value);
            }
            return self::model($class, $value, $shape, $write, $path, $depth);
        }
        switch ($kind) {
            case 'string':
                self::check(is_string($value), $path, 'expected a string');
                if (isset($rule['minLength']) || isset($rule['maxLength'])) {
                    $length = preg_match_all('/./us', $value);
                    self::check($length !== false, $path, 'invalid UTF-8');
                    self::length($length, $rule, $path);
                }
                if (isset($rule['pattern'])) {
                    $pattern = str_replace('~', '\~', $rule['pattern']);
                    self::check(@preg_match('~' . $pattern . '~u', $value) === 1, $path, 'pattern mismatch');
                }
                break;
            case 'binary': self::check(is_string($value), $path, 'expected bytes'); break;
            case 'boolean': self::check(is_bool($value), $path, 'expected a boolean'); break;
            case 'integer':
            case 'number':
                self::check(is_int($value) || ($kind === 'number' && is_float($value) && is_finite($value)), $path, 'expected ' . $kind);
                if (isset($rule['min'])) {
                    self::check(($rule['exclusiveMin'] ?? false) ? $value > $rule['min'] : $value >= $rule['min'], $path, 'below minimum');
                }
                if (isset($rule['max'])) {
                    self::check(($rule['exclusiveMax'] ?? false) ? $value < $rule['max'] : $value <= $rule['max'], $path, 'above maximum');
                }
                if (($rule['multipleOf'] ?? 0) > 0) {
                    $ratio = $value / $rule['multipleOf'];
                    self::check(abs($ratio - round($ratio)) <= PHP_FLOAT_EPSILON * max(1, abs($ratio)), $path, 'invalid multiple');
                }
                break;
            case 'array':
                self::check(is_array($value) && array_is_list($value), $path, 'expected an array');
                self::length(count($value), $rule, $path);
                foreach ($value as $i => $item) {
                    $value[$i] = self::convert($item, $rule['item'], $write, $path . '[' . $i . ']', $depth + 1);
                }
                break;
            case 'map':
                self::check($value instanceof \stdClass || ($write && is_array($value)), $path, 'expected a map');
                $out = [];
                foreach ($value as $key => $item) {
                    $out[$key] = self::convert($item, $rule['item'], $write, $path . '.' . $key, $depth + 1);
                }
                return $write ? (object)$out : $out;
            default: throw new ValidationException($path . ': unknown type ' . $kind);
        }
        return $value;
    }

    private static function length(int $count, array $rule, string $path): void
    {
        self::check($count >= ($rule['minLength'] ?? 0), $path, 'too short');
        self::check($count <= ($rule['maxLength'] ?? PHP_INT_MAX), $path, 'too long');
    }

    private static function check(bool $valid, string $path, string $reason): void
    {
        if (!$valid) {
            throw new ValidationException($path . ': ' . $reason);
        }
    }

    private static function model(string $class, mixed $value, array $shape, bool $write, string $path, int $depth): object
    {
        if ($value instanceof Model) {
            $value = $value->jsonSerialize();
        }
        self::check($value instanceof \stdClass, $path, 'expected an object');
        $raw = (array)$value;
        $result = [];
        foreach ($shape['fields'] as $field) {
            $key = $field['wire'];
            $present = array_key_exists($key, $raw);
            $item = $raw[$key] ?? null;
            unset($raw[$key]);
            if ($field[$write ? 'readOnly' : 'writeOnly'] ?? false) {
                continue;
            }
            if (!$present) {
                self::check(!($field['required'] ?? false), $path . '.' . $key, 'required');
                continue;
            }
            $result[$write ? $key : $field['name']] = self::convert($item, $field['type'], $write, $path . '.' . $key, $depth + 1);
        }
        foreach ($raw as $key => $item) {
            self::check(!$shape['closed'], $path . '.' . $key, 'unexpected property');
            $raw[$key] = self::convert($item, $shape['extra'] ?? null, $write, $path . '.' . $key, $depth + 1);
        }
        if ($write) {
            return (object)($result + $raw);
        }
        if ($raw) {
            $result['additionalProperties'] = $raw;
        }
        return new $class(...$result);
    }

    private static function choice(string $class, mixed $value, array $shape, bool $write, string $path, int $depth): mixed
    {
        $index = $value instanceof Choice ? $value->index : null;
        $raw = $value instanceof Choice ? $value->value : $value;
        if (!empty($shape['tags']) || !empty($shape['tagPatterns'])) {
            $object = $raw instanceof Model ? $raw->jsonSerialize() : $raw;
            $tag = $object instanceof \stdClass ? ($object->{$shape['property']} ?? null) : null;
            if ($tag instanceof WireValue) {
                $tag = $tag->value;
            }
            $key = is_string($tag) ? $tag : self::json($tag);
            $rule = is_scalar($tag) ? ($shape['tags'][$key] ?? null) : null;
            if ($rule === null && is_string($tag)) {
                foreach ($shape['tagPatterns'] ?? [] as $match) {
                    $pattern = str_replace('~', '\~', $match['pattern']);
                    if (@preg_match('~' . $pattern . '~u', $tag) === 1) {
                        $rule = $match['rule'];
                        break;
                    }
                }
            }
            if ($rule === null) {
                self::check(!$write, $path, 'missing or unknown discriminator');
                return new $class($raw, -1);
            }
            $selected = array_search($rule, $shape['variants'], true);
            self::check($index === null || $index === $selected, $path, 'wrong discriminator');
            $item = self::convert($raw, $rule, $write, $path, $depth + 1);
            return $write ? $item : new $class($item, $selected);
        }
        $best = -1;
        $score = -1;
        $winner = null;
        foreach ($shape['variants'] as $i => $rule) {
            $type = self::schema()['types'][$rule['kind']] ?? [];
            try {
                if (isset($type['enum']) && !$write && !in_array($raw, $type['enum'], true)) {
                    continue;
                }
                $item = self::convert($raw, $rule, $write, $path, $depth + 1);
            } catch (ValidationException) {
                continue;
            }
            if ($best !== -1 && ($shape['oneOf'] ?? false)) {
                self::check(!$write, $path, 'ambiguous oneOf');
                return ($shape['scalar'] ?? false) ? $raw : new $class($raw, -1);
            }
            $matches = isset($type['enum']) ? PHP_INT_MAX : 0;
            if ($raw instanceof \stdClass && isset($type['fields'])) {
                $matches = count(array_intersect(array_keys((array)$raw), array_column($type['fields'], 'wire')));
            }
            if ($matches > $score || $index === $i) {
                $best = $i;
                $winner = $item;
                $score = $index === $i ? PHP_INT_MAX : $matches;
            }
        }
        if ($write || ($shape['scalar'] ?? false)) {
            self::check($best !== -1 && ($index === null || $index === $best), $path, 'no matching variant');
            return $winner;
        }
        return new $class($best === -1 ? $raw : $winner, $best);
    }
}
