package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/jsonschema-go/jsonschema"
)

// resolveSchema round-trips a compact JSON schema string through
// jsonschema.Schema (unmarshal + Resolve), the same path the generated
// mcpserver runtime takes at startup. It fails the test on any error, giving
// the strongest available correctness gate on a converted schema.
func resolveSchema(t *testing.T, label, raw string) {
	t.Helper()
	var schema jsonschema.Schema
	if err := json.Unmarshal([]byte(raw), &schema); err != nil {
		t.Fatalf("%s: unmarshal schema: %v", label, err)
	}
	if _, err := schema.Resolve(nil); err != nil {
		t.Fatalf("%s: resolve schema: %v", label, err)
	}
}

// schemaFromBody loads a spec and returns the JSON request-body schema ref for
// the given path/POST operation.
func bodySchemaRef(t *testing.T, spec, path string) *openapi3.SchemaRef {
	t.Helper()
	doc := loadTestSpec(t, spec)
	item := doc.Paths.Value(path)
	if item == nil || item.Post == nil {
		t.Fatalf("no POST op at %s", path)
	}
	return item.Post.RequestBody.Value.Content.Get("application/json").Schema
}

func findOp(api *OpenAPI, path, method string) *Operation {
	for _, o := range api.Operations {
		if o.Path == path && strings.EqualFold(o.Method, method) {
			return o
		}
	}
	for _, g := range api.Groups {
		for _, o := range g.Operations {
			if o.Path == path && strings.EqualFold(o.Method, method) {
				return o
			}
		}
	}
	return nil
}

