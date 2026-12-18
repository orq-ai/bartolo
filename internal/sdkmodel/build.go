package sdkmodel

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/orq-ai/bartolo/internal/spec"
)

// Options configure Build.
type Options struct {
	// Names pins declared type names by origin: the content of a name lock
	// file. A type whose origin is listed gets that name whatever it would be
	// called otherwise.
	Names map[string]string
	// PreserveShapes retains independently named branches and empty objects
	// when a published SDK exposes them as distinct public declarations.
	PreserveShapes bool
}

// Load parses an OpenAPI document for Build. It records where each element
// sits in the source, which Build uses to keep properties in document order.
func Load(data []byte) (*openapi3.T, error) {
	return spec.Load(data, true)
}

// Build models doc. It fails when the document cannot produce a usable SDK:
// two operations with the same name in one group, or a lock file that gives
// one name to two types. Anything it can approximate is modeled and reported
// in Model.Warnings.
func Build(doc *openapi3.T, opts Options) (*Model, error) {
	names, err := newNamer(opts.Names)
	if err != nil {
		return nil, err
	}
	b := &builder{
		preserveShapes: opts.PreserveShapes,
		doc:            doc,
		names:          names,
		model:          &Model{},
		components:     map[string]*Type{},
		active:         map[*openapi3.Schema]*Type{},
		resolved:       map[string]Ref{},
		anyType:        &Type{Kind: KindAny},
	}
	b.describe()
	b.buildComponents()
	if err := b.buildOperations(); err != nil {
		return nil, err
	}
	b.finish()
	if err := checkUnionCycles(b.model.Types); err != nil {
		return nil, err
	}
	return b.model, nil
}

// Names returns the declared name of every type by origin: what a name lock
// file holds.
func (m *Model) Names() map[string]string {
	names := make(map[string]string, len(m.Types))
	for _, t := range m.Types {
		names[t.Origin] = t.Name
	}
	return names
}

type builder struct {
	preserveShapes bool
	doc            *openapi3.T
	names          *namer
	model          *Model
	// components holds the type of each referenced component, by $ref. It is
	// filled in before the component is built so a recursive reference finds
	// it; resolved holds the finished reference.
	components map[string]*Type
	// An inline property can inherit itself through allOf on its parent.
	// Only reuse the type while expanding that exact schema, so unrelated
	// uses of the same inline shape still get their own names.
	active   map[*openapi3.Schema]*Type
	resolved map[string]Ref
	anyType  *Type
}

const componentPrefix = "#/components/schemas/"

func (b *builder) warn(format string, args ...any) {
	b.model.Warnings = append(b.model.Warnings, fmt.Sprintf(format, args...))
}

func (b *builder) any() Ref { return Ref{Type: b.anyType} }

func (b *builder) describe() {
	if info := b.doc.Info; info != nil {
		b.model.Title = info.Title
		b.model.Version = info.Version
		b.model.Description = info.Description
	}
	for _, server := range b.doc.Servers {
		if server != nil {
			url := server.URL
			for _, name := range sortedKeys(server.Variables) {
				if variable := server.Variables[name]; variable != nil {
					url = strings.ReplaceAll(url, "{"+name+"}", variable.Default)
				}
			}
			b.model.Servers = append(b.model.Servers, Server{URL: url, Description: server.Description})
		}
	}
	b.model.Timeout = timeout(b.doc.Extensions)
	if b.doc.Components == nil {
		return
	}
	for _, name := range sortedKeys(b.doc.Components.SecuritySchemes) {
		ref := b.doc.Components.SecuritySchemes[name]
		if ref == nil || ref.Value == nil {
			continue
		}
		scheme := ref.Value
		b.model.Security = append(b.model.Security, &SecurityScheme{
			Name:        name,
			Type:        scheme.Type,
			Scheme:      strings.ToLower(scheme.Scheme),
			In:          scheme.In,
			ParamName:   scheme.Name,
			Description: scheme.Description,
		})
	}
}

