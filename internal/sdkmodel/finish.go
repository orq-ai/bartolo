package sdkmodel

import (
	"fmt"
	"sort"
	"strings"
)

// finish runs the passes that need every type to exist: pointing recursive
// references at their targets, tidying unions, marking which types requests
// and responses use, and ordering the result.
func (b *builder) finish() {
	b.resolveReferences()
	if !b.preserveShapes {
		b.collapseUnions()
	}
	for _, t := range b.model.Types {
		if t.Kind == KindUnion {
			discriminate(t, b.preserveShapes)
		}
	}
	for _, op := range b.model.Operations {
		input, output := op.refs()
		for _, r := range input {
			mark(r.Type, true)
		}
		for _, r := range output {
			mark(r.Type, false)
		}
	}
	sort.SliceStable(b.model.Types, func(i, j int) bool { return b.model.Types[i].Name < b.model.Types[j].Name })
	sort.SliceStable(b.model.Operations, func(i, j int) bool {
		gi, gj := strings.Join(b.model.Operations[i].Group, "."), strings.Join(b.model.Operations[j].Group, ".")
		if gi != gj {
			return gi < gj
		}
		return b.model.Operations[i].Name < b.model.Operations[j].Name
	})
	sort.Strings(b.model.Warnings)
}

// Only follow direct union-to-union edges. An object field or container
// consumes part of the JSON, so recursive trees through either are safe.
// Direct cycles would keep decoding the same bytes and can also produce
// illegal circular type aliases.
func checkUnionCycles(types []*Type) error {
	active, done := map[*Type]bool{}, map[*Type]bool{}
	var visit func(*Type) error
	visit = func(t *Type) error {
		if t.Kind != KindUnion || done[t] {
			return nil
		}
		if active[t] {
			return fmt.Errorf("%s: direct union cycle through %s; put recursive references inside an object field or container", t.Origin, t.Name)
		}
		active[t] = true
		for _, v := range t.Variants {
			if err := visit(v.Type.Type); err != nil {
				return err
			}
		}
		delete(active, t)
		done[t] = true
		return nil
	}
	for _, t := range types {
		if err := visit(t); err != nil {
			return err
		}
	}
	return nil
}

// A recursive array or map needs a name. Without one, neither a signature
// nor a generated declaration can ever finish spelling its element type.
// Repeat after collapsing unions, which can expose another structural cycle.
func (b *builder) resolveReferences() {
	b.eachRef(resolveAlias)
	for _, origin := range sortedKeys(b.resolved) {
		r := b.resolved[origin]
		resolveAlias(&r)
		t := r.Type
		if !recursiveContainer(t) {
			continue
		}
		t.Origin = origin
		t.Name = b.names.name(origin, origin[strings.LastIndex(origin, "/")+1:])
		b.model.Types = append(b.model.Types, t)
	}
}

// A named type already terminates the spelling of a reference. Only name
// a container on the cycle, never another container that points into it.
func recursiveContainer(start *Type) bool {
	seen := map[*Type]bool{}
	for t := start; t != nil && !t.Declared(); t = t.Elem.Type {
		if t.Kind != KindArray && t.Kind != KindMap {
			return false
		}
		if seen[t] {
			return t == start
		}
		seen[t] = true
	}
	return false
}

// collapseUnions merges the variants of each union that are one type, and
// replaces a union left with a single variant by that variant: `oneOf` of a
// date-time string and a date-time string is a date-time string. Collapsing
// one union can make two variants of another the same, so it repeats until
// nothing changes.
func (b *builder) collapseUnions() {
	for changed := true; changed; {
		changed = false
		kept := b.model.Types[:0]
		for _, t := range b.model.Types {
			if t.Kind == KindUnion {
				mergeVariants(t)
				if len(t.Variants) == 1 {
					t.alias = &t.Variants[0].Type
					changed = true
					continue
				}
			}
			kept = append(kept, t)
		}
		b.model.Types = kept
		if changed {
			b.resolveReferences()
		}
	}
}