func TestConvertSchemaNullableScalars(t *testing.T) {
	cases := []struct {
		name string
		prop string
		want []any
	}{
		{"nullable-flag", "flag_nullable", []any{"string", "null"}},
		{"type-array-3.1", "arr_null", []any{"integer", "null"}},
	}

	ref := bodySchemaRef(t, `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/x": {"post": {"operationId": "X",
    "requestBody": {"content": {"application/json": {"schema": {
      "type": "object",
      "properties": {
        "flag_nullable": {"type": "string", "nullable": true},
        "arr_null": {"type": ["integer", "null"]}
      }
    }}}},
    "responses": {"200": {"description": "ok"}}}}}
}`, "/x")

	out := convertSchema(ref, schemaInput)
	props, _ := out["properties"].(map[string]any)
	for _, tc := range cases {
		p, _ := props[tc.prop].(map[string]any)
		got, ok := p["type"].([]any)
		if !ok {
			t.Fatalf("%s: type not an array: %#v", tc.name, p["type"])
		}
		if len(got) != len(tc.want) || got[0] != tc.want[0] || got[1] != tc.want[1] {
			t.Errorf("%s: type = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestConvertSchemaEnumsPreserved(t *testing.T) {
	ref := bodySchemaRef(t, `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/x": {"post": {"operationId": "X",
    "requestBody": {"content": {"application/json": {"schema": {
      "type": "object",
      "properties": {"color": {"type": "string", "enum": ["red", "green", "blue"]}}
    }}}},
    "responses": {"200": {"description": "ok"}}}}}
}`, "/x")

	out := convertSchema(ref, schemaInput)
	props := out["properties"].(map[string]any)
	color := props["color"].(map[string]any)
	enum, ok := color["enum"].([]any)
	if !ok || len(enum) != 3 || enum[0] != "red" || enum[2] != "blue" {
		t.Fatalf("enum = %#v", color["enum"])
	}
}

func TestConvertSchemaCompositions(t *testing.T) {
	ref := bodySchemaRef(t, `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/x": {"post": {"operationId": "X",
    "requestBody": {"content": {"application/json": {"schema": {
      "oneOf": [
        {"type": "object", "properties": {"a": {"type": "string"}}},
        {"type": "object", "properties": {"b": {"type": "integer"}}}
      ]
    }}}},
    "responses": {"200": {"description": "ok"}}}}}
}`, "/x")

	// oneOf is folded into anyOf (see convertCompositions).
	out := convertSchema(ref, schemaInput)
	branches, ok := out["anyOf"].([]any)
	if !ok || len(branches) != 2 {
		t.Fatalf("oneOf should become anyOf: %#v", out)
	}
	if _, ok := out["oneOf"]; ok {
		t.Errorf("oneOf should not survive: %#v", out["oneOf"])
	}

	// anyOf + allOf pass through.
	for _, kw := range []string{"anyOf", "allOf"} {
		refK := bodySchemaRef(t, `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/x": {"post": {"operationId": "X",
    "requestBody": {"content": {"application/json": {"schema": {
      "`+kw+`": [
        {"type": "object", "properties": {"a": {"type": "string"}}},
        {"type": "object", "properties": {"b": {"type": "integer"}}}
      ]
    }}}},
    "responses": {"200": {"description": "ok"}}}}}
}`, "/x")
		o := convertSchema(refK, schemaInput)
		b, ok := o[kw].([]any)
		if !ok || len(b) != 2 {
			t.Errorf("%s not preserved: %#v", kw, o[kw])
		}
	}
}

func TestConvertSchemaRefCycleTerminates(t *testing.T) {
	ref := bodySchemaRef(t, `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "components": {"schemas": {"Node": {"type": "object", "properties": {
    "name": {"type": "string"},
    "child": {"$ref": "#/components/schemas/Node"}
  }}}},
  "paths": {"/n": {"post": {"operationId": "CreateNode",
    "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Node"}}}},
    "responses": {"200": {"description": "ok"}}}}}
}`, "/n")

	out := convertSchema(ref, schemaInput) // must terminate
	props := out["properties"].(map[string]any)
	child, ok := props["child"].(map[string]any)
	if !ok {
		t.Fatalf("child missing: %#v", props)
	}
	// The cycle back-edge collapses to a bare object.
	if child["type"] != "object" {
		t.Errorf("cycle back-edge type = %v, want object", child["type"])
	}
	if _, hasProps := child["properties"]; hasProps {
		t.Errorf("cycle back-edge should not recurse into properties: %#v", child)
	}
	// Must be JSON-serializable.
	if _, err := json.Marshal(out); err != nil {
		t.Fatalf("marshal cyclic result: %v", err)
	}
}

func TestConvertSchemaReadOnlyWriteOnlyStripping(t *testing.T) {
	spec := `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/x": {"post": {"operationId": "X",
    "requestBody": {"content": {"application/json": {"schema": {
      "type": "object",
      "required": ["id", "name", "secret"],
      "properties": {
        "id": {"type": "string", "readOnly": true},
        "secret": {"type": "string", "writeOnly": true},
        "name": {"type": "string"}
      }
    }}}},
    "responses": {"200": {"description": "ok"}}}}}
}`
	ref := bodySchemaRef(t, spec, "/x")

	in := convertSchema(ref, schemaInput)
	inProps := in["properties"].(map[string]any)
	if _, ok := inProps["id"]; ok {
		t.Errorf("readOnly id must be stripped from input")
	}
	if _, ok := inProps["secret"]; !ok {
		t.Errorf("writeOnly secret must remain in input")
	}
	inReq := toStringSlice(in["required"])
	if contains(inReq, "id") {
		t.Errorf("readOnly id must be removed from input required: %v", inReq)
	}

	out := convertSchema(ref, schemaOutput)
	outProps := out["properties"].(map[string]any)
	if _, ok := outProps["secret"]; ok {
		t.Errorf("writeOnly secret must be stripped from output")
	}
	if _, ok := outProps["id"]; !ok {
		t.Errorf("readOnly id must remain in output")
	}
	// Output schemas describe shape only: no required list at all.
	if req, ok := out["required"]; ok {
		t.Errorf("output schema must not carry required: %v", req)
	}
}

func toStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func TestBuildMCPToolParamBodyCollision(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /widgets/{name}:
    post:
      operationId: CreateWidget
      parameters:
        - in: path
          name: name
          required: true
          schema: {type: string}
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                name: {type: string}
                size: {type: integer}
      responses:
        "200": {description: ok}
`))
	op := findOp(api, "/widgets/{name}", "post")
	if op == nil || op.MCP == nil {
		t.Fatal("op/MCP missing")
	}

	var schema map[string]any
	if err := json.Unmarshal([]byte(op.MCP.InputSchema), &schema); err != nil {
		t.Fatalf("input schema not JSON: %v", err)
	}
	props := schema["properties"].(map[string]any)
	if _, ok := props["name"]; !ok {
		t.Errorf("param 'name' should keep the plain property")
	}
	if _, ok := props["body_name"]; !ok {
		t.Errorf("colliding body prop should be prefixed body_name; got %v", keysOf(props))
	}

	// Route for body_name should point at wire name "name" in body.
	var found bool
	for _, r := range op.MCP.Routes {
		if r.Prop == "body_name" {
			found = true
			if r.WireName != "name" || r.In != "body" {
				t.Errorf("body_name route = %+v", r)
			}
		}
	}
	if !found {
		t.Errorf("no route for body_name")
	}
}

func TestBuildMCPToolNonObjectBody(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /bulk:
    post:
      operationId: BulkCreate
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: array
              items: {type: string}
      responses:
        "200": {description: ok}
`))
	op := findOp(api, "/bulk", "post")
	var schema map[string]any
	if err := json.Unmarshal([]byte(op.MCP.InputSchema), &schema); err != nil {
		t.Fatalf("input schema: %v", err)
	}
	props := schema["properties"].(map[string]any)
	if _, ok := props["body"]; !ok {
		t.Fatalf("non-object body should be under 'body': %v", keysOf(props))
	}
	req := toStringSlice(schema["required"])
	if !contains(req, "body") {
		t.Errorf("required body missing: %v", req)
	}
	var route MCPArgRoute
	for _, r := range op.MCP.Routes {
		if r.Prop == "body" {
			route = r
		}
	}
	if route.In != "body" || route.WireName != "" {
		t.Errorf("body route = %+v", route)
	}
}

func TestMCPExclusionSSEOnlyVsJSONAndSSE(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /stream:
    post:
      operationId: StreamOnly
      responses:
        "200":
          description: ok
          content:
            text/event-stream: {schema: {type: string}}
  /chat:
    post:
      operationId: ChatCompletions
      responses:
        "200":
          description: ok
          content:
            application/json: {schema: {type: object, properties: {id: {type: string}}}}
            text/event-stream: {schema: {type: string}}
`))

	sse := findOp(api, "/stream", "post")
	if !sse.MCP.Excluded || sse.MCP.ExcludedReason != "sse-only" {
		t.Errorf("stream op should be sse-only excluded, got excluded=%v reason=%q", sse.MCP.Excluded, sse.MCP.ExcludedReason)
	}
	chat := findOp(api, "/chat", "post")
	if chat.MCP.Excluded {
		t.Errorf("json+sse op should be included, got excluded reason %q", chat.MCP.ExcludedReason)
	}
	if chat.MCP.OutputSchema == "" {
		t.Errorf("json+sse op should get an output schema from the JSON media type")
	}
}

func TestMCPExclusionMultipart(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /upload:
    post:
      operationId: Upload
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object, properties: {file: {type: string, format: binary}}}
      responses:
        "200": {description: ok}
`))
	op := findOp(api, "/upload", "post")
	if !op.MCP.Excluded || op.MCP.ExcludedReason != "multipart/binary request body" {
		t.Errorf("multipart op should be excluded, got excluded=%v reason=%q", op.MCP.Excluded, op.MCP.ExcludedReason)
	}
}

