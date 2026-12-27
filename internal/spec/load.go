// Package spec loads OpenAPI documents for all Bartolo targets.
package spec

import (
	"bytes"

	"github.com/getkin/kin-openapi/openapi3"
	"gopkg.in/yaml.v3"
)

// Load normalizes OpenAPI 3.1 numeric exclusive bounds for kin-openapi, which
// otherwise leaves Min and Max unset. SDKs also need document order, so edit
// the YAML tree in place instead of encoding a map with sorted keys.
func Load(data []byte, includeOrigin bool) (*openapi3.T, error) {
	loader := openapi3.NewLoader()
	loader.IncludeOrigin = includeOrigin
	if bytes.Contains(data, []byte("exclusiveMin")) || bytes.Contains(data, []byte("exclusiveMax")) {
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err == nil && normalizeBounds(&doc) {
			if normalized, err := yaml.Marshal(&doc); err == nil {
				if result, err := loader.LoadFromData(normalized); err == nil {
					return result, nil
				}
			}
		}
	}
	return loader.LoadFromData(data)
}

func normalizeBounds(node *yaml.Node) bool {
	changed := false
	for _, child := range node.Content {
		if normalizeBounds(child) {
			changed = true
		}
	}
	if node.Kind != yaml.MappingNode {
		return changed
	}
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i].Value, node.Content[i+1]
		if key != "exclusiveMinimum" && key != "exclusiveMaximum" {
			continue
		}
		if value.ShortTag() != "!!int" && value.ShortTag() != "!!float" {
			continue
		}
		bound := "minimum"
		if key == "exclusiveMaximum" {
			bound = "maximum"
		}
		// The two constraints are conjunctive. Only the winning bound
		// carries its exclusivity. An equal exclusive bound wins the tie.
		exclusive := "true"
		pos := boundIndex(node, bound)
		if pos < 0 {
			k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: bound}
			node.Content = append(node.Content, k, value)
		} else {
			var inclusiveValue, exclusiveValue float64
			if node.Content[pos].Decode(&inclusiveValue) != nil || value.Decode(&exclusiveValue) != nil {
				continue
			}
			if (bound == "minimum" && inclusiveValue > exclusiveValue) || (bound == "maximum" && inclusiveValue < exclusiveValue) {
				exclusive = "false"
			} else {
				node.Content[pos] = value
			}
		}
		node.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: exclusive}
		changed = true
	}
	return changed
}

func boundIndex(node *yaml.Node, key string) int {
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return i + 1
		}
	}
	return -1
}
