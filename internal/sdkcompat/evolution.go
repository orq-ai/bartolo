package sdkcompat

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// Traverse only definitions reachable from a public model. A lock records
// historical spellings, not a closed list of the fields and types in the API.
// Use a queue so newly added models can refer back to existing ones.
func (g *symbols) extendModels(lang string) error {
	queue := slices.Clone(g.models)
	for i := 0; i < len(queue); i++ {
		d := queue[i]
		if d.Role != "" {
			continue
		}
		t := g.Keys[d.Origin]
		if t == nil {
			return fmt.Errorf("missing OpenAPI schema for %s", d.id())
		}
		// When an existing response becomes part of a request, serializers
		// are needed down to its leaves. Revisit a model only when it gains
		// a direction. This also terminates for recursive references.
		need := func(child *projection) {
			if lang == sdkclient.TypeScript && child != nil && child.Role == "" &&
				(d.In && !child.In || d.Out && !child.Out) {
				child.In = child.In || d.In
				child.Out = child.Out || d.Out
				child.Wire = child.Out && g.Keys[child.Origin].Kind != sdkmodel.KindEnum
				queue = append(queue, child)
			}
		}
		start := len(g.models)
		seen := map[string]string{}
		for _, f := range t.Fields {
			if omit(d, f) {
				continue
			}
			l, known := d.Fields[f.Name]
			name := fieldName(d, f)
			if lang == sdkclient.Python {
				name = pyFieldName(d, f)
				if !known && name != f.Name {
					l.Alias = f.Name
				}
			}
			if other, ok := seen[name]; ok {
				return fmt.Errorf("%s fields %q and %q both map to %q, set a field name override", d.id(), other, f.Name, name)
			}
			seen[name] = f.Name
			if l.Ref == "" {
				l.Ref = g.discover(lang, d, f.Type, need)
			} else {
				need(g.names[l.Ref])
			}
			if l != (label{}) {
				if d.Fields == nil {
					d.Fields = map[string]label{}
				}
				d.Fields[f.Name] = l
			}
		}
		if t.Additional != nil {
			g.discover(lang, d, *t.Additional, need)
		}
		if t.Kind == sdkmodel.KindUnion {
			refs := flattened(t)
			if lang == sdkclient.Python {
				refs = nil
				for _, v := range t.Variants {
					refs = append(refs, v.Type)
				}
			}
			used := map[int]bool{}
			for _, a := range d.Cases {
				if a.Index < 0 || a.Index >= len(refs) {
					return fmt.Errorf("%s has no variant at index %d", d.id(), a.Index)
				}
				used[a.Index] = true
				need(g.names[a.Ref])
			}
			for index, r := range refs {
				if used[index] || t.Discriminator != nil && !t.Discriminator.Inferred && index < len(t.Variants) && len(t.Variants[index].Tags) == 0 {
					continue
				}
				id := g.discover(lang, d, r, need)
				if id == "" && r.Type.Declared() {
					if child := g.resolve(r.Type, d.Out); child != nil {
						id = child.id()
					}
				}
				d.Cases = append(d.Cases, alternative{Index: index, Ref: id})
				if len(d.DictOrder) > 0 && id != "" {
					d.DictOrder = append(d.DictOrder, id)
				}
			}
		}
		queue = append(queue, g.models[start:]...)
	}
	return nil
}

// Inline literal and homogeneous string alternatives need no exported name.
func (g *symbols) discover(lang string, owner *projection, r sdkmodel.Ref, need func(*projection)) string {
	t := r.Type
	for t.Kind == sdkmodel.KindArray || t.Kind == sdkmodel.KindMap {
		if t.Declared() {
			return ""
		}
		t = t.Elem.Type
	}
	if !t.Declared() || t.Kind == sdkmodel.KindEnum && len(t.Values) == 1 {
		return ""
	}
	if child := g.resolve(t, owner.Out); child != nil {
		need(child)
		// TypeScript may intentionally inline an existing named union.
		if lang == sdkclient.TypeScript && t.Kind == sdkmodel.KindUnion {
			return ""
		}
		return child.id()
	}
	if t.Kind == sdkmodel.KindUnion && !slices.ContainsFunc(t.Variants, func(v *sdkmodel.Variant) bool {
		return v.Type.Type.Kind != sdkmodel.KindString
	}) {
		return ""
	}
	d := &projection{Name: t.Name, Origin: t.Origin, File: strings.ToLower(t.Name)}
	if lang == sdkclient.TypeScript {
		d.Area = "components"
		if strings.HasPrefix(t.Origin, "#/paths/") {
			d.Area = "operations"
		}
		d.Out, d.In = t.Input || owner.Out, t.Output || owner.In
		d.Wire = d.Out && t.Kind != sdkmodel.KindEnum
	} else {
		d.Typed = t.Kind != sdkmodel.KindEnum
		d.Tagged = t.Discriminator != nil && !t.Discriminator.Inferred
	}
	for i := 2; g.names[d.id()] != nil; i++ {
		d.Name = fmt.Sprintf("%s%d", t.Name, i)
		d.File = strings.ToLower(d.Name)
	}
	if d.Area == owner.Area && strings.HasPrefix(t.Origin, owner.Origin+"/") {
		d.File = owner.File
	}
	g.names[d.id()] = d
	g.byOrigin[t.Origin] = append(g.byOrigin[t.Origin], d)
	g.models = append(g.models, d)
	return d.id()
}

func pyFieldName(d *projection, f *sdkmodel.Field) string {
	return cmp.Or(d.Fields[f.Name].Name, pyName(cmp.Or(f.SDKName, f.Name)))
}

// Extend the original Python keyword ordering for flattened requests.
func (g *symbols) extendKeywords(m method) (method, error) {
	p := *m.Py
	d := g.names[p.Request]
	if d == nil || len(m.Arguments) == 1 && len(p.Paths[m.Arguments[0]]) == 0 {
		return m, nil
	}
	m.Py = &p
	p.Paths = maps.Clone(p.Paths)
	m.Arguments = slices.Clone(m.Arguments)
	used := map[string]bool{}
	nested := map[string]bool{}
	for _, path := range p.Paths {
		used[strings.Join(path, ".")] = true
		if len(path) == 2 {
			nested[path[0]] = true
		}
	}
	var appendFields func(*projection, string) error
	appendFields = func(owner *projection, prefix string) error {
		if owner == nil || g.Keys[owner.Origin] == nil {
			return fmt.Errorf("unknown argument owner on %s", m.ID)
		}
		for _, f := range g.Keys[owner.Origin].Fields {
			name := pyFieldName(owner, f)
			if prefix == "" && nested[name] {
				if err := appendFields(g.names[owner.Fields[f.Name].Ref], name); err != nil {
					return err
				}
				continue
			}
			path := []string{name}
			if prefix != "" {
				path = []string{prefix, name}
			}
			if used[strings.Join(path, ".")] || f.ReadOnly {
				continue
			}
			if _, taken := p.Paths[name]; taken || slices.Contains([]string{"self", "retries", "http_headers", "timeout_ms", "server_url", "accept_header_override"}, name) {
				return fmt.Errorf("new field %q conflicts with a parameter on %s, set a name override", name, m.ID)
			}
			if p.Paths == nil {
				p.Paths = map[string][]string{}
			}
			p.Paths[name] = path
			m.Arguments = append(m.Arguments, name)
		}
		return nil
	}
	err := appendFields(d, "")
	return m, err
}
