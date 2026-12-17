package sdkcompat

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

type tsCall struct {
	params, input, parser, result, errors string
	replies                               []string
}

func (g *symbols) tsCall(m method) (tsCall, error) {
	op := g.Ops[m.key()]
	fn := m.TS
	render := &tsFile{symbols: g, imports: map[string]map[string]bool{}}
	call := tsCall{input: "undefined", parser: "undefined"}
	var params []string
	opts := "options?: RequestOptions"
	if fn.Request != "" {
		d := g.names[fn.Request]
		if d == nil {
			return call, fmt.Errorf("unknown request %s", fn.Request)
		}
		r := sdkmodel.Ref{Type: g.Keys[d.Origin]}
		if len(op.Params) == 0 && op.Body != nil {
			r = op.Body.Contents[0].Type
		}
		if r.Type == nil {
			return call, fmt.Errorf("missing OpenAPI request for %s", m.ID)
		}
		call.parser = render.validator(r, d.id(), true)
		if fn.Optional {
			call.parser += ".optional()"
		}
		if !fn.BodyArgument && slices.Equal(m.Arguments, []string{"request"}) {
			typ := render.ref(r, d.id(), false)
			if fn.Optional {
				params = append(params, "request?: "+typ+" | undefined")
			} else {
				params = append(params, "request: "+typ)
			}
			call.input = "request"
		} else {
			for _, arg := range m.Arguments {
				var param string
				for _, f := range r.Type.Fields {
					if fieldName(d, f) != arg {
						continue
					}
					typ := render.ref(f.Type, d.Fields[f.Name].Ref, false)
					param = arg + ": " + typ
					if !f.Required {
						param = arg + "?: " + typ + " | undefined"
					}
					break
				}
				if param == "" {
					return call, fmt.Errorf("no field for %s.%s", d.Name, arg)
				}
				params = append(params, param)
			}
			// A new optional query parameter must not move the options
			// argument of an existing positional method.
			input := slices.Clone(m.Arguments)
			var query []string
			for _, f := range r.Type.Fields {
				name := fieldName(d, f)
				if slices.Contains(m.Arguments, name) || !slices.ContainsFunc(op.Params, func(p *sdkmodel.Param) bool {
					return p.In == "query" && p.Name == f.Name && !p.Required
				}) {
					continue
				}
				query = append(query, literal(name))
				input = append(input, literal(name)+": options?.query?.["+literal(name)+"]")
			}
			if len(query) > 0 {
				opts += " & { query?: Pick<" + d.id() + ", " + strings.Join(query, " | ") + "> }"
			}
			call.input = "{ " + strings.Join(input, ", ") + " }"
		}
	}
	if fn.Override != "" {
		opts += " & { acceptHeaderOverride?: " + fn.Override + " }"
	}
	call.params = strings.Join(append(params, opts), ", ")
	var results, errs []string
	empty := false
	for _, r := range fn.Results {
		var status *sdkmodel.Response
		var content *sdkmodel.Content
		for _, resp := range op.Responses {
			if resp.Status != r.Status {
				continue
			}
			status = resp
			for _, v := range resp.Contents {
				if v.MediaType == r.Media {
					content = v
					break
				}
			}
			break
		}
		if status == nil || content == nil && r.Media != "" {
			return call, fmt.Errorf("%s no longer has response %s %s", m.ID, r.Status, r.Media)
		}
		if content == nil {
			empty = true
			call.replies = append(call.replies, "{ status: "+status.Status+", kind: \"empty\" }")
			continue
		}
		target := g.names[r.Model]
		if r.Model != "" && target == nil {
			return call, fmt.Errorf("unknown response %s", r.Model)
		}
		kind := "json"
		// Published methods expose absence through empty responses.
		reply := content.Type
		reply.Nullable = false
		typ := render.ref(reply, r.Model, false)
		parser := render.validator(reply, r.Model, false)
		switch {
		case !status.Success():
			kind = "error"
		case target != nil && target.Role == "media":
			typ = target.id()
			parser = target.id() + "$inboundSchema"
			if len(target.Cases) > 0 && target.Cases[0].Tag == "ReadableStream" {
				kind = "raw"
			} else if content.Encoding == sdkmodel.EncodingEventStream {
				kind = "events"
			}
		case target != nil && target.Role == "headers":
			kind = "headers"
		case content.Encoding == sdkmodel.EncodingEventStream:
			kind = "stream"
			typ = "EventStream<" + typ + ">"
		case content.Encoding == sdkmodel.EncodingJSONLines || content.Encoding == sdkmodel.EncodingText:
			kind = "text"
			typ = "string"
			parser = "z.string()"
		}
		if status.Success() {
			if !slices.Contains(results, typ) {
				results = append(results, typ)
			}
		} else if !slices.Contains(errs, typ) {
			errs = append(errs, typ)
		}
		call.replies = append(call.replies, fmt.Sprintf("{ status: %s, media: %s, kind: %s, parse: %s, sentinel: %s }", status.Status, literal(content.MediaType), literal(kind), parser, literal(content.Sentinel)))
	}
	if len(results) == 0 {
		results = []string{"void"}
	} else if empty {
		results = append(results, "undefined")
	}
	call.result = strings.Join(results, " | ")
	errs = append(errs, g.baseError, "ResponseValidationError", "ConnectionError", "RequestAbortedError", "RequestTimeoutError", "InvalidRequestError", "UnexpectedClientError", "SDKValidationError")
	call.errors = strings.Join(errs, " | ")
	return call, nil
}

