import json

from .forms import multipart
from .serializers import to_wire


def request_body(op, request, body_key):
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