func TestMCPExclusionDeprecated(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /old:
    get:
      operationId: OldThing
      deprecated: true
      responses:
        "200": {description: ok}
`))
	op := findOp(api, "/old", "get")
	if !op.MCP.Excluded || op.MCP.ExcludedReason != "deprecated" {
		t.Errorf("deprecated op should be excluded, got excluded=%v reason=%q", op.MCP.Excluded, op.MCP.ExcludedReason)
	}
}

func TestMCPExclusionXMCPIgnore(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /hidden:
    get:
      operationId: HiddenThing
      x-mcp-ignore: true
      responses:
        "200": {description: ok}
`))
	op := findOp(api, "/hidden", "get")
	if !op.MCP.Excluded || op.MCP.ExcludedReason != "x-mcp-ignore" {
		t.Errorf("x-mcp-ignore op should be excluded, got excluded=%v reason=%q", op.MCP.Excluded, op.MCP.ExcludedReason)
	}
}

func TestMCPExclusionBartoloMCPIgnore(t *testing.T) {
	// The canonical x-bartolo-mcp-ignore excludes from MCP only; the op still
	// generates a CLI command (CLIExcluded stays false).
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /hidden:
    get:
      operationId: HiddenThing
      x-bartolo-mcp-ignore: true
      responses:
        "200": {description: ok}
`))
	op := findOp(api, "/hidden", "get")
	if op == nil {
		t.Fatal("mcp-ignored op must still enter the IR for the CLI")
	}
	if !op.MCP.Excluded || op.MCP.ExcludedReason != "x-mcp-ignore" {
		t.Errorf("x-bartolo-mcp-ignore op should be excluded from MCP, got excluded=%v reason=%q", op.MCP.Excluded, op.MCP.ExcludedReason)
	}
	if op.CLIExcluded {
		t.Error("x-bartolo-mcp-ignore must not exclude the op from the CLI")
	}
	cliOps := len(cliVisibleOperations(api.Operations))
	for _, g := range api.Groups {
		cliOps += len(cliVisibleOperations(g.Operations))
	}
	if cliOps != 1 {
		t.Errorf("mcp-ignored op should still be a CLI command, got %d CLI ops", cliOps)
	}
}

func TestMCPAnnotationMappingPerMethod(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /r:
    get: {operationId: G, responses: {"200": {description: ok}}}
    put: {operationId: U, responses: {"200": {description: ok}}}
    post: {operationId: C, responses: {"200": {description: ok}}}
    delete: {operationId: D, responses: {"200": {description: ok}}}
    patch: {operationId: P, responses: {"200": {description: ok}}}
  /h:
    head: {operationId: H, responses: {"200": {description: ok}}}
`))

	cases := []struct {
		path, method                      string
		readOnly, destructive, idempotent bool
	}{
		{"/r", "get", true, false, true},
		{"/h", "head", true, false, true},
		{"/r", "put", false, true, true},
		{"/r", "post", false, false, false},
		{"/r", "patch", false, true, false},
		{"/r", "delete", false, true, true},
	}
	for _, tc := range cases {
		op := findOp(api, tc.path, tc.method)
		if op == nil || op.MCP == nil {
			t.Fatalf("%s %s missing", tc.method, tc.path)
		}
		m := op.MCP
		if m.ReadOnly != tc.readOnly || m.Destructive != tc.destructive || m.Idempotent != tc.idempotent {
			t.Errorf("%s %s: ro=%v dest=%v idem=%v, want %v/%v/%v",
				tc.method, tc.path, m.ReadOnly, m.Destructive, m.Idempotent,
				tc.readOnly, tc.destructive, tc.idempotent)
		}
	}
}

