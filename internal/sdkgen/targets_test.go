package sdkgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPackageConfiguration(t *testing.T) {
	for _, tc := range []struct {
		lang, pkg, namespace, manifest, client, method string
	}{
		{"php", "example/shelf", `Example\Shelf`, "composer.json", "src/Client.php", "lookup("},
		{"java", "shelf-api", "dev.example.shelf", "pom.xml", "src/main/java/dev/example/shelf/Library.java", "lookup("},
		{"kotlin", "shelf-api", "dev.example.shelf", "pom.xml", "src/main/kotlin/dev/example/shelf/Library.kt", "lookup("},
		{"csharp", "Shelf.API", "Example.Shelf", "Sdk.csproj", "Generated/Client.cs", "LookupAsync("},
		{"unity", "com.example.shelf", "Example.Shelf", "package.json", "Runtime/Client.cs", "LookupAsync("},
		{"swift", "shelf-api", "ShelfAPI", "Package.swift", "Sources/ShelfAPI/Client.swift", "lookup("},
		{"dart", "shelf_api", "", "pubspec.yaml", "lib/src/client.dart", "lookup("},
		{"elixir", "shelf_api", "Example.Shelf", "mix.exs", "lib/shelf_api/services.ex", "lookup("},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			cfg, err := InitConfig("demo", []string{tc.lang})
			if err != nil {
				t.Fatal(err)
			}
			target := cfg.Languages.PackageConfig(tc.lang)
			target.Output = t.TempDir()
			target.Package, target.Namespace, target.ClientName = tc.pkg, tc.namespace, "Library"
			target.TypeNames = map[string]string{"#/components/schemas/Thread": "Topic"}
			spec := fmt.Sprintf(`openapi: 3.1.0
info: {title: Demo, version: "1"}
paths:
  /threads:
    get:
      operationId: find
      x-sdk-%[1]s: {name: lookup, group: [forum, topics]}
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Thread"}
  /hidden:
    get:
      operationId: hidden
      x-sdk-%[1]s: {ignore: true}
      responses: {"204": {description: OK}}
components:
  schemas:
    Thread:
      type: object
      properties:
        id: {type: string}
        some-id: {type: string}
        some_id: {type: integer}
        class: {type: string}
`, tc.lang)
			plan := renderTargets(t, cfg, spec)[0]
			if !reflect.DeepEqual(plan.files, renderTargets(t, cfg, spec)[0].files) {
				t.Fatal("non-deterministic output")
			}
			for _, want := range []string{"Library", "Topic", tc.method} {
				if !bytes.Contains(plan.files[tc.client], []byte(want)) {
					t.Errorf("%s missing %q", tc.client, want)
				}
			}
			// Swift declares the module in its manifest. Dart uses the package name.
			source := tc.client
			if tc.lang == "swift" {
				source = tc.manifest
			}
			if tc.namespace != "" && !bytes.Contains(plan.files[source], []byte(tc.namespace)) {
				t.Errorf("%s missing namespace %s", source, tc.namespace)
			}
			for path, data := range plan.files {
				if bytes.Contains(data, []byte("/hidden")) || bytes.Contains(data, []byte("iddenAsync(")) {
					t.Errorf("%s exposes an ignored operation", path)
				}
			}
			if err := plan.Write(); err != nil {
				t.Fatal(err)
			}
			// The package entry point can export custom helpers on regeneration.
			if tc.lang == "dart" || tc.lang == "elixir" {
				entry := "lib/" + tc.pkg + map[string]string{"dart": ".dart", "elixir": ".ex"}[tc.lang]
				path := filepath.Join(target.Output, entry)
				owned := append(bytes.Clone(plan.files[entry]), []byte("my extensions\n")...)
				if err := os.WriteFile(path, owned, 0600); err != nil {
					t.Fatal(err)
				}
				if err := plan.Write(); err != nil {
					t.Fatal(err)
				}
				if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, owned) {
					t.Fatalf("entry point overwritten: %v", err)
				}
			}
			// Keep handwritten metadata on regeneration.
			manifest := filepath.Join(target.Output, tc.manifest)
			user := append(bytes.Clone(plan.files[tc.manifest]), '\n')
			if err := os.WriteFile(manifest, user, 0600); err != nil {
				t.Fatal(err)
			}
			if err := plan.Write(); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(manifest); err != nil || !bytes.Equal(got, user) {
				t.Fatalf("manifest overwritten: %v", err)
			}
			wrong := bytes.Replace(user, []byte(tc.pkg), []byte("unrelated"), 1)
			if err := os.WriteFile(manifest, wrong, 0600); err != nil {
				t.Fatal(err)
			}
			if err := plan.Write(); err == nil {
				t.Fatal("overwrote a different package")
			}
			if err := os.WriteFile(manifest, user, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target.Output, tc.client), []byte("handwritten"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := plan.Write(); err == nil || !strings.Contains(err.Error(), "without the Bartolo SDK header") {
				t.Fatalf("handwritten code: %v", err)
			}
		})
	}
}

