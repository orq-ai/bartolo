//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orq-ai/bartolo/internal/infra"
)

func infraRun(t *testing.T, dir string, env []string, status int, cmd string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, cmd, args...)
	c.Dir = dir
	c.Env = append(os.Environ(), env...)
	data, err := c.CombinedOutput()
	if err != nil && c.ProcessState == nil {
		t.Fatal(err)
	}
	if c.ProcessState.ExitCode() != status {
		t.Fatalf("%s %v expected %d, got %v\n%s", cmd, args, status, err, data)
	}
	return string(data)
}

func infraModule(t *testing.T, target string, edits ...string) string {
	t.Helper()
	spec, err := filepath.Abs("website/public/managed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), target)
	cfg := &ProjectConfig{AppName: "shelf", Config: infra.Config{}}
	if len(edits) > 0 {
		data, err := os.ReadFile(spec)
		if err != nil {
			t.Fatal(err)
		}
		spec = filepath.Join(filepath.Dir(dir), "managed.yaml")
		if err := os.WriteFile(spec, []byte(strings.NewReplacer(edits...).Replace(string(data))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if target == targetOperator {
		cfg.Operator = &infra.Operator{Output: dir, ResyncSeconds: 1}
	} else {
		cfg.Terraform = &infra.Terraform{Output: dir}
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(dir))
	if err := generateProject(spec, cfg, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Run the generated controller against a disposable Kubernetes API server
// with its own etcd. The real user kubeconfig is never used.
func TestOperatorLifecycle(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Fatal("set KUBEBUILDER_ASSETS with setup-envtest")
	}
	dir := infraModule(t, targetOperator, "create: createBook", "create: createBook\n    idempotent_create: true")
	b, err := os.ReadFile("testdata/infra/operator_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "operator_test.go"), b, 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{"GOWORK=off", "USE_EXISTING_CLUSTER=false", "KUBECONFIG=" + filepath.Join(dir, "absent")}
	infraRun(t, dir, env, 0, "go", "mod", "tidy")
	infraRun(t, dir, env, 0, "go", "build", "-o", "manager", ".")
	t.Log(infraRun(t, dir, env, 0, "go", "test", "-count=1", "-timeout=3m", "-v", "."))
}

func TestProviderLifecycle(t *testing.T) {
	dir := infraModule(t, targetTerraform)
	b, err := os.ReadFile("testdata/infra/provider_custom.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "custom.go"), b, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) { t.Helper(); infraRun(t, dir, []string{"GOWORK=off"}, 0, "go", args...) }
	run("mod", "tidy")
	run("vet", "./...")
	run("build", "-o", "terraform-provider-shelf", ".")
	t.Run("recovery", func(t *testing.T) { testProviderRecovery(t, dir) })
	for _, bin := range []string{"terraform", "tofu"} {
		t.Run(bin, func(t *testing.T) {
			var mu sync.Mutex
			var next, creates, updates, deletes int
			books := map[string]map[string]any{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if r.Header.Get("X-Library") != "local" {
					t.Error("missing custom transport header")
				}
				id := strings.TrimPrefix(r.URL.Path, "/books/")
				if r.Method == "POST" && r.URL.Path == "/books" {
					if r.Header.Get("Idempotency-Key") == "" {
						t.Error("missing idempotency key")
					}
					next++
					creates++
					id = fmt.Sprint(next)
					books[id] = map[string]any{"id": id}
				}
				obj := books[id]
				if obj == nil {
					http.NotFound(w, r)
					return
				}
				switch r.Method {
				case "POST", "PATCH":
					if r.Method == "PATCH" {
						updates++
					}
					var input map[string]any
					if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
						t.Error(err)
					}
					if input["title"] == "error" {
						http.Error(w, "secret server response", 400)
						return
					}
					for k, v := range input {
						obj[k] = v
					}
					if details, ok := obj["details"].(map[string]any); ok {
						details["serverField"] = 42
					}
				case "DELETE":
					deletes++
					delete(books, id)
					w.WriteHeader(204)
					return
				case "GET":
				default:
					t.Errorf("unexpected API call %s", r.Method)
				}
				if err := json.NewEncoder(w).Encode(obj); err != nil {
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
 dev_overrides {
  "registry.terraform.io/local/shelf" = %q
 }
 direct {}
}`, dir))
			config := func(title, edition, access string) {
				write("main.tf", fmt.Sprintf(`terraform {
 required_providers {
  shelf = { source = "registry.terraform.io/local/shelf" }
 }
}
provider "shelf" {}
resource "shelf_book" "reading" {
 title = %q
 edition = %q
 tags = ["novel", "test"]
 details = { page_count = 381, illustrated = false }
 access = jsonencode(%s)
}
data "shelf_library" "custom" {}
output "library" { value = data.shelf_library.custom.name }
data "shelf_book" "current" {
 id = shelf_book.reading.id
}
output "title" { value = data.shelf_book.current.title }
`, title, edition, access))
			}
			env := []string{"TF_CLI_CONFIG_FILE=" + filepath.Join(work, "dev.tfrc"), "TF_IN_AUTOMATION=true", "TF_INPUT=0", "TF_DATA_DIR=" + filepath.Join(work, "tfdata"), "CHECKPOINT_DISABLE=1", "SHELF_BASE_URL=" + srv.URL}
			tf := func(status int, args ...string) string {
				t.Helper()
				return infraRun(t, work, env, status, bin, args...)
			}
			apply := func() {
				t.Helper()
				tf(0, "apply", "-no-color", "-auto-approve")
				tf(0, "plan", "-no-color", "-detailed-exitcode")
			}
			config("Book", "paperback", `{kind="member"}`)
			if out := tf(1, "validate", "-no-color"); !strings.Contains(out, "Invalid access") {
				t.Fatal(out)
			}
			const member = `{kind="member", memberId="b13"}`
			config("Book", "paperback", member)
			tf(0, "validate", "-no-color")
			apply()
			if name := strings.TrimSpace(tf(0, "output", "-raw", "library")); name != "local" {
				t.Fatal(name)
			}
			config("error", "paperback", member)
			if out := tf(1, "apply", "-no-color", "-auto-approve"); strings.Contains(out, "secret server response") || !strings.Contains(out, "HTTP 400") {
				t.Fatal(out)
			}
			config("Revised", "paperback", member)
			apply()
			if out := tf(0, "output", "-raw", "title"); strings.TrimSpace(out) != "Revised" {
				t.Fatal(out)
			}
			mu.Lock()
			books["1"]["title"] = "manual edit"
			mu.Unlock()
			tf(2, "plan", "-no-color", "-detailed-exitcode")
			apply()
			tf(0, "state", "rm", "shelf_book.reading")
			tf(0, "import", "-no-color", "shelf_book.reading", "1")
			tf(0, "plan", "-no-color", "-detailed-exitcode")
			config("Revised", "hardcover", member)
			apply()
			mu.Lock()
			delete(books, "2")
			mu.Unlock()
			apply()
			tf(0, "destroy", "-no-color", "-auto-approve")
			mu.Lock()
			defer mu.Unlock()
			if creates != 3 || updates != 3 || deletes != 2 || len(books) != 0 {
				t.Fatalf("unexpected CRUD calls: creates=%d updates=%d deletes=%d remaining=%v", creates, updates, deletes, books)
			}
		})
	}
}
