package sdkcompat

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

const pyServiceImports = `from datetime import datetime
from enum import Enum
from typing import TYPE_CHECKING, Any, Callable, Dict, Iterable, List, Literal, Mapping, Optional, Union
from typing_extensions import deprecated as _deprecated

from . import models as _models
from .basesdk import BaseSDK
from .types import Nullable, OptionalNullable, UNSET
from .utils import eventstreaming
from .utils.retries import RetryConfig`

// The message is observable through the published method's __deprecated__
// attribute. The current OpenAPI operation decides whether to emit it.
const deprecationWarning = "warning: ** DEPRECATED ** - This will be removed in a future release, please migrate away from it as soon as possible."

// Python exposes fields as keyword arguments, including flattened bodies.
// Retain their spelling and position. Resolve their types and defaults using
// the current schema, including the model-or-dictionary overload.
func (m *pyFile) keyword(op *sdkmodel.Operation, p *pyBinding, arg string) (string, error) {
	id := p.Request
	path := p.Paths[arg]
	var f *sdkmodel.Field
	if len(path) == 0 && op.Body != nil && len(op.Body.Contents) > 0 {
		f = &sdkmodel.Field{Type: op.Body.Contents[0].Type, Required: op.Body.Required}
	}
	for _, key := range path {
		d := m.names[id]
		if d == nil || m.Keys[d.Origin] == nil {
			return "", fmt.Errorf("unknown argument owner %s", id)
		}
		f = nil
		for _, field := range m.Keys[d.Origin].Fields {
			label := d.Fields[field.Name]
			if pyFieldName(d, field) == key {
				f, id = field, label.Ref
				break
			}
		}
		if f == nil {
			return "", fmt.Errorf("no matching field %s.%s", d.Name, key)
		}
	}
	if f == nil {
		return "", fmt.Errorf("missing argument %s", arg)
	}
	value := func(typed bool) string {
		typ := m.ref(sdkmodel.Ref{Type: f.Type.Type}, id, typed)
		return strings.NewReplacer("List[", "Iterable[", "Dict[", "Mapping[").Replace(typ)
	}
	typ := value(false)
	if alt := value(true); alt != typ {
		typ = "Union[" + typ + ", " + alt + "]"
	}
	if f.Type.Nullable {
		typ = "Nullable[" + typ + "]"
		if !f.Required {
			typ = "Optional" + typ
		}
	} else if !f.Required {
		typ = "Optional[" + typ + "]"
	}
	if def := pyDefault(f, false); def != "" {
		typ += " = " + def
	}
	return arg + ": " + typ, nil
}

func (m *pyFile) returns(p *pyBinding, op *sdkmodel.Operation, async bool) (string, []string, error) {
	result := ""
	var replies []string
	empty := false
	for _, r := range p.Results {
		status := r.Status
		if codes, ok := status.([]any); ok && len(codes) > 0 {
			status = codes[0]
		}
		var content *sdkmodel.Content
		for _, response := range op.Responses {
			if response.Status != status {
				continue
			}
			for _, v := range response.Contents {
				if v.MediaType == r.Media {
					content = v
					break
				}
			}
			break
		}
		if content == nil && r.Kind != "empty" {
			return "", nil, fmt.Errorf("no response for %s %s", status, r.Media)
		}
		args := []string{literal(r.Status), literal(r.Media), literal(r.Kind)}
		typ := ""
		if r.Kind == "json" || r.Kind == "headers" || r.Kind == "error" || r.Kind == "stream" {
			ref := content.Type
			ref.Nullable = false
			typ = m.ref(ref, r.Model, false)
			args = append(args, "model="+typ)
		}
		if r.Wrapper != "" {
			typ = m.symbol(r.Wrapper, false)
			args = append(args, "wrapper="+typ)
		}
		switch r.Kind {
		case "stream":
			args = append(args, "required="+pyLiteral(r.Required), "sentinel="+literal(cmp.Or(content.Sentinel, r.Sentinel)))
			stream := "EventStream"
			if async {
				stream += "Async"
			}
			typ = "eventstreaming." + stream + "[" + typ + "]"
		case "text":
			typ = "str"
		case "empty":
			empty = true
		}
		if r.Kind != "error" && result == "" {
			result = typ
		}
		replies = append(replies, "_bartolo.Reply("+strings.Join(args, ", ")+")")
	}
	if p.Response != "" {
		result = m.symbol(p.Response, false)
	}
	if result != "" {
		if empty {
			result = "Optional[" + result + "]"
		}
		result = " -> " + result
	}
	return result, replies, nil
}

