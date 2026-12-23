package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orq-ai/bartolo/internal/sdkgen"
)

func TestInitPackageLanguages(t *testing.T) {
	for _, tc := range []struct{ targets, languages, want string }{
		{"", "typescript,python", "typescript,python"},
		{"cli,mcp,sdk", "go,python,go", "go,python"},
		{"sdk", "python", "python"},
		{"sdk", "ruby,rust", "rust,ruby"},
		{"sdk", "swift,unity,csharp,java,php,kotlin", "php,java,kotlin,csharp,unity,swift"},
		{"cli,mcp,sdk", "go,typescript,python,rust,ruby", "go,typescript,python,rust,ruby"},
		{"sdk", "unknown", ""},
		{"mcp", "typescript", ""},
	} {
		t.Run(tc.targets+"-"+tc.languages, func(t *testing.T) {
			cmd := initTestCmd(tc.targets)
			cmd.Flags().StringSlice("sdk-languages", strings.Split(tc.languages, ","), "")
			config, err := resolveInitConfig(cmd, []string{"demo"})
			if tc.want == "" {
				if err == nil {
					t.Fatal("expected invalid language or conflicting target to fail")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = ensureConfigTargets(config); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(config.SDK.Languages.Enabled(), ","); got != tc.want {
				t.Fatalf("languages %q, want %q", got, tc.want)
			}
			if config.TargetCLI() != strings.Contains(tc.targets, "cli") || config.TargetMCP() != strings.Contains(tc.targets, "mcp") {
				t.Fatal("SDK language selection changed unrelated targets")
			}
		})
	}
}

func TestSDKNamespaceFlag(t *testing.T) {
	spec, err := filepath.Abs("website/public/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	run := func(language string, flags ...string) error {
		cmd := sdkCommand()
		cmd.SetArgs(append([]string{"generate", spec, "--language", language}, flags...))
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		return cmd.Execute()
	}
	if err := run("kotlin", "--package", "library-sdk", "--namespace", "dev.library", "--client-name", "BooksApi", "--output", "custom"); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, "custom/src/main/kotlin/dev/library/BooksApi.kt", "class BooksApi")
	assertFileContains(t, "custom/pom.xml", "<artifactId>library-sdk</artifactId>")
	for _, lang := range []string{"go", "rust", "ruby", "typescript", "python"} {
		if err := run(lang, "--namespace", "Demo"); err == nil || !strings.Contains(err.Error(), "namespace") {
			t.Errorf("%s accepted a namespace: %v", lang, err)
		}
	}
	if err := run("swift", "--module", "example.com/lib"); err == nil || !strings.Contains(err.Error(), "--module") {
		t.Fatalf("Swift accepted a Go module path: %v", err)
	}
	if fileExists(t, projectConfigFilename) || fileExists(t, "sdk") {
		t.Fatal("standalone generation wrote outside the selected output directory")
	}
}

func TestSDKOutputCannotOverwriteLock(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip(err)
	}
	plans := []*sdkgen.Plan{
		{Language: "go", Output: filepath.Join(link, "lock", "assets")},
		{Language: "python", Output: filepath.Join(dir, "sdk"), Lock: filepath.Join(dir, "lock")},
	}
	if err := writeSDKs(plans, false); err == nil || !strings.Contains(err.Error(), "overlaps lock") {
		t.Fatalf("expected a lock directory conflict, got %v", err)
	}
}

