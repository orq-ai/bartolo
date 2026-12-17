import json

from ..types import BaseModel, Unset
from .metadata import FormMetadata, MultipartFormMetadata, parameters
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

def serialize_multipart_form(media_type: str, request):
    if not isinstance(request, BaseModel):
        raise TypeError("Multipart requests require a Pydantic model")
    data: dict = {}
    files: list = []
    for key, item, meta in parameters(request, None, MultipartFormMetadata):
        if meta.file:
            for file in item if isinstance(item, list) else [item]:
                part = (file.file_name, file.content)
                content_type = getattr(file, "content_type", None)
                name = key + "[]" if isinstance(item, list) else key
                files.append((name, (*part, content_type) if content_type else part))
        elif meta.json:
            files.append((key, (None, json.dumps(to_wire(item), separators=(",", ":")), "application/json")))
        elif isinstance(item, list):
            data[key + "[]"] = [scalar(to_wire(v)) for v in item if v is not None and not isinstance(v, Unset)]
        else:
            data[key] = scalar(to_wire(item))
    return media_type, data, files


def serialize_form_data(data):
    if isinstance(data, dict):
        return {k: [scalar(to_wire(v))] for k, v in data.items() if v is not None and not isinstance(v, Unset)}
    if not isinstance(data, BaseModel):
        raise TypeError("Form requests require a dictionary or a Pydantic model")
    result: dict[str, list[str]] = {}
    for key, value, meta in parameters(data, None, FormMetadata):
        item = to_wire(value)
        if meta.json:
            result[key] = [json.dumps(item, separators=(",", ":"))]
        elif meta.style != "form":
            raise ValueError(f"Unsupported form style for {key}")
        elif isinstance(item, dict):
            if meta.explode:
                result.update({k: [scalar(v)] for k, v in item.items()})
            else:
                result[key] = [",".join(k + "," + scalar(v) for k, v in item.items())]
        elif isinstance(item, list):
            items = list(map(scalar, item))
            result[key] = items if meta.explode else [",".join(items)]
        else:
            result[key] = [scalar(item)]
    return result
