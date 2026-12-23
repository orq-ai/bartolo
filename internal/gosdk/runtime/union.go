package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
)

type unionCase struct {
	target   any
	tags     []string
	pattern  string
	values   []string
	required []string
	fields   []string
}

func discriminatorTag(fields map[string]json.RawMessage, property string) (string, bool) {
	raw, found := fields[property]
	if property == "" || !found || string(raw) == "null" {
		return "", false
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return string(raw), true
	}
	return value, true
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
	tag, tagged := discriminatorTag(fields, discriminator)
	var best reflect.Value
	bestScore := -1
	for _, c := range cases {
		if c.pattern != "" && exactMatch(cases, tag) {
			continue
		}
		score := c.score(tag, tagged, fields, data)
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

func exactMatch(cases []unionCase, tag string) bool {
	for _, c := range cases {
		if slices.Contains(c.tags, tag) {
			return true
		}
	}
	return false
}

func (c unionCase) accepts(tag string) bool {
	if c.pattern != "" {
		ok, _ := regexp.MatchString(c.pattern, tag)
		return ok
	}
	return slices.Contains(c.tags, tag)
}

func (c unionCase) score(tag string, tagged bool, fields map[string]json.RawMessage, data []byte) int {
	for _, name := range c.required {
		if _, ok := fields[name]; !ok {
			return -1
		}
	}
	if len(c.tags) > 0 || c.pattern != "" {
		if tagged && c.accepts(tag) {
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
	score := len(c.required)
	for _, name := range c.fields {
		if _, ok := fields[name]; ok {
			score++
		}
	}
	return score
}

func encodeUnion(raw json.RawMessage, discriminator string, variants []unionCase) ([]byte, error) {
	var selected unionCase
	for _, v := range variants {
		if reflect.ValueOf(v.target).IsNil() {
			continue
		}
		if selected.target != nil || len(raw) > 0 {
			return nil, errors.New("set only one union variant")
		}
		selected = v
	}
	if selected.target != nil {
		data, err := json.Marshal(selected.target)
		if err != nil || len(selected.tags) == 0 && selected.pattern == "" {
			return data, err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
		tag, ok := discriminatorTag(fields, discriminator)
		if !ok || !selected.accepts(tag) || selected.pattern != "" && exactMatch(variants, tag) {
			return nil, errors.New("wrong discriminator for selected union variant")
		}
		return data, nil
	}
	if len(raw) == 0 {
		return nil, errors.New("missing union variant")
	}
	return json.Marshal(raw)
}
