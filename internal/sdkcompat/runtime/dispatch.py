"""Dispatch generated bindings through the SDK's transport, hooks and codecs."""

from dataclasses import dataclass
from typing import Any

from . import models, utils
from ._hooks import HookContext
from .types import UNSET
from .utils import eventstreaming, get_security_from_env
from .utils.unmarshal_json_response import unmarshal_json_response


@dataclass(frozen=True)
class Reply:
    codes: str | list[str]
    media: str
    kind: str
    model: Any = None
    wrapper: Any = None
    sentinel: str | None = None
    required: bool = True


def _prepare(
    service,
    op,
    request,
    asynchronous,
    *,
    server_url,
    timeout_ms,
    http_headers,
    retries,
    tags,
    accept=None,
    encode=None,
    stream=False,
):
    config = service.sdk_configuration
    url = server_url if server_url is not None else service._get_url(None, None)
    if timeout_ms is None:
        timeout_ms = config.timeout_ms if config.timeout_ms is not None else op["timeout"]
    if retries is UNSET:
        retries = config.retry_config
    retry = None
    if isinstance(retries, utils.RetryConfig):
        retry = (retries, ["429", "500", "502", "503", "504"])
    security = None if op.get("public") else config.security
    build = service._build_request_async if asynchronous else service._build_request
    req = build(
        method=op["method"],
        path=op["path"],
        base_url=url,
        url_variables=None,
        request=request,
        request_body_required=op.get("required", False),
        request_has_path_params=bool(op.get("pathParams")),
        request_has_query_params=bool(op.get("query")),
        user_agent_header="user-agent",
        accept_header_value=op["accept"] if accept is None else accept.value,
        http_headers=http_headers,
        security=security,
        timeout_ms=timeout_ms,
        get_serialized_body=(lambda: encode(request)) if encode else None,
    )
    hook = HookContext(
        config=config,
        base_url=url or "",
        operation_id=op["id"],
        oauth2_scopes=None,
        security_source=get_security_from_env(security, models.Security),
        tags=tags,
        extensions={},
    )
    return dict(
        hook_ctx=hook,
        request=req,
        retry_config=retry,
        stream=stream,
        is_error_status_code=lambda code: 400 <= code < 600,
    )


def _select(response, bindings):
    for binding in bindings:
        if utils.match_response(response, binding.codes, binding.media):
            return binding
    return Reply("", "", "unexpected")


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
        raise binding.wrapper("API error occurred", response, response.text)
    if kind == "unexpected":
        raise models.APIDefaultError("Unexpected response received", response, response.text)
    value = unmarshal_json_response(binding.model, response)
    if kind == "error":
        raise binding.wrapper(value, response, response.text)
    if kind == "headers":
        return binding.wrapper(result=value, headers=utils.get_response_headers(response.headers))
    return value


def call(service, op, request, bindings, **options):
    response = service.do_request(**_prepare(service, op, request, False, **options))
    binding = _select(response, bindings)
    if binding.kind not in ("stream", "raw"):
        response.read()
    return _decode(service, response, binding, False)


async def call_async(service, op, request, bindings, **options):
    response = await service.do_request_async(**_prepare(service, op, request, True, **options))
    binding = _select(response, bindings)
    if binding.kind not in ("stream", "raw"):
        await response.aread()
    return _decode(service, response, binding, True)
