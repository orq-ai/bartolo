package sdkgen

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

var update = flag.Bool("update", false, "rewrite the generated SDK golden files")

const fixture = "../sdkmodel/testdata/fixture.yaml"

func prepare(t *testing.T, c *Config, path string) *Plan {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sdkmodel.Load(data)
	if err != nil {
		t.Fatal(err)
	}
	plans, err := c.Prepare("demo", doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 {
		t.Fatalf("expected one SDK, got %d", len(plans))
	}
	return plans[0]
}

func TestGoGolden(t *testing.T) {
	plan := prepare(t, DefaultConfig("demo"), fixture)
	for _, name := range []string{"client.gen.go", "models.gen.go"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", name+".golden")
			if *update {
				if err := os.WriteFile(path, plan.files[name], 0644); err != nil {
					t.Fatal(err)
				}
			}
			golden, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(plan.files[name], golden) {
				t.Fatalf("review generated %s with go test ./internal/sdkgen -update", name)
			}
		})
	}
}

func TestSDKCustomization(t *testing.T) {
	c := DefaultConfig("my-tools")
	c.Operations = []string{"ListWidgets", "GetWidget"}
	c.UserAgent = "common"
	c.ClientName = "AccountClient"
	timeout := int64(10000)
	c.TimeoutMS = &timeout
	retries := 0
	g := c.Languages.Go
	g.Package = "tools"
	g.Retries = &retries
	g.UserAgent = "sdk-test"
	g.TypeNames = map[string]string{"#/components/schemas/Widget": "Item"}
	plan := prepare(t, c, fixture)
	src := string(plan.files["client.gen.go"])
	for _, part := range []string{"package tools", "type AccountClient struct", `"sdk-test"`, "10000000000", "retries: 0", "(*Item, error)", " ListPages("} {
		if !strings.Contains(src, part) {
			t.Errorf("client lacks %q", part)
		}
	}
	if strings.Contains(src, " Create(") {
		t.Error("unselected method generated")
	}
	if !strings.Contains(string(plan.files["models.gen.go"]), "type Item struct") {
		t.Error("type name ignored")
	}
}

func TestSDKWriteOwnership(t *testing.T) {
	for _, name := range []string{"handwritten", "symlink", "different module", "old module", "matching module"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			config := DefaultConfig("demo")
			config.Languages.Go.Output = root
			p := prepare(t, config, fixture)
			first := filepath.Join(root, "body.gen.go")
			last := filepath.Join(root, "values.gen.go")
			module := filepath.Join(root, "go.mod")
			data := []byte("// user-owned\n")
			var err error
			switch name {
			case "handwritten":
				err = os.WriteFile(last, data, 0644)
			case "symlink":
				external := filepath.Join(t.TempDir(), "target")
				if err = os.WriteFile(external, data, 0644); err == nil {
					err = os.Symlink(external, last)
				}
			case "different module":
				err = os.WriteFile(module, []byte("module wrong\n"), 0644)
			case "old module":
				err = os.WriteFile(module, []byte("module demo-go\n\ngo 1.23.0\n"), 0644)
			case "matching module":
				data = []byte("module demo-go\n\ngo 1.24.0\n\n// custom dependency notes\n")
				err = os.WriteFile(module, data, 0644)
			}
			if err != nil {
				t.Fatal(err)
			}
			err = p.Write()
			if name == "matching module" {
				if err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(module)
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("go.mod overwritten: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected destination error")
			}
			if _, err := os.Stat(first); !os.IsNotExist(err) {
				t.Error("wrote another file before validation")
			}
			if name == "handwritten" || name == "symlink" {
				got, err := os.ReadFile(last)
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("user-owned file changed: %v", err)
				}
			}
		})
	}
}

func TestInvalidOperationSelection(t *testing.T) {
	data := []byte(`openapi: 3.1.0
info: {title: selection, version: "1"}
paths:
  /a:
    get: {operationId: A, x-sdk-group: a, responses: {"200": {description: OK}}}
  /b:
    get: {operationId: A, x-sdk-group: b, responses: {"200": {description: OK}}}
  /c:
    get: {operationId: C, x-sdk-go: {ignore: true}, responses: {"200": {description: OK}}}
`)
	doc, err := sdkmodel.Load(data)
	if err != nil {
		t.Fatal(err)
	}
	for want, ids := range map[string][]string{
		"ambiguous": {"A"},
		"excluded":  {"C"},
		"duplicate": {"A", "A"},
		"blank":     {" "},
		"unknown":   {"X"},
		"empty":     {},
	} {
		c := Config{Operations: ids}
		if _, err := c.Prepare("demo", doc); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("selection %v: got %v, want %s", ids, err, want)
		}
	}
}
