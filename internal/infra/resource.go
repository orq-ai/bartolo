package infra

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/infra/remote"
	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

func response(op *sdkmodel.Operation, path string) (*sdkmodel.Type, error) {
	for _, res := range op.Responses {
		if !strings.HasPrefix(res.Status, "2") {
			continue
		}
		for _, c := range res.Contents {
			if c.Encoding != sdkmodel.EncodingJSON {
				continue
			}
			t := c.Type.Type
			if path != "" {
				for _, key := range strings.Split(path, ".") {
					f := findField(t, key)
					if f == nil {
						return nil, fmt.Errorf("%s: response_path %q not found", op.ID, path)
					}
					t = f.Type.Type
				}
			}
			if t.Kind != sdkmodel.KindObject {
				return nil, fmt.Errorf("%s: expected a JSON object response", op.ID)
			}
			return t, nil
		}
	}
	return nil, fmt.Errorf("%s must return a JSON object with an ID", op.ID)
}

func findField(t *sdkmodel.Type, key string) *sdkmodel.Field {
	if t != nil {
		for _, f := range t.Fields {
			if f.Name == key {
				return f
			}
		}
	}
	return nil
}

func body(op *sdkmodel.Operation) (*sdkmodel.Type, error) {
	if op == nil || op.Body == nil {
		return nil, nil
	}
	for _, c := range op.Body.Contents {
		if c.Encoding == sdkmodel.EncodingJSON && c.Type.Type.Kind == sdkmodel.KindObject {
			return c.Type.Type, nil
		}
	}
	return nil, fmt.Errorf("%s: expected a JSON object request", op.ID)
}

func kindNameFor(name string) string {
	var s string
	for _, word := range sdkclient.Words(name) {
		s += strings.ToUpper(word[:1]) + word[1:]
	}
	return s
}

var pathParam = regexp.MustCompile(`\{([^{}]+)\}`)

func params(path string) []string {
	var out []string
	for _, match := range pathParam.FindAllStringSubmatch(path, -1) {
		out = append(out, match[1])
	}
	return out
}