// refs returns the references a type holds.
func (t *Type) refs() []*Ref {
	var out []*Ref
	if t.Kind == KindArray || t.Kind == KindMap {
		out = append(out, &t.Elem)
	}
	for _, f := range t.Fields {
		out = append(out, &f.Type)
	}
	if t.Additional != nil {
		out = append(out, t.Additional)
	}
	for _, v := range t.Variants {
		out = append(out, &v.Type)
	}
	return out
}

// refs returns the references an operation takes in and gives back.
func (op *Operation) refs() (input, output []*Ref) {
	for _, p := range op.Params {
		input = append(input, &p.Type)
	}
	if op.Body != nil {
		for _, c := range op.Body.Contents {
			input = append(input, &c.Type)
		}
	}
	for _, r := range op.Responses {
		for _, c := range r.Contents {
			output = append(output, &c.Type)
		}
	}
	return input, output
}

// eachRef calls visit on every reference in the model, once.
func (b *builder) eachRef(visit func(*Ref)) {
	seen := map[*Type]bool{}
	var walk func(r *Ref)
	walk = func(r *Ref) {
		visit(r)
		t := r.Type
		if t == nil || seen[t] {
			return
		}
		seen[t] = true
		for _, held := range t.refs() {
			walk(held)
		}
	}
	for _, t := range b.model.Types {
		walk(&Ref{Type: t})
	}
	for _, op := range b.model.Operations {
		input, output := op.refs()
		for _, r := range append(input, output...) {
			walk(r)
		}
	}
}

// resolveAlias points a reference to a placeholder at the type the
// placeholder turned out to be.
func resolveAlias(r *Ref) {
	// The bound guards against a component that only wraps itself.
	for hops := 0; r.Type != nil && r.Type.alias != nil && hops < 64; hops++ {
		alias := r.Type.alias
		r.Nullable = r.Nullable || alias.Nullable
		r.Type = alias.Type
	}
	if r.Type == nil || r.Type.alias != nil || r.Type.Kind == "" {
		r.Type = &Type{Kind: KindAny}
	}
}

// Equal host-language types can still accept different JSON values. Keep
// their constraints in the branch identity, including nested array items.
func variantConstraints(r Ref) string {
	t := r.Type
	if t == nil || t.Declared() {
		return ""
	}
	c := t.Constraints
	var out strings.Builder
	if c.Pattern != "" {
		fmt.Fprintf(&out, " pattern=%q", c.Pattern)
	}
	if c.MinLength > 0 {
		fmt.Fprintf(&out, " minLength=%d", c.MinLength)
	}
	if c.MaxLength != nil {
		fmt.Fprintf(&out, " maxLength=%d", *c.MaxLength)
	}
	if c.Minimum != nil {
		fmt.Fprintf(&out, " minimum=%v", *c.Minimum)
		if c.ExclusiveMin {
			out.WriteString(" exclusive")
		}
	}
	if c.Maximum != nil {
		fmt.Fprintf(&out, " maximum=%v", *c.Maximum)
		if c.ExclusiveMax {
			out.WriteString(" exclusive")
		}
	}
	if c.MultipleOf != nil {
		fmt.Fprintf(&out, " multipleOf=%v", *c.MultipleOf)
	}
	if c.MinItems > 0 {
		fmt.Fprintf(&out, " minItems=%d", c.MinItems)
	}
	if c.MaxItems != nil {
		fmt.Fprintf(&out, " maxItems=%d", *c.MaxItems)
	}
	if t.Kind == KindArray || t.Kind == KindMap {
		if nested := variantConstraints(t.Elem); nested != "" {
			out.WriteString(" items(" + nested[1:] + ")")
		}
	}
	return out.String()
}

// mergeVariants folds only branches with equivalent types and constraints.
func mergeVariants(t *Type) {
	var out []*Variant
	index := map[string]int{}
	for _, v := range t.Variants {
		key := signature(v.Type) + variantConstraints(v.Type)
		if i, seen := index[key]; seen {
			out[i].Tags = append(out[i].Tags, v.Tags...)
			continue
		}
		index[key] = len(out)
		out = append(out, v)
	}
	t.Variants = out
}

