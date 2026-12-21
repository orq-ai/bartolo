package sdkmodel

import (
	"strings"
	"testing"
)

const diffBase = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /things:
    get:
      x-sdk-group: things
      x-sdk-name: list
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: array, items: {$ref: "#/components/schemas/Thing"}}
    post:
      x-sdk-group: things
      x-sdk-name: create
      requestBody:
        content:
          application/json:
            schema: {$ref: "#/components/schemas/ThingInput"}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Thing"}
components:
  schemas:
    Thing:
      type: object
      required: [id]
      properties:
        id: {type: string}
        state: {type: string, enum: [on, off]}
        size: {oneOf: [{type: string}, {type: integer}]}
    ThingInput:
      type: object
      properties:
        name: {type: string}
`

// edit applies replacements to the base document.
func edit(t *testing.T, replacements ...string) string {
	t.Helper()
	out := diffBase
	for i := 0; i < len(replacements); i += 2 {
		if !strings.Contains(out, replacements[i]) {
			t.Fatalf("the base document has no %q", replacements[i])
		}
		out = strings.Replace(out, replacements[i], replacements[i+1], 1)
	}
	return out
}

func TestUnionChanges(t *testing.T) {
	m := func(tag string, exclusive bool) *Model {
		v := &Variant{Type: Ref{Type: &Type{Name: "Cat", Kind: KindObject}}, Tags: []string{tag}}
		return &Model{Types: []*Type{{Name: "Pet", Kind: KindUnion, OneOf: exclusive, Variants: []*Variant{v}, Discriminator: &Discriminator{Property: "kind"}}}}
	}
	old := m("cat", true)
	for _, next := range []*Model{m("kitten", true), m("cat", false)} {
		if got := Bump(Diff(old, next)); got != "major" {
			t.Errorf("expected a breaking union change, got %q", got)
		}
	}
	next := m("cat", true)
	next.Types[0].Variants[0].Tags = append(next.Types[0].Variants[0].Tags, "kitten")
	if got := Bump(Diff(old, next)); got != "minor" {
		t.Errorf("new alias should be additive, got %q", got)
	}
}

func TestDiff(t *testing.T) {
	tests := []struct {
		name string
		edit []string
		want []string
		bump string
	}{
		{name: "no change", bump: "none"},
		{
			name: "default on a later allOf member",
			edit: []string{
				"    ThingInput:\n      type: object\n      properties:\n        name: {type: string}",
				"    ThingInput:\n      allOf:\n        - {type: object, properties: {name: {type: string}}}\n        - {type: object, properties: {name: {type: string, default: volatile}}}",
			},
			want: []string{`breaking: type ThingInput: field "name" default changed`},
			bump: "major",
		},
		{
			name: "default values affect requests and responses",
			edit: []string{
				"name: limit, in: query, schema: {type: integer}", "name: limit, in: query, schema: {type: integer, default: 0}",
				"name: {type: string}", "name: {type: string, default: private}",
				"id: {type: string}", "id: {type: string, default: dynamic}",
			},
			want: []string{
				`breaking: operation things.list: query parameter "limit" default changed`,
				`breaking: type Thing: field "id" default changed`,
				`breaking: type ThingInput: field "name" default changed`,
			},
			bump: "major",
		},
		{
			name: "parameter SDK alias changes the caller API without changing the wire name",
			edit: []string{"name: limit, in: query", "name: limit, in: query, x-speakeasy-name-override: max_results"},
			want: []string{`breaking: operation things.list: query parameter "limit" renamed from "limit" to "max_results"`},
			bump: "major",
		},
		{
			name: "a description is not part of the surface",
			edit: []string{"description: ok", "description: fine"},
			bump: "none",
		},
		{
			name: "Rust and Ruby overrides change only their own public methods",
			edit: []string{"x-sdk-name: list", "x-sdk-name: list\n      x-sdk-rust: {name: fetch}\n      x-sdk-ruby: {ignore: true}"},
			want: []string{
				"breaking: operation things.list: ruby method things.list removed",
				"breaking: operation things.list: rust method is things.fetch, was things.list",
			},
			bump: "major",
		},
		{
			name: "operation removed",
			edit: []string{"x-sdk-name: create", "x-sdk-name: add"},
			want: []string{
				"compatible: operation things.add: added",
				"breaking: operation things.create: removed",
			},
			bump: "major",
		},
		{
			name: "a format that leaves the SDK's type alone",
			edit: []string{"id: {type: string}", "id: {type: string, format: ulid}"},
			bump: "none",
		},
		{
			name: "a format that changes the SDK's type",
			edit: []string{"id: {type: string}", "id: {type: string, format: date-time}"},
			want: []string{`breaking: type Thing: field "id" is string(date-time), was string`},
			bump: "major",
		},
		{
			name: "optional parameter added",
			edit: []string{
				"- {name: limit, in: query, schema: {type: integer}}",
				"- {name: limit, in: query, schema: {type: integer}}\n        - {name: after, in: query, schema: {type: string}}",
			},
			want: []string{`compatible: operation things.list: optional query parameter "after" added`},
			bump: "minor",
		},
		{
			name: "parameter made required and retyped",
			edit: []string{
				"- {name: limit, in: query, schema: {type: integer}}",
				"- {name: limit, in: query, required: true, schema: {type: string}}",
			},
			want: []string{`breaking: operation things.list: query parameter "limit" is string, was integer`},
			bump: "major",
		},
		{
			name: "request body made required",
			edit: []string{"      requestBody:\n", "      requestBody:\n        required: true\n"},
			want: []string{"breaking: operation things.create: request body is now required"},
			bump: "major",
		},
		{
			name: "return type changed",
			edit: []string{
				`schema: {type: array, items: {$ref: "#/components/schemas/Thing"}}`,
				`schema: {$ref: "#/components/schemas/Thing"}`,
			},
			want: []string{"breaking: operation things.list: response 200 returns Thing, was [Thing]"},
			bump: "major",
		},
		{
			name: "required field added to a request type",
			edit: []string{
				"    ThingInput:\n      type: object\n",
				"    ThingInput:\n      type: object\n      required: [name]\n",
			},
			want: []string{`breaking: type ThingInput: field "name" is now required`},
			bump: "major",
		},
		{
			name: "field of a response type made optional",
			edit: []string{"      required: [id]\n", ""},
			want: []string{`breaking: type Thing: field "id" is now optional`},
			bump: "major",
		},
		{
			name: "field added and enum value added",
			edit: []string{
				"enum: [on, off]}", "enum: [on, off, idle]}\n        color: {type: string}",
			},
			want: []string{
				`compatible: type Thing: field "color" added`,
				`compatible: type ThingState: value "idle" added`,
			},
			bump: "minor",
		},
		{
			name: "enum value and union variant removed",
			edit: []string{
				"enum: [on, off]}", "enum: [on]}",
				"oneOf: [{type: string}, {type: integer}]", "oneOf: [{type: string}, {type: boolean}]",
			},
			want: []string{
				"breaking: type ThingSize: variant integer removed",
				"compatible: type ThingSize: variant boolean added",
				`breaking: type ThingState: value "off" removed`,
			},
			bump: "major",
		},
		{
			name: "field removed and type removed",
			edit: []string{"        state: {type: string, enum: [on, off]}\n", ""},
			want: []string{
				`breaking: type Thing: field "state" removed`,
				"breaking: type ThingState: removed",
			},
			bump: "major",
		},
	}
	old := buildData(t, []byte(diffBase), Options{})
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			updated := buildData(t, []byte(edit(t, test.edit...)), Options{})
			changes := Diff(old, updated)
			var got []string
			for _, change := range changes {
				got = append(got, change.String())
			}
			if strings.Join(got, "\n") != strings.Join(test.want, "\n") {
				t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(test.want, "\n"))
			}
			if bump := Bump(changes); bump != test.bump {
				t.Errorf("bump = %s, want %s", bump, test.bump)
			}
		})
	}
}
