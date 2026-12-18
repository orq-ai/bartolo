package sdkcompat

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

type pyFile struct {
	service bool
	*symbols
	file    string
	imports map[string]map[string]bool
	source
}

func (g *symbols) pythonModels(files map[string][]byte, c *Contract) error {
	modules := map[string]*pyFile{}
	index := map[string]string{}
	prefix := "src/" + c.Package + "/models/"
	for _, d := range g.models {
		index[d.Name] = d.File
		if d.Typed {
			index[d.Name+"TypedDict"] = d.File
		}
		if d.Role == "runtime" {
			continue
		}
		m := modules[d.File]
		if m == nil {
			m = &pyFile{symbols: g, file: d.File, imports: map[string]map[string]bool{}}
			modules[d.File] = m
		}
		if err := m.declare(d); err != nil {
			return fmt.Errorf("model %s: %w", d.Name, err)
		}
	}
	for name, m := range modules {
		var b source
		b.WriteString(sdkclient.PyHeader)
		b.line("from __future__ import annotations")
		pyImports(&b, `import io
from datetime import datetime
from typing import TYPE_CHECKING, Any, Dict, IO, List, Literal, Optional, Union

import httpx
import pydantic
from pydantic import Discriminator, Tag
from typing_extensions import Annotated, NotRequired, TypeAliasType, TypedDict

from ..types import BaseModel, Nullable, OptionalNullable, UNSET, serialize_with_info
from ..utils import get_discriminator
from ..utils import eventstreaming, metadata as _meta`, m.String())
		for _, file := range slices.Sorted(maps.Keys(m.imports)) {
			b.line("from .%s import %s", file, strings.Join(slices.Sorted(maps.Keys(m.imports[file])), ", "))
		}
		b.WriteString(m.String())
		files[prefix+name+".py"] = []byte(b.String())
	}
	var b source
	b.WriteString(sdkclient.PyHeader)
	b.line("from importlib import import_module\nfrom typing import TYPE_CHECKING\n\n_modules = {")
	for _, name := range slices.Sorted(maps.Keys(index)) {
		b.line("    %s: %s,", literal(name), literal(index[name]))
	}
	b.line(`}
__all__ = [`)
	for _, name := range slices.Sorted(maps.Keys(index)) {
		b.line("    %s,", literal(name))
	}
	b.line(`]

def __getattr__(name: str):
    if name not in _modules:
        raise AttributeError(name)
    cls = getattr(import_module("." + _modules[name], __name__), name)
    globals()[name] = cls
    return cls

def __dir__():
    return __all__

if TYPE_CHECKING:`)
	for _, name := range slices.Sorted(maps.Keys(index)) {
		b.line("    from .%s import %s", index[name], name)
	}
	files[prefix+"__init__.py"] = []byte(b.String())
	return nil
}

func (m *pyFile) symbol(id string, typed bool) string {
	d := m.names[id]
	if d == nil {
		return "Any"
	}
	name := id
	if typed && d.Typed {
		name += "TypedDict"
	}
	if m.service {
		return "_models." + name
	}
	if d.File != m.file {
		if m.imports[d.File] == nil {
			m.imports[d.File] = map[string]bool{}
		}
		m.imports[d.File][name] = true
	}
	return name
}

func pyLiteral(v any) string {
	switch v {
	case true:
		return "True"
	case false:
		return "False"
	case nil:
		return "None"
	}
	return literal(v)
}

func pyValues(values []any) string {
	var items []string
	for _, v := range values {
		items = append(items, pyLiteral(v))
	}
	return "Literal[" + strings.Join(items, ", ") + "]"
}

