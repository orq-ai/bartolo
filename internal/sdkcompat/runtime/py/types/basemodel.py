from typing import Optional, TypeVar, Union

import pydantic
from typing_extensions import TypeAliasType


class BaseModel(pydantic.BaseModel):
    model_config = pydantic.ConfigDict(
        populate_by_name=True,
        arbitrary_types_allowed=True,
        protected_namespaces=(),
        regex_engine="python-re",
    )

    def _serialize_fields(self, handler, info, optional):
        # Let Pydantic handle nested values and include/exclude filters.
        # Apply the wire aliases even when the caller uses model_dump().
        raw = handler(self)
        fields = type(self).model_fields
        filtered = (
            info.exclude_unset
            or info.exclude_defaults
            or info.include is not None
            or info.exclude is not None
        )
        result = {}
        for name, field in fields.items():
            wire = field.serialization_alias if field.serialization_alias is not None else name
            key = wire if info.by_alias else name
            if key not in raw and (filtered or not info.exclude_none):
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
    def _serialize(self):
        return UNSET_SENTINEL


UNSET = Unset()
UNSET_SENTINEL = "~?~unset~?~sentinel~?~"
T = TypeVar("T")
Nullable = TypeAliasType("Nullable", Union[T, None], type_params=(T,))
OptionalNullable = TypeAliasType("OptionalNullable", Union[Optional[Nullable[T]], Unset], type_params=(T,))
