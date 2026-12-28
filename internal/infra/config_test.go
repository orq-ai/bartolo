package infra

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/orq-ai/bartolo/internal/spec"
)

func TestContracts(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("../../website/public/managed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	base := string(source)
	change := func(from, to string) string {
		t.Helper()
		if !strings.Contains(base, from) {
			t.Fatal(from)
		}
		return strings.Replace(base, from, to, 1)
	}
	with := func(value string) string { return change("replace: [edition]", value) }
	dataSource := base[:strings.Index(base, "    create:")] + "    read: getBook\n" + base[strings.Index(base, "paths:\n"):]
	both := Config{Terraform: &Terraform{}, Operator: &Operator{}}
	for _, tc := range []struct {
		name, src string
		cfg       Config
		want      string
	}{
		{"missing mapping", base[strings.Index(base, "openapi:"):strings.Index(base, "x-bartolo-")] + base[strings.Index(base, "paths:\n"):], both, "declare resources"},
		{"read only", dataSource, Config{Terraform: &Terraform{}}, ""},
		{"read only controller", dataSource, both, "at least one managed resource"},
		{"ambiguous override", base, Config{Terraform: &Terraform{}, Resources: map[string]Mapping{"book": {Read: "getBook"}}}, "defined in both"},
		{"missing delete", change("delete: deleteBook", ""), both, "managed resources require"},
		{"unknown method", change("create: createBook", "create: typo"), both, "unknown operationId"},
		{"wrong method", change("update: updateBook", "update: getBook"), both, "expected PATCH PUT"},
		{"wrong parent", change("  /books:", "  /orgs/{org}/books:"), both, "path parameters"},
		{"unknown key", with("renamed: [title]"), both, "unknown field"},
		{"missing id path", with("id_param: key"), both, "id_param"},
		{"unreadable id", with("id: missing"), both, "readable string or integer"},
		{"bad id type", change("id: { type: string, readOnly: true }", "id: { type: boolean, readOnly: true }"), both, "readable string or integer"},
		{"unsafe image", base, Config{Operator: &Operator{Image: "acme/controller:tag\nprivileged: true"}}, "operator.image"},
		{"missing image tag", base, Config{Operator: &Operator{Image: "registry.example.org/controllers/manager"}}, "operator.image"},
		{"pinned image", base, Config{Operator: &Operator{Image: "registry.example.org/controllers/manager@sha256:" + strings.Repeat("a", 64)}}, ""},
		{"key without create", strings.Replace(dataSource, "read: getBook", "read: getBook\n    idempotent_create: true", 1), Config{Terraform: &Terraform{}}, "idempotent_create"},
		{"required resource envelope", change("      description: A book\n      content:\n        application/json:\n          schema: { $ref: \"#/components/schemas/Book\" }", "      description: A book\n      content:\n        application/json:\n          schema: {type: object, required: [book], properties: {book: { $ref: \"#/components/schemas/Book\" }}}"), both, ""},
		{"bad envelope", with("response_path: data.book"), both, "response_path"},
		{"typo in fields", with("replace: [edtion]"), both, "unknown replace"},
		{"typo in sensitive", with("sensitive: [tokne]"), both, "unknown sensitive"},
		{"ignore required", with("ignore: [title]"), both, "cannot ignore required"},
		{"sensitive input", with("sensitive: [title]"), both, "sensitive input"},
		{"nested secret", change("illustrated: { type: boolean }", "password: { type: string, writeOnly: true }"), both, "sensitive input"},
		{"no update", change("update: updateBook", ""), both, ""},
		{"read only nested field", change("illustrated: { type: boolean }", "generated: { type: string, readOnly: true }"), both, ""},
		{"invalid registry suffix", base, Config{Terraform: &Terraform{Address: "registry.terraform.io/local/other"}}, "must end in"},
		{"unsafe path", change("  /books:", "  /../books:"), both, "unsafe path"},
		{"normal", base, both, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, err := spec.Load([]byte(tc.src), true)
			if err != nil {
				t.Fatal(err)
			}
			result, err := tc.cfg.Render(doc, "shelf", "", "")
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("expected %q, got %v", tc.want, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			again, err := tc.cfg.Render(doc, "shelf", "", "")
			if err != nil || !reflect.DeepEqual(result, again) {
				t.Fatalf("non-deterministic generation: %v", err)
			}
			if tc.name == "read only" {
				if _, ok := result[0].Files["docs/resources/book.md"]; ok {
					t.Error("unexpected managed resource")
				}
				if len(result[0].Files["docs/data-sources/book.md"]) == 0 {
					t.Error("missing data source")
				}
			}
			if tc.name == "pinned image" && !bytes.Contains(result[0].Files["deploy/controller.yaml"], []byte(tc.cfg.Operator.Image)) {
				t.Fatal("configured image was not rendered")
			}
			if tc.name == "read only nested field" && bytes.Contains(result[1].Files["deploy/crds.yaml"], []byte("generated:")) {
				t.Fatal("exposed a nested read-only field")
			}
		})
	}
}
