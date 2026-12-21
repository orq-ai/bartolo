package sdkmodel

import (
	"bytes"
	"flag"
	"os"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden model")

func load(t *testing.T, path string) *Model {
	t.Helper()
	return build(t, path, Options{})
}

func build(t *testing.T, path string, opts Options) *Model {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return buildData(t, data, opts)
}

func buildData(t *testing.T, data []byte, opts Options) *Model {
	t.Helper()
	doc, err := Load(data)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	model, err := Build(doc, opts)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return model
}

func dump(m *Model) string {
	var out bytes.Buffer
	m.Dump(&out)
	return out.String()
}

// The fixture holds one of every schema shape and annotation the model
// handles; the golden file is the model it builds. Run
// `go test ./internal/sdkmodel -update` after an intended change and read the
// diff.
func TestFixtureModel(t *testing.T) {
	got := dump(load(t, "testdata/fixture.yaml"))
	const golden = "testdata/fixture.model"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read %s (run `go test ./internal/sdkmodel -update` to create it): %v", golden, err)
	}
	if got != string(want) {
		t.Errorf("the fixture's model differs from %s. If the change is intended, run `go test ./internal/sdkmodel -update` and review the diff.\n%s", golden, got)
	}
}

func typeNamed(t *testing.T, m *Model, name string) *Type {
	t.Helper()
	for _, typ := range m.Types {
		if typ.Name == name {
			return typ
		}
	}
	t.Fatalf("no type %q", name)
	return nil
}

func field(t *testing.T, typ *Type, name string) *Field {
	t.Helper()
	for _, f := range typ.Fields {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("%s has no field %q", typ.Name, name)
	return nil
}

func operation(t *testing.T, m *Model, name string) *Operation {
	t.Helper()
	for _, op := range m.Operations {
		if operationKey(op) == name {
			return op
		}
	}
	t.Fatalf("no operation %q", name)
	return nil
}

func TestRecursiveReferencesShareOneType(t *testing.T) {
	m := load(t, "testdata/fixture.yaml")
	event := typeNamed(t, m, "Event")

	if got := field(t, event, "children").Type.Type.Elem.Type; got != event {
		t.Errorf("Event.children holds %q, want the Event type itself", got.Name)
	}
	// Cause only wraps Event, so it is Event, not a second declaration.
	if got := field(t, event, "cause").Type.Type; got != event {
		t.Errorf("Event.cause is %q, want the Event type itself", got.Name)
	}
	for _, typ := range m.Types {
		if typ.Name == "Cause" {
			t.Error("Cause is declared, but it only wraps Event")
		}
	}
}

func TestNullableBelongsToTheUse(t *testing.T) {
	m := load(t, "testdata/fixture.yaml")
	widget := typeNamed(t, m, "Widget")

	for _, name := range []string{"label", "note", "color", "parent"} {
		if !field(t, widget, name).Type.Nullable {
			t.Errorf("Widget.%s is not nullable", name)
		}
	}
	if field(t, widget, "kind").Type.Nullable {
		t.Error("Widget.kind is nullable")
	}
	color := field(t, widget, "color").Type.Type
	if len(color.Values) != 2 {
		t.Errorf("WidgetColor has values %v, want red and green without null", color.Values)
	}
}

func TestDiscriminators(t *testing.T) {
	m := load(t, "testdata/fixture.yaml")

	shape := typeNamed(t, m, "Shape")
	if shape.Discriminator == nil || shape.Discriminator.Property != "type" || shape.Discriminator.Inferred {
		t.Fatalf("Shape discriminator = %+v, want the declared `type`", shape.Discriminator)
	}
	tags := map[string]string{}
	for _, v := range shape.Variants {
		tags[v.Type.Type.Name] = strings.Join(v.Tags, ",")
	}
	if tags["Circle"] != "circle,round" || tags["Square"] != "square" {
		t.Errorf("Shape variants are selected by %v", tags)
	}

	size := typeNamed(t, m, "Size")
	if size.Discriminator == nil || size.Discriminator.Property != "unit" || !size.Discriminator.Inferred {
		t.Fatalf("Size discriminator = %+v, want `unit`, inferred", size.Discriminator)
	}
	// The inline variants are named after the value that selects them.
	typeNamed(t, m, "SizePx")
	typeNamed(t, m, "SizePercent")
}

func TestUnionDispatch(t *testing.T) {
	const path = "../sdkgen/testdata/unions.yaml"
	m := load(t, path)
	for _, tc := range []struct {
		name      string
		exclusive bool
		tags      string
	}{
		{"Pet", true, "cat,kitten/dog"},
		{"ByName", true, "Cat/Dog"},
		{"WithCommonFields", true, "cat/dog"},
		{"Tool", false, "lookup/^[a-z][a-z0-9_-]*:.+$"},
		{"Detail", false, "/"},
		{"Color", true, "/"},
		{"Scalar", true, "//"},
		{"Units", false, "day/hour"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			typ := typeNamed(t, m, tc.name)
			var choices []string
			for _, v := range typ.Variants {
				choices = append(choices, strings.Join(v.Tags, ",")+v.TagPattern)
			}
			if typ.OneOf != tc.exclusive || strings.Join(choices, "/") != tc.tags {
				t.Errorf("oneOf=%t branches=%v", typ.OneOf, choices)
			}
		})
	}
	for _, v := range typeNamed(t, m, "WithCommonFields").Variants {
		for _, k := range []string{"trace_id", "name", "pet-kind"} {
			if !field(t, v.Type.Type, k).Required {
				t.Errorf("lost %s on %s", k, v.Type.Type.Name)
			}
		}
	}
	locked := build(t, path, Options{PreserveShapes: true})
	for _, name := range []string{"Tool", "ByName"} {
		v := typeNamed(t, locked, name).Variants[1]
		if v.TagPattern != "" || len(v.Tags) != 0 {
			t.Errorf("%s: rewrote the tag table of a compatibility lock", name)
		}
	}
}

