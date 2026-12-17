import json
from dataclasses import dataclass
from typing import Any

from .forms import multipart, serialize_form_data, serialize_multipart_form
from .serializers import get_pydantic_model, marshal_json, to_wire


def prepare_body(op, request, body_key):
    media = op.get("content")
    if not media:
        return {}, {}
    value = getattr(request, body_key, None) if body_key else request
    if value is None and not op.get("required"):
        return {}, {}
    if media == "multipart/form-data":
        return {"files": multipart(value)}, {}
    payload = json.dumps(to_wire(value), ensure_ascii=False, allow_nan=False, separators=(",", ":"))
    return {"content": payload.encode("utf-8")}, {"content-type": media}


@dataclass
class SerializedRequestBody:
    media_type: str | None = None
    content: Any = None
    data: dict | None = None
    files: list | None = None


def serialize_request_body(request_body, nullable, optional, serialization_method, request_body_type):
    if optional and not nullable and request_body is None:
        return None
    if serialization_method == "json":
        return SerializedRequestBody("application/json", marshal_json(request_body, request_body_type))
    if serialization_method not in ("form", "multipart"):
        raise KeyError(serialization_method)
    model = get_pydantic_model(request_body, request_body_type)
    if serialization_method == "multipart":
        media, fields, files = serialize_multipart_form("multipart/form-data", model)
        return SerializedRequestBody(media, data=fields, files=files)
    return SerializedRequestBody("application/x-www-form-urlencoded", data=serialize_form_data(model))
