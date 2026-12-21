from dataclasses import dataclass
from typing import Any, Protocol

import httpx


@dataclass
class HookContext:
    config: Any
    base_url: str
    operation_id: str
    oauth2_scopes: list[str] | None = None
    security_source: Any = None
    tags: list[str] | None = None
    extensions: dict | None = None


class BeforeRequestContext(HookContext):
    def __init__(self, hook_ctx):
        super().__init__(**vars(hook_ctx))


class AfterSuccessContext(BeforeRequestContext):
    pass


class AfterErrorContext(BeforeRequestContext):
    pass


class SDKInitHook(Protocol):
    def sdk_init(self, base_url, client): ...


class BeforeRequestHook(Protocol):
    def before_request(
        self, hook_ctx: BeforeRequestContext, request: httpx.Request
    ) -> httpx.Request | Exception: ...


class AfterSuccessHook(Protocol):
    def after_success(
        self, hook_ctx: AfterSuccessContext, response: httpx.Response
    ) -> httpx.Response | Exception: ...


class AfterErrorHook(Protocol):
    def after_error(
        self, hook_ctx: AfterErrorContext, response: httpx.Response | None, error: Exception | None
    ) -> tuple[httpx.Response | None, Exception | None]: ...


class Hooks(Protocol):
    def register_sdk_init_hook(self, hook: SDKInitHook): ...
    def register_before_request_hook(self, hook: BeforeRequestHook): ...
    def register_after_success_hook(self, hook: AfterSuccessHook): ...
    def register_after_error_hook(self, hook: AfterErrorHook): ...
