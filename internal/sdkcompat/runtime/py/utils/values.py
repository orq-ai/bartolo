from fnmatch import fnmatchcase


def match_content_type(content_type: str, pattern: str) -> bool:
    media = content_type.partition(";")[0].strip().lower()
    return fnmatchcase(media, pattern.lower()) or (pattern == "application/json" and media.endswith("+json"))


def match_status_codes(status_codes, status_code: int) -> bool:
    if isinstance(status_codes, (str, int)):
        status_codes = [status_codes]
    return any(fnmatchcase(str(status_code), str(code).upper().replace("X", "?")) for code in status_codes)


def match_response(response, status_codes, content_type):
    return match_status_codes(status_codes, response.status_code) and match_content_type(
        response.headers.get("content-type", ""), content_type
    )