func makeResource(name string, m Mapping, model *sdkmodel.Model) (remote.Resource, error) {
	r := remote.Resource{Name: name, Kind: cmp.Or(m.Kind, kindNameFor(name)), ID: cmp.Or(m.ID, "id"), ResponsePath: m.ResponsePath}
	r.Plural = cmp.Or(m.Plural, strings.ToLower(r.Kind)+"s")
	if !attributeName.MatchString(name) || !kindName.MatchString(r.Kind) || len(r.Kind) > 63 || !validLabel(r.Plural) {
		return r, fmt.Errorf("invalid resource name, kind, or plural")
	}
	if m.Read == "" {
		return r, fmt.Errorf("read is required")
	}
	if (m.Create != "" || m.Update != "" || m.Delete != "") && (m.Create == "" || m.Delete == "") {
		return r, fmt.Errorf("managed resources require create, read and delete; specify only read for a data source")
	}
	var create, read, update *sdkmodel.Operation
	var err error
	read, r.Read, err = resolve(model, m.Read, "GET")
	if err != nil {
		return r, err
	}
	if m.IdempotentCreate && m.Create == "" {
		return r, fmt.Errorf("idempotent_create requires a managed resource")
	}
	if m.Create != "" {
		create, r.Create, err = resolve(model, m.Create, "POST")
		if err != nil {
			return r, err
		}
		r.Create.Idempotent = m.IdempotentCreate
		_, r.Delete, err = resolve(model, m.Delete, "DELETE")
		if err != nil {
			return r, err
		}
		if m.Update != "" {
			update, r.Update, err = resolve(model, m.Update, "PATCH PUT")
			if err != nil {
				return r, err
			}
		}
	}
	pathNames := params(r.Read.Path)
	if len(pathNames) == 0 {
		return r, fmt.Errorf("read must address one resource with an ID path parameter")
	}
	r.IDParam = cmp.Or(m.IDParam, pathNames[len(pathNames)-1])
	if !slices.Contains(pathNames, r.IDParam) {
		return r, fmt.Errorf("id_param %q not in read path", r.IDParam)
	}
	for _, a := range []remote.Action{r.Create, r.Update, r.Delete} {
		if a.Method == "" {
			continue
		}
		want := slices.Clone(pathNames)
		if a.Method == "POST" {
			want = slices.DeleteFunc(want, func(s string) bool { return s == r.IDParam })
		}
		got := params(a.Path)
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			return r, fmt.Errorf("%s %s path parameters must match %v", a.Method, a.Path, want)
		}
	}
	readType, err := response(read, m.ResponsePath)
	if err != nil {
		return r, err
	}
	// Some APIs moved from flat responses to a single required, named
	// envelope. Infer only this unambiguous case and verify create below.
	if r.ResponsePath == "" && len(readType.Fields) == 1 {
		f := readType.Fields[0]
		if f.Name == name && f.Required && !f.WriteOnly && f.Type.Type.Kind == sdkmodel.KindObject && findField(f.Type.Type, r.ID) != nil {
			r.ResponsePath = name
			readType = f.Type.Type
		}
	}
	if err = checkID(readType, r.ID, read.ID); err != nil {
		return r, err
	}
	if create != nil {
		out, err := response(create, r.ResponsePath)
		if err != nil {
			return r, err
		}
		if err = checkID(out, r.ID, create.ID); err != nil {
			return r, err
		}
	}
	in, err := body(create)
	if err != nil {
		return r, err
	}
	patch, err := body(update)
	if err != nil {
		return r, err
	}
	if update != nil && patch == nil {
		return r, fmt.Errorf("%s: missing update body", update.ID)
	}
	used := map[string]bool{"id": true, "count": true, "depends_on": true, "provider": true, "for_each": true, "lifecycle": true, "connection": true, "provisioner": true}
	if m.IdempotentCreate {
		used["idempotency_key"] = true
	}
	fields := map[string]remote.Field{}
	add := func(f remote.Field) error {
		f.Name = strings.Join(sdkclient.Words(f.Wire), "_")
		// The provider exposes a computed import ID. A client-chosen key or a
		// second database ID must keep a distinct address in HCL.
		if f.Name == "id" {
			f.Name = "api_id"
		}
		if used[f.Name] || !attributeName.MatchString(f.Name) {
			return fmt.Errorf("reserved, invalid or duplicate attribute %q from %q", f.Name, f.Wire)
		}
		used[f.Name] = true
		fields[f.Wire] = f
		r.Fields = append(r.Fields, f)
		return nil
	}
	for _, wire := range pathNames {
		if wire == r.IDParam {
			continue
		}
		if wire == r.ID {
			return r, fmt.Errorf("parent and ID names conflict")
		}
		f := remote.Field{Wire: wire, Parent: true, Required: true, Input: true, Replace: true, Shape: remote.Shape{Kind: "string", MinLen: 1}}
		if err := add(f); err != nil {
			return r, err
		}
	}
	seen := map[string]bool{}
	if in != nil {
		for _, f := range in.Fields {
			if f.ReadOnly {
				continue
			}
			if f.Name == r.ID && !f.Required {
				return r, fmt.Errorf("client-assigned ID %q must be required or readOnly", f.Name)
			}
			seen[f.Name] = true
			if slices.Contains(m.Ignore, f.Name) {
				if f.Required {
					return r, fmt.Errorf("cannot ignore required field %q", f.Name)
				}
				continue
			}
			p := findField(patch, f.Name)
			isMutable := p != nil && !p.ReadOnly
			out := findField(readType, f.Name)
			s, err := shape(f.Type, map[*sdkmodel.Type]bool{}, true)
			if err != nil {
				return r, fmt.Errorf("%s: %w", f.Name, err)
			}
			var updateShape *remote.Shape
			if isMutable {
				ps, err := shape(p.Type, map[*sdkmodel.Type]bool{}, true)
				updateShape = &ps
				if err != nil || ps.Kind != s.Kind {
					return r, fmt.Errorf("incompatible update type for %q", f.Name)
				}
			}
			visible := out != nil && !out.WriteOnly && !f.WriteOnly && !s.Sensitive && !slices.Contains(m.InputOnly, f.Name)
			if visible {
				outputShape, err := shape(out.Type, map[*sdkmodel.Type]bool{}, false)
				if err != nil || outputShape.Kind != s.Kind {
					return r, fmt.Errorf("incompatible read type for %q, use input_only if this value cannot be read back", f.Name)
				}
			}
			if err := add(remote.Field{Wire: f.Name, Input: true, Description: f.Description, Required: f.Required, Shape: s, UpdateShape: updateShape, Output: visible, Mutable: isMutable, Replace: f.Name == r.ID || !isMutable || slices.Contains(m.Replace, f.Name), Sensitive: f.WriteOnly || s.Sensitive || slices.Contains(m.Sensitive, f.Name)}); err != nil {
				return r, err
			}
		}
	}
	if patch != nil {
		for _, f := range patch.Fields {
			if f.Required && !f.ReadOnly && !fields[f.Name].Required {
				return r, fmt.Errorf("required update field %q must be required on create", f.Name)
			}
		}
	}
	for _, f := range readType.Fields {
		if f.Name == r.ID || f.WriteOnly {
			continue
		}
		seen[f.Name] = true
		if _, ok := fields[f.Name]; ok || slices.Contains(m.Ignore, f.Name) {
			continue
		}
		s, err := shape(f.Type, map[*sdkmodel.Type]bool{}, false)
		if err != nil {
			return r, fmt.Errorf("%s: %w", f.Name, err)
		}
		if err := add(remote.Field{Wire: f.Name, Description: f.Description, Output: true, Shape: s, Sensitive: s.Sensitive || slices.Contains(m.Sensitive, f.Name)}); err != nil {
			return r, err
		}
	}
	for _, wire := range m.Replace {
		if !fields[wire].Input || fields[wire].Parent {
			return r, fmt.Errorf("unknown replace field %q", wire)
		}
	}
	for _, wire := range m.InputOnly {
		if !fields[wire].Input || fields[wire].Parent || wire == r.ID {
			return r, fmt.Errorf("unknown or invalid input_only field %q", wire)
		}
	}
	for _, wire := range m.Sensitive {
		if _, ok := fields[wire]; !ok {
			return r, fmt.Errorf("unknown sensitive field %q", wire)
		}
	}
	for _, wire := range m.Ignore {
		if !seen[wire] {
			return r, fmt.Errorf("unknown ignored field %q", wire)
		}
	}
	return r, nil
}