// discriminate finds the value of the discriminator property that selects
// each variant of a union. Where the document declares no discriminator, it
// looks for one.
func discriminate(t *Type, preserve bool) {
	if t.Discriminator == nil {
		inferDiscriminator(t)
		return
	}
	for _, v := range t.Variants {
		if len(v.Tags) > 0 {
			continue
		}
		property := t.Discriminator.Property
		if tag, ok := literalField(v.Type.Type, property); ok {
			v.Tags = []string{tag}
			continue
		}
		// Locks reproduce the exact set of declared alternatives from the
		// published SDK, including intentional omissions from its tag table.
		if preserve {
			continue
		}
		for _, f := range v.Type.Type.Fields {
			if f.Name != property {
				continue
			}
			switch typ := f.Type.Type; {
			case typ.Kind == KindEnum:
				for _, value := range typ.Values {
					v.Tags = append(v.Tags, fmt.Sprint(value))
				}
			case typ.Kind == KindString && typ.Constraints.Pattern != "":
				v.TagPattern = typ.Constraints.Pattern
			case v.implicitTag != "":
				v.Tags = []string{v.implicitTag}
			}
			break
		}
	}
}

// inferDiscriminator finds a discriminator for a union of objects: a property
// every variant requires, with a constant that differs in each.
func inferDiscriminator(t *Type) {
	if len(t.Variants) < 2 || t.Variants[0].Type.Type.Kind != KindObject {
		return
	}
	for _, f := range t.Variants[0].Type.Type.Fields {
		tags := distinctLiterals(t.Variants, f.Name)
		if tags == nil {
			continue
		}
		t.Discriminator = &Discriminator{Property: f.Name, Inferred: true}
		for i, v := range t.Variants {
			v.Tags = []string{tags[i]}
		}
		return
	}
}

// distinctLiterals returns the constant each variant holds in property, or
// nil unless every variant has one and no two share it.
func distinctLiterals(variants []*Variant, property string) []string {
	tags := make([]string, 0, len(variants))
	seen := map[string]bool{}
	for _, v := range variants {
		tag, ok := literalField(v.Type.Type, property)
		if !ok || seen[tag] {
			return nil
		}
		seen[tag] = true
		tags = append(tags, tag)
	}
	return tags
}

// literalField returns the constant a required property of an object holds.
func literalField(t *Type, property string) (string, bool) {
	if t.Kind != KindObject {
		return "", false
	}
	for _, f := range t.Fields {
		if f.Name != property {
			continue
		}
		value, ok := f.Type.Type.Literal()
		if !ok || !f.Required {
			return "", false
		}
		return fmt.Sprint(value), true
	}
	return "", false
}

// mark records that t, and everything it holds, is used in a request (input)
// or a response.
func mark(t *Type, input bool) {
	if t == nil || (input && t.Input) || (!input && t.Output) {
		return
	}
	if input {
		t.Input = true
	} else {
		t.Output = true
	}
	for _, held := range t.refs() {
		mark(held.Type, input)
	}
}

// typedFormats are the formats that change the type an SDK gives a value: a
// date-time is a date object and an int64 a wider integer, where an email or
// a ULID is still a string.
var typedFormats = map[string]bool{
	"date-time": true, "date": true, "binary": true, "byte": true,
	"int32": true, "int64": true, "uint32": true, "uint64": true,
	"float": true, "double": true,
}

// signature spells a reference out: a declared type by name, a structural
// one by its parts. Two references with one signature are the same type to
// an SDK user.
func signature(r Ref) string { return spell(r, false) }

// spell is signature, with every format when allFormats is set and only the
// ones that change the SDK's type otherwise.
func spell(r Ref, allFormats bool) string {
	var s string
	t := r.Type
	switch {
	case t == nil:
		s = "any"
	case t.Declared():
		s = t.Name
	case t.Kind == KindArray:
		s = "[" + spell(t.Elem, allFormats) + "]"
	case t.Kind == KindMap:
		s = "{" + spell(t.Elem, allFormats) + "}"
	case t.Format != "" && (allFormats || typedFormats[t.Format]):
		s = string(t.Kind) + "(" + t.Format + ")"
	default:
		s = string(t.Kind)
	}
	if r.Nullable {
		s += "?"
	}
	return s
}
