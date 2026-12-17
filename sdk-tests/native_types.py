"""Resolve all annotations and codecs in the SDK generated solely from OpenAPI."""

import inspect
import typing

from orq_ai_sdk import client, models
from orq_ai_sdk._runtime import _adapter
from typing_extensions import is_typeddict

for name in models.__all__:
    cls = getattr(models, name)
    if is_typeddict(cls):
        typing.get_type_hints(cls, globalns=vars(models), include_extras=True)
    else:
        _adapter(cls)

for cls in vars(client).values():
    if not inspect.isclass(cls) or cls.__module__ != client.__name__:
        continue
    for name, method in vars(cls).items():
        if not name.startswith("_") and inspect.isfunction(method):
            typing.get_type_hints(method, globalns=vars(client))

print(f"Native Python · {len(models.__all__)} exports and all client annotations resolved")
