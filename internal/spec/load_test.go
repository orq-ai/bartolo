package spec

import (
	"fmt"
	"testing"
)

func TestLoadConjunctiveBounds(t *testing.T) {
	for _, tc := range []struct {
		name, version, fields      string
		min, max                   float64
		exclusiveMin, exclusiveMax bool
	}{
		{"inclusive wins", "3.1.0", `"minimum":1,"exclusiveMinimum":0,"exclusiveMaximum":21,"maximum":20`, 1, 20, false, false},
		{"exclusive wins", "3.1.0", `"exclusiveMinimum":2.5,"minimum":1,"maximum":20,"exclusiveMaximum":10.25`, 2.5, 10.25, true, true},
		{"ties", "3.1.0", `"minimum":-1,"exclusiveMinimum":-1,"maximum":0,"exclusiveMaximum":0`, -1, 0, true, true},
		{"numeric only", "3.1.0", `"exclusiveMinimum":0,"exclusiveMaximum":9`, 0, 9, true, true},
		{"legacy flags", "3.0.3", `"minimum":2,"exclusiveMinimum":false,"maximum":8,"exclusiveMaximum":true`, 2, 8, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Load([]byte(fmt.Sprintf(`{"openapi":"%s","info":{"title":"bounds","version":"1"},"paths":{},"components":{"schemas":{"Number":{"type":"number",%s}}}}`, tc.version, tc.fields)), false)
			if err != nil {
				t.Fatal(err)
			}
			s := doc.Components.Schemas["Number"].Value
			if s.Min == nil || s.Max == nil || *s.Min != tc.min || *s.Max != tc.max || s.ExclusiveMin.IsTrue() != tc.exclusiveMin || s.ExclusiveMax.IsTrue() != tc.exclusiveMax {
				t.Fatalf("unexpected normalized bounds: %+v", s)
			}
		})
	}
}

func TestLoadAgentMinima(t *testing.T) {
	doc, err := Load([]byte(`openapi: 3.1.0
info: { title: Agents, version: "1" }
paths: {}
components:
  schemas:
    Settings:
      type: object
      properties:
        max_iterations: { type: integer, minimum: 1, exclusiveMinimum: 0 }
        max_execution_time: { type: integer, exclusiveMinimum: 0, minimum: 2 }
`), true)
	if err != nil {
		t.Fatal(err)
	}
	settings := doc.Components.Schemas["Settings"].Value
	for key, min := range map[string]float64{"max_iterations": 1, "max_execution_time": 2} {
		field := settings.Properties[key].Value
		if field.VisitJSON(min) != nil || field.VisitJSON(min-1) == nil {
			t.Errorf("%s must accept %v and reject %v", key, min, min-1)
		}
	}
}
