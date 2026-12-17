import json

from ..types import Unset
from .serializers import to_wire


def multipart(model):
    parts = []
    for name, field in type(model).model_fields.items():
        item = getattr(model, name)
        key = field.serialization_alias or name
        if item is None or isinstance(item, Unset):
            continue
        if hasattr(item, "file_name") and hasattr(item, "content"):
            parts.append((key, (item.file_name, item.content, item.content_type)))
            continue
        value = to_wire(item)
        if isinstance(value, list) and all(not isinstance(entry, (dict, list)) for entry in value):
            for entry in value:
                parts.append((key + "[]", (None, scalar(entry))))
        else:
            parts.append((key, (None, scalar(value))))
    return parts


def scalar(value):
    return value if isinstance(value, str) else json.dumps(value, separators=(",", ":"), ensure_ascii=False)
