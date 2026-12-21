//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func testProviderRecovery(t *testing.T, ordinary string) {
	keyed := infraModule(t, targetTerraform,
		"create: createBook", "create: createBook\n    idempotent_create: true\n    input_only: [path, access, aliases]",
		"        edition:", "        path: {type: string}\n        aliases: {type: array, items: {type: string}}\n        edition:")
	infraRun(t, keyed, []string{"GOWORK=off"}, 0, "go", "mod", "tidy")
	infraRun(t, keyed, []string{"GOWORK=off"}, 0, "go", "build", "-o", "terraform-provider-shelf", ".")
	for _, bin := range []string{"terraform", "tofu"} {
		for _, replay := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/keyed=%t", bin, replay), func(t *testing.T) {
				dir := ordinary
				if replay {
					dir = keyed
				}
				var mu sync.Mutex
				mode := "disconnect"
				setMode := func(value string) { mu.Lock(); defer mu.Unlock(); mode = value }
				keys := map[string]bool{}
				posts := 0
				var book map[string]any
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					switch r.Method {
					case "POST":
						posts++
						key := r.Header.Get("Idempotency-Key")
						if key == "" || (replay && key != "creation-a" && key != "creation-b") {
							t.Errorf("wrong key: %q", key)
						}
						if !keys[key] {
							if book != nil {
								t.Error("duplicated create")
							}
							keys[key] = true
							if err := json.NewDecoder(r.Body).Decode(&book); err != nil {
								t.Error(err)
							}
							if _, ok := book["idempotency_key"]; ok {
								t.Error("key leaked into body")
							}
							book["id"] = "kept"
							delete(book, "path")
							if replay {
								delete(book, "access")
								delete(book, "aliases")
							}
							book["tags"] = []string{"default"}
							book["details"] = map[string]any{"pageCount": 12, "illustrated": false}
						}
						if mode == "disconnect" {
							conn, _, err := w.(http.Hijacker).Hijack()
							if err != nil {
								t.Error(err)
								return
							}
							_ = conn.Close()
							return
						}
					case "GET":
						if mode == "missing-once" {
							mode = "ok"
							http.NotFound(w, r)
							return
						}
						if mode == "read-fails" {
							http.Error(w, "private details", 403)
							return
						}
					case "DELETE":
						book = nil
						w.WriteHeader(204)
						return
					case "PATCH":
						var input map[string]any
						if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
							t.Error(err)
						}
						if _, ok := input["details"]; ok {
							t.Error("nested server default was sent by PATCH")
						}
						if _, ok := input["tags"]; ok {
							t.Error("server default was echoed by PATCH")
						}
						book["title"] = input["title"]
					default:
						t.Error(r.Method)
					}
					if book == nil {
						http.NotFound(w, r)
						return
					}
					if err := json.NewEncoder(w).Encode(book); err != nil {
						t.Error(err)
					}
				}))
				defer srv.Close()
				work := t.TempDir()
				write := func(name, value string) {
					t.Helper()
					if err := os.WriteFile(filepath.Join(work, name), []byte(value), 0600); err != nil {
						t.Fatal(err)
					}
				}
				write("dev.tfrc", fmt.Sprintf(`provider_installation {
 dev_overrides { "registry.terraform.io/local/shelf" = %q }
 direct {}
}`, dir))
				cfg := func(title, edition, key string) {
					opts := ""
					if replay {
						opts = fmt.Sprintf(" idempotency_key = %q\n path = \"/library A\"\n access = jsonencode({kind=\"public\"})\n aliases = [\"book\"]", key)
					}
					write("main.tf", fmt.Sprintf(`terraform {
 required_providers {
  shelf = { source = "registry.terraform.io/local/shelf" }
 }
}
resource "shelf_book" "reading" {
 title = %q
 edition = %q
%s
}
`, title, edition, opts))
				}
				env := []string{"TF_CLI_CONFIG_FILE=" + filepath.Join(work, "dev.tfrc"), "TF_IN_AUTOMATION=true", "TF_INPUT=0", "TF_DATA_DIR=" + filepath.Join(work, "tfdata"), "CHECKPOINT_DISABLE=1", "SHELF_BASE_URL=" + srv.URL}
				tf := func(status int, args ...string) string {
					t.Helper()
					return infraRun(t, work, env, status, bin, args...)
				}
				apply := func(want int) string { t.Helper(); return tf(want, "apply", "-no-color", "-auto-approve") }
				plan := func(want int) string { t.Helper(); return tf(want, "plan", "-no-color", "-detailed-exitcode") }
				const name = "shelf_book.reading"
				cfg("first", "paperback", "creation-a")
				out := apply(1)
				if !strings.Contains(out, "Create failed") {
					t.Fatal(out)
				}
				setMode("ok")
				if !replay {
					if out := plan(1); !strings.Contains(out, "Create outcome unknown") {
						t.Fatal(out)
					}
					for _, args := range [][]string{
						{"apply", "-no-color", "-refresh=false", "-auto-approve"},
						{"destroy", "-no-color", "-refresh=false", "-auto-approve"},
					} {
						if out := tf(1, args...); !strings.Contains(out, "Create outcome unknown") {
							t.Fatal(out)
						}
					}
					if out := apply(1); !strings.Contains(out, "Create outcome unknown") {
						t.Fatal(out)
					}
					tf(0, "state", "rm", name)
					tf(0, "import", "-no-color", name, "kept")
				} else {
					setMode("read-fails")
					if out := apply(0); !strings.Contains(out, "awaiting verification") || strings.Contains(out, "private details") {
						t.Fatal(out)
					}
					if out := plan(1); !strings.Contains(out, "Read failed") {
						t.Fatal(out)
					}
					setMode("ok")
				}
				plan(0)
				setMode("missing-once")
				plan(0)
				if replay {
					tf(0, "state", "rm", name)
					for _, invalid := range []string{"access=%7B%22kind%22%3A%22member%22%7D", "aliases=17", "path=a&path=b", "title=override"} {
						if out := tf(1, "import", "-no-color", name, "kept?"+invalid); !strings.Contains(out, "Invalid import options") {
							t.Fatal(out)
						}
					}
					tf(0, "import", "-no-color", name, "kept?path=%2Flibrary+A&idempotency_key=creation-a&access=%7B%22kind%22%3A%22public%22%7D&aliases=%5B%22book%22%5D")
					plan(0)
					cfg("next", "paperback", "creation-a")
					apply(0)
					plan(0)
					cfg("next", "hardcover", "creation-a")
					if out := plan(1); !strings.Contains(out, "New creation key required") {
						t.Fatal(out)
					}
					cfg("next", "hardcover", "creation-b")
					apply(0)
					plan(0)
				}
				tf(0, "destroy", "-no-color", "-auto-approve")
				mu.Lock()
				defer mu.Unlock()
				if book != nil || replay && (len(keys) != 2 || posts != 5) || !replay && (len(keys) != 1 || posts != 1) {
					t.Fatalf("posts=%d, distinct creates=%d, remaining book=%v", posts, len(keys), book != nil)
				}
			})
		}
	}
}
