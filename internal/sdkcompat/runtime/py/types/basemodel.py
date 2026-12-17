from contextvars import ContextVar
from typing import Optional, TypeVar, Union

import pydantic
from typing_extensions import TypeAliasType


class UnrecognizedInt(int):
    """Integer returned for an unknown enum member."""


class UnrecognizedStr(str):
    """Text returned for an unknown enum member."""


_serialization_info = ContextVar("serialization_info", default=None)


def current_exclude_none() -> Optional[bool]:
    return getattr(_serialization_info.get(), "exclude_none", None)


def current_filtered_dump() -> bool:
    info = _serialization_info.get()
    return info is not None and (
        info.exclude_unset or info.exclude_defaults or info.include is not None or info.exclude is not None
    )


def serialize_with_info(serialize, handler, info):
    token = _serialization_info.set(info)
    try:
        return serialize(handler)
    finally:
        _serialization_info.reset(token)


class BaseModel(pydantic.BaseModel):
    model_config = pydantic.ConfigDict(
        populate_by_name=True,
        arbitrary_types_allowed=True,
        protected_namespaces=(),
        regex_engine="python-re",
    )

    def _serialize_fields(self, handler, optional):
        # Let Pydantic handle nested values and include/exclude filters.
        # Apply the wire aliases even when the caller uses model_dump().
        info = _serialization_info.get()
        raw = handler(self)
        fields = type(self).model_fields
        filtered = current_filtered_dump()
        result = {}
        for name, field in fields.items():
            wire = field.serialization_alias if field.serialization_alias is not None else name
            key = wire if info is not None and info.by_alias else name
            if key not in raw and (filtered or not current_exclude_none()):
                continue
            if isinstance(getattr(self, name, None), Unset):
                continue
            item = raw.get(key)
            if item is not None or name not in optional:
                result[wire] = item
        for key in self.model_extra or {}:
            if key in raw:
                result[key] = raw[key]
        return result


class Unset(BaseModel):
    def __bool__(self):
        return False

    @pydantic.model_serializer
    def serialize_model(self):
        return UNSET_SENTINEL


UNSET = Unset()
UNSET_SENTINEL = "~?~unset~?~sentinel~?~"
T = TypeVar("T")
Nullable = TypeAliasType("Nullable", Union[T, None], type_params=(T,))
OptionalNullable = TypeAliasType("OptionalNullable", Union[Optional[Nullable[T]], Unset], type_params=(T,))
