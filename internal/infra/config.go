// Package infra builds explicit resource contracts for Terraform providers
// and Kubernetes operators. HTTP methods alone never imply ownership.
package infra

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/orq-ai/bartolo/internal/infra/remote"
	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
	"golang.org/x/mod/module"
)

type Terraform struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address,omitempty"`
	Module  string `json:"module,omitempty"`
	Output  string `json:"output,omitempty"`
}

type Operator struct {
	Image         string `json:"image,omitempty"`
	Group         string `json:"group,omitempty"`
	Version       string `json:"version,omitempty"`
	Module        string `json:"module,omitempty"`
	Output        string `json:"output,omitempty"`
	ResyncSeconds int    `json:"resync_seconds,omitempty"`
}

type Mapping struct {
	IdempotentCreate bool     `json:"idempotent_create,omitempty"`
	Create           string   `json:"create,omitempty"`
	Read             string   `json:"read"`
	Update           string   `json:"update,omitempty"`
	Delete           string   `json:"delete,omitempty"`
	ID               string   `json:"id,omitempty"`
	IDParam          string   `json:"id_param,omitempty"`
	ResponsePath     string   `json:"response_path,omitempty"`
	Kind             string   `json:"kind,omitempty"`
	Plural           string   `json:"plural,omitempty"`
	Replace          []string `json:"replace,omitempty"`
	InputOnly        []string `json:"input_only,omitempty"`
	Sensitive        []string `json:"sensitive,omitempty"`
	Ignore           []string `json:"ignore,omitempty"`
}

type Config struct {
	Terraform *Terraform         `json:"terraform,omitempty"`
	Operator  *Operator          `json:"operator,omitempty"`
	Resources map[string]Mapping `json:"resources,omitempty"`
}

func (c Config) Enabled() bool { return c.Terraform != nil || c.Operator != nil }

var (
	attributeName   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	identifier      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	kindName        = regexp.MustCompile(`^[A-Z][a-zA-Z0-9]*$`)
	labelName       = regexp.MustCompile(`^[a-z][a-z0-9-]*[a-z0-9]$|^[a-z]$`)
	groupName       = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)
	apiVersion      = regexp.MustCompile(`^v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$`)
	operatorImage   = regexp.MustCompile(`^(?:[a-z0-9][a-z0-9.-]*(?::[0-9]+)?/)?(?:[a-z0-9]+(?:[._-][a-z0-9]+)*/)*[a-z0-9]+(?:[._-][a-z0-9]+)*(?::[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}|@sha256:[0-9a-f]{64})$`)
	providerAddress = regexp.MustCompile(`^[a-z0-9.-]+/[a-zA-Z0-9_-]+/[a-z0-9-]+$`)
)

func validLabel(s string) bool { return len(s) <= 63 && labelName.MatchString(s) }

func (c Config) Check() error {
	if !c.Enabled() && c.Resources != nil {
		return fmt.Errorf("resources requires terraform or operator")
	}
	for _, target := range []string{"terraform", "operator"} {
		var mod, output string
		if target == "terraform" {
			if c.Terraform == nil {
				continue
			}
			t := c.Terraform
			mod, output = t.Module, t.Output
			if t.Name != "" && !validLabel(t.Name) {
				return fmt.Errorf("invalid terraform.name %q", t.Name)
			}
			if t.Address != "" && !providerAddress.MatchString(t.Address) {
				return fmt.Errorf("terraform.address must be hostname/namespace/name")
			}
		} else {
			if c.Operator == nil {
				continue
			}
			o := c.Operator
			mod, output = o.Module, o.Output
			if o.Group != "" && (!groupName.MatchString(o.Group) || len(o.Group) > 220 || slices.ContainsFunc(strings.Split(o.Group, "."), func(label string) bool { return !validLabel(label) })) {
				return fmt.Errorf("invalid operator.group %q", o.Group)
			}
			if o.Version != "" && !apiVersion.MatchString(o.Version) {
				return fmt.Errorf("invalid operator.version %q", o.Version)
			}
			if o.Image != "" && (len(o.Image) > 512 || !operatorImage.MatchString(o.Image)) {
				return fmt.Errorf("operator.image must be a valid image reference with a tag or sha256 digest")
			}
			if o.ResyncSeconds < 0 || o.ResyncSeconds > 86400 {
				return fmt.Errorf("operator.resync_seconds must be between 0 and 86400")
			}
		}
		if mod != "" {
			if err := module.CheckPath(mod); err != nil {
				return fmt.Errorf("%s.module: %w", target, err)
			}
		}
		if output != "" && (strings.TrimSpace(output) == "" || filepath.Clean(output) == ".") {
			return fmt.Errorf("%s.output must be a separate directory", target)
		}
	}
	return nil
}

func (c Config) mappings(doc *openapi3.T) (map[string]Mapping, error) {
	out := maps.Clone(c.Resources)
	if out == nil {
		out = map[string]Mapping{}
	}
	if ext, ok := doc.Extensions["x-bartolo-resources"]; ok {
		data, err := json.Marshal(ext)
		if err != nil {
			return nil, err
		}
		var extra map[string]Mapping
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&extra); err != nil {
			return nil, fmt.Errorf("x-bartolo-resources: %w", err)
		}
		for _, name := range slices.Sorted(maps.Keys(extra)) {
			if _, exists := out[name]; exists {
				return nil, fmt.Errorf("resource %q is defined in both x-bartolo-resources and .bartolo.json", name)
			}
			out[name] = extra[name]
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("declare resources in .bartolo.json or x-bartolo-resources in OpenAPI, e.g. {\"book\":{\"read\":\"getBook\"}}")
	}
	return out, nil
}