func (m *pyFile) ref(r sdkmodel.Ref, id string, typed bool) string {
	t := r.Type
	var value string
	switch {
	case t.Kind == sdkmodel.KindArray:
		value = "List[" + m.ref(t.Elem, id, typed) + "]"
	case t.Kind == sdkmodel.KindMap:
		value = "Dict[str, " + m.ref(t.Elem, id, typed) + "]"
	case id != "" && (t.Declared() || t.Format == "binary"):
		value = m.symbol(id, typed)
	case t.Kind == sdkmodel.KindString:
		value = "str"
		if t.Format == "date-time" {
			value = "datetime"
		}
	case t.Kind == sdkmodel.KindInteger:
		value = "int"
	case t.Kind == sdkmodel.KindNumber:
		value = "float"
	case t.Kind == sdkmodel.KindBoolean:
		value = "bool"
	case t.Kind == sdkmodel.KindEnum:
		value = pyValues(t.Values)
	case t.Kind == sdkmodel.KindObject || t.Kind == sdkmodel.KindUnion:
		if d := m.resolve(t, false); d != nil {
			value = m.symbol(d.id(), typed)
		} else if t.Kind == sdkmodel.KindUnion {
			var parts []string
			for _, v := range t.Variants {
				x := m.ref(v.Type, "", typed)
				if !slices.Contains(parts, x) {
					parts = append(parts, x)
				}
			}
			value = pyUnion(parts)
		} else {
			value = "Dict[str, Any]"
		}
	default:
		value = "Any"
	}
	if m.strict && !typed && !m.service && t.Format != "date-time" && t.Format != "binary" {
		if checks := sdkclient.PydanticChecks(t); len(checks) != 0 {
			value = "Annotated[" + value + ", pydantic.Field(" + strings.Join(checks, ", ") + ")]"
		}
	}
	if r.Nullable {
		value = "Nullable[" + value + "]"
	}
	return value
}

func pyUnion(parts []string) string {
	if len(parts) == 1 {
		return parts[0]
	}
	return "Union[" + strings.Join(parts, ", ") + "]"
}

func (m *pyFile) union(d *projection, t *sdkmodel.Type, typed bool) error {
	var parts []string
	tagged := d.Tagged && !typed
	disc := ""
	if t.Discriminator != nil {
		disc = t.Discriminator.Property
	}
	if typed && len(d.DictOrder) > 0 {
		for _, id := range d.DictOrder {
			parts = append(parts, m.symbol(id, true))
		}
		name := m.symbol(d.Name, true)
		m.line("%s = TypeAliasType(%s, %s)", name, literal(name), pyUnion(parts))
		return nil
	}
	for _, a := range d.Cases {
		if a.Index < 0 || a.Index >= len(t.Variants) {
			return fmt.Errorf("unknown variant %d", a.Index)
		}
		v := t.Variants[a.Index]
		part := m.ref(v.Type, a.Ref, typed)
		if tagged {
			if len(v.Tags) == 0 || disc == "" {
				return fmt.Errorf("missing discriminator for %s", a.Ref)
			}
			part = "Annotated[" + part + ", Tag(" + literal(v.Tags[0]) + ")]"
		}
		parts = append(parts, part)
	}
	name := m.symbol(d.Name, typed)
	if tagged {
		m.line("%s = Annotated[%s, Discriminator(lambda m: get_discriminator(m, %s, %s))]", name, pyUnion(parts), literal(disc), literal(pyName(disc)))
	} else {
		m.line("%s = TypeAliasType(%s, %s)", name, literal(name), pyUnion(parts))
	}
	return nil
}

func pyName(key string) string {
	words := sdkclient.Words(key)
	name := strings.Join(words, "_")
	if name == "" || name[0] >= '0' && name[0] <= '9' {
		name = "field_" + name
	}
	switch name {
	case "and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del", "elif", "else", "except", "finally", "for", "from", "global", "if", "import", "in", "is", "lambda", "nonlocal", "not", "or", "pass", "raise", "return", "try", "while", "with", "yield":
		return name + "_"
	}
	return name
}

func pyDefault(f *sdkmodel.Field, constant bool) string {
	if constant {
		return pyLiteral(f.Type.Type.Values[0])
	}
	if primitiveDefault(f) {
		origin := f.Type.Type.Origin
		if !componentSchema(origin) {
			v := pyLiteral(f.Default)
			if f.Type.Type.Kind == sdkmodel.KindNumber && !strings.ContainsAny(v, ".eE") {
				v += ".0"
			}
			return v
		}
	}
	if f.Required {
		return ""
	}
	if f.Type.Nullable {
		return "UNSET"
	}
	return "None"
}

