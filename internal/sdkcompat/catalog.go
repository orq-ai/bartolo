package sdkcompat

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// The importer uses a temporary graph to align existing public names with
// OpenAPI locations. Only names and presentation choices survive the import.
// The graph is rebuilt from the current input on every generation.
type catalog struct {
	discriminators map[*sdkmodel.Type]string
	multipart      map[*sdkmodel.Type]bool
	Types          map[string]*sdkmodel.Type
	Keys           map[string]*sdkmodel.Type
	Ops            routes
}

func makeCatalog(model *sdkmodel.Model, ops routes) *catalog {
	c := &catalog{multipart: map[*sdkmodel.Type]bool{}, discriminators: map[*sdkmodel.Type]string{}, Types: map[string]*sdkmodel.Type{}, Keys: map[string]*sdkmodel.Type{}, Ops: ops}
	add := func(n string, t *sdkmodel.Type) {
		c.Types[n] = t
		c.Keys[t.Origin] = t
	}
	for _, t := range model.Types {
		add(t.Name, t)
		if t.Discriminator != nil && !t.Discriminator.Inferred {
			for _, v := range t.Variants {
				if len(v.Tags) > 0 {
					c.discriminators[v.Type.Type] = t.Discriminator.Property
				}
			}
		}
	}
	for key, op := range ops {
		if op.Body != nil && len(op.Body.Contents) > 0 && op.Body.Contents[0].MediaType == "multipart/form-data" {
			c.multipart[op.Body.Contents[0].Type.Type] = true
		}
		if len(op.Params) == 0 {
			continue
		}
		t := &sdkmodel.Type{Origin: "req:" + key, Kind: sdkmodel.KindObject, Input: true}
		for _, p := range op.Params {
			t.Fields = append(t.Fields, &sdkmodel.Field{Name: p.Name, SDKName: p.SDKName, Type: p.Type, Required: p.Required, Default: p.Default, Description: p.Description})
		}
		if op.Body != nil && len(op.Body.Contents) > 0 {
			t.Fields = append(t.Fields, &sdkmodel.Field{Name: "requestBody", Type: op.Body.Contents[0].Type, Required: op.Body.Required})
		}
		add(t.Origin, t)
	}
	for _, auth := range model.Security {
		t := &sdkmodel.Type{Origin: "security:" + auth.Name, Kind: sdkmodel.KindObject, Input: true}
		t.Fields = []*sdkmodel.Field{{Name: auth.Name, Type: sdkmodel.Ref{Type: &sdkmodel.Type{Kind: sdkmodel.KindString}}}}
		add(t.Origin, t)
	}
	return c
}

type record = map[string]any

func graphRef(r sdkmodel.Ref) record {
	t := r.Type
	if t == nil {
		return nil
	}
	if t.Name != "" {
		return record{"ref": t.Name}
	}
	v := record{"k": t.Kind}
	if t.Format != "" {
		v["format"] = t.Format
	}
	if t.Elem.Type != nil {
		v["item"] = graphRef(t.Elem)
	}
	return v
}

func (c *catalog) graph() record {
	types, operations := record{}, record{}
	for name, t := range c.Types {
		v := record{"origin": t.Origin, "k": t.Kind}
		switch t.Kind {
		case sdkmodel.KindObject:
			fields := []record{}
			for _, f := range t.Fields {
				fields = append(fields, record{"key": f.Name, "alias": f.SDKName, "type": graphRef(f.Type), "required": f.Required, "read": f.ReadOnly, "write": f.WriteOnly})
			}
			v["fields"] = fields
			if t.Additional != nil {
				v["extra"] = graphRef(*t.Additional)
			}
		case sdkmodel.KindEnum:
			v["enum"] = t.Values
		case sdkmodel.KindUnion:
			var variants []record
			for _, a := range t.Variants {
				variants = append(variants, graphRef(a.Type))
			}
			v["anyOf"] = variants
		}
		types[name] = v
	}
	for key, op := range c.Ops {
		resp := record{}
		for _, r := range op.Responses {
			for _, content := range r.Contents {
				resp[r.Status+" "+content.MediaType] = graphRef(content.Type)
			}
		}
		v := record{"resp": resp}
		if len(op.Params) != 0 {
			v["request"] = record{"ref": "req:" + key}
		} else if op.Body != nil && len(op.Body.Contents) > 0 {
			v["request"] = graphRef(op.Body.Contents[0].Type)
		}
		operations[key] = v
	}
	return record{"ops": operations, "types": types}
}

