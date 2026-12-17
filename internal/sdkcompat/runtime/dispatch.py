"""HTTPX transport for the generated synchronous and asynchronous services."""

import asyncio
import time
from dataclasses import dataclass
from typing import Any

import httpx

from . import models
from ._hooks import HookContext
from .types import UNSET
from .utils import eventstreaming, template_url, match_response
from .utils.headers import get_response_headers
from .utils.queryparams import query_params
from .utils.requestbodies import request_body
from .utils.retries import Attempts
from .utils.security import bearer
from .utils.serializers import to_wire
from .utils.unmarshal_json_response import unmarshal_json_response, validate


@dataclass(frozen=True)
class Reply:
    codes: str | list[str]
    media: str
    kind: str
    model: Any = None
    wrapper: Any = None
    sentinel: str | None = None
    required: bool = True


def _prepare(config, op, request, *, server_url, timeout_ms, http_headers, retries, body_key, accept=None):
    base = server_url or config.get_server_details()[0]
    values = to_wire(request) if request is not None and (op.get("pathParams") or op.get("query")) else {}
    path = template_url(op["path"], {name: values[name] for name in op.get("pathParams", [])})
    query = query_params(op.get("query", []), values)
    body, headers = request_body(op, request, body_key)
    headers["accept"] = op["accept"] if accept is None else getattr(accept, "value", accept)
    headers["user-agent"] = config.user_agent
    if not op.get("public"):
        token = bearer(config.security)
        if token:
            headers["authorization"] = "Bearer " + token
    if http_headers:
        headers.update({k.lower(): v for k, v in http_headers.items()})
    if timeout_ms is None:
        timeout_ms = config.timeout_ms if config.timeout_ms is not None else op["timeout"]
    kwargs = dict(
        method=op["method"],
        url=base.rstrip("/") + path,
        headers=headers,
        params=query,
        timeout=timeout_ms / 1000 if timeout_ms else None,
        **body,
    )
    context = HookContext(config, base, op["id"], security_source=config.security, extensions={})
    return kwargs, Attempts(config.retry_config if retries is UNSET else retries), context


def _select(response, bindings):
    for binding in bindings:
        if match_response(response, binding.codes, binding.media):
            return binding
    return Reply("", "", "default" if response.is_error else "unexpected")


def _decode(service, response, binding, asynchronous):
    kind = binding.kind
    if kind == "raw":
        return response
    if kind == "stream":
        factory = eventstreaming.EventStreamAsync if asynchronous else eventstreaming.EventStream
        return factory(
            response,
            lambda raw: unmarshal_json_response(binding.model, response, raw),
            sentinel=binding.sentinel,
            client_ref=service,
            data_required=binding.required,
        )
    if kind == "empty":
        return None
    if kind == "text":
        return response.text
    if kind == "default":
        raise models.APIDefaultError("API error occurred", response, response.text)
    if kind == "unexpected":
        raise models.APIDefaultError("Unexpected response received", response, response.text)
    value = unmarshal_json_response(binding.model, response)
    if kind == "error":
        raise binding.wrapper(value, response, response.text)
    if kind == "headers":
        return binding.wrapper(result=value, headers=get_response_headers(response.headers))
    return value


def call(service, op, request, bindings, **options):
    config = service.sdk_configuration
    kwargs, attempts, context = _prepare(config, op, request, **options)
    client = config.client
    stream = any(r.kind in ("stream", "raw") for r in bindings)
    while True:
        try:
            response = client.send(
                config._hooks.before_request(context, client.build_request(**kwargs)), stream=stream
            )
        except httpx.TransportError as error:
            delay = attempts.next_delay(error)
            if delay is None:
                raise
        else:
            delay = attempts.next_delay(response)
            if delay is None:
                break
            response.close()
        time.sleep(delay)
    if response.is_error:
        response, error = config._hooks.after_error(context, response, None)
        if error is not None:
            raise error
    else:
        response = config._hooks.after_success(context, response)
    binding = _select(response, bindings)
    if binding.kind not in ("stream", "raw"):
        response.read()
    return _decode(service, response, binding, False)


async def call_async(service, op, request, bindings, **options):
    config = service.sdk_configuration
    kwargs, attempts, context = _prepare(config, op, request, **options)
    client = config.async_client
    stream = any(r.kind in ("stream", "raw") for r in bindings)
    while True:
        try:
            response = await client.send(
                config._hooks.before_request(context, client.build_request(**kwargs)), stream=stream
            )
        except httpx.TransportError as error:
            delay = attempts.next_delay(error)
            if delay is None:
                raise
        else:
            delay = attempts.next_delay(response)
            if delay is None:
                break
            await response.aclose()
        await asyncio.sleep(delay)
    if response.is_error:
        response, error = config._hooks.after_error(context, response, None)
        if error is not None:
            raise error
    else:
        response = config._hooks.after_success(context, response)
    binding = _select(response, bindings)
    if binding.kind not in ("stream", "raw"):
        await response.aread()
    return _decode(service, response, binding, True)