// buildComponents models every component schema, used by an operation or not.
// Their names are claimed first, so a type declared inside one component
// cannot take the name another component is about to get.
func (b *builder) buildComponents() {
	if b.doc.Components == nil {
		return
	}
	keys := sortedKeys(b.doc.Components.Schemas)
	for _, key := range keys {
		b.names.name(componentPrefix+escapePointer(key), key)
	}
	for _, key := range keys {
		if ref := b.doc.Components.Schemas[key]; ref != nil && ref.Value != nil {
			b.component(componentPrefix+escapePointer(key), ref.Value)
		}
	}
}

// ref models the schema at l and returns a use of its type.
func (b *builder) ref(sr *openapi3.SchemaRef, l loc) Ref {
	if sr == nil || sr.Value == nil {
		return b.any()
	}
	if sr.Ref != "" {
		return b.component(sr.Ref, sr.Value)
	}
	return b.schema(sr.Value, l, nil)
}

// component models a schema reached through a $ref, once.
func (b *builder) component(ref string, s *openapi3.Schema) Ref {
	if done, ok := b.resolved[ref]; ok {
		return done
	}
	if shell, ok := b.components[ref]; ok {
		// A reference back into a component that is still being built.
		return Ref{Type: shell, Nullable: nullable(s)}
	}
	shell := &Type{}
	b.components[ref] = shell
	name := ref[strings.LastIndex(ref, "/")+1:]
	name = strings.NewReplacer("~1", "/", "~0", "~").Replace(name)
	built := b.schema(s, loc{origin: ref, name: typeName(name)}, shell)
	if built.Type != shell {
		// The component only wraps another type. Recursive references took
		// the shell; finish points them at what it wraps.
		shell.alias = &built
	}
	b.resolved[ref] = built
	return built
}

// schema models s into shell, or into a new type when shell is nil. It
// returns a different type than shell when s only wraps another schema.
func (b *builder) schema(s *openapi3.Schema, l loc, shell *Type) Ref {
	if active := b.active[s]; active != nil {
		return Ref{Type: active, Nullable: nullable(s)}
	}
	if shell == nil {
		shell = &Type{}
	}
	b.active[s] = shell
	defer delete(b.active, s)
	null := nullable(s)
	if override := annotationString(s.Extensions, annType); override != "" {
		if !strings.EqualFold(override, "any") {
			b.warn("%s: type override %q is not supported; using any", l.origin, override)
		}
		return Ref{Type: b.anyType, Nullable: null}
	}

	var out Ref
	switch {
	case b.preserveShapes && len(s.Properties) > 0 && len(s.OneOf)+len(s.AnyOf) > 0:
		out = b.union(s, l, shell)
	case len(s.AllOf) > 0:
		out = b.allOf(s, l, shell)
	case len(s.OneOf)+len(s.AnyOf) > 0:
		out = b.union(s, l, shell)
	case len(s.Enum) > 0 || s.Const != nil:
		out = b.enum(s, l, shell)
	default:
		out = b.typed(s, l, shell)
	}
	out.Nullable = out.Nullable || null
	if out.Type == shell {
		shell.Constraints = constraints(s)
		if shell.Origin == "" && b.preserveShapes {
			shell.Origin = l.origin
		}
	}
	return out
}

func constraints(s *openapi3.Schema) Constraints {
	c := Constraints{Minimum: s.Min, Maximum: s.Max, MultipleOf: s.MultipleOf, Pattern: s.Pattern,
		MinLength: s.MinLength, MaxLength: s.MaxLength, MinItems: s.MinItems, MaxItems: s.MaxItems}
	if s.ExclusiveMin.Value != nil {
		c.Minimum, c.ExclusiveMin = s.ExclusiveMin.Value, true
	} else if s.ExclusiveMin.Bool != nil {
		c.ExclusiveMin = *s.ExclusiveMin.Bool
	}
	if s.ExclusiveMax.Value != nil {
		c.Maximum, c.ExclusiveMax = s.ExclusiveMax.Value, true
	} else if s.ExclusiveMax.Bool != nil {
		c.ExclusiveMax = *s.ExclusiveMax.Bool
	}
	return c
}

