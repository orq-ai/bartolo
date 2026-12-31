package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSDKOnlyCommands(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bartolo")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	spec, err := filepath.Abs("internal/sdkmodel/testdata/fixture.yaml")
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	run("init", "widgets", "--targets", "sdk", "--module-path", "example.com/widgets")
	run("generate", spec)
	run("sync")
	for _, path := range []string{"cli", "cmd", "README.md", "go.mod", "Makefile", "examples"} {
		if fileExists(t, filepath.Join(dir, path)) {
			t.Errorf("unexpected CLI file: %s", path)
		}
	}
	assertFileContains(t, filepath.Join(dir, "sdk/go/go.mod"), "module example.com/widgets")
	assertFileContains(t, filepath.Join(dir, "sdk/go/client.gen.go"), "package widgets")
	configPath := filepath.Join(dir, projectConfigFilename)
	config, err := os.ReadFile(configPath)
	if err != nil || bytes.Contains(config, []byte(`"targets"`)) || !bytes.Contains(config, []byte(`"last_spec_path"`)) {
		t.Fatalf("sdk init config: %s, %v", config, err)
	}
	run("sdk", "generate", spec, "--output", "other", "--package", "external", "--module", "example.com/other")
	assertFileContains(t, filepath.Join(dir, "other/go.mod"), "module example.com/other")
	assertFileContains(t, filepath.Join(dir, "other/client.gen.go"), "package external")
	if got, err := os.ReadFile(configPath); err != nil || !bytes.Equal(got, config) {
		t.Error("standalone sdk generate rewrote the project")
	}

	t.Run("Rust and Ruby without language toolchains", func(t *testing.T) {
		dir = t.TempDir()
		t.Setenv("PATH", dir)
		run("init", "widgets", "--sdk-languages", "rust,ruby")
		run("generate", spec)
		run("sync")
		assertFileContains(t, filepath.Join(dir, "sdk/rust/Cargo.toml"), `name = "widgets-sdk"`)
		assertFileContains(t, filepath.Join(dir, "sdk/ruby/lib/widgets-sdk/generated/client.rb"), "module WidgetsSDK")
		for _, path := range []string{"cli", "cmd", "go.mod", "sdk/go", "sdk/python", "sdk/typescript"} {
			if fileExists(t, filepath.Join(dir, path)) {
				t.Errorf("unexpected output %s", path)
			}
		}
		for _, lang := range []string{"rust", "ruby"} {
			run("sdk", "generate", spec, "--language", lang, "--output", lang, "--package", "custom", "--client-name", "Store")
		}
		assertFileContains(t, filepath.Join(dir, "rust/src/generated/client.rs"), "pub struct Store")
		assertFileContains(t, filepath.Join(dir, "ruby/lib/custom/generated/client.rb"), "class Store")
	})
}

func assertFileContains(t *testing.T, path, part string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte(part)) {
		t.Fatalf("%s: expected %q, err=%v", path, part, err)
	}
}

