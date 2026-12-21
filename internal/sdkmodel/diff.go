package sdkmodel

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Severity is what a change means to code written against the SDK.
type Severity string

const (
	// Breaking changes can stop existing code from compiling or working.
	Breaking Severity = "breaking"
	// Compatible changes only add to what existing code can do.
	Compatible Severity = "compatible"
)

// Change is one difference between two models.
type Change struct {
	Severity Severity
	// Subject is what changed: "operation agents.create", "type Agent".
	Subject string
	Message string
}

func (c Change) String() string {
	return fmt.Sprintf("%s: %s: %s", c.Severity, c.Subject, c.Message)
}

// Diff lists what changed from old to updated for an SDK user, sorted by
// subject. Changes that do not show in the SDK's surface, such as a path or a
// description, are left out.
func Diff(old, updated *Model) []Change {
	d := &differ{}
	d.operations(old, updated)
	d.types(old, updated)
	slices.SortFunc(d.changes, func(a, b Change) int {
		return cmp.Or(
			strings.Compare(a.Subject, b.Subject),
			strings.Compare(string(a.Severity), string(b.Severity)),
			strings.Compare(a.Message, b.Message),
		)
	})
	return d.changes
}

// Bump returns the version part the changes call for: "major" when any is
// breaking, "minor" when there are only compatible ones, "none" otherwise.
func Bump(changes []Change) string {
	bump := "none"
	for _, c := range changes {
		if c.Severity == Breaking {
			return "major"
		}
		bump = "minor"
	}
	return bump
}

type differ struct {
	changes []Change
}

func (d *differ) add(severity Severity, subject, format string, args ...any) {
	d.changes = append(d.changes, Change{Severity: severity, Subject: subject, Message: fmt.Sprintf(format, args...)})
}

func operationKey(op *Operation) string {
	return strings.Join(append(append([]string{}, op.Group...), op.Name), ".")
}

func (d *differ) operations(old, updated *Model) {
	before := map[string]*Operation{}
	for _, op := range old.Operations {
		before[operationKey(op)] = op
	}
	after := map[string]*Operation{}
	for _, op := range updated.Operations {
		key := operationKey(op)
		after[key] = op
		if _, existed := before[key]; !existed {
			d.add(Compatible, "operation "+key, "added")
		}
	}
	for key, was := range before {
		subject := "operation " + key
		now, exists := after[key]
		if !exists {
			d.add(Breaking, subject, "removed")
			continue
		}
		d.params(subject, was, now)
		d.body(subject, was, now)
		d.responses(subject, was, now)
		d.overrides(subject, was, now)
		d.security(subject, was.Security, now.Security)
		if now.Deprecated && !was.Deprecated {
			d.add(Compatible, subject, "deprecated")
		}
	}
}

func (d *differ) params(subject string, was, now *Operation) {
	type key struct{ in, name string }
	before := map[key]*Param{}
	for _, p := range was.Params {
		before[key{in: p.In, name: p.Name}] = p
	}
	for _, p := range now.Params {
		k := key{in: p.In, name: p.Name}
		if previous, ok := before[k]; ok {
			d.param(subject, previous, p)
			delete(before, k)
		} else if p.Required {
			d.add(Breaking, subject, "required %s parameter %q added", p.In, p.Name)
		} else {
			d.add(Compatible, subject, "optional %s parameter %q added", p.In, p.Name)
		}
	}
	for _, p := range before {
		d.add(Breaking, subject, "%s parameter %q removed", p.In, p.Name)
	}
}

// param compares a parameter both models have.
func (d *differ) param(subject string, was, now *Param) {
	if !reflect.DeepEqual(was.Default, now.Default) {
		d.add(Breaking, subject, "%s parameter %q default changed", now.In, now.Name)
	}
	if a, b := cmp.Or(was.SDKName, was.Name), cmp.Or(now.SDKName, now.Name); a != b {
		d.add(Breaking, subject, "%s parameter %q renamed from %q to %q", now.In, now.Name, a, b)
	}
	switch {
	case signature(was.Type) != signature(now.Type):
		d.add(Breaking, subject, "%s parameter %q is %s, was %s", now.In, now.Name,
			signature(now.Type), signature(was.Type))
	case now.Required && !was.Required:
		d.add(Breaking, subject, "%s parameter %q is now required", now.In, now.Name)
	case was.Required && !now.Required:
		d.add(Compatible, subject, "%s parameter %q is now optional", now.In, now.Name)
	}
}

