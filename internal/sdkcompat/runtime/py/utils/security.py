import os

from .metadata import SecurityMetadata, find_field_metadata


def get_security_from_env(security, security_class):
    if security is not None:
        return security
    value = os.getenv("ORQ_API_KEY")
    return security_class(api_key=value) if value else None


def get_security(security, allowed_fields=None):
    headers, query = {}, {}
    if callable(security):
        security = security()
    for name, field in getattr(type(security), "model_fields", {}).items():
        if allowed_fields is not None and name not in allowed_fields:
            continue
        meta = find_field_metadata(field, SecurityMetadata)
        value = getattr(security, name, None)
        if not value or not meta or not meta.scheme:
            continue
        key = meta.get_field_name(name)
        if meta.sub_type == "query":
            query[key] = [value]
        elif meta.sub_type == "bearer":
            headers[key] = value if value.lower().startswith("bearer ") else "Bearer " + value
        else:
            headers[key] = value
    return headers, query