// declare makes shell a declared type of the given kind at l and registers it.
// It runs before the type's parts are modeled, so a recursive reference finds
// a named type and a parent claims its name before its children do. It
// returns l under the name the type got, for those parts to be named after:
// that is not the proposed name when a lock file pins another or the proposed
// one was taken.
func (b *builder) declare(shell *Type, kind Kind, s *openapi3.Schema, l loc) loc {
	*shell = Type{
		Kind:        kind,
		Name:        b.names.name(l.origin, l.name),
		Origin:      l.origin,
		Title:       s.Title,
		Description: s.Description,
		Deprecated:  s.Deprecated,
	}
	b.model.Types = append(b.model.Types, shell)
	l.name = shell.Name
	return l
}

// typed models a schema by its `type`.
func (b *builder) typed(s *openapi3.Schema, l loc, shell *Type) Ref {
	types := nonNullTypes(s)
	switch len(types) {
	case 0:
		switch {
		case len(s.Properties) > 0 || s.AdditionalProperties.Schema != nil:
			return b.object(s, l, shell)
		case s.Items != nil:
			return b.single(openapi3.TypeArray, s, l, shell)
		}
		return b.any()
	case 1:
		return b.single(types[0], s, l, shell)
	}

	// `type: [string, number]`: a union of what each type alone would be.
	l = b.declare(shell, KindUnion, s, l)
	for _, typ := range types {
		variant := b.single(typ, s, l.child("type:"+typ, typ), nil)
		shell.Variants = append(shell.Variants, &Variant{Type: variant})
	}
	return Ref{Type: shell}
}

// single models a schema as one of its types.
func (b *builder) single(typ string, s *openapi3.Schema, l loc, shell *Type) Ref {
	if shell == nil {
		shell = &Type{}
	}
	switch typ {
	case openapi3.TypeObject:
		return b.object(s, l, shell)
	case openapi3.TypeArray:
		*shell = Type{Kind: KindArray, Elem: b.ref(s.Items, l.items())}
	case openapi3.TypeString:
		*shell = Type{Kind: KindString, Format: s.Format}
	case openapi3.TypeInteger:
		*shell = Type{Kind: KindInteger, Format: s.Format}
	case openapi3.TypeNumber:
		*shell = Type{Kind: KindNumber, Format: s.Format}
	case openapi3.TypeBoolean:
		*shell = Type{Kind: KindBoolean}
	default:
		return b.any()
	}
	return Ref{Type: shell}
}

// enum models `enum` and `const`. A null member makes the use nullable.
func (b *builder) enum(s *openapi3.Schema, l loc, shell *Type) Ref {
	members := s.Enum
	if len(members) == 0 {
		members = []any{s.Const}
	}
	var values []any
	null := false
	for _, member := range members {
		if member == nil {
			null = true
			continue
		}
		values = append(values, member)
	}
	if len(values) == 0 {
		return Ref{Type: b.anyType, Nullable: true}
	}
	b.declare(shell, KindEnum, s, l)
	shell.Values = values
	shell.Base = enumBase(s, values[0])
	return Ref{Type: shell, Nullable: null}
}

func enumBase(s *openapi3.Schema, first any) Kind {
	for _, typ := range nonNullTypes(s) {
		switch typ {
		case openapi3.TypeString, openapi3.TypeInteger, openapi3.TypeNumber, openapi3.TypeBoolean:
			return Kind(typ)
		}
	}
	switch first.(type) {
	case bool:
		return KindBoolean
	case string:
		return KindString
	}
	return KindNumber
}

// allOf models `allOf`. One member with a shape and nothing beside it is that
// member under another description, so its type is used as it is; anything
// else flattens into one object.
func (b *builder) allOf(s *openapi3.Schema, l loc, shell *Type) Ref {
	if len(s.Properties) == 0 && len(s.OneOf)+len(s.AnyOf) == 0 {
		only, at := -1, 0
		for i, member := range s.AllOf {
			if member == nil || member.Value == nil || (member.Ref == "" && shapeless(member.Value)) {
				continue
			}
			at++
			only = i
		}
		if at == 1 && (!b.preserveShapes || len(s.Required) == 0) {
			return b.ref(s.AllOf[only], l.through("allOf", strconv.Itoa(only)))
		}
	}
	return b.object(s, l, shell)
}