func (d *differ) body(subject string, was, now *Operation) {
	switch {
	case was.Body == nil && now.Body == nil:
	case was.Body == nil:
		if now.Body.Required {
			d.add(Breaking, subject, "required request body added")
		} else {
			d.add(Compatible, subject, "optional request body added")
		}
	case now.Body == nil:
		d.add(Breaking, subject, "request body removed")
	default:
		if a, b := contentSignature(was.Body.Contents), contentSignature(now.Body.Contents); a != b {
			d.add(Breaking, subject, "request body is %s, was %s", b, a)
		}
		if now.Body.Required && !was.Body.Required {
			d.add(Breaking, subject, "request body is now required")
		} else if was.Body.Required && !now.Body.Required {
			d.add(Compatible, subject, "request body is now optional")
		}
	}
}

// A second success body and a typed error are part of the SDK too.
func (d *differ) responses(subject string, was, now *Operation) {
	before := map[string]string{}
	for _, r := range was.Responses {
		before[r.Status] = contentSignature(r.Contents)
	}
	for _, r := range now.Responses {
		old, exists := before[r.Status]
		current := contentSignature(r.Contents)
		switch {
		case !exists:
			d.add(Compatible, subject, "response %s added", r.Status)
		case current != old:
			d.add(Breaking, subject, "response %s returns %s, was %s", r.Status, current, old)
		}
		delete(before, r.Status)
	}
	for status := range before {
		d.add(Breaking, subject, "response %s removed", status)
	}
}

func (d *differ) overrides(subject string, was, now *Operation) {
	for _, language := range Languages {
		old, current := was.ForLanguage(language), now.ForLanguage(language)
		switch {
		case old == nil && current != nil:
			d.add(Compatible, subject, "%s method %s added", language, operationKey(current))
		case old != nil && current == nil:
			d.add(Breaking, subject, "%s method %s removed", language, operationKey(old))
		case old != nil && current != nil && operationKey(old) != operationKey(current):
			d.add(Breaking, subject, "%s method is %s, was %s", language, operationKey(current), operationKey(old))
		}
	}
}

func (d *differ) security(subject string, was, now []SecurityRequirement) {
	switch {
	case !acceptsAll(now, was):
		d.add(Breaking, subject, "authentication requirements tightened")
	case !acceptsAll(was, now):
		d.add(Compatible, subject, "authentication requirements relaxed")
	}
}

// acceptsAll reports whether each previously valid set of credentials still
// satisfies at least one alternative, including the anonymous alternative.
func acceptsAll(current, previous []SecurityRequirement) bool {
	if len(current) == 0 {
		return true
	}
	if len(previous) == 0 {
		previous = []SecurityRequirement{{}}
	}
	for _, credentials := range previous {
		if !slices.ContainsFunc(current, credentials.satisfies) {
			return false
		}
	}
	return true
}

func (credentials SecurityRequirement) satisfies(required SecurityRequirement) bool {
	for scheme, scopes := range required {
		have, ok := credentials[scheme]
		if !ok {
			return false
		}
		for _, scope := range scopes {
			if !slices.Contains(have, scope) {
				return false
			}
		}
	}
	return true
}

func contentSignature(contents []*Content) string {
	if len(contents) == 0 {
		return "nothing"
	}
	parts := make([]string, len(contents))
	for i, c := range contents {
		parts[i] = signature(c.Type)
		if c.Encoding != EncodingJSON {
			parts[i] += " as " + string(c.Encoding)
		}
		if c.Envelope {
			parts[i] += " envelope"
		}
		if c.Sentinel != "" {
			parts[i] += " until " + literal(c.Sentinel)
		}
	}
	return strings.Join(parts, " or ")
}

func (d *differ) types(old, updated *Model) {
	before := map[string]*Type{}
	for _, t := range old.Types {
		before[t.Name] = t
	}
	after := map[string]*Type{}
	for _, t := range updated.Types {
		after[t.Name] = t
		if _, existed := before[t.Name]; !existed {
			d.add(Compatible, "type "+t.Name, "added")
		}
	}
	for name, was := range before {
		subject := "type " + name
		now, exists := after[name]
		switch {
		case !exists:
			d.add(Breaking, subject, "removed")
		case was.Kind != now.Kind:
			d.add(Breaking, subject, "is %s, was %s", now.Kind, was.Kind)
		case now.Kind == KindObject:
			d.fields(subject, was, now)
			d.additional(subject, was, now)
		case now.Kind == KindArray || now.Kind == KindMap:
			if a, b := signature(was.Elem), signature(now.Elem); a != b {
				d.add(Breaking, subject, "element is %s, was %s", b, a)
			}
		case now.Kind == KindEnum:
			d.members(subject, "value", enumValues(was), enumValues(now))
		case now.Kind == KindUnion:
			d.members(subject, "variant", variantSignatures(was), variantSignatures(now))
			if was.OneOf != now.OneOf {
				d.add(Breaking, subject, "changed union exclusivity")
			}
			d.members(subject, "discriminator", discriminatorSignatures(was), discriminatorSignatures(now))
		}
	}
}

