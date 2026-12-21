package sdkclient

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

//go:embed runtime/client.py
var pyRuntime string

//go:embed runtime/unions.py
var pyUnions string

func (g *generator) python() map[string][]byte {
	pkg := "src/" + g.Package + "/"
	files := map[string][]byte{
		"pyproject.toml": []byte(fmt.Sprintf(`[build-system]
requires = ["setuptools>=68"]
build-backend = "setuptools.build_meta"

[project]
name = %s
version = %s
requires-python = ">=3.10"
dependencies = ["httpx>=0.27,<1", "pydantic>=2.11,<3", "typing-extensions>=4.12"]

[tool.setuptools.packages.find]
where = ["src"]

[tool.setuptools.package-data]
"*" = ["py.typed"]
`, literal(g.Distribution), literal(g.Version))),
		pkg + "py.typed": {},
		pkg + "__init__.py": []byte(PyHeader + fmt.Sprintf(`from . import models
from .client import %s
from ._runtime import APIError, RequestOptions

__all__ = ["models", "%s", "APIError", "RequestOptions"]
__version__ = %s
`, g.ClientName, g.ClientName, literal(g.Version))),
		pkg + "_runtime.py": []byte(PyHeader + pyRuntime),
	}
	var models, client source
	models.WriteString(PyHeader + `from typing import TYPE_CHECKING, Annotated, Any, Literal, Optional, Union
from typing_extensions import NotRequired, TypeAliasType, TypedDict
from pydantic import BaseModel, BeforeValidator, ConfigDict, Field


def _present(value: Any) -> Any:
    # Missing optional fields use the default. An explicit JSON null must
    # still satisfy the OpenAPI nullable flag.
    if value is None:
        raise ValueError("Field may be omitted but cannot be null")
    return value


class _Model(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="allow", defer_build=True, protected_namespaces=(), regex_engine="python-re")
`)
	client.WriteString(PyHeader + `from __future__ import annotations

import json
from typing import Annotated, Any, AsyncIterator, Callable, Iterator, Mapping, Optional, Union

import httpx
from pydantic import Field
from typing_extensions import deprecated as _deprecated

from . import models
from ._runtime import RequestOptions, Runtime, UNSET
`)
	var exports []string
	if slices.ContainsFunc(g.model.Types, func(t *sdkmodel.Type) bool { return discriminatorFields(t) != nil }) {
		models.line("\n\n%s", pyUnions)
		exports = append(exports, "UnknownVariant")
	}
	for _, t := range g.model.Types {
		g.pyDeclaration(&models, t)
		exports = append(exports, g.types[t])
		if t.Kind == sdkmodel.KindObject {
			exports = append(exports, g.dicts[t])
		}
	}
	models.line("\n__all__ = [%s]", strings.Join(quoted(exports), ", "))
	for _, s := range g.services {
		g.pyService(&client, s)
	}
	files[pkg+"models.py"] = []byte(models.String())
	files[pkg+"client.py"] = []byte(client.String())
	return files
}

func quoted(items []string) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = literal(item)
	}
	return out
}

func (g *generator) pyRef(r sdkmodel.Ref, prefix string, input bool) string {
	name := "Any"
	if t := r.Type; t != nil {
		switch {
		case t.Declared():
			name = prefix + g.types[t]
			if input && t.Kind == sdkmodel.KindObject {
				name = "Union[" + name + ", " + prefix + g.dicts[t] + "]"
			}
		case t.Kind == sdkmodel.KindArray:
			name = "list[" + g.pyRef(t.Elem, prefix, input) + "]"
		case t.Kind == sdkmodel.KindMap:
			name = "dict[str, " + g.pyRef(t.Elem, prefix, input) + "]"
		case t.Kind == sdkmodel.KindString && t.Format == "binary":
			name = "bytes"
		case t.Kind == sdkmodel.KindString:
			name = "str"
		case t.Kind == sdkmodel.KindInteger:
			name = "int"
		case t.Kind == sdkmodel.KindNumber:
			name = "float"
		case t.Kind == sdkmodel.KindBoolean:
			name = "bool"
		}
	}
	if !input && r.Type != nil && !r.Type.Declared() {
		if checks := PydanticChecks(r.Type); len(checks) != 0 {
			name = "Annotated[" + name + ", Field(" + strings.Join(checks, ", ") + ")]"
		}
	}
	if r.Nullable {
		name = "Optional[" + name + "]"
	}
	return name
}

