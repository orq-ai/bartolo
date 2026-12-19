package spec

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"gopkg.in/yaml.v3"
)

// LoadSDK merges a local SDK-only fragment before reference resolution.
// Keep both input documents ordered. Going through map[string]any here would
// silently reorder parameters and fields in the existing client.
func LoadSDK(data []byte, extra string) (*openapi3.T, error) {
	if extra == "" {
		return Load(data, true)
	}
	fragment, err := os.ReadFile(extra)
	if err != nil {
		return nil, fmt.Errorf("sdk.extra_spec: %w", err)
	}
	merged, err := addOperations(data, fragment)
	if err != nil {
		return nil, fmt.Errorf("sdk.extra_spec %s: %w", extra, err)
	}
	return Load(merged, true)
}

func mapping(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("expected a mapping")
	}
	if err := dec.Decode(new(yaml.Node)); err != io.EOF {
		return nil, fmt.Errorf("expected exactly one YAML or JSON document")
	}
	return doc.Content[0], nil
}

func member(parent *yaml.Node, key string) *yaml.Node {
	if parent != nil && parent.Kind == yaml.MappingNode {
		for i := 0; i < len(parent.Content); i += 2 {
			if parent.Content[i].Value == key {
				return parent.Content[i+1]
			}
		}
	}
	return nil
}

func entries(parent *yaml.Node, fn func(k, v *yaml.Node) error) error {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return fmt.Errorf("expected a mapping")
	}
	seen := map[string]bool{}
	for i := 0; i < len(parent.Content); i += 2 {
		k := parent.Content[i]
		if seen[k.Value] || k.Kind != yaml.ScalarNode || k.Value == "" {
			return fmt.Errorf("duplicate or invalid key %q", k.Value)
		}
		seen[k.Value] = true
		if err := fn(k, parent.Content[i+1]); err != nil {
			return err
		}
	}
	return nil
}

func ensureMap(parent *yaml.Node, key string) (*yaml.Node, error) {
	if n := member(parent, key); n != nil {
		if n.Kind != yaml.MappingNode || member(n, "$ref") != nil {
			return nil, fmt.Errorf("cannot extend %q, expected an inline mapping", key)
		}
		return n, nil
	}
	n := &yaml.Node{Kind: yaml.MappingNode}
	parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, n)
	return n, nil
}

func addOperations(data, fragment []byte) ([]byte, error) {
	base, err := mapping(data)
	if err != nil {
		return nil, err
	}
	added, err := mapping(fragment)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	if paths := member(base, "paths"); paths != nil {
		if err := entries(paths, func(_ *yaml.Node, item *yaml.Node) error {
			return entries(item, func(_ *yaml.Node, op *yaml.Node) error {
				if id := member(op, "operationId"); id != nil {
					ids[id.Value] = true
				}
				return nil
			})
		}); err != nil {
			return nil, err
		}
	}
	count := 0
	err = entries(added, func(section, groups *yaml.Node) error {
		switch section.Value {
		case "paths", "components":
		default:
			return fmt.Errorf("only paths and components are allowed, got %q", section.Value)
		}
		root, err := ensureMap(base, section.Value)
		if err != nil {
			return err
		}
		return entries(groups, func(key, items *yaml.Node) error {
			isPath := section.Value == "paths"
			if isPath && !strings.HasPrefix(key.Value, "/") {
				return fmt.Errorf("invalid path %q", key.Value)
			}
			if !isPath {
				switch key.Value {
				case "schemas", "responses", "parameters", "requestBodies", "headers", "securitySchemes", "examples", "links", "callbacks":
				default:
					return fmt.Errorf("unsupported component group %q", key.Value)
				}
			}
			existing := member(root, key.Value) != nil
			dest, err := ensureMap(root, key.Value)
			if err != nil {
				return err
			}
			return entries(items, func(name, value *yaml.Node) error {
				if member(dest, name.Value) != nil {
					return fmt.Errorf("cannot replace %s.%s.%s", section.Value, key.Value, name.Value)
				}
				if isPath {
					switch name.Value {
					case "get", "put", "post", "delete", "patch", "options", "head", "trace":
						id := member(value, "operationId")
						if id == nil || strings.TrimSpace(id.Value) == "" || member(value, "responses") == nil {
							return fmt.Errorf("%s %s requires operationId and responses", name.Value, key.Value)
						}
						if ids[id.Value] {
							return fmt.Errorf("duplicate operationId %q", id.Value)
						}
						ids[id.Value] = true
						count++
					case "parameters":
						if existing {
							return fmt.Errorf("put new parameters on the added operation, not on existing path %q", key.Value)
						}
					default:
						return fmt.Errorf("unsupported path entry %q on %s", name.Value, key.Value)
					}
				}
				dest.Content = append(dest.Content, name, value)
				return nil
			})
		})
	})
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, fmt.Errorf("no operations to add")
	}
	return yaml.Marshal(base)
}