func TestMCPHintsOverrideMethodAnnotations(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /bulk-delete:
    post:
      operationId: BulkDelete
      x-mcp-hints: {destructive: true}
      responses: {"200": {description: ok}}
  /both:
    post:
      operationId: Both
      x-bartolo-mcp-hints: {destructive: true}
      x-mcp-hints: {destructive: false}
      responses: {"200": {description: ok}}
  /plain:
    get: {operationId: Plain, responses: {"200": {description: ok}}}
  /purge:
    get:
      operationId: Purge
      x-mcp-hints: {destructive: true}
      responses: {"200": {description: ok}}
  /canonical:
    post:
      operationId: Canonical
      x-bartolo-mcp-hints: {destructive: true}
      responses: {"200": {description: ok}}
  /soft-update:
    put:
      operationId: SoftUpdate
      x-mcp-hints: {destructive: false}
      responses: {"200": {description: ok}}
  /soft-patch:
    patch:
      operationId: SoftPatch
      x-mcp-hints: {destructive: false}
      responses: {"200": {description: ok}}
  /search:
    post:
      operationId: Search
      x-mcp-hints: {readOnly: true}
      responses: {"200": {description: ok}}
  /manual:
    put:
      operationId: Manual
      x-mcp-hints: {idempotent: false}
      responses: {"200": {description: ok}}
  /external:
    get:
      operationId: External
      x-mcp-hints: {openWorld: true}
      responses: {"200": {description: ok}}
`))

	cases := []struct {
		path, method, why                            string
		readOnly, destructive, idempotent, openWorld bool
	}{
		{"/bulk-delete", "post", "x-mcp-hints destructive on POST", false, true, false, false},
		{"/both", "post", "x-bartolo-mcp-hints wins over a malformed x-mcp-hints", false, true, false, false},
		{"/canonical", "post", "x-bartolo-mcp-hints alone", false, true, false, false},
		{"/plain", "get", "GET without hints keeps the method default", true, false, true, false},
		{"/purge", "get", "destructive clears the GET readOnly default", false, true, true, false},
		{"/soft-update", "put", "destructive: false corrects the PUT default", false, false, true, false},
		{"/soft-patch", "patch", "destructive: false corrects the PATCH default", false, false, false, false},
		{"/search", "post", "readOnly: true on a read-style POST", true, false, true, false},
		{"/manual", "put", "idempotent: false overrides the PUT default", false, true, false, false},
		{"/external", "get", "openWorld: true opts out of the closed-domain default", true, false, true, true},
	}
	for _, tc := range cases {
		op := findOp(api, tc.path, tc.method)
		if op == nil || op.MCP == nil {
			t.Fatalf("%s %s missing", tc.method, tc.path)
		}
		m := op.MCP
		if m.ReadOnly != tc.readOnly || m.Destructive != tc.destructive || m.Idempotent != tc.idempotent || m.OpenWorld != tc.openWorld {
			t.Errorf("%s: ro=%v dest=%v idem=%v open=%v, want %v/%v/%v/%v",
				tc.why, m.ReadOnly, m.Destructive, m.Idempotent, m.OpenWorld,
				tc.readOnly, tc.destructive, tc.idempotent, tc.openWorld)
		}
	}
}

func TestMCPHintsRejectDeleteNonDestructive(t *testing.T) {
	spec := loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /resource:
    delete:
      operationId: DeleteResource
      x-mcp-hints: {destructive: false}
      responses: {"200": {description: ok}}
`)
	defer func() {
		err, _ := recover().(error)
		if err == nil || !strings.Contains(err.Error(), "DELETE cannot be destructive: false") {
			t.Fatalf("a DELETE marked destructive: false should fail generation, got %v", err)
		}
	}()
	ProcessAPI("example", spec, nil)
}