func (f *tsBinding) acceptEnum(b *source) {
	if f.Override == "" {
		return
	}
	b.line("export enum %s {", f.Override)
	for _, item := range f.AcceptNames {
		b.line("  %s = %s,", item.Name, literal(item.Value))
	}
	b.line("}")
}

// Derive imports from signatures and validation expressions. Skip quoted
// literals so a media type, enum value, or field name cannot add an import.
var tsReference = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|\b(components|operations|errors|EventStream|z|v)(?:\.|<)`)

func tsModelImports(b *source, expressions string) {
	used := map[string]bool{}
	for _, match := range tsReference.FindAllStringSubmatch(expressions, -1) {
		used[match[1]] = true
	}
	for _, area := range []string{"components", "operations", "errors"} {
		if used[area] {
			b.line(`import * as %s from "../models/%s/index.js";`, area, area)
		}
	}
	if used["EventStream"] {
		b.line(`import type { EventStream } from "../lib/event-streams.js";`)
	}
	for _, name := range []string{"z", "v"} {
		if used[name] {
			b.line(`import { %s } from "../lib/schemas.js";`, name)
		}
	}
}

func (c *Contract) tsFunction(m method, call tsCall, op *sdkmodel.Operation, o sdkclient.Options) []byte {
	f := m.TS
	var b source
	b.WriteString(sdkclient.TSHeader)
	tsModelImports(&b, strings.Join([]string{call.params, call.result, call.errors, call.parser, strings.Join(call.replies, " ")}, " "))
	b.line(`import type { %sError, ResponseValidationError, ConnectionError, RequestAbortedError, RequestTimeoutError, InvalidRequestError, UnexpectedClientError, SDKValidationError } from "../models/errors/index.js";
import type { %sCore } from "../core.js";
import type { RequestOptions } from "../lib/sdks.js";
import { dispatch } from "../lib/bartolo.js";
import { APIPromise } from "../types/async.js";
import type { Result } from "../types/fp.js";`, c.Client, c.Client)
	f.acceptEnum(&b)
	b.line("")
	if op.Deprecated {
		b.line("/** @deprecated */")
	}
	b.line("export function %s(client: %sCore, %s): APIPromise<Result<%s, %s>> {", f.Module, c.Client, call.params, call.result, call.errors)
	b.line("  return new APIPromise(dispatch(")
	b.line("    client, %s,", literal(describe(op, m, o)))
	b.line("    %s, %s, %s,", call.input, call.parser, literal(f.BodyKey))
	b.line("    [\n      %s\n    ], options,", strings.Join(call.replies, ",\n      "))
	b.line("  ));\n}")
	return []byte(b.String())
}
