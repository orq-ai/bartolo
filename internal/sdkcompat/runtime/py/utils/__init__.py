from .retries import BackoffStrategy, RetryConfig, Retries
from .security import get_security_from_env
from .url import template_url


from .annotations import get_discriminator
from .datetimes import parse_datetime, parse_duration, format_duration
from .values import match_response, match_content_type, match_status_codes
from .logger import Logger, get_default_logger
from .headers import get_response_headers
from .unmarshal_json_response import validate, unmarshal_json_response


def unmarshal(value, model):
    return validate(model, value)


get_pydantic_model = unmarshal

__all__ = [
    "parse_datetime",
    "parse_duration",
    "format_duration",
    "match_response",
    "match_content_type",
    "match_status_codes",
    "Logger",
    "get_default_logger",
    "get_response_headers",
    "unmarshal",
    "unmarshal_json_response",
    "get_pydantic_model",
] + [
    "BackoffStrategy",
    "RetryConfig",
    "Retries",
    "get_security_from_env",
    "template_url",
    "get_discriminator",
]
