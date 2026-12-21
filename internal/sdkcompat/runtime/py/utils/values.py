import os
from fnmatch import fnmatchcase
from functools import partial
from typing import cast


def cast_partial(typ):
    return partial(cast, typ)


def get_global_from_env(value, env_key, type_cast):
    if value is not None:
        return value
    raw = os.getenv(env_key)
    return type_cast(raw) if raw is not None else None


def match_content_type(content_type: str, pattern: str) -> bool:
    if pattern in ("*", "*/*"):
        return True
    if not isinstance(content_type, str) or not isinstance(pattern, str):
        return False
    media = content_type.partition(";")[0].strip().lower()
    return fnmatchcase(media, pattern.lower())


def match_status_codes(status_codes, status_code: int) -> bool:
    if isinstance(status_codes, (str, int)):
        status_codes = [status_codes]
    return any(
        code == "default" or fnmatchcase(str(status_code), str(code).replace("X", "?"))
        for code in status_codes
    )


def match_response(response, code, content_type):
    return match_status_codes(code, response.status_code) and match_content_type(
        response.headers.get("content-type", ""), content_type
    )
