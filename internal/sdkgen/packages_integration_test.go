//go:build integration

package sdkgen

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestPackageConsumers builds actual standalone distributions and exercises
// public methods over HTTP. CI selects the language for the installed tools.
func TestPackageConsumers(t *testing.T) {
	cases := []struct{ name, spec string }{
		{"health", "testdata/health.yaml"},
		{"unions", "testdata/unions.yaml"},
		{"widgets", fixture},
		{"formats", "testdata/formats.yaml"},
		{"forms", "../../sdk-tests/options.yaml"},
		{"shelf", "../../website/public/openapi.yaml"},
		{"orq", "../../testdata/orq/openapi.json"},
		{"preview", ""},
	}
	for _, lang := range []string{"php", "java", "kotlin", "csharp", "unity", "swift", "dart", "elixir"} {
		t.Run(lang, func(t *testing.T) {
			var unityDLL []byte
			if lang == "unity" {
				unityDLL = unityNewtonsoft(t)
			}
			for _, tc := range cases {
				if tc.name == "health" && lang != "dart" && lang != "elixir" {
					continue
				}
				t.Run(tc.name, func(t *testing.T) {
					var data []byte
					if tc.name == "preview" {
						data = previewSchema(t)
					} else {
						var err error
						data, err = os.ReadFile(tc.spec)
						if err != nil {
							t.Fatal(err)
						}
					}
					cfg, err := InitConfig(tc.name, []string{lang})
					if err != nil {
						t.Fatal(err)
					}
					dir := t.TempDir()
					cfg.Languages.PackageConfig(lang).Output = dir
					if tc.name == "shelf" {
						cfg.ExtraSpec = "../../website/public/extra.yaml"
					}
					plans := renderTargets(t, cfg, string(data))
					if err := WriteAll(plans); err != nil {
						t.Fatal(err)
					}
					server := httptest.NewServer(packageContract(t))
					defer server.Close()
					endpoint := server.URL + "/v1"
					if tc.name == "orq" {
						endpoint = server.URL
					}
					pkg := consumer{t, dir, tc.name, lang, endpoint}
					switch lang {
					case "dart":
						pkg.copy(".dart", "bin/check.dart")
						pkg.run("dart", "pub", "get")
						pkg.run("dart", "analyze", "--fatal-infos")
						pkg.run("dart", "run", "--enable-asserts", "bin/check.dart")
					case "elixir":
						pkg.copy(".exs", "check.exs")
						pkg.run("mix", "deps.get")
						pkg.run("mix", "compile", "--warnings-as-errors")
						pkg.run("mix", "run", "check.exs")
					case "php":
						pkg.copy(".php", "consumer.php")
						pkg.run("composer", "validate", "--no-check-publish", "--no-interaction")
						pkg.run("composer", "dump-autoload", "--classmap-authoritative", "--no-interaction", "--no-plugins")
						pkg.run("php", "-d", "zend.assertions=1", "-d", "assert.exception=1", "-d", "error_reporting=-1", "consumer.php")
					case "java", "kotlin":
						pkg.jvm()
					case "swift":
						pkg.swift()
					case "csharp", "unity":
						pkg.dotnet(unityDLL)
					}
				})
			}
		})
	}
}

// Compile the same checksum-pinned Orq release candidate as the migration
// suite. It has case-colliding components, java.lang names, and a union
// containing both mapped tags and a provider-prefixed pattern.
func previewSchema(t *testing.T) []byte {
	t.Helper()
	var releases struct {
		Preview struct {
			Commit string `json:"node_commit"`
			Digest string `json:"openapi_sha256"`
		}
	}
	data, err := os.ReadFile("../../sdk-tests/releases.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &releases); err != nil {
		t.Fatal(err)
	}
	url := "https://raw.githubusercontent.com/orq-ai/orq-node/" + releases.Preview.Commit + "/openapi.yaml"
	spec, err := exec.CommandContext(t.Context(), "curl", "-fsSL", "--retry", "3", url).Output()
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(spec)) != releases.Preview.Digest {
		t.Fatal("OpenAPI schema checksum mismatch")
	}
	return spec
}

type consumer struct {
	t                    *testing.T
	dir, name, lang, url string
}

func (c consumer) run(command string, args ...string) {
	c.t.Helper()
	cmd := exec.CommandContext(c.t.Context(), command, args...)
	cmd.Dir = c.dir
	cmd.Env = append(os.Environ(), "SDK_URL="+c.url, "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1")
	if out, err := cmd.CombinedOutput(); err != nil {
		c.t.Fatalf("%s %v: %v\n%s", command, args, err, out)
	}
}

func (c consumer) file(name string, data []byte) {
	c.t.Helper()
	path := filepath.Join(c.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		c.t.Fatal(err)
	}
}

func (c consumer) copy(ext, dest string) {
	c.t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "consumers", c.name+ext))
	if err != nil {
		c.t.Fatal(err)
	}
	c.file(dest, data)
}