func TestMCPHintsMalformedFailsGeneration(t *testing.T) {
	cases := []struct{ name, hints, want string }{
		{"non-boolean value", `{destructive: "yes"}`, "destructive must be a boolean"},
		{"unknown key", `{dangerous: true}`, `unknown hint "dangerous"`},
		{"not an object", `true`, "must be an object of boolean hints"},
		{"empty object", `{}`, "is empty; set at least one of"},
		{"null value", `{destructive: null}`, "destructive is null"},
		{"contradiction", `{readOnly: true, destructive: true}`, "contradict each other"},
		{"non-boolean idempotent", `{idempotent: 1}`, "idempotent must be a boolean"},
		{"null openWorld", `{openWorld: null}`, "openWorld is null"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /bulk-delete:
    post:
      operationId: BulkDelete
      x-mcp-hints: `+tc.hints+`
      responses: {"200": {description: ok}}
`)
			defer func() {
				err, _ := recover().(error)
				if err == nil {
					t.Fatalf("x-mcp-hints: %s should fail generation", tc.hints)
				}
				if !strings.Contains(err.Error(), "POST /bulk-delete: x-mcp-hints") || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error should name the operation and say %q, got %q", tc.want, err)
				}
			}()
			ProcessAPI("example", spec, nil)
		})
	}
}

func TestMCPNamingCollisionDeterminism(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /alpha:
    post:
      operationId: AlphaRun
      x-cli-group: shared
      x-cli-name: run
      responses: {"200": {description: ok}}
  /beta:
    post:
      operationId: BetaRun
      x-cli-group: shared
      x-cli-name: run
      responses: {"200": {description: ok}}
`
	names := func() []string {
		api := mustProcessAPI(t, "example", loadTestSpec(t, spec))
		a := findOp(api, "/alpha", "post")
		b := findOp(api, "/beta", "post")
		return []string{a.MCP.Name, b.MCP.Name}
	}

	run1 := names()
	run2 := names()
	if run1[0] != run2[0] || run1[1] != run2[1] {
		t.Fatalf("non-deterministic naming: %v vs %v", run1, run2)
	}
	// /alpha sorts before /beta, so it keeps the base name.
	if run1[0] != "shared_run" || run1[1] != "shared_run_2" {
		t.Fatalf("collision resolution = %v, want [shared_run shared_run_2]", run1)
	}
}

func TestMCPDescriptionTruncation(t *testing.T) {
	long := strings.Repeat("word ", 500) // ~2500 chars
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /d:
    get:
      operationId: DescThing
      summary: A summary
      description: `+"\""+long+"\""+`
      responses: {"200": {description: ok}}
`))
	op := findOp(api, "/d", "get")
	if l := len(op.MCP.Description); l > maxMCPDescription {
		t.Fatalf("description length %d exceeds max %d", l, maxMCPDescription)
	}
	if !strings.HasPrefix(op.MCP.Description, "A summary") {
		t.Errorf("description should start with summary: %q", op.MCP.Description[:20])
	}
	// Word-boundary trim: must not end mid-word.
	if strings.HasSuffix(op.MCP.Description, "wor") {
		t.Errorf("description cut mid-word")
	}
}

// TestMCPFixtureScale loads the Orq fixture and asserts the tool surface.
//
// Every included tool's input schema AND output schema are round-tripped
// through jsonschema.Schema Resolve (the exact path the generated mcpserver
// runtime takes at startup), asserting the converter never emits a schema the
// runtime would reject — the strongest schema-correctness gate available.
func TestMCPFixtureScale(t *testing.T) {
	specPath := filepath.Join("testdata", "orq", "openapi.json")
	data, err := os.ReadFile(specPath)
	if err != nil {
		t.Skipf("fixture missing: %v", err)
	}
	doc, err := loadOpenAPIDocument(data)
	if err != nil {
		t.Fatalf("load fixture: %v", err)
	}

	api := mustProcessAPI(t, "orq", doc)

	var all []*Operation
	all = append(all, api.Operations...)
	for _, g := range api.Groups {
		all = append(all, g.Operations...)
	}

	included := 0
	byReason := map[string]int{}
	for _, o := range all {
		if o.MCP == nil {
			t.Fatalf("op %s %s has no MCP spec", o.Method, o.Path)
		}
		if o.MCP.Excluded {
			byReason[o.MCP.ExcludedReason]++
			continue
		}
		included++

		// Every included tool's input schema must parse as a JSON object and
		// resolve under jsonschema-go (the runtime registration gate).
		var parsed map[string]any
		if err := json.Unmarshal([]byte(o.MCP.InputSchema), &parsed); err != nil {
			t.Fatalf("op %s %s input schema not JSON: %v", o.Method, o.Path, err)
		}
		if parsed["type"] != "object" {
			t.Fatalf("op %s %s input schema type = %v, want object", o.Method, o.Path, parsed["type"])
		}
		resolveSchema(t, o.Method+" "+o.Path+" input", o.MCP.InputSchema)

		// The output schema (when present) must resolve too.
		if o.MCP.OutputSchema != "" {
			resolveSchema(t, o.Method+" "+o.Path+" output", o.MCP.OutputSchema)
		}
	}

	if included < 120 {
		t.Errorf("included tools = %d, want >= 120", included)
	}
	if byReason["sse-only"] != 3 {
		t.Errorf("sse-only exclusions = %d, want 3", byReason["sse-only"])
	}
	if byReason["multipart/binary request body"] != 5 {
		t.Errorf("multipart exclusions = %d, want 5", byReason["multipart/binary request body"])
	}

	// The JSON+SSE ops must be present (using the JSON media type).
	chat := findOp(api, "/v2/router/chat/completions", "post")
	if chat == nil || chat.MCP == nil {
		t.Fatal("/v2/router/chat/completions op missing")
	}
	if chat.MCP.Excluded {
		t.Errorf("/v2/router/chat/completions should be included, excluded reason=%q", chat.MCP.ExcludedReason)
	}

	t.Logf("orq fixture: included=%d exclusions=%v", included, byReason)
}

func TestMCPParamsOpLevelOverridesPathLevel(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /things:
    parameters:
      - in: query
        name: limit
        required: false
        description: path-level limit
        schema: {type: string}
      - in: query
        name: cursor
        required: false
        schema: {type: string}
    get:
      operationId: ListThings
      parameters:
        - in: query
          name: limit
          required: true
          description: op-level limit
          schema: {type: integer}
      responses:
        "200": {description: ok}
`))
	op := findOp(api, "/things", "get")
	if op == nil || op.MCP == nil {
		t.Fatal("op/MCP missing")
	}

	var schema map[string]any
	if err := json.Unmarshal([]byte(op.MCP.InputSchema), &schema); err != nil {
		t.Fatalf("input schema: %v", err)
	}
	props := schema["properties"].(map[string]any)
	if len(props) != 2 {
		t.Fatalf("expected 2 properties (limit, cursor), got %v", keysOf(props))
	}

	// Op-level schema must win: integer type + op-level description.
	limit, _ := props["limit"].(map[string]any)
	if limit["type"] != "integer" {
		t.Errorf("limit type = %v, want integer (op-level override)", limit["type"])
	}
	if limit["description"] != "op-level limit" {
		t.Errorf("limit description = %v, want op-level description", limit["description"])
	}

	// Exactly one required entry for limit (op-level required: true), no dupes.
	req := toStringSlice(schema["required"])
	count := 0
	for _, r := range req {
		if r == "limit" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("required contains limit %d times, want exactly 1: %v", count, req)
	}

	// Exactly one route for limit, using the op-level schema type.
	limitRoutes := 0
	for _, r := range op.MCP.Routes {
		if r.Prop == "limit" {
			limitRoutes++
			if !r.Required || r.In != "query" {
				t.Errorf("limit route = %+v, want a required query param (op-level)", r)
			}
		}
	}
	if limitRoutes != 1 {
		t.Errorf("routes contain limit %d times, want exactly 1: %+v", limitRoutes, op.MCP.Routes)
	}
}

