import os


def get_security_from_env(security, cls):
    if security is not None:
        return security
    return cls(api_key=os.environ.get("ORQ_API_KEY"))


def bearer(source):
    if callable(source):
        source = source()
    if hasattr(source, "api_key"):
        source = source.api_key
    return os.environ.get("ORQ_API_KEY") if source is None else source
