package infra

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/orq-ai/bartolo/internal/infra/remote"
	"gopkg.in/yaml.v3"
)

func (o *Operator) render(d remote.Definition) (Module, error) {
	name := d.Name + "-operator"
	m := Module{Target: "operator", Output: cmp.Or(o.Output, "operator"), Path: cmp.Or(o.Module, "example.com/"+name), Files: map[string][]byte{}}
	group := cmp.Or(o.Group, d.Name+".example.com")
	version := cmp.Or(o.Version, "v1alpha1")
	settings := fmt.Sprintf("const group = %q\nconst version = %q\nconst resyncSeconds = %d", group, version, cmp.Or(o.ResyncSeconds, 60))
	m.Files["go.mod"] = []byte("module " + m.Path + "\n\ngo 1.26.0\n\nrequire (\n\tk8s.io/apimachinery v0.37.0\n\tsigs.k8s.io/controller-runtime v0.25.3\n)\n")
	if err := m.render(d, settings); err != nil {
		return m, err
	}
	var crds strings.Builder
	crds.WriteString(YAMLHeader)
	var plurals, subresources []string
	authRequired := false
	for _, r := range d.Resources {
		if !r.Managed() {
			continue
		}
		if len(r.Plural+"."+group) > 253 {
			return m, fmt.Errorf("operator: CRD name too long for %q", r.Name)
		}
		if len(plurals) > 0 {
			crds.WriteString("---\n")
		}
		data, err := yaml.Marshal(crd(r, group, version))
		if err != nil {
			return m, err
		}
		crds.Write(data)
		plurals = append(plurals, r.Plural)
		subresources = append(subresources, r.Plural+"/status", r.Plural+"/finalizers")
		for _, a := range []remote.Action{r.Create, r.Read, r.Update, r.Delete} {
			if a.Header != "" && !a.OptionalAuth {
				authRequired = true
			}
		}
	}
	m.Files["deploy/crds.yaml"] = []byte(crds.String())
	src, err := sources.ReadFile("templates/operator/controller.yaml.tmpl")
	if err != nil {
		return m, err
	}
	controller := strings.NewReplacer("APP_NAME", name, "API_GROUP", strconv.Quote(group), "API_RESOURCES", quoted(plurals), "API_SUBRESOURCES", quoted(subresources), "CONTROLLER_IMAGE", strconv.Quote(cmp.Or(o.Image, "localhost/"+name+":dev")), "CREDENTIAL_FILE", strconv.Quote(d.KeyEnv+"_FILE"), "OPTIONAL_TOKEN", strconv.FormatBool(!authRequired)).Replace(string(src))
	m.Files["deploy/controller.yaml"] = []byte(YAMLHeader + controller)
	m.Files["Dockerfile"] = []byte(`FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -o /manager .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /manager /manager
USER 65532:65532
ENTRYPOINT ["/manager"]
`)
	return m, nil
}

func quoted(items []string) string {
	var values []string
	for _, s := range items {
		values = append(values, strconv.Quote(s))
	}
	return "[" + strings.Join(values, ", ") + "]"
}

type object = map[string]any

// Only structural fields are visible to CRD validation rules. Opaque JSON
// (including unions) is verified by the reconciler against the original spec.
func celVisible(s remote.Shape) bool {
	switch s.Kind {
	case "any", "union":
		return false
	case "array", "map":
		return celVisible(*s.Items)
	}
	return true
}

var celProperty = regexp.MustCompile(`^[a-zA-Z_./-][a-zA-Z0-9_./-]*$`)

func celName(name string) string {
	switch name {
	case "true", "false", "null", "in", "as", "break", "const", "continue", "else", "for", "function", "if", "import", "let", "loop", "package", "namespace", "return", "var", "void", "while":
		return "__" + name + "__"
	}
	return strings.NewReplacer("__", "__underscores__", ".", "__dot__", "-", "__dash__", "/", "__slash__").Replace(name)
}

