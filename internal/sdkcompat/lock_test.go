package sdkcompat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

func sampleModel() (*sdkmodel.Model, *Contract) {
	node := &sdkmodel.Type{Kind: sdkmodel.KindObject, Name: "Node", Output: true}
	child := &sdkmodel.Type{Kind: sdkmodel.KindObject, Name: "Child", Output: true}
	node.Fields = []*sdkmodel.Field{
		{Name: "parent", Type: sdkmodel.Ref{Type: node, Nullable: true}},
		{Name: "data", Type: sdkmodel.Ref{Type: child}},
	}
	child.Fields = []*sdkmodel.Field{{Name: "is_ok", Type: sdkmodel.Ref{Type: &sdkmodel.Type{Kind: sdkmodel.KindBoolean}}}}
	op := &sdkmodel.Operation{
		Method: "GET", Path: "/nodes/{id}", Name: "get", ID: "getNode", Group: []string{"nodes"},
		Params: []*sdkmodel.Param{{Name: "id", In: "path", Required: true, Type: sdkmodel.Ref{Type: &sdkmodel.Type{Kind: sdkmodel.KindString}}}},
		Responses: []*sdkmodel.Response{{Status: "200", Contents: []*sdkmodel.Content{{
			MediaType: "application/json", Encoding: sdkmodel.EncodingJSON, Type: sdkmodel.Ref{Type: node},
		}}}},
	}
	model := &sdkmodel.Model{Types: []*sdkmodel.Type{child, node}, Operations: []*sdkmodel.Operation{op}}
	contract := &Contract{Language: sdkclient.TypeScript, Services: []service{{
		Name: "Nodes", Group: op.Group, Module: "nodes",
		Methods: []method{{Name: "retrieve", Verb: op.Method, Route: op.Path, ID: "publishedID"}},
	}}}
	return model, contract
}

func TestLockPinsReachableModelsAndRoutes(t *testing.T) {
	for name, edit := range map[string]func(*sdkmodel.Model){
		"removed": func(m *sdkmodel.Model) { m.Operations = nil },
		"ignored": func(m *sdkmodel.Model) {
			m.Operations[0].Overrides = map[string]sdkmodel.Override{"typescript": {Ignore: true}}
		},
		"renamed parameter": func(m *sdkmodel.Model) { m.Operations[0].Params[0].SDKName = "node_id" },
		"nested field":      func(m *sdkmodel.Model) { m.Types[0].Fields[0].Type.Type.Kind = sdkmodel.KindString },
		"nullable":          func(m *sdkmodel.Model) { m.Types[1].Fields[0].Type.Nullable = false },
		"security":          func(m *sdkmodel.Model) { m.Operations[0].Security = []sdkmodel.SecurityRequirement{{"token": nil}} },
		"status":            func(m *sdkmodel.Model) { m.Operations[0].Responses[0].Status = "201" },
	} {
		t.Run(name, func(t *testing.T) {
			model, contract := sampleModel()
			if _, err := contract.bind(model, true); err != nil {
				t.Fatal(err)
			}
			edit(model)
			if _, err := contract.bind(model, false); err == nil || !strings.Contains(err.Error(), "Nodes.retrieve") {
				t.Fatalf("expected a precise compatibility failure, got %v", err)
			}
		})
	}
}

func TestLockAllowsAdditionsAndDescriptionChanges(t *testing.T) {
	model, contract := sampleModel()
	if _, err := contract.bind(model, true); err != nil {
		t.Fatal(err)
	}
	model.Operations[0].Summary = "Updated description"
	model.Types[0].Input = true
	model.Types = append(model.Types, &sdkmodel.Type{Name: "Unrelated", Kind: sdkmodel.KindObject})
	model.Operations = append(model.Operations, &sdkmodel.Operation{
		ID: "add", Method: "POST", Path: "/nodes", Group: []string{"nodes"}, Name: "add",
		Body: &sdkmodel.Body{Contents: []*sdkmodel.Content{{
			MediaType: "application/json", Encoding: sdkmodel.EncodingJSON, Type: sdkmodel.Ref{Type: model.Types[0]},
		}}},
	})
	ops, err := contract.bind(model, false)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	extra, err := contract.additions(files, model, ops, sdkclient.Options{Language: sdkclient.TypeScript, Package: "demo", Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(extra["nodes"].Methods, ","); got != "add" {
		t.Errorf("unexpected new methods %q", got)
	}
	code := string(files["src/additional/models.ts"])
	if !strings.Contains(code, "interface Child") || strings.Contains(code, "interface Node") || strings.Contains(code, "Unrelated") {
		t.Errorf("expected only the new operation's model graph, got %s", code)
	}
	if !model.Types[0].Input || !model.Types[1].Output {
		t.Error("computing model fingerprints mutated the shared model")
	}
}

func TestAdditionsCannotShadowPublishedSymbols(t *testing.T) {
	_, c := sampleModel()
	c.Language = sdkclient.Python
	c.Services[0].Children = []child{{Name: "events"}}
	for _, layout := range []sdkclient.Service{
		{Path: []string{"nodes"}, Methods: []string{"retrieve"}},
		{Path: []string{"nodes"}, Methods: []string{"retrieve_async"}},
		{Path: []string{"nodes"}, Methods: []string{"events"}},
		{Path: []string{"nodes"}, Children: []string{"retrieve"}},
	} {
		if _, err := c.bridges([]sdkclient.Service{layout}); err == nil {
			t.Errorf("accepted conflicting member %#v", layout)
		}
	}
}

func TestAssetBoundaryAndChecksums(t *testing.T) {
	c := &Contract{Language: sdkclient.TypeScript, Package: "demo"}
	for _, name := range []string{"../secret.ts", "src/lib/../../secret.ts", "src/lib/a.js", "src/sdk/sdk.ts", "src/funcs/list.ts", "src/models/../sdk/client.ts"} {
		if c.asset(name) {
			t.Errorf("invalid asset %q", name)
		}
	}
	dir := t.TempDir()
	path := "src/models/record.ts"
	c.Assets = map[string]string{path: digest([]byte("export interface R {}"))}
	file := filepath.Join(dir, "assets", path)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.assets(dir); err == nil || !strings.Contains(err.Error(), "differs") {
		t.Fatalf("changed asset was not detected: %v", err)
	}
	c.Language = sdkclient.Python
	if !c.asset("src/demo/models/__init__.py") || c.asset("src/demo/sdk.py") || c.asset("src/demo/agents.py") || c.asset("src/other/models/__init__.py") {
		t.Fatal("Python asset allowlist does not isolate package support code")
	}
}