// Preserve request introspection for hooks and helpers. Locations and
// encodings are properties of the current operation, independent of names.
func (m *pyFile) metadata(d *projection, f *sdkmodel.Field) string {
	switch {
	case strings.HasPrefix(d.Origin, "security:"):
		return `security=_meta.SecurityMetadata(scheme=True, scheme_type="http", sub_type="bearer", field_name="Authorization")`
	case strings.HasPrefix(d.Origin, "req:"):
		op := m.Ops[strings.TrimPrefix(d.Origin, "req:")]
		for _, p := range op.Params {
			if p.Name != f.Name {
				continue
			}
			return fmt.Sprintf("%s=_meta.%sParamMetadata(style=%s, explode=%s)", p.In, strings.ToUpper(p.In[:1])+p.In[1:], literal(p.Style), pyLiteral(p.Explode))
		}
		if op.Body != nil && len(op.Body.Contents) > 0 {
			return "request=_meta.RequestMetadata(media_type=" + literal(op.Body.Contents[0].MediaType) + ")"
		}
	case m.multipart[m.Keys[d.Origin]]:
		switch {
		case f.Type.Type.Format == "binary":
			return "multipart=_meta.MultipartFormMetadata(file=True)"
		case jsonPart(f.Type):
			return "multipart=_meta.MultipartFormMetadata(json=True)"
		default:
			return "multipart=_meta.MultipartFormMetadata()"
		}
	}
	return ""
}

func (m *pyFile) field(d *projection, f *sdkmodel.Field, typed bool) {
	l := d.Fields[f.Name]
	name := pyFieldName(d, f)
	t := f.Type.Type
	constant := t.Kind == sdkmodel.KindEnum && l.Ref == "" && len(t.Values) == 1
	typ := m.ref(sdkmodel.Ref{Type: t}, l.Ref, typed)
	optional := !f.Required || f.Default != nil
	if typed {
		if constant {
			name = pyName(f.Name)
		}
		if f.Type.Nullable {
			typ = "Nullable[" + typ + "]"
		}
		if optional && !constant {
			typ = "NotRequired[" + typ + "]"
		}
		m.line("    %s: %s", name, typ)
		return
	}
	switch {
	case optional && f.Type.Nullable:
		typ = "OptionalNullable[" + typ + "]"
	case f.Type.Nullable:
		typ = "Nullable[" + typ + "]"
	case optional:
		typ = "Optional[" + typ + "]"
	}
	var metadata []string
	if info := m.metadata(d, f); info != "" {
		metadata = append(metadata, "_meta.FieldMetadata("+info+")")
	}
	if l.Alias != "" {
		metadata = append(metadata, "pydantic.Field(alias="+literal(l.Alias)+")")
	}
	if len(metadata) > 0 {
		typ = "Annotated[" + typ + ", " + strings.Join(metadata, ", ") + "]"
	}
	def := pyDefault(f, constant)
	if def != "" {
		def = " = " + def
	}
	m.line("    %s: %s%s", name, typ, def)
}

func (m *pyFile) object(d *projection, t *sdkmodel.Type, typed bool) {
	name := m.symbol(d.Name, typed)
	base := "BaseModel"
	if typed {
		base = "TypedDict"
	}
	m.line("class %s(%s):", name, base)
	start := m.Len()
	switch d.Role {
	case "headers":
		m.line("    headers: Dict[str, List[str]]\n    result: %s", m.symbol(d.Target, typed))
	case "file":
		if typed {
			m.line("    file_name: str\n    content: Union[bytes, IO[bytes], io.IOBase]\n    content_type: NotRequired[str]")
		} else {
			m.line(`    file_name: Annotated[str, _meta.FieldMetadata(multipart=_meta.MultipartFormMetadata()), pydantic.Field(alias="fileName")]
    content: Annotated[Union[bytes, IO[bytes], io.IOBase], _meta.FieldMetadata(multipart=_meta.MultipartFormMetadata(content=True)), pydantic.Field(alias="")]
    content_type: Annotated[Optional[str], _meta.FieldMetadata(multipart=_meta.MultipartFormMetadata()), pydantic.Field(alias="Content-Type")] = None`)
		}
	default:
		if m.strict && t.Closed && !typed {
			m.line(`    model_config = pydantic.ConfigDict(extra="forbid")`)
		}
		if t.Additional != nil && !typed {
			m.line(`    model_config = pydantic.ConfigDict(extra="allow")`)
			// Pydantic needs a concrete dict annotation for validation.
			// Its base class also allows None for models without extras.
			typ := m.ref(*t.Additional, "", false)
			m.line(`    if not TYPE_CHECKING:
        __pydantic_extra__: Dict[str, %s] = pydantic.Field(init=False)

    @property
    def additional_properties(self) -> Dict[str, %s]:
        return self.__pydantic_extra__ if self.__pydantic_extra__ is not None else {}

    @additional_properties.setter
    def additional_properties(self, value: Dict[str, %s]) -> None:
        self.__pydantic_extra__ = value
`, typ, typ, typ)
		}
		for _, required := range []bool{true, false} {
			for _, f := range t.Fields {
				if f.Required == required && !omit(d, f) {
					m.field(d, f, typed)
				}
			}
		}
	}
	if !typed {
		m.serializer(d, t)
	}
	if m.Len() == start {
		m.line("    pass")
	}
}