func TestTruncateMCPDescriptionRuneSafe(t *testing.T) {
	// No word boundary anywhere: a solid run of multibyte runes forces the
	// raw cut path. Every rune is 3 bytes, so a byte-based value[:max] slice
	// would split a rune and produce invalid UTF-8.
	long := strings.Repeat("日", 600) // 600 runes, 1800 bytes
	got := truncateMCPDescription(long, maxMCPDescription)

	if runes := []rune(got); len(runes) > maxMCPDescription {
		t.Fatalf("truncated length = %d runes, want <= %d", len(runes), maxMCPDescription)
	}
	if !strings.HasPrefix(long, got) {
		t.Fatalf("truncation split a multibyte rune (result is not a prefix of the input)")
	}
	for i, r := range got {
		if r == '�' {
			t.Fatalf("invalid UTF-8 at index %d after truncation", i)
		}
	}

	// Word-boundary trim still applies for multibyte text with spaces.
	spaced := strings.Repeat("日本語 ", 400)
	got = truncateMCPDescription(spaced, maxMCPDescription)
	if strings.HasSuffix(got, " ") || len([]rune(got)) > maxMCPDescription {
		t.Fatalf("word-boundary trim failed for multibyte text: len=%d runes", len([]rune(got)))
	}

	// Short values are returned untouched.
	if out := truncateMCPDescription("hello", maxMCPDescription); out != "hello" {
		t.Fatalf("short value changed: %q", out)
	}
}

