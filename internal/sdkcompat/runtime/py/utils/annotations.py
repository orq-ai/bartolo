from collections.abc import Mapping
from typing import Any, Optional

from ..types import Unset


def get_discriminator(model: Any, fieldname: str, key: str) -> Optional[str]:
    if model is None or isinstance(model, Unset):
        return None
    if isinstance(model, Mapping) and key in model:
        return str(model[key])
    if hasattr(model, fieldname):
        return str(getattr(model, fieldname))
    # Returning None here lets the Unset branch of an optional tagged union
    # accept an empty object, quietly dropping invalid caller input.
    raise ValueError(f"Missing discriminator field {fieldname}")
