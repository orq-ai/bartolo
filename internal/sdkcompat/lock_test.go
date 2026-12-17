package sdkcompat

import (
	"encoding/json"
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

func TestLockPinsOperationLayouts(t *testing.T) {
	for name, edit := range map[string]func(*sdkmodel.Model){
		"removed": func(m *sdkmodel.Model) { m.Operations = nil },
		"ignored": func(m *sdkmodel.Model) {
			m.Operations[0].Overrides = map[string]sdkmodel.Override{"typescript": {Ignore: true}}
		},
		"renamed parameter": func(m *sdkmodel.Model) { m.Operations[0].Params[0].SDKName = "node_id" },

		"security": func(m *sdkmodel.Model) { m.Operations[0].Security = []sdkmodel.SecurityRequirement{{"token": nil}} },
		"status":   func(m *sdkmodel.Model) { m.Operations[0].Responses[0].Status = "201" },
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
	model.Types[0].Fields[0].Type.Type.Kind = sdkmodel.KindString
	model.Types[1].Fields[0].Type.Nullable = false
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
		t.Error("computing operation fingerprints mutated the shared model")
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

func TestInvalidModelNames(t *testing.T) {
	for _, name := range []string{"../secret", "models/foo", "index.ts", "a-b", "\\.."} {
		c := &Contract{Language: sdkclient.TypeScript, Models: []projection{{Area: "components", File: name, Name: "Example"}}}
		if err := c.checkModels(); err == nil {
			t.Errorf("accepted model module %q", name)
		}
	}
}

func TestNoSourceInNamingProfile(t *testing.T) {
	dir := t.TempDir()
	for _, data := range []string{
		`{"format":1,"assets":{"payload":"unexpected"}}`,
		`{"format":2,"models":[],"preamble":"unexpected"}`,
		`{"format":2} {"format":2}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, "contract.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir, sdkclient.TypeScript); err == nil ||
			!strings.Contains(err.Error(), "unknown field") && !strings.Contains(err.Error(), "trailing data") {
			t.Errorf("unexpected result for %q: %v", data, err)
		}
	}
}

func TestModelEvolution(t *testing.T) {
	for _, lang := range []string{sdkclient.TypeScript, sdkclient.Python} {
		t.Run(lang, func(t *testing.T) {
			model, c := sampleModel()
			node, child := model.Types[1], model.Types[0]
			node.Origin, child.Origin = "#/components/schemas/Node", "#/components/schemas/Child"
			child.Fields[0].Name = "isAvailable"
			c.Language = lang
			d := projection{Origin: node.Origin, Name: "Published", File: "published"}
			if lang == sdkclient.TypeScript {
				d.Area, d.In = "components", true
			} else {
				d.Typed = true
			}
			c.Models = []projection{d}
			before, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			g, err := c.symbols(model, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(g.models) != 2 || g.models[1].Name != "Child" || g.models[0].Fields["data"].Ref != g.models[1].id() {
				t.Fatal("new nested model missing from the generated references")
			}
			if lang == sdkclient.Python && g.models[1].Fields["isAvailable"].Alias != "isAvailable" {
				t.Fatal("new field lost its wire alias")
			}
			if after, err := json.Marshal(c); err != nil || string(before) != string(after) {
				t.Fatal("rendering changed the imported names")
			}
			child.Fields = append(child.Fields, &sdkmodel.Field{Name: "is_available", Type: child.Fields[0].Type})
			if _, err := c.symbols(model, nil); err == nil || !strings.Contains(err.Error(), "both map") {
				t.Fatalf("ambiguous field mapping not rejected: %v", err)
			}
		})
	}
}

func TestReuseResponseAsRequest(t *testing.T) {
	m, c := sampleModel()
	node, child := m.Types[1], m.Types[0]
	node.Origin, child.Origin = "#/components/schemas/Node", "#/components/schemas/Child"
	// Both nested types were published before the new request. The recursive
	// parent reference must not trigger unbounded reprocessing.
	req := &sdkmodel.Type{Kind: sdkmodel.KindObject, Name: "Input", Origin: "#/components/schemas/Input", Input: true}
	req.Fields = []*sdkmodel.Field{{Name: "payload", Type: sdkmodel.Ref{Type: node}}}
	m.Types = append(m.Types, req)
	c.Models = []projection{
		{Name: "Child", Area: "components", File: "child", Origin: child.Origin, In: true},
		{Name: "Node", Area: "components", File: "node", Origin: node.Origin, In: true, From: "readNode",
			Fields: map[string]label{"data": {Ref: "components.Child"}, "parent": {Ref: "components.Node"}}},
		{Name: "Input", Area: "components", File: "input", Origin: req.Origin, Out: true, Wire: true},
	}
	g, err := c.symbols(m, nil)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	if err := g.typescriptModels(files, c); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"node", "child"} {
		src := string(files["src/models/components/"+name+".ts"])
		if !strings.Contains(src, "$inboundSchema") || !strings.Contains(src, "$outboundSchema") ||
			!strings.Contains(src, "function "+name+"ToJSON(") {
			t.Fatalf("missing codec on %s", name)
		}
	}
	if !strings.Contains(string(files["src/models/components/node.ts"]), "function readNode(") || c.Models[0].Out {
		t.Fatal("extending the request changed a published name or the source profile")
	}
}