func TestPackageSettingsRejectInvalidNames(t *testing.T) {
	for _, raw := range []string{
		`"php":{"package":"unqualified"}`, `"php":{"namespace":"Root\\class"}`,
		`"php":{"type_names":{"a":"DataPoint","b":"Datapoint"}}`,
		`"java":{"package":"../dir"}`, `"java":{"namespace":"java.util"}`,
		`"kotlin":{"namespace":"io.invalid-object"}`, `"java":{"namespace":"com..example"}`,
		`"kotlin":{"namespace":"kotlin.sdk"}`,
		`"kotlin":{"package":"${injection}"}`, `"csharp":{"package":"pkg<xml>"}`,
		`"csharp":{"namespace":"System.Net"}`, `"unity":{"package":"My Game"}`,
		`"unity":{"client_name":"Transport"}`, `"swift":{"namespace":"Foundation"}`,
		`"swift":{"namespace":"App.Name"}`, `"swift":{"version":"1.0"}`,
		`"dart":{"package":"shelf-api"}`, `"dart":{"package":"http"}`,
		`"dart":{"namespace":"Shelf"}`, `"dart":{"client_name":"Future"}`,
		`"elixir":{"package":"some/pkg"}`, `"elixir":{"package":"req"}`,
		`"elixir":{"type_names":{"a":"DataPoint","b":"Datapoint"}}`,
		`"elixir":{"namespace":"Example.client"}`, `"elixir":{"namespace":"Elixir"}`,
		`"ruby":{"namespace":"Library"}`, `"go":{},"typescript":{"namespace":"Demo"}`,
		`"php":{"lock":"lockdir"}`, `"unity":{"strict_validation":true}`,
		`"csharp":{"distribution":"other"}`, `"java":{"module":"invalid"}`,
	} {
		var cfg Config
		if err := json.Unmarshal([]byte(`{"languages":{`+raw+`}}`), &cfg); err != nil {
			t.Fatal(err)
		}
		if err := cfg.Check(); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestUnityMetadata(t *testing.T) {
	cfg, err := InitConfig("sample", []string{"unity"})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Languages.Unity.Output = t.TempDir()
	plan := renderTargets(t, cfg, `openapi: 3.0.3
info: {title: test, version: "1"}
paths: {}
`)[0]
	guids := map[string]bool{}
	for name := range plan.files {
		if strings.HasSuffix(name, ".meta") {
			continue
		}
		_, rest, ok := strings.Cut(string(plan.files[name+".meta"]), "guid: ")
		guid, _, _ := strings.Cut(rest, "\n")
		if !ok || len(guid) != 32 || guids[guid] {
			t.Fatalf("invalid or duplicate Unity GUID for %s", name)
		}
		guids[guid] = true
	}
	if err := plan.Write(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(plan.Output, "Runtime/Client.cs.meta")
	if err := os.WriteFile(path, []byte("editor-owned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := plan.Write(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "editor-owned" {
		t.Fatalf("lost editor metadata: %v", err)
	}
	if err := os.WriteFile(filepath.Join(plan.Output, "Runtime/Bartolo.asmdef"), []byte(`{"name":"Unrelated"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := plan.Write(); err == nil {
		t.Fatal("overwrote unrelated assembly")
	}
}
