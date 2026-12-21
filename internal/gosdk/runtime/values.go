package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Ptr returns a pointer for an optional field, including false, zero or "".
func Ptr[T any](value T) *T { return &value }

// Nullable distinguishes a missing field (the zero value), explicit null and
// a value. Construct the latter two with Null and Some.
type Nullable[T any] struct {
	set   bool
	value *T
}

// Some marks a nullable field as present with a value.
func Some[T any](value T) Nullable[T] { return Nullable[T]{set: true, value: &value} }

// Null marks a nullable field as explicitly null.
func Null[T any]() Nullable[T] { return Nullable[T]{set: true} }

// IsSet reports whether the field is present, including null.
func (n Nullable[T]) IsSet() bool { return n.set }

// IsNull reports whether the field is explicitly null.
func (n Nullable[T]) IsNull() bool { return n.set && n.value == nil }

// IsZero lets encoding/json omit an unset optional field.
func (n Nullable[T]) IsZero() bool { return !n.set }

// Get returns the value if the field is present and non-null.
func (n Nullable[T]) Get() (T, bool) {
	if n.value != nil {
		return *n.value, true
	}
	var zero T
	return zero, false
}

func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if !n.set {
		return nil, errors.New("required nullable field is unset, use Some or Null")
	}
	return json.Marshal(n.value)
}

func (n *Nullable[T]) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		*n = Null[T]()
		return nil
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*n = Some(v)
	return nil
}

// decodeObject preserves explicitly typed additional properties. Unknown
// fields with another shape are ignored, as in ordinary json.Unmarshal.
func decodeObject[T any](data []byte, target any, extra *map[string]T, known []string) error {
	if err := json.Unmarshal(data, target); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, name := range known {
		delete(fields, name)
	}
	*extra = nil
	for key, raw := range fields {
		var value T
		if json.Unmarshal(raw, &value) != nil {
			continue
		}
		if *extra == nil {
			*extra = make(map[string]T)
		}
		(*extra)[key] = value
	}
	return nil
}

func encodeObject[T any](object any, extra map[string]T, known []string) ([]byte, error) {
	data, err := json.Marshal(object)
	if err != nil || len(extra) == 0 {
		return data, err
	}
	fields := make(map[string]json.RawMessage)
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	reserved := make(map[string]bool, len(known))
	for _, name := range known {
		reserved[name] = true
	}
	for k, v := range extra {
		if reserved[k] {
			continue
		}
		value, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		fields[k] = value
	}
	return json.Marshal(fields)
}
