from datetime import date
from enum import Enum

import pydantic

from ..types import Unset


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
            result.update(to_wire(value.model_extra))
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
