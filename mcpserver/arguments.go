package mcpserver

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// validateArguments uses the same validator on all dispatch paths. Its raw
// diagnostics contain submitted values (possibly secrets) and internal schema
// paths. On failure, identify the field using only the public contract.
func validateArguments(name string, resolved *jsonschema.Resolved, args map[string]any) error {
	if args == nil {
		return fmt.Errorf("invalid arguments for %s: provide a JSON object of named arguments", name)
	}
	if resolved.Validate(args) == nil {
		return nil
	}
	s := resolved.Schema()
	for _, key := range s.Required {
		if _, ok := args[key]; !ok {
			return fmt.Errorf("invalid arguments for %s: provide the required field %q", name, key)
		}
	}
	closed := len(s.PatternProperties) == 0 && reflect.DeepEqual(s.AdditionalProperties, &jsonschema.Schema{Not: &jsonschema.Schema{}})
	for _, key := range slices.Sorted(maps.Keys(args)) {
		field := s.Properties[key]
		if field == nil {
			if closed {
				return fmt.Errorf("invalid arguments for %s: remove the unrecognized field %.128q", name, key)
			}
			continue
		}
		// A subschema referencing its parent cannot be resolved alone.
		if sub, err := field.Resolve(nil); err == nil && sub.Validate(args[key]) != nil {
			hint := strings.TrimSpace(field.Description)
			if hint == "" {
				hint = "Review the field's type and limits in the tool's input schema."
			}
			return fmt.Errorf("invalid arguments for %s: check %q. %.300s", name, key, hint)
		}
	}
	return fmt.Errorf("invalid arguments for %s: check the allowed fields, types and combinations in the tool's input schema", name)
}