func TestAssignMCPToolNamesRespects128CharLimitOnCollision(t *testing.T) {
	base := strings.Repeat("a", 128)
	mkOp := func(path string) *Operation {
		return &Operation{
			Path:   path,
			Method: "Post",
			MCP:    &MCPTool{Name: sanitizeToolName(base)},
		}
	}
	api := &OpenAPI{Operations: []*Operation{mkOp("/a"), mkOp("/b"), mkOp("/c")}}

	assignMCPToolNames(api)

	seen := map[string]bool{}
	for _, o := range api.Operations {
		name := o.MCP.Name
		if len(name) > 128 || len(name) == 0 {
			t.Errorf("tool name length %d out of [1,128]: %q", len(name), name)
		}
		if seen[name] {
			t.Errorf("duplicate tool name after collision pass: %q", name)
		}
		seen[name] = true
	}
	// The later ops must carry the numeric suffix within the limit.
	if !strings.HasSuffix(api.Operations[1].MCP.Name, "_2") {
		t.Errorf("second op name = %q, want _2 suffix", api.Operations[1].MCP.Name)
	}
	if !strings.HasSuffix(api.Operations[2].MCP.Name, "_3") {
		t.Errorf("third op name = %q, want _3 suffix", api.Operations[2].MCP.Name)
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// schemaOf decodes a compact JSON schema string from the IR.
func schemaOf(t *testing.T, raw string) map[string]any {
	t.Helper()
	var schema map[string]any
	if err := json.Unmarshal([]byte(raw), &schema); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	return schema
}

func propOf(t *testing.T, schema map[string]any, name string) map[string]any {
	t.Helper()
	props, _ := schema["properties"].(map[string]any)
	prop, ok := props[name].(map[string]any)
	if !ok {
		t.Fatalf("property %q missing: %v", name, keysOf(props))
	}
	return prop
}

// Clients fail a whole tool call when structuredContent does not match the
// output schema, after the API call has happened, so output schemas carry
// shape only and tolerate the drift real APIs show.
func TestConvertSchemaOutputIsLenient(t *testing.T) {
	ref := bodySchemaRef(t, `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/x": {"post": {"operationId": "X",
    "requestBody": {"content": {"application/json": {"schema": {
      "type": "object",
      "required": ["status"],
      "properties": {
        "status": {"type": "string", "enum": ["a", "b"]},
        "created": {"type": "string", "format": "date-time"},
        "count": {"type": "integer", "minimum": 0},
        "kind": {"oneOf": [{"type": "string"}, {"type": "integer"}]}
      }
    }}}},
    "responses": {"200": {"description": "ok"}}}}}
}`, "/x")

	out := convertSchema(ref, schemaOutput)
	if out["type"] != "object" {
		t.Errorf("root type = %v, want object (the root is never widened)", out["type"])
	}
	status := propOf(t, out, "status")
	if _, ok := status["enum"]; ok {
		t.Errorf("output enum must be dropped: %v", status)
	}
	if got, ok := status["type"].([]any); !ok || len(got) != 2 || got[1] != "null" {
		t.Errorf("nested output type = %v, want [string null]", status["type"])
	}
	if _, ok := propOf(t, out, "created")["format"]; ok {
		t.Errorf("output format must be dropped")
	}
	if _, ok := propOf(t, out, "count")["minimum"]; ok {
		t.Errorf("output minimum must be dropped")
	}
	if _, ok := propOf(t, out, "kind")["anyOf"]; !ok {
		t.Errorf("output oneOf should become anyOf")
	}
}

func TestConvertSchemaInputConstraints(t *testing.T) {
	ref := bodySchemaRef(t, `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {"/x": {"post": {"operationId": "X",
    "requestBody": {"content": {"application/json": {"schema": {
      "type": "object",
      "properties": {
        "name": {"type": "string", "minLength": 1, "maxLength": 64, "pattern": "^[a-z]+$"},
        "slug": {"type": "string", "pattern": "^(?!admin).*$"},
        "tags": {"type": "array", "items": {"type": "string"}, "minItems": 1, "maxItems": 5, "uniqueItems": true},
        "score": {"type": "number", "minimum": 0, "exclusiveMinimum": true, "maximum": 1},
        "page": {"type": "integer", "format": "int32", "minimum": 1},
        "limit": {"type": "integer", "format": "int32", "maximum": 100},
        "weight": {"type": "number", "format": "double", "minimum": 0},
        "mask": {"type": "string", "format": "field-mask", "description": "Fields to replace."},
        "date": {"type": "string", "format": "date-time"},
        "mode": {"type": "string", "enum": ["fast"], "nullable": true},
        "labels": {"type": "object", "additionalProperties": {"type": "string"}}
      }
    }}}},
    "responses": {"200": {"description": "ok"}}}}}
}`, "/x")

	out := convertSchema(ref, schemaInput)
	name := propOf(t, out, "name")
	if name["minLength"] != uint64(1) || name["maxLength"] != uint64(64) || name["pattern"] != "^[a-z]+$" {
		t.Errorf("string constraints = %v", name)
	}
	if _, ok := propOf(t, out, "slug")["pattern"]; ok {
		t.Errorf("a pattern RE2 cannot compile must be dropped, or the server would not start")
	}
	tags := propOf(t, out, "tags")
	if tags["minItems"] != uint64(1) || tags["maxItems"] != uint64(5) || tags["uniqueItems"] != true {
		t.Errorf("array constraints = %v", tags)
	}
	score := propOf(t, out, "score")
	page, limit := propOf(t, out, "page"), propOf(t, out, "limit")
	if page["minimum"] != float64(1) || page["maximum"] != float64(2147483647) || page["format"] != nil {
		t.Errorf("page bounds = %v", page)
	}
	if limit["minimum"] != float64(-2147483648) || limit["maximum"] != float64(100) {
		t.Errorf("limit bounds = %v", limit)
	}
	weight := propOf(t, out, "weight")
	if weight["type"] != "number" || weight["format"] != nil || weight["minimum"] != float64(0) {
		t.Errorf("weight = %v", weight)
	}
	mask := propOf(t, out, "mask")
	if mask["format"] != nil || mask["description"] != "Comma-separated field paths. Fields to replace." {
		t.Errorf("mask = %v", mask)
	}
	if propOf(t, out, "date")["format"] != "date-time" {
		t.Error("standard date-time format was lost")
	}
	if _, ok := score["minimum"]; ok || score["exclusiveMinimum"] != float64(0) || score["maximum"] != float64(1) {
		t.Errorf("OpenAPI 3.0 exclusiveMinimum should become numeric: %v", score)
	}
	mode := propOf(t, out, "mode")
	if enum, _ := mode["enum"].([]any); len(enum) != 2 || enum[1] != nil {
		t.Errorf("a nullable enum must admit null: %v", mode["enum"])
	}
	labels := propOf(t, out, "labels")
	if ap, ok := labels["additionalProperties"].(map[string]any); !ok || ap["type"] != "string" {
		t.Errorf("map value schema should be kept: %v", labels)
	}

	resolveSchema(t, "input constraints", mustCompactJSON(out))
}

func TestBuildMCPToolFreeFormObjectBody(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /metadata:
    patch:
      operationId: SetMetadata
      requestBody:
        content:
          application/json:
            schema:
              type: object
              additionalProperties: {type: string}
      responses:
        "200": {description: ok}
`))
	op := findOp(api, "/metadata", "patch")
	schema := schemaOf(t, op.MCP.InputSchema)
	if _, ok := propOf(t, schema, "body")["additionalProperties"]; !ok {
		t.Errorf("a free-form body should travel whole under 'body'")
	}
	if len(op.MCP.Routes) != 1 || op.MCP.Routes[0].WireName != "" {
		t.Errorf("routes = %+v, want one whole-body route", op.MCP.Routes)
	}
}

func TestBuildMCPToolParamRouting(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /items/{item-id}:
    get:
      operationId: GetItem
      description: The spec description.
      x-bartolo-description: The curated description.
      parameters:
        - {name: item-id, in: path, required: true, schema: {type: string}}
        - {name: page-size, in: query, schema: {type: integer}, x-bartolo-name: size}
        - {name: page_size, in: header, schema: {type: integer}}
        - {name: session, in: cookie, schema: {type: string}}
      responses:
        2XX:
          description: ok
          content:
            application/json:
              schema: {type: array, items: {type: string}}
`))
	op := findOp(api, "/items/{item-id}", "get")
	routes := map[string]MCPArgRoute{}
	for _, r := range op.MCP.Routes {
		routes[r.Prop] = r
	}

	if r := routes["item_id"]; !r.Required || r.In != "path" || r.WireName != "item-id" {
		t.Errorf("path route = %+v", r)
	}
	if r := routes["page_size"]; r.Flag != "size" || r.Required {
		t.Errorf("an optional param must route to its CLI flag name: %+v", r)
	}
	if r := routes["header_page_size"]; r.In != "header" || r.WireName != "page_size" {
		t.Errorf("a colliding param name should be prefixed by its location: %+v", routes)
	}
	if _, ok := routes["session"]; ok {
		t.Errorf("cookie params cannot be sent by the client func and must be skipped")
	}

	if !strings.Contains(op.MCP.Description, "The curated description.") {
		t.Errorf("x-bartolo-description should override the description: %q", op.MCP.Description)
	}

	if !op.MCP.WrapResult {
		t.Fatalf("a 2XX array response should produce a wrapped output schema")
	}
	result := propOf(t, schemaOf(t, op.MCP.OutputSchema), "result")
	if got, ok := result["type"].([]any); !ok || got[0] != "array" {
		t.Errorf("wrapped result type = %v", result["type"])
	}
}

