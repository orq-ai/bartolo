package sdkmodel

import (
	"slices"
	"strings"
	"testing"
)

func TestDiffSDKSurface(t *testing.T) {
	const (
		id     = "id: {type: string}"
		method = "x-sdk-name: list"
		query  = "- {name: limit, in: query, schema: {type: integer}}"
		header = "- {name: limit, in: header, schema: {type: string}}"
		extra  = "\n      additionalProperties: {type: "
		auth   = "\n      security: "
	)
	response := func(code, kind string) string {
		return "responses:\n        '" + code + `':
          description: Another response
          content:
            application/json:
              schema: {type: ` + kind + "}"
	}
	tests := []struct {
		name, original, before, after, message, bump string
	}{
		{
			name: "property SDK rename", original: id, before: id,
			after:   "id: {type: string, x-sdk-name: identifier}",
			message: `field "id" renamed to "identifier"`, bump: "major",
		},
		{
			name: "language name", original: method, before: method,
			after:   method + "\n      x-sdk-python: {name: all}",
			message: "python method is things.all, was things.list", bump: "major",
		},
		{
			name: "language group", original: method, before: method,
			after:   method + "\n      x-sdk-go: {group: [things, admin]}",
			message: "go method is things.admin.list", bump: "major",
		},
		{
			name: "language ignored", original: method, before: method,
			after:   method + "\n      x-sdk-typescript: {ignore: true}",
			message: "typescript method things.list removed", bump: "major",
		},
		{
			name: "language added", original: method, after: method,
			before:  method + "\n      x-sdk-go: {ignore: true}",
			message: "go method things.list added", bump: "minor",
		},
		{
			name: "extra properties", original: "    Thing:",
			before: "    Thing:" + extra + "string}", after: "    Thing:" + extra + "integer}",
			message: "additional properties are integer, were string", bump: "major",
		},
		{
			name: "shared parameter name", original: query, before: query + "\n        " + header, after: header,
			message: `query parameter "limit" removed`, bump: "major",
		},
		{
			name: "error", original: "responses:", before: response("400", "string"), after: response("400", "integer"),
			message: "response 400 returns integer, was string", bump: "major",
		},
		{
			name: "second success", original: "responses:", before: response("201", "integer"), after: response("201", "string"),
			message: "response 201 returns string, was integer", bump: "major",
		},
		{
			name: "new auth", original: method, before: method + auth + "[]", after: method + auth + "[{key: []}]",
			message: "authentication requirements tightened", bump: "major",
		},
		{
			name: "new anonymous alternative", original: method, before: method + auth + "[{key: []}]",
			after: method + auth + "[{}, {key: []}]", message: "authentication requirements relaxed", bump: "minor",
		},
		{
			name: "auth OR becomes AND", original: method, before: method + auth + "[{a: []}, {b: []}]",
			after: method + auth + "[{a: [], b: []}]", message: "authentication requirements tightened", bump: "major",
		},
		{
			name: "scope added", original: method, before: method + auth + "[{token: [read]}]",
			after: method + auth + "[{token: [read, write]}]", message: "authentication requirements tightened", bump: "major",
		},
		{
			name: "equivalent auth alternatives", original: method,
			before: method + auth + "[{token: [read, write]}, {key: []}]",
			after:  method + auth + "[{key: []}, {token: [write, read]}]", bump: "none",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			old := buildData(t, []byte(edit(t, tc.original, tc.before)), Options{})
			updated := buildData(t, []byte(edit(t, tc.original, tc.after)), Options{})
			changes := Diff(old, updated)
			if Bump(changes) != tc.bump {
				t.Fatalf("changes = %v, want %s", changes, tc.bump)
			}
			if tc.message != "" && (len(changes) != 1 || !strings.Contains(changes[0].Message, tc.message)) {
				t.Fatalf("changes = %v, want %q", changes, tc.message)
			}
		})
	}
}

func TestDiffOrdersChangesWithinSubject(t *testing.T) {
	spec := edit(t, "      parameters:", `      parameters:
        - {name: page, in: query, schema: {type: string}}
        - {name: size, in: query, schema: {type: integer}}`)
	old := buildData(t, []byte(spec), Options{})
	updated := buildData(t, []byte(edit(t, "name: limit", "name: after")), Options{})
	const subject = "operation things.list"
	want := []Change{
		{Subject: subject, Severity: Breaking, Message: `query parameter "limit" removed`},
		{Subject: subject, Severity: Breaking, Message: `query parameter "page" removed`},
		{Subject: subject, Severity: Breaking, Message: `query parameter "size" removed`},
		{Subject: subject, Severity: Compatible, Message: `optional query parameter "after" added`},
	}
	for range 20 {
		if got := Diff(old, updated); !slices.Equal(got, want) {
			t.Fatalf("changes = %v, want %v", got, want)
		}
	}
}
