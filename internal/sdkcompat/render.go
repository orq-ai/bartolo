package sdkcompat

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// Pin the pieces that select a published call signature and response parser.
// The selector includes the root reference, so changing a response to a
// different model cannot accidentally keep its old validator. Fields,
// validations and defaults still come from the current schema.
func shape(model *sdkmodel.Model, op *sdkmodel.Operation) string {
	sum := sha256.New()
	write := func(values ...any) { _, _ = sum.Write([]byte(literal(values))) }
	write(op.Security, op.Public)
	for _, scheme := range model.Security {
		write(scheme.Name, scheme.Type, scheme.Scheme, scheme.In, scheme.ParamName)
	}
	for _, p := range op.Params {
		write(p.In, p.Name, p.SDKName, p.Required, p.Style, p.Explode)
	}
	content := func(contents []*sdkmodel.Content) {
		for _, c := range contents {
			write(c.MediaType, c.Encoding, c.Envelope, c.Sentinel, sourceType(c.Type))
		}
	}
	if op.Body != nil {
		write("body", op.Body.Required)
		content(op.Body.Contents)
	}
	for _, r := range op.Responses {
		write("response", r.Status)
		content(r.Contents)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// Keep references pointing at the original types so recursive definitions and
// type lookups in the native renderers continue to share identity.
func subset(model *sdkmodel.Model, ops []*sdkmodel.Operation) *sdkmodel.Model {
	seen := map[*sdkmodel.Type]bool{}
	var walk func(sdkmodel.Ref)
	walk = func(r sdkmodel.Ref) {
		t := r.Type
		if t == nil || seen[t] {
			return
		}
		seen[t] = true
		walk(t.Elem)
		if t.Additional != nil {
			walk(*t.Additional)
		}
		for _, f := range t.Fields {
			walk(f.Type)
		}
		for _, v := range t.Variants {
			walk(v.Type)
		}
	}
	for _, op := range ops {
		for _, p := range op.Params {
			walk(p.Type)
		}
		if op.Body != nil {
			for _, c := range op.Body.Contents {
				walk(c.Type)
			}
		}
		for _, r := range op.Responses {
			for _, c := range r.Contents {
				walk(c.Type)
			}
		}
	}
	part := &sdkmodel.Model{Operations: ops, Security: model.Security}
	for _, t := range model.Types {
		if seen[t] {
			part.Types = append(part.Types, t)
		}
	}
	return part
}

type routes map[string]*sdkmodel.Operation

func (m method) key() string { return m.Verb + " " + m.Route }

// Match by verb and path. Operation IDs for anonymous endpoints can differ
// between generators, while hook consumers still depend on the published ID.
func (c *Contract) bind(model *sdkmodel.Model, capture bool) (routes, error) {
	available := routes{}
	for _, raw := range model.Operations {
		if op := raw.ForLanguage(c.Language); op != nil {
			available[op.Method+" "+op.Path] = op
		}
	}
	locked := routes{}
	for _, service := range c.Services {
		for i := range service.Methods {
			m := &service.Methods[i]
			key := m.key()
			op := available[key]
			if op == nil {
				return nil, fmt.Errorf("published method %s.%s has no matching operation for %s", service.Name, m.Name, key)
			}
			if locked[key] != nil {
				return nil, fmt.Errorf("ambiguous compatibility binding for %s", key)
			}
			if capture {
				m.Shape = shape(model, op)
			} else if m.Shape != shape(model, op) {
				return nil, fmt.Errorf("operation layout changed for %s.%s (%s), run sdk update-lock to review the new bindings", service.Name, m.Name, key)
			}
			locked[key] = op
		}
	}
	return locked, nil
}

type source struct{ strings.Builder }

func (s *source) line(pattern string, args ...any) {
	_, _ = fmt.Fprintf(s, pattern+"\n", args...)
}

func literal(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

type queryParam struct {
	Name    string `json:"name"`
	Explode bool   `json:"explode"`
}

type endpoint struct {
	ID         string            `json:"id"`
	Method     string            `json:"method"`
	Path       string            `json:"path"`
	Timeout    int64             `json:"timeout"`
	UserAgent  string            `json:"userAgent,omitempty"`
	PathParams []string          `json:"pathParams,omitempty"`
	Query      []queryParam      `json:"query,omitempty"`
	Headers    []string          `json:"headers,omitempty"`
	Aliases    map[string]string `json:"aliases,omitempty"`
	Content    string            `json:"content,omitempty"`
	FormJSON   []string          `json:"formJSON,omitempty"`
	HTTPMeta   bool              `json:"httpMeta,omitempty"`
	Required   bool              `json:"required,omitempty"`
	Public     bool              `json:"public,omitempty"`
	Accept     string            `json:"accept"`
}

func describe(op *sdkmodel.Operation, m method, opts sdkclient.Options) endpoint {
	e := endpoint{ID: m.ID, Method: op.Method, Path: op.Path, Timeout: cmp.Or(op.Timeout.Milliseconds(), opts.TimeoutMS), Public: op.Public}
	if m.TS != nil {
		e.Accept = m.TS.Accept
		e.UserAgent = opts.UserAgent
	} else {
		e.Accept = m.Py.Accept
	}
	for _, p := range op.Params {
		if p.SDKName != "" {
			if e.Aliases == nil {
				e.Aliases = map[string]string{}
			}
			e.Aliases[p.Name] = p.SDKName
		}
		switch p.In {
		case "path":
			e.PathParams = append(e.PathParams, p.Name)
		case "query":
			e.Query = append(e.Query, queryParam{Name: p.Name, Explode: p.Explode})
		case "header":
			e.Headers = append(e.Headers, p.Name)
		}
	}
	if op.Body != nil && len(op.Body.Contents) > 0 {
		e.Content = op.Body.Contents[0].MediaType
		e.Required = op.Body.Required
		if e.Content == "multipart/form-data" {
			for _, f := range op.Body.Contents[0].Type.Type.Fields {
				if jsonPart(f.Type) {
					e.FormJSON = append(e.FormJSON, f.Name)
				}
			}
		}
	}
	return e
}

// Plain scalar lists use the package's form encoding. Nested structures
// require a JSON part, including a list whose items are objects.
func jsonPart(r sdkmodel.Ref) bool {
	t := r.Type
	if t.Kind == sdkmodel.KindArray {
		t = t.Elem.Type
	}
	switch t.Kind {
	case sdkmodel.KindMap, sdkmodel.KindObject, sdkmodel.KindArray:
		return true
	}
	return false
}

// Render regenerates every service and operation from the matched schema.
func (c *Contract) Render(model *sdkmodel.Model, o sdkclient.Options) (map[string][]byte, error) {
	if err := o.Check(); err != nil {
		return nil, err
	}
	ops, err := c.bind(model, false)
	if err != nil {
		return nil, err
	}
	names, err := c.symbols(model, ops)
	if err != nil {
		return nil, err
	}
	names.strict = o.StrictValidation
	files := map[string][]byte{}
	if c.Language == sdkclient.TypeScript {
		if err := names.typescriptModels(files, c); err != nil {
			return nil, err
		}
	} else if err := names.pythonModels(files, c); err != nil {
		return nil, err
	}
	extra, err := c.additions(files, model, ops, o)
	if err != nil {
		return nil, err
	}
	if c.Language == sdkclient.TypeScript {
		if err := c.typescript(files, names, model, o, extra); err != nil {
			return nil, err
		}
	} else {
		if err := c.python(files, names, model, o, extra); err != nil {
			return nil, err
		}
	}
	return files, nil
}