func (g *symbols) pythonMethod(b *source, method method, async bool) error {
	op := g.Ops[method.key()]
	p := method.Py
	m := &pyFile{symbols: g, service: true}
	prefix, suffix, callPrefix := "", "", ""
	if async {
		prefix, suffix, callPrefix = "async ", "_async", "await "
	}
	ret, replies, err := m.returns(p, op, async)
	if err != nil {
		return err
	}
	b.line("")
	if op.Deprecated {
		b.line("    @_deprecated(%s)", literal(deprecationWarning))
	}
	b.line("    %sdef %s%s(", prefix, method.Name, suffix)
	b.line("        self, *,")
	for _, arg := range method.Arguments {
		kw, err := m.keyword(op, p, arg)
		if err != nil {
			return err
		}
		b.line("        %s,", kw)
	}
	b.line("        retries: OptionalNullable[RetryConfig] = UNSET,")
	b.line("        server_url: Optional[str] = None,")
	if p.Override != "" {
		b.line("        accept_header_override: Optional[%s] = None,", p.Override)
	}
	b.line("        timeout_ms: Optional[int] = None,")
	b.line("        http_headers: Optional[Mapping[str, str]] = None,")
	b.line("    )%s:", ret)
	b.line("        %s", literal(cmp.Or(op.Summary, op.ID)))
	bodyKey := ""
	request := "None"
	if d := g.names[p.Request]; d != nil {
		if len(method.Arguments) == 1 && len(p.Paths[method.Arguments[0]]) == 0 {
			request = m.ref(op.Body.Contents[0].Type, d.id(), false)
			if !op.Body.Required {
				request = "Optional[" + request + "]"
			}
			request = "_bartolo.validate(" + request + ", " + method.Arguments[0] + ")"
		} else {
			request = "_models." + p.Request
			if len(op.Params) > 0 && op.Body != nil {
				bodyKey = cmp.Or(d.Fields["requestBody"].Name, "request_body")
			}
			b.line("        _value = %s.model_validate({", request)
			var body []string
			for _, arg := range method.Arguments {
				path := p.Paths[arg]
				switch len(path) {
				case 1:
					b.line("            %s: %s,", literal(path[0]), arg)
				case 2:
					if path[0] != bodyKey {
						return fmt.Errorf("unmatched request body %s", path[0])
					}
					body = append(body, literal(path[1])+": "+arg)
				default:
					return fmt.Errorf("unsupported argument path for %s", arg)
				}
			}
			if len(body) > 0 {
				b.line("            %s: {\n                %s\n            },", literal(bodyKey), strings.Join(body, ",\n                "))
			}
			b.line("        })")
			request = "_value"
		}
	}
	// Empty operations historically have no return annotation. Discard the
	// dispatch result so type checkers infer None for both sync and async.
	if ret != "" {
		callPrefix = "return " + callPrefix
	}
	b.line("        %s_bartolo.call%s(", callPrefix, suffix)
	b.line("            self, _op_%s, %s,", method.Name, request)
	b.line("            [\n                %s,\n            ],", strings.Join(replies, ",\n                "))
	if p.Override != "" {
		b.line("            accept=accept_header_override,")
	}
	b.line("            server_url=server_url, timeout_ms=timeout_ms, http_headers=http_headers,")
	b.line("            retries=retries, body_key=%s,", literal(bodyKey))
	b.line("        )")
	return nil
}
