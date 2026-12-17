"""Replay a synthetic success and an error for each sync and async endpoint.

Run once per installed distribution. The shell harness diffs the observations.
"""

import asyncio
import collections.abc as abc
import datetime
import email.parser
import email.policy
import enum
import inspect
import json
import operator
import os
import pathlib
import sys
import types
import typing
import warnings

import httpx
from orq_ai_sdk import Orq, models
from pydantic import BaseModel


fixture = json.loads(pathlib.Path(os.environ["BARTOLO_COMPAT_RELEASE"]).read_text())


def sample(typ, depth=0):
    if depth > 20:
        raise ValueError("recursive annotation")
    origin = typing.get_origin(typ)
    args = typing.get_args(typ)

    def sub(v):
        return sample(v, depth + 1)

    if getattr(origin, "__name__", None) == "Nullable":
        return None
    if hasattr(typ, "__value__"):
        return sub(typ.__value__)
    if typ is typing.Any:
        return "example"
    if typ in [None, type(None)]:
        return None
    if origin in [typing.Annotated, typing.Required, typing.NotRequired]:
        return sub(args[0])
    if origin is typing.Literal:
        return args[0]
    if origin in [typing.Union, types.UnionType]:
        if type(None) in args:
            return None
        for opt in args:
            try:
                return sub(opt)
            except Exception:
                continue
        raise ValueError(f"no union option for {typ!r}")
    if origin in [list, abc.Iterable, abc.Sequence, tuple, set]:
        return []
    if origin in [dict, abc.Mapping]:
        return {}
    if isinstance(typ, typing.ForwardRef):
        return sub(getattr(models, typ.__forward_arg__))
    if typ in [str, int, float, bool, bytes]:
        return {str: "sample", int: 1, float: 1.0, bool: True, bytes: b"test bytes"}[typ]
    if typ is datetime.datetime:
        return datetime.datetime(2025, 1, 1)
    if typ is datetime.date:
        return datetime.date(2025, 1, 1)
    if inspect.isclass(typ) and issubclass(typ, enum.Enum):
        return next(iter(typ))
    if inspect.isclass(typ) and issubclass(typ, BaseModel):
        typ.model_rebuild()
        return typ(**{k: sub(f.annotation) for k, f in typ.model_fields.items() if f.is_required()})
    raise ValueError(f"unknown annotation {str(typ)[:180]}")


def validate_models():
    """Probe public model construction, validation and serialization separately from HTTP."""
    output = {}
    trials = 0
    for name in sorted(models.__all__):
        cls = getattr(models, name)
        if not (inspect.isclass(cls) and issubclass(cls, BaseModel)):
            continue
        cls.model_rebuild()
        fields = cls.model_fields
        required = {key: sample(field.annotation) for key, field in fields.items() if field.is_required()}
        present = {key: sample(field.annotation) for key, field in fields.items()}
        cases = {}
        for label, inputs in (("minimal", required), ("present", present)):
            value = cls(**inputs)
            cases[label] = [
                json.loads(value.model_dump_json(**options))
                for options in ({}, {"by_alias": True}, {"exclude_unset": True}, {"exclude_none": True})
            ]
        accepted = {}
        for key in fields:
            missing = dict(required)
            missing.pop(key, None)
            probes = [missing] + [{**required, key: value} for value in (None, True, 1.5, "invalid", [], {})]
            outcome = []
            for value in probes:
                try:
                    cls.model_validate(value)
                except ValueError:  # Includes Pydantic errors and missing discriminators.
                    outcome.append(False)
                else:
                    outcome.append(True)
            accepted[key] = outcome
            trials += len(probes)
        output[name] = {**cases, "fields": accepted}
    assert len(output) == fixture["python_models"]
    assert trials == fixture["python_checks"]
    print(
        f"Python · compared inputs for {len(output)} models with {trials} field probes and direct JSON dumps"
    )
    return output


def body(req):
    media = req.headers.get("content-type", "")
    if not req.content:
        return ""
    if media == "application/json":
        return json.loads(req.content)
    if media.startswith("multipart/form-data"):
        msg = email.parser.BytesParser(policy=email.policy.default).parsebytes(
            b"Content-Type: " + media.encode() + b"\r\n\r\n" + req.content
        )
        return sorted(
            [
                (
                    v.get_param("name", header="Content-Disposition"),
                    v.get_filename(),
                    str(v.get_payload(decode=True)),
                )
                for v in msg.iter_parts()
            ]
        )
    return req.content.decode()


calls = []


def handle(req):
    calls.append(
        dict(
            method=req.method,
            route=req.url.path,
            query=sorted(req.url.params.multi_items()),
            auth=req.headers.get("authorization") == "Bearer fake",
            headers={k: v for k, v in req.headers.items() if k not in ("content-length", "content-type")},
            user_agent=req.headers.get("user-agent"),
            accept=req.headers.get("accept"),
            type=req.headers.get("content-type", "").split(";")[0],
            body=body(req),
        )
    )
    return httpx.Response(
        reply["status"],
        content=reply["body"] or "",
        headers={"content-type": reply["media"], "x-orq-test": "local"},
    )