func (d *differ) fields(subject string, was, now *Type) {
	before := map[string]*Field{}
	for _, f := range was.Fields {
		before[f.Name] = f
	}
	after := map[string]*Field{}
	for _, f := range now.Fields {
		after[f.Name] = f
		if _, existed := before[f.Name]; existed {
			continue
		}
		// A new required field breaks code that builds the type to send it.
		if f.Required && now.Input {
			d.add(Breaking, subject, "required field %q added", f.Name)
		} else {
			d.add(Compatible, subject, "field %q added", f.Name)
		}
	}
	for name, f := range before {
		if g, exists := after[name]; exists {
			d.field(subject, now, f, g)
		} else {
			d.add(Breaking, subject, "field %q removed", name)
		}
	}
}

func (d *differ) additional(subject string, was, now *Type) {
	switch {
	case was.Additional != nil && now.Additional != nil:
		if a, b := signature(*was.Additional), signature(*now.Additional); a != b {
			d.add(Breaking, subject, "additional properties are %s, were %s", b, a)
		}
	case was.Additional != nil:
		d.add(Breaking, subject, "additional properties removed")
	case now.Additional != nil:
		d.add(Compatible, subject, "additional properties added")
	case now.Closed && !was.Closed && now.Input:
		d.add(Breaking, subject, "additional properties forbidden")
	}
}

// field compares a field both models have. Whether a change in `required`
// breaks depends on which side builds the value: the caller for a request
// type, the API for a response type.
func (d *differ) field(subject string, owner *Type, was, now *Field) {
	// An omitted value can change the serialized request or decoded response.
	// Never print default values, which may contain sensitive data.
	if !reflect.DeepEqual(was.Default, now.Default) {
		d.add(Breaking, subject, "field %q default changed", now.Name)
	}
	if a, b := cmp.Or(was.SDKName, was.Name), cmp.Or(now.SDKName, now.Name); a != b {
		d.add(Breaking, subject, "field %q renamed to %q", a, b)
	}
	severity := func(breaks bool) Severity {
		if breaks {
			return Breaking
		}
		return Compatible
	}
	switch {
	case signature(was.Type) != signature(now.Type):
		d.add(Breaking, subject, "field %q is %s, was %s", now.Name, signature(now.Type), signature(was.Type))
	case now.Required && !was.Required && owner.Input:
		d.add(Breaking, subject, "field %q is now required", now.Name)
	case now.Required && !was.Required:
		d.add(Compatible, subject, "field %q is now always present", now.Name)
	case was.Required && !now.Required:
		// Code reading a response relied on the field being there.
		d.add(severity(owner.Output), subject, "field %q is now optional", now.Name)
	}
}

// members compares two sets of enum values or union variants.
func (d *differ) members(subject, what string, was, now []string) {
	before := map[string]bool{}
	for _, member := range was {
		before[member] = true
	}
	after := map[string]bool{}
	for _, member := range now {
		after[member] = true
		if !before[member] {
			d.add(Compatible, subject, "%s %s added", what, member)
		}
	}
	for _, member := range was {
		if !after[member] {
			d.add(Breaking, subject, "%s %s removed", what, member)
		}
	}
}

func enumValues(t *Type) []string {
	out := make([]string, len(t.Values))
	for i, value := range t.Values {
		out[i] = literal(value)
	}
	return out
}

func variantSignatures(t *Type) []string {
	out := make([]string, len(t.Variants))
	for i, v := range t.Variants {
		out[i] = signature(v.Type) + variantConstraints(v.Type)
	}
	return out
}

// Tag aliases are additive, but removing a tag or moving it to a different
// branch changes how existing payloads are interpreted.
func discriminatorSignatures(t *Type) []string {
	if t.Discriminator == nil {
		return nil
	}
	key := t.Discriminator.Property
	out := []string{key}
	for _, v := range t.Variants {
		for _, tag := range v.Tags {
			out = append(out, fmt.Sprintf("%s=%q selects %s", key, tag, signature(v.Type)))
		}
		if v.TagPattern != "" {
			out = append(out, fmt.Sprintf("%s matching %q selects %s", key, v.TagPattern, signature(v.Type)))
		}
	}
	return out
}
