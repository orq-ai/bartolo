package spec

import (
	"strings"
	"testing"
)

func TestAddOperations(t *testing.T) {
	t.Parallel()
	base := []byte(`openapi: 3.0.3
info: {title: Test, version: "1"}
paths:
  /books:
    get: {operationId: list, responses: {"200": {description: OK}}}
components:
  schemas:
    Book: {type: object, properties: {id: {type: string}}}
`)
	added := `paths:
  /books:
    post:
      operationId: create
      responses:
        "201":
          description: Created
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Result"}
components:
  schemas:
    Result:
      type: object
      properties:
        book: {$ref: "#/components/schemas/Book"}
`
	for _, tc := range []struct{ name, extra, wantErr string }{
		{"new method", added, ""},
		{"new path", strings.Replace(added, "/books:", "/favorites:", 1), ""},
		{"duplicate ID", strings.Replace(added, "operationId: create", "operationId: list", 1), "duplicate operationId"},
		{"existing method", strings.Replace(added, "post:", "get:", 1), "cannot replace"},
		{"redefine type", strings.Replace(added, "Result:", "Book:", 1), "cannot replace"},
		{"change base path parameters", "paths: {/books: {parameters: []}}", "existing path"},
		{"override server", "servers: []", "only paths and components"},
		{"no operations", "components: {}", "no operations"},
		{"multiple documents", added + "---\npaths: {}", "exactly one"},
		{"bad paths", "paths: []", "mapping"},
		{"unrecognized method", "paths: {/books: {psot: {}}}", "unsupported path entry"},
		{"missing ID", "paths: {/books: {delete: {}}}", "operationId"},
		{"duplicate fragment", added + added, "duplicate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, err := addOperations(base, []byte(tc.extra))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			doc, err := Load(data, true)
			if err != nil {
				t.Fatal(err)
			}
			if doc.Paths.Find("/books").Get.OperationID != "list" || doc.Components.Schemas["Result"].Value.Properties["book"].Value != doc.Components.Schemas["Book"].Value {
				t.Fatal("lost upstream operation or schema reference")
			}
		})
	}
}
