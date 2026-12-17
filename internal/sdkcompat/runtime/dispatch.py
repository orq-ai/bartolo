"""HTTPX transport for the generated synchronous and asynchronous services."""

from dataclasses import dataclass
from typing import Any

import httpx

from . import models
from ._hooks import HookContext
from .types import UNSET
from .utils import eventstreaming, match_response
from .utils.url import request_path
from .utils.headers import get_response_headers
from .utils.queryparams import get_query_params
from .utils.requestbodies import request_body
from .utils.retries import Retries, retry, retry_async
from .utils.security import get_security, get_security_from_env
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
    values = to_wire(request) if request is not None and op.get("pathParams") else {}
    path = request_path(op["path"], {name: values[name] for name in op.get("pathParams", [])})
    query = get_query_params(request) if op.get("query") else {}
    body, headers = request_body(op, request, body_key)
    headers["accept"] = op["accept"] if accept is None else getattr(accept, "value", accept)
    headers["user-agent"] = config.user_agent
    if not op.get("public"):
        auth, params = get_security(get_security_from_env(config.security, models.Security))
        headers.update({k.lower(): v for k, v in auth.items()})
        query.update(params)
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
    retry_config = config.retry_config if retries is UNSET else retries
    return kwargs, Retries(retry_config, ["429", "500", "502", "503", "504"]), context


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


def _after_request(config, context, response):
    config.debug_logger.debug("Response %s %s", context.operation_id, response.status_code)
    if response.is_error:
        updated, error = config._hooks.after_error(context, response, None)
        if error is not None:
            raise error
        return updated
    return config._hooks.after_success(context, response)


def call(service, op, request, bindings, **options):
    config = service.sdk_configuration
    kwargs, attempts, context = _prepare(config, op, request, **options)
    client = config.client
    stream = any(r.kind in ("stream", "raw") for r in bindings)

    def send():
        request = config._hooks.before_request(context, client.build_request(**kwargs))
        config.debug_logger.debug("Request %s %s", op["method"], op["path"])
        return client.send(request, stream=stream)

    try:
        response = retry(send, attempts)
    except httpx.TransportError as error:
        response, cause = config._hooks.after_error(context, None, error)
        if cause is not None:
            raise cause
        if response is None:
            raise
    response = _after_request(config, context, response)
    binding = _select(response, bindings)
    if binding.kind not in ("stream", "raw"):
        response.read()
    return _decode(service, response, binding, False)


async def call_async(service, op, request, bindings, **options):
    config = service.sdk_configuration
    kwargs, attempts, context = _prepare(config, op, request, **options)
    client = config.async_client
    stream = any(r.kind in ("stream", "raw") for r in bindings)

    def send():
        request = config._hooks.before_request(context, client.build_request(**kwargs))
        config.debug_logger.debug("Request %s %s", op["method"], op["path"])
        return client.send(request, stream=stream)

    try:
        response = await retry_async(send, attempts)
    except httpx.TransportError as error:
        response, cause = config._hooks.after_error(context, None, error)
        if cause is not None:
            raise cause
        if response is None:
            raise
    response = _after_request(config, context, response)
    binding = _select(response, bindings)
    if binding.kind not in ("stream", "raw"):
        await response.aread()
    return _decode(service, response, binding, True)
