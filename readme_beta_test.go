package main

import (
	"github.com/getkin/kin-openapi/openapi3"
	"strings"
	"testing"
)

func TestREADMEExampleFlagsBetaCommand(t *testing.T) {
	const note = "This command is beta: it may change."
	for _, beta := range []bool{true, false} {
		short := "Get a thing"
		if beta {
			short += betaMarker
		}
		op := &Operation{Short: short, Use: "get-thing", CommandPath: "things get-thing"}
		for name, api := range map[string]*OpenAPI{
			"grouped":   {CommandName: "x", Groups: []*CommandGroup{{CLIName: "things", Operations: []*Operation{op}}}},
			"ungrouped": {CommandName: "x", Operations: []*Operation{op}},
		} {
			found := false
			for _, ex := range buildREADMEExamples(api) {
				found = found || strings.Contains(ex.Description, note)
			}
			if found != beta {
				t.Errorf("%s, beta=%v: note shown=%v", name, beta, found)
			}
		}
	}
}

func TestRequestSchemaSummaryMarksBetaField(t *testing.T) {
	schema := &openapi3.Schema{Properties: openapi3.Schemas{
		"name":  {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}}},
		"trial": {Value: &openapi3.Schema{Type: &openapi3.Types{"string"}, Extensions: map[string]interface{}{"x-bartolo-beta": true}}},
	}}
	got := summarizeRequestSchema("application/json", schema)
	if !strings.Contains(got, "- `trial` (string) (beta)") || strings.Contains(got, "- `name` (string) (beta)") {
		t.Errorf("only trial should be marked beta:\n%s", got)
	}
}
