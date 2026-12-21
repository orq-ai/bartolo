import re as _re
from pydantic import Discriminator as _Discriminator, RootModel as _RootModel, Tag as _Tag
from pydantic import ValidationInfo as _ValidationInfo, model_validator as _model_validator


class UnknownVariant(_RootModel[dict[str, Any]]):
    """A future server-side variant. The original JSON is available as root."""

    @_model_validator(mode="before")
    @classmethod
    def _response(cls, value: Any, info: _ValidationInfo) -> Any:
        if not (info.context or {}).get("sdk_response"):
            raise ValueError("Missing or unknown discriminator")
        return value


def _tagged(wire: str, aliases: list[str], tags: dict[str, str], patterns: list[list[str]]) -> _Discriminator:
    # Called by Pydantic for JSON, Python inputs and serialization. A single
    # class can have several tags and play different roles in different unions.
    def choose(value: Any) -> str:
        if isinstance(value, UnknownVariant):
            return "_unknown"
        if isinstance(value, dict):
            key = next((value[k] for k in [wire, *aliases] if k in value), None)
        else:
            key = next((getattr(value, k) for k in aliases if hasattr(value, k)), None)
        if key is None:
            return "_unknown"
        token = str(key).lower() if isinstance(key, bool) else str(key)
        if token in tags:
            return tags[token]
        if isinstance(key, str):
            for pattern, member in patterns:
                if _re.search(pattern, key):
                    return member
        return "_unknown"

    return _Discriminator(choose)
