package sdkmodel

import (
	"fmt"
	"sort"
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
	sort.SliceStable(d.changes, func(i, j int) bool { return d.changes[i].Subject < d.changes[j].Subject })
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
		if a, b := result(was), result(now); a != b {
			d.add(Breaking, subject, "returns %s, was %s", b, a)
		}
		if now.Deprecated && !was.Deprecated {
			d.add(Compatible, subject, "deprecated")
		}
	}
}

func (d *differ) params(subject string, was, now *Operation) {
	before := map[string]*Param{}
	for _, p := range was.Params {
		before[p.Name] = p
	}
	after := map[string]*Param{}
	for _, p := range now.Params {
		after[p.Name] = p
		if _, existed := before[p.Name]; existed {
			continue
		}
		if p.Required {
			d.add(Breaking, subject, "required parameter %q added", p.Name)
		} else {
			d.add(Compatible, subject, "optional parameter %q added", p.Name)
		}
	}
	for name, p := range before {
		if q, exists := after[name]; exists {
			d.param(subject, p, q)
		} else {
			d.add(Breaking, subject, "parameter %q removed", name)
		}
	}
}

// param compares a parameter both models have.
func (d *differ) param(subject string, was, now *Param) {
	switch {
	case signature(was.Type) != signature(now.Type):
		d.add(Breaking, subject, "parameter %q is %s, was %s", now.Name, signature(now.Type), signature(was.Type))
	case now.Required && !was.Required:
		d.add(Breaking, subject, "parameter %q is now required", now.Name)
	case was.Required && !now.Required:
		d.add(Compatible, subject, "parameter %q is now optional", now.Name)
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
		}
	}
}

// result spells out what a call returns: the body of its first successful
// response.
func result(op *Operation) string {
	for _, r := range op.Responses {
		if r.Success() {
			return contentSignature(r.Contents)
		}
	}
	return "nothing"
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
		case now.Kind == KindEnum:
			d.members(subject, "value", enumValues(was), enumValues(now))
		case now.Kind == KindUnion:
			d.members(subject, "variant", variantSignatures(was), variantSignatures(now))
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

// field compares a field both models have. Whether a change in `required`
// breaks depends on which side builds the value: the caller for a request
// type, the API for a response type.
func (d *differ) field(subject string, owner *Type, was, now *Field) {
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
		out[i] = signature(v.Type)
	}
	return out
}