func TestBuildMCPToolUntypedJSONBody(t *testing.T) {
	api := mustProcessAPI(t, "example", loadTestSpec(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /echo:
    post:
      operationId: Echo
      requestBody:
        content:
          application/json:
            example: {hello: world}
      responses:
        "200": {description: ok}
`))
	op := findOp(api, "/echo", "post")
	if body := propOf(t, schemaOf(t, op.MCP.InputSchema), "body"); len(body) != 0 {
		t.Errorf("an untyped JSON body should be a permissive 'body' argument, got %v", body)
	}
}

// Tool schemas reach the model on every turn, so prose and nesting are budgeted:
// nested and output descriptions keep their first sentence, and
// deep structures are cut to their type.
func TestConvertSchemaBudget(t *testing.T) {
	ref := bodySchemaRef(t, `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {"/x": {"post": {"operationId": "X",
    "requestBody": {"content": {"application/json": {"schema": {
      "type": "object",
      "description": "The body. It has a long story.",
      "properties": {
        "config": {
          "type": "object",
          "description": "Nested config. Second sentence that should go, e.g. this.",
          "properties": {"a": {"type": "object", "properties": {"b": {"type": "object", "properties": {
            "c": {"type": "object", "properties": {"d": {"type": "object", "properties": {
              "e": {"type": "object", "description": "Deep.", "properties": {"f": {"type": "string"}}}
            }}}}
          }}}}}
        }
      }
    }}}},
    "responses": {"200": {"description": "ok"}}}}}
}`, "/x")

	in := convertSchema(ref, schemaInput)
	if in["description"] != "The body. It has a long story." {
		t.Errorf("a top-level description should be kept whole: %v", in["description"])
	}
	config := propOf(t, in, "config")
	if config["description"] != "Nested config." {
		t.Errorf("a nested description should keep its first sentence: %q", config["description"])
	}
	node := config
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		node = propOf(t, node, name)
	}
	if _, ok := node["properties"]; ok || node["type"] != "object" {
		t.Errorf("below the depth limit a node keeps only its type: %v", node)
	}

	out := convertSchema(ref, schemaOutput)
	if out["description"] != "The body." || propOf(t, out, "config")["description"] != "Nested config." {
		t.Errorf("output schemas should preserve short descriptions: %v", out)
	}
	resolveSchema(t, "budgeted input", mustCompactJSON(in))
}

func TestMCPResponseDocumentation(t *testing.T) {
	t.Parallel()
	doc := loadTestSpec(t, `
openapi: 3.1.0
info: {title: library, version: "1"}
paths:
  /books:
    post:
      operationId: AddBooks
      requestBody:
        description: Books to add to the library.
        content:
          application/json:
            schema: {type: array, items: {type: string}}
      responses:
        "200":
          description: The records that were created.
          content:
            application/json:
              schema:
                anyOf:
                  - type: object
                    properties:
                      id: {type: string, description: New record identifier.}
                      title: {type: string}
                  - type: object
                    properties:
                      id: {type: string, description: New record identifier.}
                      pages: {type: integer}
                  - type: object
                    properties:
                      id: {type: string, description: New record identifier.}
                      pages: {type: integer}
    delete:
      operationId: RemoveBooks
      responses:
        "204": {description: No content}
    get:
      operationId: ReadBooks
      responses:
        "204": {description: No content}
        "200": {description: Undocumented body}
`)
	api := mustProcessAPI(t, "books", doc)
	tool := findOp(api, "/books", "post").MCP
	input := propOf(t, schemaOf(t, tool.InputSchema), "body")
	if input["description"] != "Books to add to the library." {
		t.Errorf("request body: %v", input)
	}
	result := propOf(t, schemaOf(t, tool.OutputSchema), "result")
	if result["description"] != "The records that were created." || propOf(t, result, "id")["description"] != "New record identifier." {
		t.Fatalf("missing output guidance: %v", result)
	}
	if len(result["anyOf"].([]any)) != 2 || strings.Count(tool.OutputSchema, `"id"`) != 1 {
		t.Errorf("expected two variants and one shared id field, got %s", tool.OutputSchema)
	}
	resolveSchema(t, "shared result", tool.OutputSchema)
	if out := findOp(api, "/books", "delete").MCP.OutputSchema; !strings.Contains(out, "empty object") {
		t.Errorf("204 should describe empty success, got %s", out)
	}
	if out := findOp(api, "/books", "get").MCP.OutputSchema; out != "" {
		t.Errorf("unspecified successful response body must stay open, got %s", out)
	}
}