func (c Config) definition(doc *openapi3.T, app, prefix, key string) (remote.Definition, error) {
	d := remote.Definition{}
	mappings, err := c.mappings(doc)
	if err != nil {
		return d, err
	}
	model, err := sdkmodel.Build(doc, sdkmodel.Options{})
	if err != nil {
		return d, err
	}
	if len(model.Servers) > 0 {
		d.Server = model.Servers[0].URL
	}
	name := strings.Join(sdkclient.Words(app), "-")
	if !validLabel(name) {
		name = "api"
	}
	d.Name = name
	d.EnvPrefix = cmp.Or(prefix, strings.ToUpper(strings.ReplaceAll(name, "-", "_")))
	d.KeyEnv = cmp.Or(key, d.EnvPrefix+"_API_KEY")
	if !identifier.MatchString(d.EnvPrefix) || !identifier.MatchString(d.KeyEnv) {
		return d, fmt.Errorf("invalid credential environment name")
	}
	if c.Operator != nil && len(name) > 45 {
		return d, fmt.Errorf("operator app name too long")
	}
	kinds, plurals := map[string]bool{}, map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(mappings)) {
		r, err := makeResource(name, mappings[name], model)
		if err != nil {
			return d, fmt.Errorf("resources.%s: %w", name, err)
		}
		if c.Operator != nil && r.Managed() {
			if kinds[r.Kind] || plurals[r.Plural] {
				return d, fmt.Errorf("duplicate operator kind or plural for %s", name)
			}
			kinds[r.Kind] = true
			plurals[r.Plural] = true
			for _, f := range r.Fields {
				if f.Sensitive && f.Input {
					return d, fmt.Errorf("operator %s: sensitive input %q cannot be stored in a custom resource, omit it or handle with a custom controller", name, f.Wire)
				}
			}
		}
		d.Resources = append(d.Resources, r)
	}
	if c.Operator != nil && len(kinds) == 0 {
		return d, fmt.Errorf("operator requires at least one managed resource with create, read and delete operations")
	}
	return d, nil
}

func resolve(model *sdkmodel.Model, id, methods string) (*sdkmodel.Operation, remote.Action, error) {
	var a remote.Action
	var op *sdkmodel.Operation
	for _, candidate := range model.Operations {
		if candidate.ID != id {
			continue
		}
		if op != nil {
			return nil, a, fmt.Errorf("ambiguous operationId %q", id)
		}
		op = candidate
	}
	if op == nil {
		return nil, a, fmt.Errorf("unknown operationId %q", id)
	}
	if !slices.Contains(strings.Fields(methods), op.Method) {
		return nil, a, fmt.Errorf("expected %s for %s, got %s", methods, id, op.Method)
	}
	a.Method, a.Path = op.Method, op.Path
	if !strings.HasPrefix(a.Path, "/") || strings.ContainsAny(a.Path, "?#\\") || strings.Contains(a.Path, "//") {
		return nil, a, fmt.Errorf("%s has an unsupported path", id)
	}
	for _, part := range strings.Split(a.Path, "/") {
		if part == "." || part == ".." || strings.Contains(part, "%") {
			return nil, a, fmt.Errorf("%s has unsafe path segments", id)
		}
	}
	for _, p := range op.Params {
		if p.In != "path" && p.Required && !(p.In == "header" && strings.EqualFold(p.Name, "Idempotency-Key") && op.Method == http.MethodPost) {
			return nil, a, fmt.Errorf("%s has an unsupported required %s parameter %q", id, p.In, p.Name)
		}
	}
	if op.Body != nil {
		if a.Method == "GET" || a.Method == "DELETE" {
			return nil, a, fmt.Errorf("%s must not require a request body", id)
		}
		for _, c := range op.Body.Contents {
			if c.Encoding == sdkmodel.EncodingJSON {
				a.MediaType = c.MediaType
				break
			}
		}
		if a.MediaType == "" {
			return nil, a, fmt.Errorf("%s requires a JSON request", id)
		}
	}
	if len(op.Security) == 0 {
		return op, a, nil
	}
	for _, req := range op.Security {
		if len(req) == 0 {
			a.OptionalAuth = true
		}
		if len(req) != 1 || a.Header != "" {
			continue
		}
		for _, s := range model.Security {
			if _, ok := req[s.Name]; !ok {
				continue
			}
			switch {
			case s.Type == "http" && strings.EqualFold(s.Scheme, "bearer"), s.Type == "oauth2", s.Type == "openIdConnect":
				a.Header, a.Prefix = "Authorization", "Bearer "
			case s.Type == "apiKey" && s.In == "header":
				a.Header = s.ParamName
			}
		}
	}
	if a.Header == "" && !a.OptionalAuth {
		return nil, a, fmt.Errorf("%s requires unsupported authentication, use a bearer token or header API key", id)
	}
	return op, a, nil
}
