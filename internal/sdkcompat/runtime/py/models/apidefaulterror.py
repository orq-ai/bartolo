from .clientnamexxerror import ClientNameXXError


class APIDefaultError(ClientNameXXError):
    def __init__(self, message, raw_response, body=None):
        text = body or raw_response.text or '""'
        if len(text) > 10_000:
            text = text[:10_000] + f"...and {len(text) - 10_000} more chars"
        prefix = message + ": " if message else ""
        media = raw_response.headers.get("content-type", '""')
        media = f'"{media}"' if " " in media else media
        suffix = "" if media == "application/json" else " Content-Type " + media
        detail = f"{prefix}Status {raw_response.status_code}{suffix}. Body: {text}"
        super().__init__(detail.strip(), raw_response, body)
