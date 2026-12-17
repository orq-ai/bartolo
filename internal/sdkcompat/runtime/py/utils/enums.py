from enum import EnumMeta
from typing import Any


class OpenEnumMeta(EnumMeta):
    """Preserve unknown values when talking to a newer server."""

    def __call__(cls, value, *args, **kwargs) -> Any:
        try:
            return super().__call__(value, *args, **kwargs)
        except ValueError:
            if args or kwargs or not isinstance(value, (str, int)):
                raise
            return value