// union builds the list of alternatives and preserves oneOf exclusivity.
func (b *builder) union(s *openapi3.Schema, l loc, shell *Type) Ref {
	keyword, branches := "oneOf", s.OneOf
	if len(branches) == 0 {
		keyword, branches = "anyOf", s.AnyOf
	} else if len(s.AnyOf) > 0 {
		b.warn("%s: has both oneOf and anyOf; anyOf is ignored", l.origin)
	}
	if len(s.Properties) > 0 && objectBranches(branches, b.preserveShapes) {
		// A published union can present the common fields on each branch.
		// Keep the branch's narrower fields first when composing its shape.
		base := *s
		base.OneOf, base.AnyOf = nil, nil
		combined := make(openapi3.SchemaRefs, len(branches))
		for i, branch := range branches {
			if isNull(branch.Value) {
				combined[i] = branch
				continue
			}
			combined[i] = &openapi3.SchemaRef{Value: &openapi3.Schema{
				Title: branch.Value.Title, AllOf: openapi3.SchemaRefs{branch, {Value: &base}},
				Required: branch.Value.Required,
			}}
		}
		branches = combined
	} else if len(s.Properties) > 0 {
		// The schema is an object in its own right and the branches only
		// constrain it ("`emails` is required when `type` is ..."). An SDK
		// cannot express that, so it gets the object with every property.
		return b.object(s, l, shell)
	}

	kept, null := unionBranches(branches)
	switch len(kept) {
	case 0:
		if len(nonNullTypes(s)) > 0 {
			out := b.typed(s, l, shell)
			out.Nullable = out.Nullable || null
			return out
		}
		return Ref{Type: b.anyType, Nullable: null}
	case 1:
		// `anyOf: [X, null]` is a nullable X.
		out := b.ref(branches[kept[0]], l.through(keyword, strconv.Itoa(kept[0])))
		out.Nullable = out.Nullable || null
		return out
	}

	b.variants(shell, s, b.declare(shell, KindUnion, s, l), keyword, branches, kept)
	shell.OneOf = keyword == "oneOf"
	return Ref{Type: shell, Nullable: null}
}

func objectBranches(branches openapi3.SchemaRefs, preserve bool) bool {
	found := false
	for _, branch := range branches {
		if branch == nil || branch.Value == nil {
			return false
		}
		if isNull(branch.Value) {
			continue
		}
		// A conditional required list alone doesn't introduce a new shape.
		if len(branch.Value.Properties)+len(branch.Value.AllOf) == 0 && !(preserve && len(branch.Value.Required) > 0) {
			return false
		}
		found = true
	}
	return found
}

// variants models the kept branches of a union as shell's variants.
func (b *builder) variants(shell *Type, s *openapi3.Schema, l loc, keyword string, branches openapi3.SchemaRefs, kept []int) {
	tags := discriminatorTags(s.Discriminator)
	original := s.OneOf
	if keyword == "anyOf" {
		original = s.AnyOf
	}
	if s.Discriminator != nil && s.Discriminator.PropertyName != "" {
		shell.Discriminator = &Discriminator{Property: s.Discriminator.PropertyName}
	}
	keptBranches := make([]*openapi3.Schema, len(kept))
	for n, i := range kept {
		keptBranches[n] = branches[i].Value
	}
	constants := branchConstants(keptBranches, shell.Discriminator)
	for n, i := range kept {
		branch := branches[i]
		ref := wrappedRef(original[i])
		variantTags := tags[ref]
		implicit := ""
		if shell.Discriminator != nil && len(variantTags) == 0 {
			if key, ok := strings.CutPrefix(ref, componentPrefix); ok && !strings.Contains(key, "/") {
				implicit = strings.NewReplacer("~1", "/", "~0", "~").Replace(key)
			}
		}
		at := l.through(keyword, strconv.Itoa(i))
		at.name = l.name + variantWord(branch.Value, variantTags, constants[n], i)
		shell.Variants = append(shell.Variants, &Variant{Type: b.ref(branch, at), Tags: variantTags, implicitTag: implicit})
	}
}