func TestUnionConstraints(t *testing.T) {
	const schema = `
openapi: 3.1.0
info: {title: Alternatives, version: "1"}
paths: {}
components:
  schemas:
    Range: {oneOf: [{type: integer, maximum: 0}, {type: integer, minimum: 10}]}
    Distinct: {anyOf: [{type: string, maxLength: 0}, {type: string, minLength: 2}]}
    Nested:
      oneOf:
        - {type: array, items: {type: string, pattern: '^red'}}
        - {type: array, items: {type: string, pattern: '^blue'}}
    Mixed: {anyOf: [{type: integer}, {type: string}]}
    Copies: {anyOf: [{type: integer, maximum: 0}, {type: integer, maximum: 0}]}
`
	m := buildData(t, []byte(schema), Options{})
	for _, tc := range []struct {
		name   string
		shared Kind
	}{
		{"Range", KindInteger}, {"Distinct", KindString}, {"Nested", ""}, {"Mixed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			typ := typeNamed(t, m, tc.name)
			var shared Kind
			if scalar := typ.SharedScalar(); scalar != nil {
				shared = scalar.Kind
			}
			if len(typ.Variants) != 2 || shared != tc.shared {
				t.Fatalf("variants = %d, shared scalar = %q", len(typ.Variants), shared)
			}
		})
	}
	if strings.Contains(dump(m), "union Copies") {
		t.Error("identical constraints should still collapse")
	}
	changed := buildData(t, []byte(strings.Replace(schema, "^red", "^green", 1)), Options{})
	if Bump(Diff(m, changed)) != "major" {
		t.Fatal("removing a nested pattern was not reported")
	}
}

