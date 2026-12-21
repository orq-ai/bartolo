"""Build the standalone Python RC probes from the installed reference wheel.

The two registries can publish at different times. This path does not require
the corresponding Node release. Run it once, before testing either wheel.
"""

import inspect
import json
import operator
import os
import sys
import typing
from pathlib import Path

from orq_ai_sdk import Orq, models
from pydantic import BaseModel
from pydantic_core import to_json
from python_requests import sample


def payload(result, method):
    kind = result["kind"]
    if kind == "empty":
        return None
    if kind in {"raw", "text"}:
        return "a,b\n1,2\n" if result["media"] == "text/csv" else '{"example":true}\n'
    if kind == "json" and typing.get_origin(inspect.signature(method).return_annotation) is list:
        return "[]"
    typ = getattr(models, result["model"])
    if kind == "stream":
        field = typ.model_fields["data"].annotation
        if type(None) in typing.get_args(field):
            field = next(t for t in typing.get_args(field) if t is not type(None))
        data = to_json(sample(field), by_alias=True).decode()
        return f"data: {data}\n\ndata: [DONE]\n\ndata: {{}}\n\n"
    assert kind in {"json", "headers", "error"}, result
    return to_json(sample(typ), by_alias=True).decode()


def main():
    services = json.loads(Path(sys.argv[1]).read_text())["services"]
    replies = {}
    with Orq(api_key="fake", server_url="https://local.invalid") as sdk:
        for service in services:
            for op in service["methods"]:
                name = ".".join([*service["group"], op["name"]])
                method = operator.attrgetter(name)(sdk)
                cases = []
                for result in op["py"]["results"]:
                    statuses = result["status"]
                    body = payload(result, method)
                    for status in statuses if isinstance(statuses, list) else [statuses]:
                        cases.append(
                            {
                                "status": int(status),
                                "media": "application/json" if result["media"] == "*" else result["media"],
                                "body": body,
                                "override": bool(
                                    cases and op["py"].get("override") and status.startswith("2")
                                ),
                            }
                        )
                assert any(case["status"] < 300 for case in cases), name
                cases.append({"status": 418, "media": "application/json", "body": '{"message":"sample"}'})
                replies[op["verb"] + " " + op["route"]] = cases
    Path("responses.json").write_text(json.dumps(replies))
    path = Path(os.environ["BARTOLO_COMPAT_RELEASE"])
    fixture = json.loads(path.read_text())
    assert len(replies) == fixture["methods"] > 0
    assert sum(map(len, replies.values())) == fixture["wire"]
    exported = {name: getattr(models, name) for name in models.__all__}
    classes = [cls for cls in exported.values() if inspect.isclass(cls) and issubclass(cls, BaseModel)]
    assert classes and exported
    counts = {
        "python_exports": len(exported),
        "python_models": len(classes),
        "python_checks": 7 * sum(len(cls.model_fields) for cls in classes),
    }
    if fixture.get("registry"):
        path.write_text(json.dumps({**fixture, **counts}, indent=2) + "\n")
    else:
        assert all(fixture[key] == count for key, count in counts.items())


if __name__ == "__main__":
    main()