// unionBranches returns the indexes of the branches that are variants, and
// whether a null branch makes the union nullable. A branch that says nothing
// about shape, or repeats an earlier reference, is not a variant.
func unionBranches(branches openapi3.SchemaRefs) (kept []int, null bool) {
	seen := map[string]bool{}
	for i, branch := range branches {
		switch {
		case branch == nil || branch.Value == nil:
		case isNull(branch.Value):
			null = true
		case branch.Ref == "" && shapeless(branch.Value):
		case branch.Ref != "" && seen[branch.Ref]:
		default:
			seen[branch.Ref] = branch.Ref != ""
			kept = append(kept, i)
		}
	}
	return kept, null
}

// variantWord is what a type declared inside a union branch adds to the
// union's name: the value that selects the branch, its title, or its position.
func variantWord(s *openapi3.Schema, tags []string, constant string, index int) string {
	if len(tags) > 0 && pascal(tags[0]) != "" {
		return pascal(tags[0])
	}
	if word := pascal(constant); word != "" {
		return word
	}
	if word := pascal(s.Title); word != "" {
		return word
	}
	return strconv.Itoa(index + 1)
}

// branchConstants returns, for each branch, the constant that tells it apart
// from the others: the value of the discriminator property, or of the first
// property every branch requires with a different constant. It reads the
// schemas as written, to name the branches before they are modeled; finish
// works the discriminator itself out from the modeled types.
func branchConstants(branches []*openapi3.Schema, d *Discriminator) []string {
	constants := func(property string) []string {
		out := make([]string, len(branches))
		seen := map[string]bool{}
		for i, branch := range branches {
			value, ok := requiredConstant(branch, property)
			if !ok || seen[value] {
				return nil
			}
			seen[value] = true
			out[i] = value
		}
		return out
	}
	if d != nil {
		if found := constants(d.Property); found != nil {
			return found
		}
		return make([]string, len(branches))
	}
	for _, property := range orderedProperties(branches[0]) {
		if found := constants(property); found != nil {
			return found
		}
	}
	return make([]string, len(branches))
}

