package sdkcompat

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// Update builds a replacement naming profile in a new directory. Its only
// inputs are the previous profile and the two OpenAPI revisions. Validate
// both ends of the migration before exposing the new profile to the caller.
func Update(out io.Writer, lang, src, dest string, old, next *sdkmodel.Model, allowBreaking bool) error {
	if err := newDestination(dest); err != nil {
		return err
	}
	c, err := Load(src, lang)
	if err != nil {
		return err
	}
	before, err := c.bind(old, false)
	if err != nil {
		return fmt.Errorf("original schema: %w", err)
	}
	prior, err := c.symbols(old, before)
	if err != nil {
		return fmt.Errorf("original schema: %w", err)
	}
	changes := sdkmodel.Diff(old, next)
	for _, change := range changes {
		if change.Severity == sdkmodel.Breaking {
			if _, err := fmt.Fprintln(out, change); err != nil {
				return err
			}
		}
	}
	bump := sdkmodel.Bump(changes)
	if _, err := fmt.Fprintln(out, "version bump:", bump); err != nil {
		return err
	}
	if !allowBreaking && bump == "major" {
		return fmt.Errorf("review the breaking changes before using --allow-breaking for a major release")
	}
	after, err := c.bind(next, true)
	if err != nil {
		return err
	}
	updated := makeCatalog(next, after)
	if err := c.updateModels(prior, updated, allowBreaking); err != nil {
		return err
	}
	for i := range c.Services {
		for j := range c.Services[i].Methods {
			m := &c.Services[i].Methods[j]
			key := m.key()
			if err := c.updateMethod(m, old, next, prior, updated); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
	}
	if err := c.check(lang); err != nil {
		return err
	}
	if err := c.checkModels(); err != nil {
		return err
	}
	opts := sdkclient.Options{Language: lang, Package: c.Package, Distribution: c.Distribution, Version: c.Version, ClientName: c.Client}
	if _, err := c.Render(next, opts); err != nil {
		return err
	}
	return c.save(dest)
}

// An inline schema can disappear along with the property owning it. Remove
// the label only when the caller has opted in to a breaking revision.
func (c *Contract) updateModels(prior *symbols, updated *catalog, allowBreaking bool) error {
	kept := c.Models[:0]
	for _, d := range c.Models {
		if d.Origin != "" && updated.Keys[d.Origin] == nil {
			if !allowBreaking {
				return fmt.Errorf("missing published model %s at %s", d.id(), d.Origin)
			}
			continue
		}
		if d.Role == "" {
			t := updated.Keys[d.Origin]
			if t.Kind != prior.Keys[d.Origin].Kind {
				return fmt.Errorf("type kind changed for %s, review its binding", d.id())
			}
			for name, label := range d.Fields {
				field := property(t, name)
				if field == nil {
					if !allowBreaking {
						return fmt.Errorf("missing published field %s.%s", d.id(), name)
					}
					delete(d.Fields, name)
					continue
				}
				// Keep the field spelling when a property starts referring
				// to a different schema. Re-discover its current type.
				before := property(prior.Keys[d.Origin], name)
				if label.Ref != "" && before != nil && sourceType(before.Type) != sourceType(field.Type) {
					label.Ref = ""
					d.Fields[name] = label
				}
			}
			if t.Kind == sdkmodel.KindEnum {
				for key := range d.Members {
					if !slices.ContainsFunc(t.Values, func(value any) bool { return fmt.Sprint(value) == key }) {
						delete(d.Members, key)
					}
				}
			}
		}
		kept = append(kept, d)
	}
	c.Models = kept
	return nil
}

func property(t *sdkmodel.Type, name string) *sdkmodel.Field {
	for _, f := range t.Fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

func sourceType(r sdkmodel.Ref) string {
	for r.Type != nil && !r.Type.Declared() && r.Type.Elem.Type != nil {
		r = r.Type.Elem
	}
	if r.Type == nil {
		return ""
	}
	return r.Type.Origin
}

// Retain the published parameter positions, success types and authentication.
// A new optional query value or JSON error has a deterministic binding. Other
// call layout changes require a human decision even for a major release.
func (c *Contract) updateMethod(m *method, old, next *sdkmodel.Model, prior *symbols, updated *catalog) error {
	before, after := prior.Ops[m.key()], updated.Ops[m.key()]
	was, now := *before, *after
	was.Responses = successes(before)
	now.Responses = successes(after)
	now.Params = nil
	for _, p := range after.Params {
		if slices.ContainsFunc(before.Params, func(q *sdkmodel.Param) bool { return q.In == p.In && q.Name == p.Name }) {
			now.Params = append(now.Params, p)
		} else if p.Required || p.In != "query" || p.Style != "form" {
			return fmt.Errorf("cannot infer where to put new %s parameter %q", p.In, p.Name)
		}
	}
	if shape(old, &was) != shape(next, &now) {
		return fmt.Errorf("authentication, request or success layout changed, review the method signature")
	}
	if m.Py != nil {
		if err := m.updateKeywords(prior, updated); err != nil {
			return err
		}
	}
	if len(before.Params) == 0 && len(after.Params) > 0 {
		if err := c.addRequestModel(m, before.Body != nil); err != nil {
			return err
		}
	}
	if !maps.Equal(errorLayout(before), errorLayout(after)) {
		return c.updateErrors(m, after)
	}
	return nil
}

// The first query parameter needs a request object, even on a method
// that used to take just a body. Keep that transport detail out of the
// public signature. Nested paths keep Python's flattened keywords intact.
func (c *Contract) addRequestModel(m *method, hasBody bool) error {
	name := tsMember(m.ID) + "Parameters"
	if !moduleName.MatchString(name) {
		name = tsMember(m.Name) + "Parameters"
	}
	d := projection{Name: name, File: strings.ToLower(name), Origin: "req:" + m.key()}
	if m.TS != nil {
		d.Area, d.Out, d.Wire = "operations", true, true
		if hasBody {
			if m.TS.Request == "" || !slices.Equal(m.Arguments, []string{"request"}) {
				return fmt.Errorf("cannot preserve the body argument on %s", m.ID)
			}
			d.Fields = map[string]label{"requestBody": {Name: "request", Ref: m.TS.Request}}
			m.TS.BodyArgument = true
			m.TS.BodyKey = "requestBody"
		}
		m.TS.Request = d.id()
	} else {
		d.Typed = true
		if hasBody {
			if m.Py.Request == "" {
				return fmt.Errorf("cannot preserve the body keywords on %s", m.ID)
			}
			d.Fields = map[string]label{"requestBody": {Name: "request_body", Ref: m.Py.Request}}
			for arg, path := range m.Py.Paths {
				m.Py.Paths[arg] = append([]string{"request_body"}, path...)
			}
		}
		m.Py.Request = d.id()
	}
	c.Models = append(c.Models, d)
	return nil
}

// Each flattened Python argument points to a path of public field names.
// A major revision may remove an optional field inside the request body.
func (m *method) updateKeywords(prior *symbols, updated *catalog) error {
	kept := m.Arguments[:0]
args:
	for _, arg := range m.Arguments {
		id := m.Py.Request
		for _, name := range m.Py.Paths[arg] {
			d := prior.names[id]
			if d == nil {
				return fmt.Errorf("missing request model for %s", arg)
			}
			t := updated.Keys[d.Origin]
			if t == nil {
				return fmt.Errorf("missing request schema for %s", arg)
			}
			idx := slices.IndexFunc(t.Fields, func(f *sdkmodel.Field) bool { return pyFieldName(d, f) == name })
			if idx < 0 {
				delete(m.Py.Paths, arg)
				continue args
			}
			id = d.Fields[t.Fields[idx].Name].Ref
		}
		kept = append(kept, arg)
	}
	m.Arguments = kept
	return nil
}

func successes(op *sdkmodel.Operation) []*sdkmodel.Response {
	var results []*sdkmodel.Response
	for _, r := range op.Responses {
		if r.Success() {
			results = append(results, r)
		}
	}
	return results
}

func errorLayout(op *sdkmodel.Operation) map[string]string {
	out := map[string]string{}
	for _, r := range op.Responses {
		if !r.Success() {
			out[r.Status] = ""
			for _, v := range r.Contents {
				out[r.Status+" "+v.MediaType] = sourceType(v.Type)
			}
		}
	}
	return out
}

func (c *Contract) updateErrors(m *method, op *sdkmodel.Operation) error {
	if m.TS != nil {
		m.TS.Results = slices.DeleteFunc(m.TS.Results, func(r tsResult) bool { return !strings.HasPrefix(r.Status, "2") })
	} else {
		m.Py.Results = slices.DeleteFunc(m.Py.Results, func(r pyResult) bool { return r.Kind == "error" })
	}
	for _, r := range op.Responses {
		if r.Success() {
			continue
		}
		// Unspecified error bodies use the transport's fallback error.
		if len(r.Contents) == 0 {
			continue
		}
		if !statusCode.MatchString(r.Status) || len(r.Contents) != 1 || r.Contents[0].MediaType != "application/json" || r.Contents[0].Type.Type.Kind != sdkmodel.KindObject {
			return fmt.Errorf("expected a JSON error model for status %s", r.Status)
		}
		d := c.errorModel(r.Contents[0].Type.Type)
		if m.TS != nil {
			m.TS.Results = append(m.TS.Results, tsResult{Status: r.Status, Media: "application/json", Model: d.id()})
		} else {
			m.Py.Results = append(m.Py.Results, pyResult{Status: r.Status, Media: "application/json", Kind: "error", Model: d.Target, Wrapper: d.id()})
		}
	}
	return nil
}

func (c *Contract) errorModel(t *sdkmodel.Type) projection {
	for _, d := range c.Models {
		if d.Role == "error" && d.Origin == t.Origin {
			return d
		}
	}
	wrapper := projection{Role: "error", Name: t.Name, File: strings.ToLower(t.Name), Origin: t.Origin}
	if c.Language == sdkclient.TypeScript {
		wrapper.Area = "errors"
		wrapper.In = true
	}
	data := projection{Name: t.Name + "Data", File: wrapper.File, Area: wrapper.Area, Origin: t.Origin}
	wrapper.Target = data.id()
	c.Models = append(c.Models, data, wrapper)
	return wrapper
}
