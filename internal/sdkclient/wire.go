package sdkclient

import (
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// The transport only needs wire names, locations, media types and which
// credentials are safe for this operation. Keep type expressions in source.
type parameter struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	In       string `json:"in"`
	Style    string `json:"style,omitempty"`
	Explode  bool   `json:"explode"`
	Required bool   `json:"required,omitempty"`
	Type     string `json:"type,omitempty"`
}

type content struct {
	Media    string            `json:"media"`
	Encoding sdkmodel.Encoding `json:"encoding"`
	Type     string            `json:"type,omitempty"`
	Sentinel string            `json:"sentinel,omitempty"`
	Envelope bool              `json:"envelope,omitempty"`
}

type credential struct {
	ID     string `json:"id"`
	In     string `json:"in"`
	Name   string `json:"name"`
	Scheme string `json:"scheme,omitempty"`
}

type operation struct {
	Method    string              `json:"method"`
	Path      string              `json:"path"`
	Params    []parameter         `json:"params,omitempty"`
	Body      *content            `json:"body,omitempty"`
	Required  bool                `json:"required,omitempty"`
	Accept    string              `json:"accept,omitempty"`
	Results   map[string]*content `json:"results"`
	Security  [][]credential      `json:"security,omitempty"`
	TimeoutMS int64               `json:"timeout,omitempty"`
}

func (g *generator) wire(op *method) operation {
	o := operation{Method: op.op.Method, Path: op.op.Path, Accept: op.accept, Results: map[string]*content{}, TimeoutMS: op.op.Timeout.Milliseconds()}
	for _, v := range op.params {
		p := v.p
		o.Params = append(o.Params, parameter{v.name, p.Name, p.In, p.Style, p.Explode, p.Required, g.codec(p.Type)})
	}
	if op.body != nil {
		o.Body = g.content(op.body)
		o.Required = op.op.Body.Required
	}
	for status, c := range op.results {
		o.Results[status] = g.content(c)
	}
	for _, requirement := range op.op.Security {
		group := []credential{}
		for _, name := range slices.Sorted(maps.Keys(requirement)) {
			c := credential{ID: name}
			for _, scheme := range g.model.Security {
				if scheme.Name != name {
					continue
				}
				switch scheme.Type {
				case "apiKey":
					c.In, c.Name = scheme.In, scheme.ParamName
				case "http", "oauth2", "openIdConnect":
					if scheme.Type == "http" && !strings.EqualFold(scheme.Scheme, "basic") && !strings.EqualFold(scheme.Scheme, "bearer") {
						continue
					}
					c.In, c.Name = "header", "Authorization"
					c.Scheme = "Bearer"
					if strings.EqualFold(scheme.Scheme, "basic") {
						c.Scheme = "Basic"
					}
				}
			}
			group = append(group, c)
		}
		o.Security = append(o.Security, group)
	}
	return o
}

func (g *generator) content(c *sdkmodel.Content) *content {
	if c == nil {
		return nil
	}
	return &content{c.MediaType, c.Encoding, g.codec(c.Type), c.Sentinel, c.Envelope}
}

func (g *generator) server() string {
	if len(g.model.Servers) == 0 {
		return ""
	}
	return g.model.Servers[0].URL
}

// Only TypeScript needs a wire-name table. Python uses Pydantic aliases.
// Collection prefixes keep recursive model references finite.
func (g *generator) codec(ref sdkmodel.Ref) string {
	t := ref.Type
	if g.Language != TypeScript || t == nil {
		return ""
	}
	if t.Declared() {
		return g.types[t]
	}
	switch t.Kind {
	case sdkmodel.KindArray:
		return "[]" + g.codec(t.Elem)
	case sdkmodel.KindMap:
		return "{}" + g.codec(t.Elem)
	}
	return ""
}

func streaming(c *sdkmodel.Content) bool {
	return c != nil && (c.Encoding == sdkmodel.EncodingEventStream || c.Encoding == sdkmodel.EncodingJSONLines)
}