func (c consumer) jvm() {
	main := "Consumer"
	if c.lang == "kotlin" {
		c.copy(".kt", "src/main/kotlin/Consumer.kt")
		main = "ConsumerKt"
	} else {
		c.copy(".java", "src/main/java/Consumer.java")
	}
	c.run("mvn", "-B", "-q", "package", "dependency:build-classpath", "-Dmdep.outputFile=cp.txt")
	cp, err := os.ReadFile(filepath.Join(c.dir, "cp.txt"))
	if err != nil {
		c.t.Fatal(err)
	}
	artifact := c.name + "-sdk"
	if c.lang == "kotlin" {
		artifact += "-kotlin"
	}
	jar := fmt.Sprintf("target/%s-0.1.0.jar", artifact)
	c.run("java", "-ea", "-cp", jar+string(os.PathListSeparator)+strings.TrimSpace(string(cp)), main)
}

func packageContract(t *testing.T) http.HandlerFunc {
	rest := clientContract(t)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/echo":
			const message = `{"pet":{"pet-kind":"dog","name":"Spot"},"values":["seven",7,false],"units":{"unit":"hour","amount":2},"implicit":{"pet-kind":"Dog","name":"Scout"},"detail":{"points":42},"tool":{"kind":"openai:web_search"},"color":"red"}`
			var got, want any
			if err := json.Unmarshal([]byte(message), &want); err != nil {
				t.Error(err)
			}
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Error(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("union round trip: got %#v, want %#v", got, want)
			}
			// The response uses an alias, nested known and future tags, and the other string pattern.
			response := strings.Replace(message, `"dog"`, `"kitten","friends":[{"pet-kind":"dog","name":"Jo"},{"pet-kind":"ferret","name":"New","future":true}]`, 1)
			fmt.Fprint(w, strings.Replace(response, `"red"`, `"#ff0000"`, 1))
		case "GET /v1/health":
			if r.Header.Get("X-Retry") == "yes" {
				w.Header().Set("Retry-After", time.Now().UTC().Add(time.Minute).Format(http.TimeFormat))
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "GET /v1/future":
			fmt.Fprint(w, `{"pet-kind":"ferret","name":"New","future":true}`)
		case "GET /v1/books":
			if r.URL.Query().Get("limit") != "5" {
				t.Error("wrong limit")
			}
			fmt.Fprint(w, `[{"id":"b1","title":"Dune"}]`)
		case "POST /v1/books":
			var book struct{ Title string }
			if err := json.NewDecoder(r.Body).Decode(&book); err != nil || book.Title != "Dune" {
				t.Errorf("create book: %v %v", book, err)
			}
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"id":"b1","title":"Dune"}`)
		case "GET /v1/books/b1", "GET /v1/featured":
			fmt.Fprint(w, `{"id":"b1","title":"Dune"}`)
		default:
			rest.ServeHTTP(w, r)
		}
	}
}

func (c consumer) swift() {
	product := strings.ToUpper(c.name[:1]) + c.name[1:] + "Sdk"
	c.file("consumer/Package.swift", []byte(fmt.Sprintf(`// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "Consumer",
    platforms: [.macOS(.v12)],
    dependencies: [.package(name: "generated", path: "..")],
    targets: [.executableTarget(name: "App", dependencies: [.product(name: %q, package: "generated")])]
)
`, product)))
	c.copy(".swift", "consumer/Sources/App/main.swift")
	c.run("swift", "run", "-j", "2", "--package-path", "consumer", "-Xswiftc", "-warnings-as-errors", "App")
}

// TestWebSDKConsumers runs in sdk-tests/native.sh with the same TypeScript and
// Pydantic installations used by the rest of the package tests.
func TestWebSDKConsumers(t *testing.T) {
	for _, tc := range []struct{ name, path, extra string }{
		{"unions", "testdata/unions.yaml", ""},
		{"shelf", "../../website/public/openapi.yaml", "../../website/public/extra.yaml"},
	} {
		for _, lang := range []string{"typescript", "python"} {
			t.Run(tc.name+"/"+lang, func(t *testing.T) {
				data, err := os.ReadFile(tc.path)
				if err != nil {
					t.Fatal(err)
				}
				cfg, err := InitConfig(tc.name, []string{lang})
				if err != nil {
					t.Fatal(err)
				}
				dir := t.TempDir()
				cfg.Languages.PackageConfig(lang).Output = dir
				cfg.ExtraSpec = tc.extra
				if err := WriteAll(renderTargets(t, cfg, string(data))); err != nil {
					t.Fatal(err)
				}
				server := httptest.NewServer(packageContract(t))
				defer server.Close()
				pkg := consumer{t, dir, tc.name, lang, server.URL + "/v1"}
				if lang == "typescript" {
					pkg.copy(".ts", "consumer.ts")
					pkg.run("tsc", "--strict", "--target", "ES2022", "--module", "Node16", "--outDir", "build", "consumer.ts")
					pkg.run("node", "build/consumer.js")
				} else {
					pkg.copy(".py", "src/consumer.py")
					pkg.run("python", "-Werror", "src/consumer.py")
				}
			})
		}
	}
}