func pyUnion(types []string) string {
	types = slices.Compact(types)
	if len(types) == 0 {
		return "Any"
	}
	if len(types) == 1 {
		return types[0]
	}
	return "Union[" + strings.Join(types, ", ") + "]"
}

// Quoted references allow recursive types and schema-order independent
// imports. Keep NotRequired outside the quote for runtime TypedDict users.
func (g *generator) pyDeclaration(b *source, t *sdkmodel.Type) {
	name := g.types[t]
	switch t.Kind {
	case sdkmodel.KindObject:
		b.line("\n\nclass %s(_Model):", name)
		switch {
		case t.Closed:
			b.line(`    model_config = ConfigDict(extra="forbid")`)
		case t.Additional != nil:
			b.line("    if not TYPE_CHECKING:")
			b.line("        __pydantic_extra__: %s = Field(init=False)", literal("dict[str, "+g.pyRef(*t.Additional, "", false)+"]"))
		case len(t.Fields) == 0:
			b.line("    pass")
		}
		for _, f := range t.Fields {
			typ := g.pyRef(f.Type, "", false)
			def := ""
			if !f.Required || f.ReadOnly {
				def = "default=None, "
				if !f.Type.Nullable && typ != "Any" {
					typ = "Annotated[Optional[" + typ + "], BeforeValidator(_present)]"
				}
			}
			b.line("    %s: %s = Field(%salias=%s)", g.fields[f], literal(typ), def, literal(f.Name))
		}
		b.line("\n\nclass %s(TypedDict):", g.dicts[t])
		count := 0
		for _, f := range t.Fields {
			if f.ReadOnly {
				continue
			}
			typ := literal(g.pyRef(f.Type, "", true))
			if !f.Required {
				typ = "NotRequired[" + typ + "]"
			}
			b.line("    %s: %s", g.fields[f], typ)
			count++
		}
		if count == 0 {
			b.line("    pass")
		}
	case sdkmodel.KindEnum:
		var values []string
		for _, v := range t.Values {
			value := literal(v)
			switch value {
			case "true":
				value = "True"
			case "false":
				value = "False"
			case "null":
				value = "None"
			}
			values = append(values, value)
		}
		if len(values) > 0 {
			b.line("\n\n%s = Literal[%s]", name, strings.Join(values, ", "))
		} else {
			b.line("\n\n%s = Any", name)
		}
	case sdkmodel.KindUnion, sdkmodel.KindArray, sdkmodel.KindMap:
		var choices []string
		if t.Kind == sdkmodel.KindUnion {
			for _, v := range t.Variants {
				choices = append(choices, g.pyRef(v.Type, "", false))
			}
		} else {
			wrapper := "list["
			if t.Kind == sdkmodel.KindMap {
				wrapper = "dict[str, "
			}
			choices = append(choices, wrapper+g.pyRef(t.Elem, "", false)+"]")
		}
		expression := pyUnion(choices)
		if fields := discriminatorFields(t); fields != nil {
			tags := map[string]string{}
			patterns := [][2]string{}
			var aliases []string
			for i, field := range fields {
				member := g.types[t.Variants[i].Type.Type]
				choices[i] = fmt.Sprintf("Annotated[%s, _Tag(%s)]", choices[i], literal(member))
				for _, tag := range t.Variants[i].Tags {
					tags[tag] = member
				}
				if pattern := t.Variants[i].TagPattern; pattern != "" {
					patterns = append(patterns, [2]string{pattern, member})
				}
				if alias := g.fields[field]; !slices.Contains(aliases, alias) {
					aliases = append(aliases, alias)
				}
			}
			choices = append(choices, `Annotated[UnknownVariant, _Tag("_unknown")]`)
			expression = fmt.Sprintf("Annotated[%s, _tagged(%s, %s, %s, %s)]", pyUnion(choices), literal(t.Discriminator.Property), literal(aliases), literal(tags), literal(patterns))
		}
		b.line("\n\n%s = TypeAliasType(%s, %s)", name, literal(name), literal(expression))
	}
}

