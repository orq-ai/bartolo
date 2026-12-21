package remote

import (
	"encoding/json"
	"testing"
)

func TestUnionValidation(t *testing.T) {
	t.Parallel()
	text := Shape{Kind: "string", MinLen: 1}
	constraint := Shape{Kind: "string", Pattern: "^acme:"}
	tool := Shape{Kind: "union", Tag: "kind", OneOf: true, Alternatives: []Choice{
		{Pattern: "^acme:", Shape: Shape{Kind: "object", Required: []string{"kind"}, Properties: map[string]Shape{"kind": constraint}}},
		{Tags: []string{"acme:web", "web"}, Shape: Shape{Kind: "object", Required: []string{"query"}, Properties: map[string]Shape{"query": text}}},
	}}
	numeric := Shape{Kind: "union", OneOf: true, Alternatives: []Choice{{Shape: Shape{Kind: "integer"}}, {Shape: Shape{Kind: "number"}}}}
	for _, tc := range []struct {
		name  string
		shape Shape
		value any
		valid bool
	}{
		{"explicit beats pattern", tool, map[string]any{"kind": "acme:web"}, false},
		{"alias", tool, map[string]any{"kind": "web", "query": "q"}, true},
		{"pattern", tool, map[string]any{"kind": "acme:other"}, true},
		{"unmapped", tool, map[string]any{"kind": "new"}, false},
		{"missing tag", tool, map[string]any{"query": "q"}, false},
		{"overlap", numeric, json.Number("2"), false},
		{"single alternative", numeric, json.Number("0.5"), true},
		{"wrong type", numeric, "1", false},
		{"anyOf", Shape{Kind: "union", Alternatives: numeric.Alternatives}, int64(1), true},
		{"nullable", Shape{Kind: "integer", Nullable: true}, nil, true},
		{"closed", Shape{Kind: "object", Closed: true}, map[string]any{"other": true}, false},
		{"runes", Shape{Kind: "string", MinLen: 2}, "é", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.shape.Valid(tc.value); got != tc.valid {
				t.Fatalf("got %t, expected %t", got, tc.valid)
			}
		})
	}
}

func TestNestedComparison(t *testing.T) {
	t.Parallel()
	item := Shape{Kind: "object", Names: map[string]string{"pageCount": "page_count", "other": "other"}, Properties: map[string]Shape{"pageCount": {Kind: "integer"}, "other": {Kind: "boolean"}}}
	s := Shape{Kind: "map", Items: &Shape{Kind: "array", Items: &item}}
	desired := map[string]any{"a": []any{map[string]any{"pageCount": int64(27)}}}
	actual := map[string]any{"a": []any{map[string]any{"pageCount": json.Number("27"), "other": true, "id": "key"}}}
	if !s.Matches(desired, actual) {
		t.Error("server defaults or read-only values caused drift")
	}
	for _, drift := range []map[string]any{
		{"a": []any{map[string]any{"pageCount": json.Number("28")}}},
		{"a": []any{map[string]any{}}},
		{"a": []any{}},
		{"a": actual["a"], "b": []any{}},
	} {
		if s.Matches(desired, drift) {
			t.Errorf("missed drift in %v", drift)
		}
	}
}