// A field the caller omitted is distinct from a field explicitly set to
// null. The published models implement this even for direct model_dump calls.
func (m *pyFile) serializer(d *projection, t *sdkmodel.Type) {
	needs := d.Role == "file"
	optional := []string{}
	if d.Role == "" {
		for _, other := range m.byOrigin[d.Origin] {
			if other.Role == "error" && other.Target == d.id() {
				return
			}
		}
		for _, f := range t.Fields {
			if omit(d, f) {
				continue
			}
			_, literalType := f.Type.Type.Literal()
			constant := literalType && d.Fields[f.Name].Ref == ""
			if f.Type.Nullable || !f.Required && !constant {
				needs = true
			}
			isBody := f.Name == "requestBody" && strings.HasPrefix(d.Origin, "req:")
			if (!f.Required || f.Default != nil) && !f.Type.Nullable && !isBody && !strings.HasPrefix(d.Origin, "security:") {
				optional = append(optional, pyFieldName(d, f))
			}
		}
	}
	if needs {
		m.line(`
    def serialize_model(self, handler):
        return self._serialize_fields(handler, %s)

    @pydantic.model_serializer(mode="wrap")
    def _serialize_model_with_info(self, handler, info):
        return serialize_with_info(self.serialize_model, handler, info)`, literal(optional))
	}
}

func (m *pyFile) declare(d *projection) error {
	t := m.Keys[d.Origin]
	for _, typed := range []bool{true, false} {
		if typed && !d.Typed {
			continue
		}
		m.line("\n")
		name := m.symbol(d.id(), typed)
		switch d.Role {
		case "file", "headers":
			m.object(d, t, typed)
		case "alias":
			m.line("%s = %s", name, m.symbol(d.Target, typed))
		case "error":
			m.line("class %s(%s):", name, m.symbol(m.baseError, false))
			m.line("    data: %s", m.symbol(d.Target, false))
			m.line(`
    def __init__(self, data, raw_response, body=None):
        detail = getattr(data, "error", data)
        super().__init__(getattr(detail, "message", "") or body or raw_response.text, raw_response, body)
        self.data = data`)
		case "media":
			var parts []string
			for _, v := range d.Cases {
				switch v.Tag {
				case "ReadableStream":
					parts = append(parts, "httpx.Response")
				case "EventStream":
					item := m.symbol(v.Ref, typed)
					parts = append(parts, "eventstreaming.EventStream["+item+"]", "eventstreaming.EventStreamAsync["+item+"]")
				default:
					parts = append(parts, m.symbol(v.Ref, typed))
				}
			}
			m.line("%s = TypeAliasType(%s, %s)", name, literal(name), pyUnion(parts))
		default:
			switch t.Kind {
			case sdkmodel.KindObject:
				m.object(d, t, typed)
			case sdkmodel.KindEnum:
				m.line("%s = %s", name, pyValues(t.Values))
			case sdkmodel.KindUnion:
				if err := m.union(d, t, typed); err != nil {
					return err
				}
			default:
				return fmt.Errorf("unsupported kind %s", t.Kind)
			}
		}
	}
	return nil
}
