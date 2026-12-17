package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
)

type unionCase struct {
	target   any
	tags     []string
	values   []string
	required []string
	fields   []string
}

// decodeUnion prefers a discriminator, then literal values and object shape.
// An unfamiliar variant stays available as raw JSON for forward compatibility.
func decodeUnion(data []byte, raw *json.RawMessage, discriminator string, cases []unionCase) error {
	data = bytes.TrimSpace(data)
	if !json.Valid(data) {
		return errors.New("invalid union JSON")
	}
	var fields map[string]json.RawMessage
	if data[0] == '{' {
		if err := json.Unmarshal(data, &fields); err != nil {
			return err
		}
	}
	var tag string
	if v, ok := fields[discriminator]; ok && discriminator != "" {
		if json.Unmarshal(v, &tag) != nil {
			tag = string(v)
		}
	}
	var best reflect.Value
	bestScore := -1
	for _, c := range cases {
		score := c.score(tag, fields, data)
		if score <= bestScore {
			continue
		}
		target := reflect.ValueOf(c.target).Elem()
		if err := json.Unmarshal(data, c.target); err != nil || target.IsNil() {
			target.SetZero()
			continue
		}
		if best.IsValid() {
			best.SetZero()
		}
		best, bestScore = target, score
	}
	if !best.IsValid() {
		*raw = bytes.Clone(data)
	}
	return nil
}

func (c unionCase) score(tag string, fields map[string]json.RawMessage, data []byte) int {
	if tag != "" && len(c.tags) > 0 {
		if slices.Contains(c.tags, tag) {
			return 1 << 30
		}
		return -1
	}
	if len(c.values) > 0 {
		if slices.Contains(c.values, string(data)) {
			return 1 << 20
		}
		return -1
	}
	for _, name := range c.required {
		if _, ok := fields[name]; !ok {
			return -1
		}
	}
	score := len(c.required)
	for _, name := range c.fields {
		if _, ok := fields[name]; ok {
			score++
		}
	}
	return score
}

func encodeUnion(raw json.RawMessage, variants ...any) ([]byte, error) {
	var selected any
	for _, v := range variants {
		if reflect.ValueOf(v).IsNil() {
			continue
		}
		if selected != nil || len(raw) > 0 {
			return nil, errors.New("set only one union variant")
		}
		selected = v
	}
	if selected != nil {
		return json.Marshal(selected)
	}
	if len(raw) == 0 {
		return nil, errors.New("missing union variant")
	}
	return json.Marshal(raw)
}
