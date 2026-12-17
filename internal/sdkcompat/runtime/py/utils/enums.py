from enum import EnumMeta


class OpenEnumMeta(EnumMeta):
    """Preserve unknown values when talking to a newer server."""

    def __call__(cls, value, *args, **kwargs):
        try:
            return super().__call__(value, *args, **kwargs)
        except ValueError:
            if args or kwargs or not isinstance(value, (str, int)):
                raise
            return value