def normalize(value):
    if isinstance(value, BaseModel):
        return value.model_dump(mode="json", by_alias=True, exclude_unset=True)
    if isinstance(value, httpx.Response):
        return value.read().decode()
    if hasattr(value, "__aiter__"):
        raise ValueError("unexpected async stream")
    if hasattr(value, "__next__"):
        return [normalize(item) for item in value]
    if isinstance(value, list):
        return [normalize(x) for x in value]
    if isinstance(value, dict):
        return {k: normalize(v) for k, v in value.items()}
    return value


async def run():
    global reply
    output = {}
    names = [k[4:] for k in json.loads(pathlib.Path(sys.argv[1]).read_text()) if k.startswith("Orq.")]
    responses = json.loads(pathlib.Path("responses.json").read_text())
    groups = json.loads(pathlib.Path(sys.argv[3]).read_text())["services"]
    routes = {
        ".".join(s["group"] + [m["name"]]): m["verb"] + " " + m["route"] for s in groups for m in s["methods"]
    }
    with httpx.Client(transport=httpx.MockTransport(handle)) as sync:
        async with httpx.AsyncClient(transport=httpx.MockTransport(handle)) as async_http:
            with Orq(
                api_key="fake", server_url="https://local.invalid", client=sync, async_client=async_http
            ) as sdk:
                for name in sorted(names):
                    fn = operator.attrgetter(name)(sdk)
                    method = name.removesuffix("_async")
                    for reply in responses[routes[method]]:
                        calls.clear()
                        k = name + " " + str(reply["status"]) + " " + reply["media"]
                        try:
                            params = inspect.signature(fn).parameters
                            kwargs = {
                                arg: sample(p.annotation)
                                for arg, p in params.items()
                                if p.default is inspect.Parameter.empty
                            }
                            if method == "agents.list":
                                kwargs = dict(limit=2, starting_after="cursor+7", type_="internal")
                            if method == "websearch.search":
                                kwargs = dict(provider="exa", query="test", limit=1)
                            if method in {
                                "router.audio.transcriptions.create",
                                "router.audio.translations.create",
                                "router.images.edits.create",
                                "router.images.variations.create",
                            }:
                                audio = method.startswith("router.audio.")
                                kwargs["file" if audio else "image"] = {
                                    "file_name": "sample.mp3" if audio else "sample.png",
                                    "content": bytes([0, 7, 42, 255]),
                                }
                                kwargs.update(
                                    fallback_on_codes=[429, 503], fallbacks=[{"model": "alternate"}]
                                )
                                if method == "router.audio.transcriptions.create":
                                    kwargs["timestamp_granularities"] = ["word", "segment"]
                            if reply.get("override"):
                                accept = typing.get_args(params["accept_header_override"].annotation)[0]
                                kwargs["accept_header_override"] = accept(reply["media"])
                            result = fn(**kwargs)
                            if inspect.isawaitable(result):
                                result = await result
                            if isinstance(result, httpx.Response) and inspect.iscoroutinefunction(fn):
                                result = (await result.aread()).decode()
                            if hasattr(result, "__aiter__"):
                                result = [x async for x in result]
                            assert len(calls) == 1 and reply["status"] < 300
                            output[k] = {**calls[0], "output": normalize(result)}
                            if reply.get("override"):
                                assert calls[0]["accept"] == reply["media"], k
                            if reply["media"] == "text/event-stream":
                                assert len(output[k]["output"]) == 1, k
                        except models.OrqError as ex:
                            assert (
                                len(calls) == 1
                                and reply["status"] >= 400
                                and ex.status_code == reply["status"]
                            ), k
                            if reply["status"] == 418:
                                assert type(ex).__name__ == "APIDefaultError", k
                            else:
                                assert hasattr(ex, "data"), k
                            output[k] = {
                                **calls[0],
                                "error": type(ex).__name__,
                                "message": ex.message,
                                "bodyText": ex.body,
                                "data": normalize(getattr(ex, "data", None)),
                            }
                        except Exception as ex:
                            raise AssertionError(f"{k} failed") from ex
                        assert calls[0]["auth"], k
    assert len(output) == fixture["wire"] * 2
    print(
        f"Python · {len(names)} methods exercised for success and HTTP 418, plus {fixture['typed_errors'] * 2} typed errors"
    )
    output["models"] = validate_models()
    pathlib.Path(sys.argv[2]).write_text(json.dumps(output, indent=2, sort_keys=True) + "\n")


if __name__ == "__main__":
    warnings.filterwarnings("ignore", category=DeprecationWarning)
    asyncio.run(run())
