package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orq-ai/bartolo/internal/infra"
	"github.com/orq-ai/bartolo/internal/sdkgen"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

func TestInfrastructureTargets(t *testing.T) {
	spec, err := filepath.Abs("website/public/managed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	cfg := &ProjectConfig{AppName: "shelf", Targets: []string{"terraform", "operator", "sdk"}}
	if err := generateProject(spec, cfg, true); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadProjectConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Terraform == nil || cfg.Operator == nil || cfg.SDK == nil || cfg.TargetCLI() || cfg.TargetMCP() {
		t.Fatalf("targets: %v", cfg.effectiveTargets())
	}
	for _, path := range []string{"cli", "cmd", "go.mod"} {
		if fileExists(t, path) {
			t.Fatal(path)
		}
	}
	for _, path := range []string{"terraform/custom.go", "operator/custom.go", "operator/Dockerfile", "sdk/go/helpers.go"} {
		if err := os.WriteFile(path, []byte("my code"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	assertFileContains(t, "operator/deploy/crds.yaml", "books.shelf.example.com")
	assertFileContains(t, "terraform/docs/resources/book.md", "terraform import shelf_book.example id")
	if err := generateProject(spec, cfg, true); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"terraform/custom.go", "operator/custom.go", "operator/Dockerfile", "sdk/go/helpers.go"} {
		assertFileContains(t, path, "my code")
	}
	cfg.Terraform.Output = "sdk/go/provider"
	if err := generateProject(spec, cfg, true); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("overlap: %v", err)
	}
	cfg.Terraform.Output = ""
	cfg.Terraform.Name = "library"
	cfg.Terraform.Module = "example.com/terraform-provider-shelf"
	if err := os.WriteFile("operator/deploy/controller.yaml", []byte("handwritten"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := generateProject(spec, cfg, true); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("ownership: %v", err)
	}
	assertFileContains(t, "terraform/config.gen.go", "registry.terraform.io/local/shelf")
	assertFileContains(t, "operator/deploy/controller.yaml", "handwritten")
}

func TestOrqResources(t *testing.T) {
	cfg, err := os.ReadFile("testdata/infra/orq.json")
	if err != nil {
		t.Fatal(err)
	}
	path, err := filepath.Abs("testdata/orq/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := os.WriteFile(projectConfigFilename, cfg, 0600); err != nil {
		t.Fatal(err)
	}
	project, err := loadProjectConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := generateProject(path, project, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agent", "identity", "dataset", "memory_store", "prompt"} {
		assertFileContains(t, "terraform/docs/resources/"+name+".md", "orq_"+name)
		assertFileContains(t, "terraform/docs/data-sources/"+name+".md", "orq_"+name)
	}
	assertFileContains(t, "operator/deploy/crds.yaml", "agents.orq.example.com")
	assertFileContains(t, "operator/deploy/controller.yaml", "ORQ_API_KEY")
}

func TestExtraSDKMethods(t *testing.T) {
	source, err := filepath.Abs("website/public/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	extra, err := filepath.Abs("website/public/extra.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	sdk, err := sdkgen.InitConfig("shelf", sdkmodel.Languages)
	if err != nil {
		t.Fatal(err)
	}
	sdk.ExtraSpec = extra
	cfg := &ProjectConfig{AppName: "shelf", EnvPrefix: "SHELF", SDK: sdk, CLI: &struct{}{}, MCP: &MCPConfig{}}
	if err := generateProject(source, cfg, false); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadProjectConfig()
	if err != nil || cfg.SDK.ExtraSpec != extra {
		t.Fatalf("config lost extra_spec: %v", err)
	}
	for _, lang := range sdkmodel.Languages {
		t.Run(lang, func(t *testing.T) {
			found := false
			if err := filepath.WalkDir("sdk/"+lang, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				b, err := os.ReadFile(path)
				if filepath.Ext(path) != ".json" && bytes.Contains(bytes.ToLower(b), []byte("featured")) {
					found = true
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if !found {
				t.Fatal("missing custom SDK method")
			}
		})
	}
	for _, file := range []string{"cli/generated/mcp_tools.go", "cli/generated/books_commands.go"} {
		b, err := os.ReadFile(file)
		if err != nil || bytes.Contains(bytes.ToLower(b), []byte("featured")) {
			t.Fatalf("unexpected generated surface: %s (%v)", file, err)
		}
	}
}

func TestInfrastructureConfigErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  infra.Config
		want string
	}{
		{"unused mappings", infra.Config{Resources: map[string]infra.Mapping{}}, "requires"},
		{"invalid address", infra.Config{Terraform: &infra.Terraform{Address: "insecure"}}, "terraform.address"},
		{"invalid group", infra.Config{Operator: &infra.Operator{Group: "a/invalid"}}, "operator.group"},
		{"bad version", infra.Config{Operator: &infra.Operator{Version: "v1.0"}}, "operator.version"},
		{"bad module", infra.Config{Terraform: &infra.Terraform{Module: "bad module"}}, "terraform.module"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.cfg.Check(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error: %v", err)
			}
		})
	}
}