func TestLegacyMCPConfigWarnsBeforeRemovingCLI(t *testing.T) {
	t.Chdir(t.TempDir())
	for name, content := range map[string]string{
		projectConfigFilename:            `{"app_name":"legacy","mcp":{"title":"Server"}}`,
		"api.json":                       targetsMatrixSpec,
		"cli/generated/root_commands.go": "previous CLI",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	log, err := os.CreateTemp(t.TempDir(), "migration")
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stderr
	os.Stderr = log
	defer func() { os.Stderr = original }()
	for range 2 {
		if err := generateFromSpec("api.json"); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log.Name())
	if err != nil || strings.Count(string(data), `Add "cli": {}`) != 1 {
		t.Fatalf("want a single migration warning with the fix, got %q (%v)", data, err)
	}
	if fileExists(t, "cli/generated/root_commands.go") || !fileExists(t, "cli/generated/mcp_tools.go") {
		t.Fatal("expected MCP-only output")
	}
}

func TestProjectTargetBlocks(t *testing.T) {
	for _, tc := range []struct {
		name, config  string
		cli, mcp, sdk bool
	}{
		{name: "default", config: `{}`, cli: true, mcp: true},
		{name: "legacy CLI", config: `{"targets":["cli"]}`, cli: true},
		{name: "legacy MCP with settings", config: `{"targets":["mcp"],"mcp":{"title":"Server"}}`, mcp: true},
		{name: "explicit CLI", config: `{"cli":{}}`, cli: true},
		{name: "explicit MCP", config: `{"mcp":{}}`, mcp: true},
		{name: "SDK", config: `{"sdk":{}}`, sdk: true},
		{name: "MCP with SDK", config: `{"mcp":{},"sdk":{}}`, sdk: true, mcp: true},
		{name: "all", config: `{"targets":["cli","mcp","sdk"]}`, sdk: true, cli: true, mcp: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.WriteFile(projectConfigFilename, []byte(tc.config), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("spec.json", []byte(targetsMatrixSpec), 0600); err != nil {
				t.Fatal(err)
			}
			if err := generateFromSpec("spec.json"); err != nil {
				t.Fatal(err)
			}
			c, err := loadProjectConfig()
			if err != nil {
				t.Fatal(err)
			}
			if c.Targets != nil || (c.CLI != nil) != tc.cli || (c.MCP != nil) != tc.mcp || (c.SDK != nil) != tc.sdk {
				t.Fatalf("incorrect migration: %+v", c)
			}
			if strings.Contains(tc.config, "Server") && c.MCP.Title != "Server" {
				t.Error("lost MCP settings")
			}
			for path, want := range map[string]bool{
				"cli/generated/root_commands.go": tc.cli,
				"cli/generated/mcp_tools.go":     tc.mcp,
				"sdk/go/client.gen.go":           tc.sdk,
			} {
				if fileExists(t, path) != want {
					t.Errorf("%s presence should be %t", path, want)
				}
			}
		})
	}
}

func TestInvalidProjectLeavesOutputsAlone(t *testing.T) {
	for name, config := range map[string]string{
		"ambiguous":            `{"targets":["cli"],"mcp":{"title":"Keep"}}`,
		"empty list":           `{"targets":[]}`,
		"unknown target":       `{"targets":["batch"]}`,
		"null block":           `{"sdk":null}`,
		"invalid module":       `{"cli":{},"sdk":{"languages":{"go":{"module":"bad dir"}}}}`,
		"package":              `{"cli":{},"sdk":{"languages":{"go":{"package":"package"}}}}`,
		"unsupported language": `{"sdk":{"languages":{"unknown":{}}}}`,
		"typo":                 `{"sdk":{"languages":{"go":{"modul":"x"}}}}`,
		"empty languages":      `{"sdk":{"languages":{}}}`,
		"bad operation":        `{"cli":{},"sdk":{"operations":["Unknown"]}}`,
		"bad retries":          `{"cli":{},"sdk":{"retries":-1}}`,
		"bad timeout":          `{"cli":{},"sdk":{"timeout_ms":-1}}`,
		"bad client name":      `{"sdk":{"client_name":"Option"}}`,
		"collision":            `{"cli":{},"sdk":{"languages":{"go":{"output":"cli/generated/sdk"}}}}`,
		"mixed root":           `{"mcp":{},"sdk":{"languages":{"go":{"output":"."}}}}`,
		"invalid MCP":          `{"mcp":{"list_ttl_seconds":-1},"sdk":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.MkdirAll("cli/generated", 0755); err != nil {
				t.Fatal(err)
			}
			for path, text := range map[string]string{projectConfigFilename: config, "api.json": targetsMatrixSpec, "cli/generated/keep": "safe"} {
				if err := os.WriteFile(path, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := generateFromSpec("api.json")
			if err == nil {
				t.Fatal("invalid configuration accepted")
			}
			if name == "ambiguous" && !strings.Contains(err.Error(), `add "mcp" to targets or remove the mcp block`) {
				t.Error(err)
			}
			assertFileContains(t, "cli/generated/keep", "safe")
			if got, err := os.ReadFile(projectConfigFilename); err != nil || string(got) != config {
				t.Errorf("changed config: %s, %v", got, err)
			}
			if fileExists(t, "sdk") {
				t.Error("SDK written on validation failure")
			}
		})
	}
}

func TestSDKIndependentFromCommandSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	config := `{"app_name":"things","cli":{},"mcp":{},"commands":{"include":{"tags":["Old"]}},"sdk":{}}`
	doc := `openapi: 3.1.0
info: {title: Test, version: "1"}
paths:
  /a:
    get:
      operationId: A
      tags: [Old]
      responses: {"200": {description: OK}}
  /b:
    get:
      operationId: B
      tags: [New]
      x-bartolo-group: [apple, pie]
      x-bartolo-beta: true
      x-sdk-group: [orders, pending]
      x-sdk-go: {name: custom}
      responses: {"200": {description: OK}}
`
	if err := os.WriteFile(projectConfigFilename, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("api.yaml", []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	if err := generateFromSpec("api.yaml"); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, "sdk/go/client.gen.go", "(s *OrdersPendingService) Custom(")
	assertFileContains(t, "sdk/go/client.gen.go", "(s *OldService) A(")
	if data, err := os.ReadFile("cli/generated/mcp_tools.go"); err != nil || bytes.Contains(data, []byte(`"/b"`)) {
		t.Fatalf("MCP selection: %v", err)
	}
}

func TestConflictingSDKOutputAliases(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("cli/generated", 0755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"root": ".", "generated": "cli/generated", "other": t.TempDir()} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"root", "root/cli", "cmd/app", "generated", "generated/not/yet/created"} {
		if err := checkSDKOutput(path); err == nil {
			t.Errorf("accepted conflicting output %q", path)
		}
	}
	for _, path := range []string{"cli-sdk", "other/go", "root/sdk/go"} {
		if err := checkSDKOutput(path); err != nil {
			t.Errorf("unexpected conflict for %q: %v", path, err)
		}
	}
}

func TestIsInsideSDKOutput(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("out/sub", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("out2", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("out", "sub"), "link"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path, dir string
		want            bool
	}{
		{"same directory", "out", "out", true},
		{"child", "out/sub", "out", true},
		{"parent", "out", "out/sub", false},
		{"sibling with a shared prefix", "out2", "out", false},
		{"symlink into the directory", "link", "out", true},
		{"new path below a symlink", "link/not/yet", "out", true},
		{"missing path below the directory", "out/not/yet", "out", true},
		{"missing path beside the directory", "not-yet", "out", false},
		{"missing directory", "missing/child", "missing", true},
		{"outside a missing directory", "out", "missing", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, err := physicalPath(filepath.FromSlash(tc.path))
			if err != nil {
				t.Fatal(err)
			}
			dir, err := physicalPath(filepath.FromSlash(tc.dir))
			if err != nil {
				t.Fatal(err)
			}
			if got := isInside(path, dir); got != tc.want {
				t.Errorf("isInside(%q, %q) = %t", tc.path, tc.dir, got)
			}
		})
	}
}

// physicalPath resolves links, so checkSDKOutput alone cannot show a second
// spelling of the root on a file system that respects case. An unresolved link
// stands in for one: its path differs, its directory is the same.
func TestOwnedByCLIComparesIdentity(t *testing.T) {
	base, err := physicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, alias := filepath.Join(base, "project"), filepath.Join(base, "PROJECT-alias")
	if err := os.MkdirAll(filepath.Join(root, "cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		root:                                true,
		alias:                               true,
		filepath.Join(alias, "cli", "new"):  true,
		filepath.Join(root, "cmd", "new"):   true,
		filepath.Join(alias, "sdk"):         false,
		filepath.Join(root, "sdk"):          false,
		filepath.Join(base, "project-sdks"): false,
	} {
		got, err := ownedByCLI(path, root)
		if err != nil || got != want {
			t.Errorf("ownedByCLI(%q) = %t, %v, want %t", path, got, err, want)
		}
	}
}
