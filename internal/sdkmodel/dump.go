package sdkmodel

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Dump writes the model as text, one declaration or operation per block. It
// is what the golden tests compare and what `bartolo sdk model` prints.
func (m *Model) Dump(w io.Writer) {
	fmt.Fprintf(w, "api %q version %q\n", m.Title, m.Version)
	for _, s := range m.Servers {
		fmt.Fprintf(w, "server %s\n", s.URL)
	}
	for _, s := range m.Security {
		fmt.Fprintf(w, "security %s %s\n", s.Name, strings.TrimSpace(s.Type+" "+s.Scheme+" "+s.In+" "+s.ParamName))
	}
	if m.Timeout > 0 {
		fmt.Fprintf(w, "timeout %s\n", m.Timeout)
	}
	for _, t := range m.Types {
		fmt.Fprintln(w)
		dumpType(w, t)
	}
	for _, op := range m.Operations {
		fmt.Fprintln(w)
		dumpOperation(w, op)
	}
	if len(m.Warnings) > 0 {
		fmt.Fprintln(w)
		for _, warning := range m.Warnings {
			fmt.Fprintf(w, "warning %s\n", warning)
		}
	}
}

// words joins the words whose condition holds, each after a space.
func words(pairs ...any) string {
	var out strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i].(bool) {
			out.WriteString(" " + pairs[i+1].(string))
		}
	}
	return out.String()
}

func usage(t *Type) string {
	switch {
	case t.Input && t.Output:
		return "input output"
	case t.Input:
		return "input"
	case t.Output:
		return "output"
	}
	return "unused"
}

func dumpType(w io.Writer, t *Type) {
	fmt.Fprintf(w, "%s %s  # %s, %s\n", t.Kind, t.Name, usage(t), t.Origin)
	switch t.Kind {
	case KindObject:
		dumpObject(w, t)
	case KindArray, KindMap:
		fmt.Fprintf(w, "  element: %s\n", spell(t.Elem, true))
	case KindEnum:
		values := make([]string, len(t.Values))
		for i, value := range t.Values {
			values[i] = literal(value)
		}
		fmt.Fprintf(w, "  %s: %s\n", t.Base, strings.Join(values, " | "))
	case KindUnion:
		dumpUnion(w, t)
	}
}

func dumpObject(w io.Writer, t *Type) {
	for _, f := range t.Fields {
		line := "  " + f.Name
		if f.SDKName != "" {
			line += " as " + f.SDKName
		}
		line += ": " + spell(f.Type, true)
		line += words(f.Required, "required", f.ReadOnly, "readonly", f.WriteOnly, "writeonly", f.Deprecated, "deprecated")
		if f.Default != nil {
			line += " default=" + literal(f.Default)
		}
		fmt.Fprintln(w, line)
	}
	if t.Additional != nil {
		fmt.Fprintf(w, "  ...: %s\n", spell(*t.Additional, true))
	}
	if t.Closed {
		fmt.Fprintln(w, "  closed")
	}
}

func dumpUnion(w io.Writer, t *Type) {
	if t.OneOf {
		fmt.Fprintln(w, "  oneOf")
	}
	if d := t.Discriminator; d != nil {
		fmt.Fprintf(w, "  discriminator %s%s\n", d.Property, words(d.Inferred, "inferred"))
	}
	for _, v := range t.Variants {
		line := "  | " + spell(v.Type, true) + variantConstraints(v.Type)
		if len(v.Tags) > 0 {
			line += " when " + strings.Join(v.Tags, ", ")
		} else if v.TagPattern != "" {
			line += " when matching " + literal(v.TagPattern)
		}
		fmt.Fprintln(w, line)
	}
}

func dumpOperation(w io.Writer, op *Operation) {
	fmt.Fprintf(w, "operation %s  # %s %s, %s%s\n", operationKey(op), op.Method, op.Path, op.ID,
		words(op.Deprecated, "deprecated", op.Public, "public", op.Timeout > 0, "timeout="+op.Timeout.String()))
	for _, language := range Languages {
		if o, ok := op.Overrides[language]; ok {
			fmt.Fprintf(w, "  %s: name=%q group=%q ignore=%t\n", language, o.Name, strings.Join(o.Group, "."), o.Ignore)
		}
	}
	for _, p := range op.Params {
		dumpParam(w, p)
	}
	if op.Body != nil {
		for _, c := range op.Body.Contents {
			fmt.Fprintf(w, "  body %s%s\n", dumpContent(c), words(op.Body.Required, "required"))
		}
	}
	for _, r := range op.Responses {
		if len(r.Contents) == 0 {
			fmt.Fprintf(w, "  %s\n", r.Status)
		}
		for _, c := range r.Contents {
			fmt.Fprintf(w, "  %s %s\n", r.Status, dumpContent(c))
		}
	}
}

func dumpParam(w io.Writer, p *Param) {
	name := p.Name
	if p.SDKName != "" {
		name += " as " + p.SDKName
	}
	line := fmt.Sprintf("  %s %s: %s%s", p.In, name, spell(p.Type, true), words(p.Required, "required"))
	if p.Default != nil {
		line += " default=" + literal(p.Default)
	}
	// Serialization is shown only where it is not the location's default.
	if style, explode := serialization(&openapi3.Parameter{In: p.In}); p.Style != style || p.Explode != explode {
		line += fmt.Sprintf(" style=%s explode=%t", p.Style, p.Explode)
	}
	fmt.Fprintln(w, line)
}

func dumpContent(c *Content) string {
	line := fmt.Sprintf("%s (%s): %s", c.MediaType, c.Encoding, spell(c.Type, true))
	if c.Envelope {
		line += " envelope"
	}
	if c.Sentinel != "" {
		line += " until " + literal(c.Sentinel)
	}
	return line
}

func literal(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}