func checkID(t *sdkmodel.Type, key, id string) error {
	f := findField(t, key)
	if f != nil && !f.WriteOnly {
		typ := f.Type.Type
		if scalar := typ.SharedScalar(); scalar != nil {
			typ = scalar
		}
		k := typ.Kind
		if k == sdkmodel.KindEnum {
			k = typ.Base
		}
		if k == sdkmodel.KindString || k == sdkmodel.KindInteger {
			return nil
		}
	}
	return fmt.Errorf("%s: expected readable string or integer ID field %q", id, key)
}

func shape(ref sdkmodel.Ref, active map[*sdkmodel.Type]bool, input bool) (remote.Shape, error) {
	t := ref.Type
	var v remote.Shape
	if active[t] {
		return v, fmt.Errorf("recursive shapes require a custom resource")
	}
	active[t] = true
	defer delete(active, t)
	c := t.Constraints
	v = remote.Shape{Kind: string(t.Kind), Nullable: ref.Nullable, Sensitive: t.Format == "password", Enum: t.Values, Min: c.Minimum, Max: c.Maximum, ExclusiveMin: c.ExclusiveMin, ExclusiveMax: c.ExclusiveMax, Multiple: c.MultipleOf, Pattern: c.Pattern, MinLen: c.MinLength, MaxLen: c.MaxLength}
	if _, err := regexp.Compile(v.Pattern); err != nil {
		return v, err
	}
	switch t.Kind {
	case sdkmodel.KindEnum:
		v.Kind = string(t.Base)
	case sdkmodel.KindArray, sdkmodel.KindMap:
		elem, err := shape(t.Elem, active, input)
		if err != nil {
			return v, err
		}
		v.Items = &elem
		v.Sensitive = elem.Sensitive
		v.MinLen, v.MaxLen = c.MinItems, c.MaxItems
	case sdkmodel.KindObject:
		v.Properties = map[string]remote.Shape{}
		names := map[string]string{}
		used := map[string]bool{}
		v.Closed = t.Closed
		for _, f := range t.Fields {
			if input && f.ReadOnly || !input && f.WriteOnly {
				continue
			}
			field, err := shape(f.Type, active, input)
			if err != nil {
				return v, err
			}
			v.Sensitive = v.Sensitive || field.Sensitive || f.WriteOnly
			v.Properties[f.Name] = field
			key := strings.Join(sdkclient.Words(f.Name), "_")
			if attributeName.MatchString(key) && !used[key] {
				names[f.Name] = key
				used[key] = true
			}
			if f.Required {
				v.Required = append(v.Required, f.Name)
			}
		}
		if t.Additional == nil && len(names) > 0 && len(names) == len(v.Properties) {
			v.Names = names
		}
		if t.Additional != nil {
			s, err := shape(*t.Additional, active, input)
			if err != nil {
				return v, err
			}
			v.Items = &s
			v.Sensitive = v.Sensitive || s.Sensitive
		}
	case sdkmodel.KindUnion:
		if t.Discriminator != nil {
			v.Tag = t.Discriminator.Property
		}
		v.OneOf = t.OneOf
		for _, alt := range t.Variants {
			s, err := shape(alt.Type, active, input)
			if err != nil {
				return v, err
			}
			if _, err := regexp.Compile(alt.TagPattern); err != nil {
				return v, err
			}
			v.Sensitive = v.Sensitive || s.Sensitive
			v.Alternatives = append(v.Alternatives, remote.Choice{Tags: alt.Tags, Pattern: alt.TagPattern, Shape: s})
		}
	}
	return v, nil
}