func crd(r remote.Resource, group, version string) object {
	var required []string
	var rules []object
	fields := object{}
	for _, f := range r.Fields {
		if !f.Input {
			continue
		}
		s := structural(f.Shape)
		if f.Description != "" {
			s["description"] = f.Description
		}
		if f.Replace && celVisible(f.Shape) {
			s["x-kubernetes-validations"] = []object{{"rule": "self == oldSelf", "message": "immutable property, create a new resource instead"}}
			// A transition rule on the field alone isn't evaluated when the
			// field is added or removed.
			if !f.Required && celProperty.MatchString(f.Wire) {
				key := celName(f.Wire)
				rules = append(rules, object{"rule": "has(self." + key + ") == has(oldSelf." + key + ")", "message": f.Wire + " cannot be added or removed"})
			}
		}
		fields[f.Wire] = s
		if f.Required {
			required = append(required, f.Wire)
		}
	}
	params := object{"type": "object", "properties": fields}
	if len(rules) > 0 {
		params["x-kubernetes-validations"] = rules
	}
	if len(required) > 0 {
		params["required"] = required
	}
	str := object{"type": "string"}
	generation := object{"type": "integer", "format": "int64"}
	condition := object{"type": "object", "required": []string{"type", "status", "reason", "message", "lastTransitionTime"}, "properties": object{
		"type": str, "status": str, "message": str, "reason": str, "lastTransitionTime": object{"type": "string", "format": "date-time"}, "observedGeneration": generation,
	}}
	status := object{"type": "object", "properties": object{"id": str, "requestId": str, "observedRetry": str, "retryAt": str, "failures": generation, "missingSince": str, "immutableHash": str, "observedGeneration": generation, "appliedGeneration": generation, "conditions": object{"type": "array", "items": condition, "x-kubernetes-list-type": "map", "x-kubernetes-list-map-keys": []string{"type"}}}}
	spec := object{"type": "object", "required": []string{"parameters"}, "properties": object{"parameters": params, "deletionPolicy": object{"type": "string", "enum": []string{"Delete", "Retain"}, "default": "Delete"}}}
	schema := object{"type": "object", "required": []string{"spec"}, "properties": object{"spec": spec, "status": status}}
	return object{
		"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": object{"name": r.Plural + "." + group},
		"spec": object{"group": group, "scope": "Namespaced", "names": object{"kind": r.Kind, "plural": r.Plural, "singular": strings.ToLower(r.Kind)},
			"versions": []object{{"name": version, "served": true, "storage": true, "subresources": object{"status": object{}}, "schema": object{"openAPIV3Schema": schema},
				"additionalPrinterColumns": []object{{"name": "ID", "type": "string", "jsonPath": ".status.id"}, {"name": "Ready", "type": "string", "jsonPath": `.status.conditions[?(@.type=="Ready")].status`}, {"name": "Age", "type": "date", "jsonPath": ".metadata.creationTimestamp"}}}},
		},
	}
}

// Kubernetes structural schemas cannot represent arbitrary OpenAPI unions.
// Preserve those values and check their alternatives before any API write.
func structural(s remote.Shape) object {
	out := object{"type": s.Kind}
	if s.Nullable {
		out["nullable"] = true
	}
	if len(s.Enum) > 0 {
		out["enum"] = s.Enum
	}
	switch s.Kind {
	case "integer", "number":
		if s.Min != nil {
			out["minimum"] = *s.Min
			out["exclusiveMinimum"] = s.ExclusiveMin
		}
		if s.Max != nil {
			out["maximum"] = *s.Max
			out["exclusiveMaximum"] = s.ExclusiveMax
		}
		if s.Multiple != nil {
			out["multipleOf"] = *s.Multiple
		}
	case "string":
		if s.Pattern != "" {
			out["pattern"] = s.Pattern
		}
		if s.MinLen > 0 {
			out["minLength"] = s.MinLen
		}
		if s.MaxLen != nil {
			out["maxLength"] = *s.MaxLen
		}
	case "boolean":
	case "array":
		out["items"] = structural(*s.Items)
		if s.MinLen > 0 {
			out["minItems"] = s.MinLen
		}
		if s.MaxLen != nil {
			out["maxItems"] = *s.MaxLen
		}
	case "map":
		out["type"] = "object"
		out["additionalProperties"] = structural(*s.Items)
	case "object":
		if s.Items != nil {
			out["x-kubernetes-preserve-unknown-fields"] = true
		}
		if len(s.Required) > 0 {
			out["required"] = s.Required
		}
		props := object{}
		for k, sub := range s.Properties {
			props[k] = structural(sub)
		}
		out["properties"] = props
	default:
		out = object{"x-kubernetes-preserve-unknown-fields": true}
	}
	return out
}
