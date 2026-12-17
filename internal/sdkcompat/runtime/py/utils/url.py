import re
from types import UnionType
from typing import Union, get_args, get_origin
from urllib.parse import quote

from .metadata import PathParamMetadata, parameters


def is_optional(field):
    return get_origin(field) in (Union, UnionType) and type(None) in get_args(field)


def remove_suffix(input_string, suffix):
    return input_string.removesuffix(suffix)


def template_url(url_with_params: str, params: dict) -> str:
    """Substitute already formatted URL variables without expanding nested values."""
    return re.sub(r"\{([^{}]+)\}", lambda m: str(params.get(m[1], m[0])), url_with_params)


def generate_url(server_url, path, path_params, gbls=None):
    values = {k: v for k, v, _ in parameters(path_params, gbls, PathParamMetadata)}
    return server_url.removesuffix("/") + template_url(path, values)


def request_path(path, values):
    encoded = {}
    for key, value in values.items():
        segment = str(value)
        if segment in (".", ".."):
            raise ValueError(f"Invalid path segment for {key}")
        encoded[key] = quote(segment, safe="")
    return template_url(path, encoded)
