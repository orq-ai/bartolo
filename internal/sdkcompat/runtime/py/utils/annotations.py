from collections.abc import Mapping
from enum import Enum
from typing import Any, Optional

from ..types import UNSET_SENTINEL, Unset


def get_discriminator(model: Any, fieldname: str, key: str) -> Optional[str]:
    if model is None or isinstance(model, Unset) or (isinstance(model, str) and model == UNSET_SENTINEL):
        return None

    # Inspect containers in document order. Do not recurse into a cycle in
    # a caller-provided object, or turn a missing tag into an omitted field.
    pending = [model]
    visited = set()
    while pending:
        item = pending.pop()
        if id(item) in visited:
            continue
        visited.add(id(item))
        if isinstance(item, Mapping):
            if key not in item:
                pending.extend(reversed([v for v in item.values() if isinstance(v, (Mapping, list))]))
                continue
            value = item[key]
        elif isinstance(item, list):
            pending.extend(reversed(item))
            continue
        elif hasattr(item, fieldname):
            value = getattr(item, fieldname)
        elif hasattr(item, fieldname.upper()):
            value = getattr(item, fieldname.upper())
        else:
            continue
        return str(value.value if isinstance(value, Enum) else value)
    raise ValueError(f"Missing discriminator field {fieldname}")
