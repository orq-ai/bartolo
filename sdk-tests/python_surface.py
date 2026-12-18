"""Capture the public Python surface or check a candidate against it.

Introspect the installed orq_ai_sdk. No requests are sent.
"""

import argparse
import hashlib
import importlib.metadata
import inspect
import json
import os
import re
import sys
from operator import attrgetter
from pathlib import Path

import orq_ai_sdk
from orq_ai_sdk import Orq, models, types, utils
from typing_extensions import is_typeddict


fixture = json.loads(Path(os.environ["BARTOLO_COMPAT_RELEASE"]).read_text())
operations = fixture["methods"]
models_count = fixture["python_exports"]


def describe(obj):
    if is_typeddict(obj):
        return {
            "kind": "TypedDict",
            "types": {key: repr(typ) for key, typ in obj.__annotations__.items()},
            "required": sorted(obj.__required_keys__),
            "optional": sorted(obj.__optional_keys__),
        }
    if hasattr(obj, "model_fields"):
        return {
            "kind": "Pydantic",
            "serializer": hasattr(obj, "serialize_model"),
            "fields": {
                key: {
                    "type": repr(field.annotation),
                    "required": field.is_required(),
                    "default": repr(field.default),
                    "alias": repr(field.alias),
                    "validation_alias": repr(field.validation_alias),
                    "serialization_alias": repr(field.serialization_alias),
                    "metadata": [
                        {name: vars(value) for name, value in vars(meta).items() if value is not None}
                        for meta in field.metadata
                        if isinstance(meta, utils.FieldMetadata)
                    ],
                }
                for key, field in obj.model_fields.items()
            },
        }
    if inspect.isclass(obj):
        return {
            "kind": "class",
            "bases": [cls.__name__ for cls in obj.__bases__],
            "types": {key: repr(typ) for key, typ in getattr(obj, "__annotations__", {}).items()},
        }
    return {"kind": "alias", "type": repr(obj), "value": repr(getattr(obj, "__value__", None))}


def service_methods(service, path=""):
    from orq_ai_sdk.basesdk import BaseSDK

    for name in vars(type(service)):
        if name.startswith("_") or name == "dynamic_import":
            continue
        if inspect.ismethod(getattr(service, name)):
            yield path + name
    # The published root loads children lazily, nested services are eager.
    children = set(getattr(service, "_sub_sdk_map", {}))
    children.update(
        name for name, child in vars(service).items() if isinstance(child, BaseSDK) and name != "parent_ref"
    )
    for name in sorted(children):
        yield from service_methods(getattr(service, name), path + name + ".")


def inspect_sdk(expected):
    result = {"Orq": str(inspect.signature(Orq))}
    for key in ("__title__", "__version__", "VERSION", "OPENAPI_DOC_VERSION", "USER_AGENT", "SERVERS"):
        result["sdk." + key] = getattr(orq_ai_sdk, key)
    assert result["sdk.VERSION"] == fixture["python"]
    assert sorted(orq_ai_sdk.__all__) == sorted(models.__all__)
    for package in (types, utils):
        result[package.__name__] = sorted(package.__all__)
        for name in package.__all__:
            getattr(package, name)
    dist = importlib.metadata.distribution("orq-ai-sdk")
    for file in dist.files:
        if file.parts[0] != "orq_ai_sdk" or (file.suffix not in (".py", ".pyi") and file.name != "py.typed"):
            continue
        # Optional integrations have independent dependency trees. Check the
        # shipped modules without importing or activating their instrumentation.
        integration = file.parts[1] in (
            "traced",
            "langchain",
            "openai_agents_instrumentation",
            "integrations",
            "function_tools.py",
        )
        result["file." + str(file)] = hashlib.sha256(file.read_binary()).hexdigest() if integration else True
    with Orq(server_url="http://127.0.0.1:1", api_key="test-token") as client:
        if expected is None:
            methods = sorted(service_methods(client))
            assert len(methods) == operations * 2 and sum(x.endswith("_async") for x in methods) == operations
        else:
            methods = [key.removeprefix("Orq.") for key in expected if key.startswith("Orq.")]
        for path in methods:
            try:
                method = attrgetter(path)(client)
                result["Orq." + path] = {
                    "owner": type(method.__self__).__module__ + "." + type(method.__self__).__qualname__,
                    "async": inspect.iscoroutinefunction(method),
                    "deprecated": getattr(method, "__deprecated__", None),
                    "signature": str(inspect.signature(method)),
                }
            except (TypeError, AttributeError, ValueError):
                result["Orq." + path] = None
    exported = set(models.__all__)
    if expected is None:
        assert len(exported) == models_count
        names = sorted(exported)
    else:
        names = [key.removeprefix("models.") for key in expected if key.startswith("models.")]
    for name in names:
        item = getattr(models, name) if name in exported and hasattr(models, name) else None
        assert getattr(orq_ai_sdk, name, None) is item, name
        result["models." + name] = (
            {**describe(item), "module": getattr(item, "__module__", None)} if item is not None else None
        )
    # Avoid nondeterministic object addresses in annotations.
    return json.loads(re.sub(r" at 0x[a-fA-F0-9]+>", ">", json.dumps(result, sort_keys=True)))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--capture", action="store_true")
    parser.add_argument("--baseline", type=Path, default=Path("reference-python.json"))
    args = parser.parse_args()
    expected = None if args.capture else json.loads(args.baseline.read_text())
    actual = inspect_sdk(expected)
    if args.capture:
        missing = [key for key, value in actual.items() if value is None]
        if missing:
            raise SystemExit(f"Reference lacks {len(missing)} required symbols, including {missing[:5]}")
        args.baseline.write_text(json.dumps(actual, sort_keys=True, indent=2) + "\n")
        print(f"Captured {operations * 2} methods and {models_count} exported names")
        return
    failures = [key for key in expected if actual.get(key) != expected[key]]
    if failures:
        for key in failures[:20]:
            print(
                f"{key}\n  reference {str(expected[key])[:350]}\n  candidate {str(actual.get(key))[:350]}",
                file=sys.stderr,
            )
        raise SystemExit(f"Different or missing Python symbols: {len(failures)}")
    print(f"Python OK · Orq, {operations * 2} method signatures, {models_count} exports")


if __name__ == "__main__":
    main()
