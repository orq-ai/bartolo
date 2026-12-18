from datetime import date
from decimal import Decimal
from enum import Enum
from types import UnionType
from typing import Union, get_args, get_origin

import pydantic

from ..types import Nullable, OptionalNullable, Unset
from .unmarshal_json_response import adapter

# Keep the existing Pydantic context key for user-provided model validators.
ALLOW_UNKNOWN_UNION_VARIANTS = "speakeasy_allow_unknown_union_variants"


def is_union(obj: object) -> bool:
    return obj is Union or obj is UnionType


def is_nullable(field):
    kind = get_origin(field)
    if kind in (Nullable, OptionalNullable):
        return True
    args = get_args(field)
    return is_union(kind) and type(None) in args and any(
        get_origin(arg) in (Nullable, OptionalNullable) for arg in args
    )


def to_wire(value):
    """Apply aliases, preserve explicit nulls, and omit absent optional fields."""
    if isinstance(value, pydantic.BaseModel):
        result = {}
        for name, field in type(value).model_fields.items():
            item = getattr(value, name)
            if isinstance(item, Unset) or (
                item is None and (field.default is None or name not in value.model_fields_set)
            ):
                continue
            result[field.serialization_alias or name] = to_wire(item)
        if value.model_extra:
            result.update({
                key: to_wire(item) for key, item in value.model_extra.items()
                if not isinstance(item, Unset)
            })
        return result
    if isinstance(value, list):
        return [to_wire(item) for item in value]
    if isinstance(value, dict):
        return {key: to_wire(item) for key, item in value.items() if not isinstance(item, Unset)}
    if isinstance(value, date):
        return value.isoformat().replace("+00:00", "Z")
    if isinstance(value, Enum):
        return value.value
    return value


def unmarshal(val, typ, coerce_iterables=True, allow_unknown_union_variants=False):
    context = {ALLOW_UNKNOWN_UNION_VARIANTS: allow_unknown_union_variants}
    parsed = adapter(typ).validate_python(val, context=context)
    if coerce_iterables and hasattr(parsed, "__next__"):
        return list(parsed)
    return parsed


def unmarshal_json(raw, typ):
    return adapter(typ).validate_json(raw)


def get_pydantic_model(data, typ):
    return adapter(typ).validate_python(data)


def marshal_json(val, typ):
    value = get_pydantic_model(val, typ)
    return adapter(typ).dump_json(value, by_alias=True).decode("utf-8")


def validate_const(v):
    def check(value):
        if value is not None and value != v:
            raise ValueError(f"Expected {v!r}")
        return value

    return check


def _number(value, kind):
    if value is None or isinstance(value, kind):
        return value
    if isinstance(value, str):
        return kind(value)
    raise ValueError(f"Expected {kind.__name__} or a numeric string")


def validate_int(b):
    return _number(b, int)


def validate_float(f):
    return _number(f, float)


def validate_decimal(d):
    if d is None:
        return None
    if isinstance(d, (Decimal, str, float, int)):
        return Decimal(str(d))
    raise ValueError("Expected a decimal number")


def _serialize_number(kind, as_str):
    def serialize(value):
        if value is None:
            return None
        if not isinstance(value, kind):
            raise ValueError(f"Expected {kind.__name__}")
        if as_str:
            return str(value)
        return float(value) if kind is Decimal else value

    return serialize


def serialize_decimal(as_str):
    return _serialize_number(Decimal, as_str)


def serialize_int(as_str):
    return _serialize_number(int, as_str)


def serialize_float(as_str):
    return _serialize_number(float, as_str)


def stream_to_bytes(stream) -> bytes:
    return stream.read()


async def stream_to_bytes_async(stream) -> bytes:
    return await stream.aread()


def stream_to_text(stream) -> str:
    stream.read()
    return stream.text


async def stream_to_text_async(stream) -> str:
    await stream.aread()
    return stream.text