func TestDirectUnionCycles(t *testing.T) {
	for _, tc := range []struct{ name, branch string }{
		{"direct", "A"}, {"indirect", "B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Load([]byte(`
openapi: 3.1.0
info: {title: Recursion, version: "1"}
paths: {}
components:
  schemas:
    A: {anyOf: [{$ref: "#/components/schemas/` + tc.branch + `"}, {type: integer}]}
    B: {oneOf: [{$ref: "#/components/schemas/A"}, {type: boolean}]}
`))
			if err != nil {
				t.Fatal(err)
			}
			for _, preserve := range []bool{false, true} {
				_, err := Build(doc, Options{PreserveShapes: preserve})
				if err == nil || !strings.Contains(err.Error(), "#/components/schemas/A: direct union cycle") {
					t.Errorf("preserve=%t: got %v", preserve, err)
				}
			}
		})
	}
}

func TestUsage(t *testing.T) {
	m := load(t, "testdata/fixture.yaml")
	for name, want := range map[string][2]bool{
		"WidgetInput": {true, false},
		"Widget":      {false, true},
		"Orphan":      {false, false},
	} {
		typ := typeNamed(t, m, name)
		if typ.Input != want[0] || typ.Output != want[1] {
			t.Errorf("%s: input=%t output=%t, want input=%t output=%t", name, typ.Input, typ.Output, want[0], want[1])
		}
	}
}

func TestAnnotations(t *testing.T) {
	m := load(t, "testdata/fixture.yaml")

	create := operation(t, m, "widgets.create")
	if create.Overrides["python"].Name != "create_one" {
		t.Errorf("widgets.create python override = %+v", create.Overrides["python"])
	}
	for _, op := range m.Operations {
		if op.ID == "Debug" {
			t.Error("the ignored operation is in the model")
		}
	}
	// `x-speakeasy-ignore: false` keeps the operation.
	operation(t, m, "metrics")

	get := operation(t, m, "widgets.get")
	if !get.Public {
		t.Error("widgets.get sets `security: []` but is not public")
	}
	if len(get.Params) != 2 || get.Params[1].Name != "verbose" || !get.Params[1].Required || get.Params[1].Type.Type.Kind != KindString {
		t.Errorf("widgets.get parameters = %+v, want the operation's `verbose` in place of the path's", get.Params)
	}

	widget := typeNamed(t, m, "Widget")
	for _, f := range widget.Fields {
		if f.Name == "internal" {
			t.Error("the ignored property is in the model")
		}
	}
	if field(t, widget, "from").SDKName != "source" {
		t.Error("Widget.from is not renamed to source")
	}
	if field(t, widget, "raw").Type.Type.Kind != KindAny {
		t.Error("Widget.raw has a type override but is not any")
	}
}

func TestLockedNames(t *testing.T) {
	const circle = "#/components/schemas/Circle"
	m := build(t, "testdata/fixture.yaml", Options{Names: map[string]string{
		circle:                         "Round",
		circle + "/properties/type":    "Kind",
		"#/components/schemas/Missing": "Square",
	}})
	names := m.Names()

	if names[circle] != "Round" || names[circle+"/properties/type"] != "Kind" {
		t.Errorf("locked names were not used: %q, %q", names[circle], names[circle+"/properties/type"])
	}
	// The components that proposed the locked names get others.
	if got := names["#/components/schemas/Kind"]; got != "Kind2" {
		t.Errorf("the Kind component is named %q, want Kind2: its name is locked to another type", got)
	}
	if got := names["#/components/schemas/Square"]; got != "Square2" {
		t.Errorf("the Square component is named %q, want Square2: its name is locked to another type", got)
	}

	// A model built from its own names is the same model.
	again := build(t, "testdata/fixture.yaml", Options{Names: names})
	if dump(again) != dump(m) {
		t.Error("building with the model's own names changed it")
	}
}

func TestLockedNameGivenTwice(t *testing.T) {
	doc, err := Load([]byte("openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Build(doc, Options{Names: map[string]string{"#/a": "Same", "#/b": "Same"}})
	if err == nil || !strings.Contains(err.Error(), `"Same"`) {
		t.Errorf("Build = %v, want an error naming the name given twice", err)
	}
}

func TestOperationNamedTwice(t *testing.T) {
	doc, err := Load([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get: {x-sdk-group: things, x-sdk-name: list, responses: {"200": {description: ok}}}
  /b:
    get: {x-sdk-group: things, x-sdk-name: list, responses: {"200": {description: ok}}}
`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Build(doc, Options{})
	if err == nil || !strings.Contains(err.Error(), "GET /a and GET /b") {
		t.Errorf("Build = %v, want an error naming both operations", err)
	}
}

// The orq.ai API is the schema the SDKs are for: a few thousand types, with
// every construct the model has to get right.
func TestOrqSchema(t *testing.T) {
	m := load(t, "../../testdata/orq/openapi.json")

	if len(m.Warnings) > 0 {
		t.Errorf("%d warnings, the first: %s", len(m.Warnings), m.Warnings[0])
	}
	names, origins := map[string]bool{}, map[string]bool{}
	counts := map[Kind]int{}
	discriminated := 0
	for _, typ := range m.Types {
		counts[typ.Kind]++
		if typ.Discriminator != nil {
			discriminated++
		}
		if names[typ.Name] || origins[typ.Origin] {
			t.Fatalf("type %q at %s is declared twice", typ.Name, typ.Origin)
		}
		names[typ.Name], origins[typ.Origin] = true, true
		if !typ.Declared() || (typ.Kind != KindObject && typ.Kind != KindEnum && typ.Kind != KindUnion) {
			t.Errorf("%q (%s) is in Types but is not a declared kind", typ.Name, typ.Kind)
		}
		if typ.Kind == KindUnion && len(typ.Variants) < 2 {
			t.Errorf("union %s has %d variants", typ.Name, len(typ.Variants))
		}
		if typ.Kind == KindEnum && len(typ.Values) == 0 {
			t.Errorf("enum %s has no values", typ.Name)
		}
	}
	// Keep the snapshot in docs/sdk-generation.md reproducible.
	if len(m.Operations) != 142 || discriminated != 223 {
		t.Errorf("got %d operations and %d discriminated unions", len(m.Operations), discriminated)
	}
	for kind, want := range map[Kind]int{KindObject: 2359, KindEnum: 1661, KindUnion: 677} {
		if counts[kind] != want {
			t.Errorf("%s count = %d, want %d", kind, counts[kind], want)
		}
	}

	checked := 0
	(&builder{model: m}).eachRef(func(r *Ref) {
		checked++
		if r.Type == nil || r.Type.Kind == "" || r.Type.alias != nil {
			t.Fatalf("a reference does not resolve to a finished type: %+v", r.Type)
		}
	})
	if checked == 0 {
		t.Error("no references were walked")
	}

	// Map iteration must not leak into the result.
	if again := load(t, "../../testdata/orq/openapi.json"); dump(again) != dump(m) {
		t.Error("two builds of the same schema differ")
	}
}

func TestLoadNormalizesBoundsWithoutSortingProperties(t *testing.T) {
	doc, err := Load([]byte(`
openapi: 3.1.0
info: {title: Bounds, version: "1"}
paths: {}
components:
  schemas:
    Limits:
      type: object
      properties:
        z: {type: number, exclusiveMinimum: -1.5, exclusiveMaximum: 2}
        a: {type: string}
`))
	if err != nil {
		t.Fatal(err)
	}
	s := doc.Components.Schemas["Limits"].Value
	z := s.Properties["z"].Value
	if z.Min == nil || *z.Min != -1.5 || !z.ExclusiveMin.IsTrue() {
		t.Fatalf("exclusive minimum not normalized: %+v", z)
	}
	if z.Max == nil || *z.Max != 2 || !z.ExclusiveMax.IsTrue() {
		t.Fatalf("exclusive maximum not normalized: %+v", z)
	}
	if got := strings.Join(orderedProperties(s), ","); got != "z,a" {
		t.Errorf("property order = %q", got)
	}
}

func TestRecursiveContainers(t *testing.T) {
	m := buildData(t, []byte(`
openapi: 3.1.0
info: {title: Recursive, version: "1"}
paths:
  /tree:
    get:
      operationId: getTree
      responses:
        "200":
          description: A tree
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Tree"}
components:
  schemas:
    Tree: {type: object, additionalProperties: {$ref: "#/components/schemas/Tree"}}
    Links: {type: array, items: {$ref: "#/components/schemas/Map"}}
    Map: {type: object, additionalProperties: {$ref: "#/components/schemas/Links"}}
`), Options{Names: map[string]string{"#/components/schemas/Tree": "LockedTree"}})
	tree := typeNamed(t, m, "LockedTree")
	if !tree.Output || tree.Elem.Type != tree {
		t.Fatal("recursive map lost its element type or usage")
	}
	if links := typeNamed(t, m, "Links"); links.Elem.Type.Elem.Type != links {
		t.Fatal("mutual recursion lost")
	}
	if got := dump(m); !strings.Contains(got, "application/json (json): LockedTree") {
		t.Error(got)
	}
	if changes := Diff(m, m); len(changes) > 0 {
		t.Errorf("diff with itself = %v", changes)
	}
}

func TestCompatibilityShapesAndValidation(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: Example, version: 1.0.0}
paths: {}
components:
  schemas:
    Input:
      type: object
      properties:
        id: {type: string, minLength: 2, maxLength: 5, pattern: '^[a-z]+$'}
        count: {type: integer, minimum: 0, exclusiveMaximum: 10, multipleOf: 2}
        items: {type: array, items: {type: boolean}, minItems: 1, maxItems: 3}
    Options:
      type: object
      properties:
        name: {type: string}
        slug: {type: string}
      anyOf:
        - required: [name]
        - required: [slug]
    Empty:
      type: object
`
	m := buildData(t, []byte(spec), Options{PreserveShapes: true})
	input := typeNamed(t, m, "Input")
	text := field(t, input, "id").Type.Type.Constraints
	count := field(t, input, "count").Type.Type.Constraints
	items := field(t, input, "items").Type.Type.Constraints
	if text.MinLength != 2 || text.MaxLength == nil || *text.MaxLength != 5 || text.Pattern != "^[a-z]+$" {
		t.Errorf("missing string constraints: %+v", text)
	}
	if count.Minimum == nil || *count.Minimum != 0 || !count.ExclusiveMax || count.Maximum == nil || *count.Maximum != 10 || count.MultipleOf == nil || *count.MultipleOf != 2 {
		t.Errorf("missing numeric constraints: %+v", count)
	}
	if items.MinItems != 1 || items.MaxItems == nil || *items.MaxItems != 3 {
		t.Errorf("missing array constraints: %+v", items)
	}
	union := typeNamed(t, m, "Options")
	if len(union.Variants) != 2 || !field(t, union.Variants[0].Type.Type, "name").Required || !field(t, union.Variants[1].Type.Type, "slug").Required {
		t.Fatal("conditional branch requirements were lost")
	}
	if typeNamed(t, m, "Empty").Kind != KindObject {
		t.Error("empty public object disappeared")
	}
}
