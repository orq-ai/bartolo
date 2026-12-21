"""Helpers available to applications and SDK hooks."""

import asyncio
from typing import Callable, TypeVar

from .annotations import get_discriminator
from .datetimes import parse_datetime, parse_duration
from .enums import OpenEnumMeta
from .headers import get_headers, get_response_headers
from .logger import Logger, get_body_content, get_default_logger
from .metadata import (
    FieldMetadata,
    FormMetadata,
    HeaderMetadata,
    MultipartFormMetadata,
    PathParamMetadata,
    QueryParamMetadata,
    RequestMetadata,
    SecurityMetadata,
    find_metadata,
)
from .queryparams import get_query_params
from .requestbodies import SerializedRequestBody, serialize_request_body
from .retries import BackoffStrategy, Retries, RetryConfig, retry, retry_async
from .security import get_security, get_security_from_env
from .serializers import (
    ALLOW_UNKNOWN_UNION_VARIANTS,
    get_pydantic_model,
    marshal_json,
    serialize_decimal,
    serialize_float,
    serialize_int,
    stream_to_bytes,
    stream_to_bytes_async,
    stream_to_text,
    stream_to_text_async,
    unmarshal,
    unmarshal_json,
    validate_const,
    validate_decimal,
    validate_float,
    validate_int,
)
from .url import generate_url, remove_suffix, template_url
from .values import cast_partial, get_global_from_env, match_content_type, match_response, match_status_codes

__all__ = [
    "ALLOW_UNKNOWN_UNION_VARIANTS",
    "BackoffStrategy",
    "FieldMetadata",
    "FormMetadata",
    "HeaderMetadata",
    "Logger",
    "MultipartFormMetadata",
    "OpenEnumMeta",
    "PathParamMetadata",
    "QueryParamMetadata",
    "RequestMetadata",
    "Retries",
    "RetryConfig",
    "SecurityMetadata",
    "SerializedRequestBody",
    "cast_partial",
    "find_metadata",
    "generate_url",
    "get_body_content",
    "get_default_logger",
    "get_discriminator",
    "get_global_from_env",
    "get_headers",
    "get_pydantic_model",
    "get_query_params",
    "get_response_headers",
    "get_security",
    "get_security_from_env",
    "marshal_json",
    "match_content_type",
    "match_response",
    "match_status_codes",
    "parse_datetime",
    "parse_duration",
    "remove_suffix",
    "retry",
    "retry_async",
    "serialize_decimal",
    "serialize_float",
    "serialize_int",
    "serialize_request_body",
    "stream_to_bytes",
    "stream_to_bytes_async",
    "stream_to_text",
    "stream_to_text_async",
    "template_url",
    "unmarshal",
    "unmarshal_json",
    "validate_const",
    "validate_decimal",
    "validate_float",
    "validate_int",
]

_T = TypeVar("_T")


async def run_sync_in_thread(func: Callable[..., _T], *args) -> _T:
    return await asyncio.to_thread(func, *args)