func TestPackageSDKs(t *testing.T) {
	spec, err := filepath.Abs("internal/sdkmodel/testdata/fixture.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	config := `{"app_name":"demo","sdk":{"client_name":"Demo","languages":{
		"go":{"module":"example.org/demo"},
		"typescript":{"package":"@demo/node","type_names":{"#/components/schemas/Widget":"Item"}},
		"python":{"package":"demo_sdk","distribution":"demo-sdk","client_name":"MyDemo"}
	}}}`
	if err := os.WriteFile(projectConfigFilename, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) error {
		cmd := sdkCommand()
		cmd.SetArgs(args)
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		return cmd.Execute()
	}
	if err := run("generate", spec, "--output", "shared"); err == nil || !strings.Contains(err.Error(), "--language") {
		t.Fatalf("ambiguous CLI flags: %v", err)
	}
	if err := run("generate", spec, "--language", "python", "--package", "custom", "--output", "custom"); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, "custom/src/custom/client.py", "class MyDemo:")
	if fileExists(t, "sdk") {
		t.Fatal("unselected SDK generated")
	}
	if err := run("generate", spec); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, "sdk/go/client.gen.go", "type Demo struct")
	assertFileContains(t, "sdk/typescript/package.json", "@demo/node")
	assertFileContains(t, "sdk/typescript/src/client.ts", "Promise<models.Item>")
	assertFileContains(t, "sdk/typescript/src/models.ts", "export interface Item")
	assertFileContains(t, "sdk/python/src/demo_sdk/client.py", "async def create_one_async(")
	assertFileContains(t, "sdk/python/src/demo_sdk/models.py", "class WidgetTypedDict(TypedDict)")
	assertFileContains(t, "sdk/python/pyproject.toml", `name = "demo-sdk"`)
	if got, err := os.ReadFile(projectConfigFilename); err != nil || string(got) != config {
		t.Error("sdk generate rewrote the project")
	}
	custom := `{"name":"@demo/node","scripts":{"custom":"check"}}`
	if err := os.WriteFile("sdk/typescript/package.json", []byte(custom), 0600); err != nil {
		t.Fatal(err)
	}
	if err := generateFromSpec(spec); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, "sdk/typescript/package.json", custom)
	assertFileContains(t, projectConfigFilename, "typescript")
	assertFileContains(t, projectConfigFilename, "demo_sdk")
}

func TestPackageSDKPreflight(t *testing.T) {
	spec, err := filepath.Abs("internal/sdkmodel/testdata/fixture.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for name, config := range map[string]string{
		"overlap":              `{"typescript":{"output":"out"},"python":{"output":"out/src"}}`,
		"overlap rust ruby":    `{"rust":{"output":"out"},"ruby":{"output":"out/src"}}`,
		"invalid npm name":     `{"typescript":{"package":"@evil/../name"}}`,
		"invalid import path":  `{"python":{"package":"../x"}}`,
		"invalid identifier":   `{"python":{"client_name":"class"}}`,
		"reserved TS client":   `{"typescript":{"client_name":"function"}}`,
		"invalid TS version":   `{"typescript":{"version":"1.0.0-.."}}`,
		"invalid Py version":   `{"python":{"version":"1.0.0-nightly"}}`,
		"conflicting manifest": `{"typescript":{},"python":{}}`,
		"handwritten":          `{"typescript":{},"python":{}}`,
		"symlink":              `{"typescript":{},"python":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.WriteFile(projectConfigFilename, []byte(`{"app_name":"demo","sdk":{"languages":`+config+`}}`), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll("sdk/python/src", 0755); err != nil {
				t.Fatal(err)
			}
			target := "sdk/python/src/demo_sdk"
			switch name {
			case "handwritten":
				if err := os.MkdirAll(target, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target+"/models.py", []byte("# mine"), 0600); err != nil {
					t.Fatal(err)
				}
			case "conflicting manifest":
				if err := os.WriteFile("sdk/python/pyproject.toml", []byte("[project]\nname = 'other'\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(t.TempDir(), target); err != nil {
					t.Skip(err)
				}
			}
			if err := generateFromSpec(spec); err == nil {
				t.Fatal("expected failure")
			}
			for _, path := range []string{"sdk/typescript/package.json", "out/package.json", "out/Cargo.toml", "out/src/demo-sdk.gemspec", target + "/client.py"} {
				if fileExists(t, path) {
					t.Fatalf("unexpected output %s", path)
				}
			}
		})
	}
}