// A projection names a schema in a client. Multiple public names can refer to
// the same schema, e.g. an HTTP error class and its JSON payload.
type projection struct {
	DictOrder []string          `json:"dictOrder,omitempty"`
	Typed     bool              `json:"typed,omitempty"`
	Tagged    bool              `json:"tagged,omitempty"`
	Area      string            `json:"area,omitempty"`
	Name      string            `json:"name"`
	File      string            `json:"file"`
	Origin    string            `json:"origin,omitempty"`
	Role      string            `json:"role,omitempty"`
	Target    string            `json:"target,omitempty"`
	Fields    map[string]label  `json:"fields,omitempty"`
	Members   map[string]string `json:"members,omitempty"`
	Cases     []alternative     `json:"cases,omitempty"`
	In        bool              `json:"in,omitempty"`
	Out       bool              `json:"out,omitempty"`
	Wire      bool              `json:"wire,omitempty"`
	To        string            `json:"to,omitempty"`
	From      string            `json:"from,omitempty"`
}

type label struct {
	Alias string `json:"alias,omitempty"`
	Name  string `json:"name,omitempty"`
	Ref   string `json:"ref,omitempty"`
}
type alternative struct {
	Index int    `json:"index"`
	Ref   string `json:"ref,omitempty"`
	Tag   string `json:"tag,omitempty"`
}

func (d projection) id() string {
	if d.Area != "" {
		return d.Area + "." + d.Name
	}
	return d.Name
}

type symbols struct {
	bodyKeys  map[string]string
	strict    bool
	baseError string
	*catalog
	models   []*projection
	names    map[string]*projection
	byOrigin map[string][]*projection
}

func (c *Contract) symbols(model *sdkmodel.Model, ops routes) (*symbols, error) {
	g := &symbols{bodyKeys: map[string]string{}, baseError: c.Client + "Error", catalog: makeCatalog(model, ops), names: map[string]*projection{}, byOrigin: map[string][]*projection{}}
	for _, s := range c.Services {
		for _, m := range s.Methods {
			if m.TS != nil && m.TS.BodyKey != "" {
				g.bodyKeys["req:"+m.key()] = m.TS.BodyKey
			}
		}
	}
	// Keep derived names local to this render. The same lock can be used
	// concurrently with multiple revisions of the OpenAPI document.
	for _, decl := range c.Models {
		d := &decl
		d.Fields = maps.Clone(d.Fields)
		d.Cases = slices.Clone(d.Cases)
		d.DictOrder = slices.Clone(d.DictOrder)
		g.models = append(g.models, d)
		if g.names[d.id()] != nil {
			return nil, fmt.Errorf("duplicate model %q", d.id())
		}
		g.names[d.id()] = d
		if d.Origin != "" {
			if g.Keys[d.Origin] == nil {
				return nil, fmt.Errorf("missing OpenAPI schema for %s at %s", d.id(), d.Origin)
			}
			g.byOrigin[d.Origin] = append(g.byOrigin[d.Origin], d)
		}
	}
	if err := g.extendModels(c.Language); err != nil {
		return nil, err
	}
	return g, nil
}

func flattened(t *sdkmodel.Type) []sdkmodel.Ref {
	var refs []sdkmodel.Ref
	for _, v := range t.Variants {
		x := v.Type.Type
		if x.Kind == sdkmodel.KindUnion && strings.HasPrefix(x.Origin, t.Origin+"/") {
			refs = append(refs, flattened(x)...)
		} else {
			refs = append(refs, v.Type)
		}
	}
	return refs
}