func (g *generator) pyService(b *source, s *service) {
	for _, m := range s.methods {
		b.line("\n_%s_%s = json.loads(%s)", s.class, m.name, literal(literal(g.wire(m))))
	}
	b.line("\n\nclass %s:", s.class)
	if s.path == "" {
		b.line(`    def __init__(
        self,
        *,
        api_key: str | Callable[[], str] | None = None,
        server_url: str = %s,
        user_agent: str = %s,
        credentials: Mapping[str, str] | None = None,
        headers: Mapping[str, str] | None = None,
        timeout_ms: int | None = None,
        retries: int = %d,
        client: httpx.Client | None = None,
        async_client: httpx.AsyncClient | None = None,
    ) -> None:
        self._runtime = Runtime(api_key, server_url, user_agent, credentials, headers,
                                timeout_ms, %d, retries, client, async_client)`, literal(g.server()), literal(g.UserAgent), g.Retries, g.TimeoutMS)
	} else {
		b.line("    def __init__(self, runtime: Runtime) -> None:\n        self._runtime = runtime")
	}
	for _, child := range s.children {
		b.line("        self.%s = %s(self._runtime)", child.name, child.class)
	}
	if s.path == "" {
		b.line(`
    def close(self) -> None:
        self._runtime.close()

    async def aclose(self) -> None:
        await self._runtime.aclose()

    def __enter__(self) -> %s:
        return self

    def __exit__(self, *args: Any) -> None:
        self.close()

    async def __aenter__(self) -> %s:
        return self

    async def __aexit__(self, *args: Any) -> None:
        await self.aclose()`, s.class, s.class)
	}
	for _, m := range s.methods {
		g.pyMethod(b, s, m, false)
		g.pyMethod(b, s, m, true)
	}
}

func (g *generator) pyMethod(b *source, s *service, m *method, async bool) {
	prefix, suffix, await, iterator := "", "", "", "Iterator"
	if async {
		prefix, suffix, await, iterator = "async ", "_async", "await ", "AsyncIterator"
	}
	b.line("")
	if m.op.Deprecated {
		b.line("    @_deprecated(%s)", literal(m.op.ID+" is deprecated by the API."))
	}
	b.line("    %sdef %s%s(\n        self, *,", prefix, m.name, suffix)
	var args, returns, types []string
	arg := func(name, input, wire string, required bool) {
		def := ""
		if !required {
			def = " = UNSET"
		}
		b.line("        %s: %s%s,", name, input, def)
		args = append(args, fmt.Sprintf("%s: (%s, %s)", literal(name), name, wire))
	}
	for _, v := range m.params {
		arg(v.name, g.pyRef(v.p.Type, "models.", true), g.pyRef(v.p.Type, "models.", false), v.p.Required)
	}
	if c := m.body; c != nil {
		arg(m.bodyName, g.pyContent(c, true), g.pyContent(c, false), m.op.Body.Required)
	}
	for _, status := range slices.Sorted(maps.Keys(m.results)) {
		c := m.results[status]
		typ := g.pyContent(c, false)
		types = append(types, literal(status)+": "+typ)
		if streaming(c) {
			typ = iterator + "[" + typ + "]"
		}
		returns = append(returns, typ)
	}
	if len(returns) == 0 {
		returns = []string{"None"}
	}
	b.line("        options: RequestOptions | None = None,\n    ) -> %s:", pyUnion(returns))
	b.line("        %s", literal(summary(m.op)))
	b.line("        return %sself._runtime.call%s(", await, suffix)
	b.line("            _%s_%s, {%s},\n            {%s}, options,\n        )", s.class, m.name, strings.Join(args, ", "), strings.Join(types, ", "))
	if m.page != nil {
		g.pyPagination(b, m, prefix, suffix, await, iterator, pyUnion(returns))
	}
}

func (g *generator) pyContent(c *sdkmodel.Content, input bool) string {
	if c == nil {
		return "None"
	}
	switch c.Encoding {
	case sdkmodel.EncodingBinary, sdkmodel.EncodingOther:
		return "bytes"
	case sdkmodel.EncodingText:
		return "str"
	}
	return g.pyRef(c.Type, "models.", input)
}
