// Package remote is the shared boundary between an infrastructure target
// and its API. These files are also compiled into generated Go modules.
package remote

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Definition struct {
	Name, Server, EnvPrefix, KeyEnv string
	Resources                       []Resource
}

// Resource describes just the explicitly selected operations. Terraform and
// Kubernetes both use wire names internally, even when HCL names differ.
type Resource struct {
	Name, Kind, Plural, ID, IDParam, ResponsePath string
	Create, Read, Update, Delete                  Action
	Fields                                        []Field
}

type Action struct {
	Method, Path, MediaType, Header, Prefix string
	OptionalAuth                            bool
}

type Field struct {
	Name, Wire, Description                                      string
	Required, Input, Mutable, Output, Replace, Sensitive, Parent bool
	Shape                                                        Shape
	UpdateShape                                                  *Shape
}

type Shape struct {
	Names                                                          map[string]string // wire to HCL names for fixed-shape nested objects
	Kind, Pattern, Tag                                             string
	Enum                                                           []any
	Min, Max, Multiple                                             *float64
	ExclusiveMin, ExclusiveMax, Nullable, OneOf, Closed, Sensitive bool
	MinLen                                                         uint64
	MaxLen                                                         *uint64
	Items                                                          *Shape
	Properties                                                     map[string]Shape
	Required                                                       []string
	Alternatives                                                   []Choice
}

type Choice struct {
	Tags    []string
	Pattern string
	Shape   Shape
}

func (r Resource) Managed() bool { return r.Create.Method != "" }

func (r Resource) Parents() []string {
	var names []string
	for _, f := range r.Fields {
		if f.Parent {
			names = append(names, f.Wire)
		}
	}
	return names
}

func (r Resource) Body(values map[string]any, update bool) map[string]any {
	body := map[string]any{}
	for _, f := range r.Fields {
		if f.Parent || !f.Input || update && !f.Mutable {
			continue
		}
		if v, ok := values[f.Wire]; ok {
			body[f.Wire] = v
		}
	}
	return body
}

func (r Resource) Validate(values map[string]any) error {
	for _, f := range r.Fields {
		if !f.Input {
			continue
		}
		value, ok := values[f.Wire]
		if !ok {
			if f.Required {
				return fmt.Errorf("%s is required", f.Wire)
			}
			continue
		}
		if !f.Shape.Valid(value) {
			return fmt.Errorf("%s violates its OpenAPI schema", f.Wire)
		}
	}
	return nil
}

// Equal uses the JSON representation so an integer read through the
// Kubernetes JSON decoder compares equal to a json.Number from the API.
func Equal(a, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && string(x) == string(y)
}

// Matches compares only configured fields of fixed-shape nested objects.
// An API may add read-only fields or populate optional defaults on GET.
// Collections still own their membership, including the keys of a map.
func (s Shape) Matches(desired, actual any) bool {
	switch s.Kind {
	case "array":
		a, aok := desired.([]any)
		b, bok := actual.([]any)
		if aok && bok {
			if len(a) != len(b) {
				return false
			}
			for i, v := range a {
				if !s.Items.Matches(v, b[i]) {
					return false
				}
			}
			return true
		}
	case "object", "map":
		a, aok := desired.(map[string]any)
		b, bok := actual.(map[string]any)
		if aok && bok && (len(s.Names) > 0 || s.Kind == "map") {
			if s.Kind == "map" && len(a) != len(b) {
				return false
			}
			for key, v := range a {
				t := s.Properties[key]
				if s.Kind == "map" {
					t = *s.Items
				}
				if got, ok := b[key]; !ok || !t.Matches(v, got) {
					return false
				}
			}
			return true
		}
	}
	return Equal(desired, actual)
}

func (s Shape) Valid(value any) bool {
	if value == nil {
		return s.Nullable || s.Kind == "any"
	}
	if len(s.Enum) > 0 && !slices.ContainsFunc(s.Enum, func(x any) bool { return Equal(x, value) }) {
		return false
	}
	switch s.Kind {
	case "any":
		return true
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "string":
		str, ok := value.(string)
		return ok && s.validLength(utf8.RuneCountInString(str)) && matches(s.Pattern, str)
	case "integer", "number":
		switch value.(type) {
		case json.Number, float64, int64, int:
		default:
			return false
		}
		n, err := strconv.ParseFloat(fmt.Sprint(value), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || s.Kind == "integer" && math.Trunc(n) != n {
			return false
		}
		if s.Min != nil && (n < *s.Min || s.ExclusiveMin && n == *s.Min) || s.Max != nil && (n > *s.Max || s.ExclusiveMax && n == *s.Max) {
			return false
		}
		if s.Multiple != nil && *s.Multiple > 0 {
			q := n / *s.Multiple
			return math.Abs(q-math.Round(q)) < 1e-8
		}
		return true
	case "array":
		items, ok := value.([]any)
		if !ok || !s.validLength(len(items)) {
			return false
		}
		for _, v := range items {
			if !s.Items.Valid(v) {
				return false
			}
		}
		return true
	case "object", "map":
		obj, ok := value.(map[string]any)
		if !ok {
			return false
		}
		for _, key := range s.Required {
			if _, present := obj[key]; !present {
				return false
			}
		}
		for key, v := range obj {
			if rule, known := s.Properties[key]; known {
				if !rule.Valid(v) {
					return false
				}
			} else if s.Items != nil {
				if !s.Items.Valid(v) {
					return false
				}
			} else if s.Closed {
				return false
			}
		}
		return true
	case "union":
		if s.Tag != "" {
			obj, _ := value.(map[string]any)
			tag, ok := obj[s.Tag].(string)
			if !ok {
				return false
			}
			for _, c := range s.Alternatives {
				if slices.Contains(c.Tags, tag) {
					return c.Shape.Valid(value)
				}
			}
			for _, c := range s.Alternatives {
				if c.Pattern != "" && matches(c.Pattern, tag) {
					return c.Shape.Valid(value)
				}
			}
			return false
		}
		n := 0
		for _, c := range s.Alternatives {
			if c.Shape.Valid(value) {
				n++
			}
		}
		return n > 0 && (!s.OneOf || n == 1)
	}
	return false
}

func matches(pattern, value string) bool {
	if pattern == "" {
		return true
	}
	ok, err := regexp.MatchString(pattern, value)
	return err == nil && ok
}

func (s Shape) validLength(n int) bool {
	return uint64(n) >= s.MinLen && (s.MaxLen == nil || uint64(n) <= *s.MaxLen)
}

// Strings are used for IDs (also for APIs which return a numeric ID).
func (r Resource) Identifier(obj map[string]any) (string, error) {
	var id string
	switch v := obj[r.ID].(type) {
	case string:
		id = v
	case json.Number:
		if _, err := v.Int64(); err == nil {
			id = v.String()
		}
	}
	if !validID(id) {
		return "", fmt.Errorf("response has no usable %s", r.ID)
	}
	return id, nil
}

func validID(s string) bool {
	return strings.TrimSpace(s) != "" && s != "." && s != ".." && !strings.ContainsAny(s, "\x00\r\n")
}