// requiredConstant returns the one value a required property of s may hold.
func requiredConstant(s *openapi3.Schema, property string) (string, bool) {
	ref := s.Properties[property]
	if ref == nil || ref.Value == nil || !contains(s.Required, property) {
		return "", false
	}
	value := ref.Value.Const
	if len(ref.Value.Enum) == 1 {
		value = ref.Value.Enum[0]
	} else if len(ref.Value.Enum) > 1 {
		return "", false
	}
	if value == nil {
		return "", false
	}
	return fmt.Sprint(value), true
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// discriminatorTags returns the discriminator values that select each mapped
// schema, by $ref.
func discriminatorTags(d *openapi3.Discriminator) map[string][]string {
	if d == nil {
		return nil
	}
	tags := map[string][]string{}
	for _, value := range sortedKeys(d.Mapping) {
		ref := d.Mapping[value].Ref
		if !strings.HasPrefix(ref, "#") {
			ref = componentPrefix + escapePointer(ref)
		}
		tags[ref] = append(tags[ref], value)
	}
	return tags
}

// wrappedRef returns the $ref a union branch stands for: its own, or that of
// the one member an `allOf` wraps to add a description.
func wrappedRef(sr *openapi3.SchemaRef) string {
	if sr.Ref != "" || sr.Value == nil {
		return sr.Ref
	}
	ref := ""
	for _, member := range sr.Value.AllOf {
		if member == nil || member.Value == nil || (member.Ref == "" && shapeless(member.Value)) {
			continue
		}
		if ref != "" || member.Ref == "" {
			return ""
		}
		ref = member.Ref
	}
	return ref
}

// object models an object: the schema's own properties, those of its `allOf`
// members, and, as optional, those of its `oneOf`/`anyOf` branches.
func (b *builder) object(s *openapi3.Schema, l loc, shell *Type) Ref {
	m := &merged{props: map[string]mergedProp{}, required: map[string]bool{}, visited: map[*openapi3.Schema]bool{}}
	b.collect(m, s, l, false)

	if len(m.names) == 0 && !m.closed && (!b.preserveShapes || m.open || m.additional != nil) {
		// No named properties: a map.
		elem := b.any()
		if m.additional != nil {
			elem = b.ref(m.additional, m.additionalAt)
		}
		*shell = Type{Kind: KindMap, Elem: elem}
		return Ref{Type: shell}
	}

	declared := b.declare(shell, KindObject, s, l)
	// The properties were located under the proposed name.
	rename := func(at loc) loc {
		at.name = declared.name + strings.TrimPrefix(at.name, l.name)
		return at
	}
	shell.Closed = m.closed
	for _, name := range m.names {
		prop := m.props[name]
		prop.at = rename(prop.at)
		ext := prop.ref.Extensions
		if prop.ref.Ref == "" {
			ext = prop.ref.Value.Extensions
		}
		if ignored(ext) {
			continue
		}
		value := prop.ref.Value
		shell.Fields = append(shell.Fields, &Field{
			Name:        name,
			SDKName:     annotationString(ext, annName),
			Type:        b.ref(prop.ref, prop.at),
			Required:    m.required[name],
			Description: value.Description,
			Default:     value.Default,
			Deprecated:  value.Deprecated,
			ReadOnly:    value.ReadOnly,
			WriteOnly:   value.WriteOnly,
		})
	}
	switch {
	case m.additional != nil:
		additional := b.ref(m.additional, rename(m.additionalAt))
		shell.Additional = &additional
	case m.open:
		additional := b.any()
		shell.Additional = &additional
	}
	return Ref{Type: shell}
}

// merged is an object flattened out of a schema and its compositions.
type merged struct {
	names        []string
	props        map[string]mergedProp
	required     map[string]bool
	additional   *openapi3.SchemaRef
	additionalAt loc
	open, closed bool
	visited      map[*openapi3.Schema]bool
}

type mergedProp struct {
	ref *openapi3.SchemaRef
	at  loc
}

// collect adds s to m. The first schema to define a property wins. Properties
// reached through a union branch are optional: a value has to satisfy only
// one branch.
func (b *builder) collect(m *merged, s *openapi3.Schema, l loc, optional bool) {
	if m.visited[s] {
		return
	}
	m.visited[s] = true

	m.collectProperties(s, l, optional)
	b.collectAll(m, s.AllOf, l, "allOf", optional)
	b.collectAll(m, s.OneOf, l, "oneOf", true)
	b.collectAll(m, s.AnyOf, l, "anyOf", true)
}

// collectProperties adds s's own properties, requirements, and
// additionalProperties to m.
func (m *merged) collectProperties(s *openapi3.Schema, l loc, optional bool) {
	for _, name := range orderedProperties(s) {
		if s.Properties[name] == nil || s.Properties[name].Value == nil {
			continue
		}
		if first, exists := m.props[name]; exists {
			// A later allOf member can supply a default for an inherited
			// property without changing its type or declaration order.
			if !optional && first.ref.Value.Default == nil && s.Properties[name].Value.Default != nil {
				ref := *first.ref
				value := *ref.Value
				value.Default = s.Properties[name].Value.Default
				ref.Value = &value
				first.ref = &ref
				m.props[name] = first
			}
			continue
		}
		m.names = append(m.names, name)
		m.props[name] = mergedProp{ref: s.Properties[name], at: l.property(name)}
	}
	if !optional {
		for _, name := range s.Required {
			m.required[name] = true
		}
	}
	m.collectAdditional(s.AdditionalProperties, l)
}

// collectAdditional records what a schema says about properties it does not
// name: their type, that any are allowed, or that none are.
func (m *merged) collectAdditional(ap openapi3.AdditionalProperties, l loc) {
	switch {
	case ap.Schema != nil && ap.Schema.Value != nil:
		if m.additional == nil {
			m.additional, m.additionalAt = ap.Schema, l.additional()
		}
	case ap.Has != nil:
		m.open = m.open || *ap.Has
		m.closed = m.closed || !*ap.Has
	}
}

func (b *builder) collectAll(m *merged, members openapi3.SchemaRefs, l loc, keyword string, optional bool) {
	for i, member := range members {
		if member == nil || member.Value == nil || isNull(member.Value) {
			continue
		}
		at := l.through(keyword, strconv.Itoa(i))
		switch {
		case objectLike(member.Value, map[*openapi3.Schema]bool{}):
			b.collect(m, member.Value, at, optional)
		case !shapeless(member.Value):
			b.warn("%s: not an object, so it is left out of the object it is composed into", at.origin)
		}
	}
}

// orderedProperties returns a schema's property names in document order when
// the loader recorded it, and sorted otherwise.
func orderedProperties(s *openapi3.Schema) []string {
	names := sortedKeys(s.Properties)
	position := func(name string) (int, int, bool) {
		ref := s.Properties[name]
		if ref == nil || ref.Origin == nil || ref.Origin.Key == nil {
			return 0, 0, false
		}
		return ref.Origin.Key.Line, ref.Origin.Key.Column, true
	}
	for _, name := range names {
		if _, _, ok := position(name); !ok {
			return names
		}
	}
	sort.SliceStable(names, func(i, j int) bool {
		li, ci, _ := position(names[i])
		lj, cj, _ := position(names[j])
		if li != lj {
			return li < lj
		}
		return ci < cj
	})
	return names
}

// nonNullTypes returns the schema's types other than "null".
func nonNullTypes(s *openapi3.Schema) []string {
	var out []string
	for _, typ := range s.Type.Slice() {
		if typ != openapi3.TypeNull {
			out = append(out, typ)
		}
	}
	return out
}

// nullable reports whether the schema itself admits null: `nullable: true`,
// "null" among its types, or null among its enum members. A null union branch
// is handled where the union is modeled.
func nullable(s *openapi3.Schema) bool {
	if s.Nullable || s.Type.Includes(openapi3.TypeNull) {
		return true
	}
	for _, member := range s.Enum {
		if member == nil {
			return true
		}
	}
	return false
}

// isNull reports whether the schema admits only null.
func isNull(s *openapi3.Schema) bool {
	if s.Type.Is(openapi3.TypeNull) {
		return true
	}
	return s.Type.IsEmpty() && len(s.Enum) == 1 && s.Enum[0] == nil
}

// shapeless reports whether the schema says nothing about a value's shape:
// only a description, or constraints on properties defined elsewhere.
func shapeless(s *openapi3.Schema) bool {
	return len(nonNullTypes(s)) == 0 && !s.Type.Includes(openapi3.TypeNull) &&
		len(s.Properties) == 0 && len(s.AllOf)+len(s.OneOf)+len(s.AnyOf) == 0 &&
		len(s.Enum) == 0 && s.Const == nil && s.Items == nil &&
		s.AdditionalProperties.Schema == nil && s.AdditionalProperties.Has == nil
}

// objectLike reports whether the schema can be flattened into an object.
func objectLike(s *openapi3.Schema, seen map[*openapi3.Schema]bool) bool {
	if seen[s] {
		return false
	}
	seen[s] = true
	if len(s.Properties) > 0 || s.Type.Includes(openapi3.TypeObject) {
		return true
	}
	if len(nonNullTypes(s)) > 0 || len(s.Enum) > 0 {
		return false
	}
	for _, members := range []openapi3.SchemaRefs{s.AllOf, s.OneOf, s.AnyOf} {
		for _, member := range members {
			if member != nil && member.Value != nil && objectLike(member.Value, seen) {
				return true
			}
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
