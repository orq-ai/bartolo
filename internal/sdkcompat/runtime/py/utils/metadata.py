from dataclasses import dataclass
from typing import Any

from ..types import Unset


@dataclass
class SecurityMetadata:
    option: bool = False
    scheme: bool = False
    scheme_type: str | None = None
    sub_type: str | None = None
    field_name: str | None = None
    composite: bool = False

    def get_field_name(self, default):
        return self.field_name or default


@dataclass
class ParamMetadata:
    serialization: str | None = None
    style: str = "simple"
    explode: bool = False


class PathParamMetadata(ParamMetadata):
    pass


@dataclass
class QueryParamMetadata(ParamMetadata):
    style: str = "form"
    explode: bool = True


class HeaderMetadata(ParamMetadata):
    pass


@dataclass
class RequestMetadata:
    media_type: str = "application/octet-stream"


@dataclass
class MultipartFormMetadata:
    file: bool = False
    content: bool = False
    json: bool = False


@dataclass
class FormMetadata:
    json: bool = False
    style: str = "form"
    explode: bool = True


@dataclass
class FieldMetadata:
    security: SecurityMetadata | None = None
    path: PathParamMetadata | None = None
    query: QueryParamMetadata | None = None
    header: HeaderMetadata | None = None
    request: RequestMetadata | None = None
    form: FormMetadata | None = None
    multipart: MultipartFormMetadata | None = None

    def __post_init__(self):
        for name, kind in (
            ("path", PathParamMetadata),
            ("query", QueryParamMetadata),
            ("header", HeaderMetadata),
            ("request", RequestMetadata),
            ("form", FormMetadata),
            ("multipart", MultipartFormMetadata),
        ):
            if getattr(self, name) is True:
                setattr(self, name, kind())


def find_field_metadata(field_info, metadata_type):
    for group in field_info.metadata:
        if isinstance(group, FieldMetadata):
            for value in vars(group).values():
                if isinstance(value, metadata_type):
                    return value
    return None


def find_metadata(field_info, metadata_type):
    return next((item for item in field_info.metadata if isinstance(item, metadata_type)), None)


def parameters(model, gbls, kind, allow_empty=None):
    """Yield the explicitly annotated parameters with local values taking precedence."""
    if gbls is not None and not hasattr(type(gbls), "model_fields"):
        raise TypeError("globals must be a pydantic model")
    seen = set()
    for owner in (model, gbls):
        for name, field in getattr(type(owner), "model_fields", {}).items():
            meta = find_field_metadata(field, kind)
            key = field.serialization_alias or name
            value: Any = getattr(owner, name, None)
            if value is None and allow_empty and key in allow_empty:
                value = ""
            if meta is not None and key not in seen and value is not None and not isinstance(value, Unset):
                seen.add(key)
                yield key, value, meta
