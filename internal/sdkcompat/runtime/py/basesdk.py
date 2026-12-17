from collections.abc import Callable
from copy import copy

import httpx

from ._hooks import HookContext
from .utils import run_sync_in_thread
from .utils.retries import Retries, RetryConfig, retry, retry_async
from .sdkconfiguration import SDKConfiguration
from .utils.url import template_url


class BaseSDK:
    def __init__(self, sdk_config: SDKConfiguration, parent_ref: object | None = None) -> None:
        self.sdk_configuration = sdk_config
        self.parent_ref = parent_ref

    def _get_url(self, server_url=None, url_params=None):
        default_url, variables = self.sdk_configuration.get_server_details()
        return template_url(server_url or default_url, variables if url_params is None else url_params)

    def _before(self, hook_ctx, request):
        config = self.sdk_configuration
        # A hook may consume headers (e.g. environment) while rewriting a body.
        # Keep the original request intact in case of a retry.
        attempt = copy(request)
        # HTTPX omits the body stream when copying a Request.
        attempt.stream = request.stream
        attempt.headers = httpx.Headers(request.headers)
        attempt.extensions = request.extensions.copy()
        updated = config.hooks.before_request(hook_ctx, attempt)
        if "timeout" in request.extensions:
            updated.extensions.setdefault("timeout", request.extensions["timeout"])
        config.debug_logger.debug("Request %s %s", updated.method, hook_ctx.operation_id)
        return updated

    def _after(self, hook_ctx, response, is_error_status_code):
        config = self.sdk_configuration
        config.debug_logger.debug("Response %s %s", hook_ctx.operation_id, response.status_code)
        if not is_error_status_code(response.status_code):
            return config.hooks.after_success(hook_ctx, response)
        return self._recover(hook_ctx, response, None)

    def _recover(self, context, response, error):
        result, cause = self.sdk_configuration.hooks.after_error(context, response, error)
        if cause is not None:
            raise cause
        if result is None:
            if error is not None:
                raise error
            raise RuntimeError("The error hook returned neither a response nor an exception")
        return result

    def do_request(
        self,
        hook_ctx: HookContext,
        request: httpx.Request,
        is_error_status_code: Callable[[int], bool],
        stream: bool = False,
        retry_config: tuple[RetryConfig, list[str]] | None = None,
    ) -> httpx.Response:
        def send():
            outgoing = self._before(hook_ctx, request)
            return self.sdk_configuration.client.send(outgoing, stream=stream)

        try:
            response = send() if retry_config is None else retry(send, Retries(*retry_config))
        except httpx.TransportError as error:
            return self._recover(hook_ctx, None, error)
        return self._after(hook_ctx, response, is_error_status_code)

    async def do_request_async(
        self,
        hook_ctx: HookContext,
        request: httpx.Request,
        is_error_status_code: Callable[[int], bool],
        stream: bool = False,
        retry_config: tuple[RetryConfig, list[str]] | None = None,
    ) -> httpx.Response:
        async def send():
            outgoing = await run_sync_in_thread(self._before, hook_ctx, request)
            return await self.sdk_configuration.async_client.send(outgoing, stream=stream)

        try:
            response = await send() if retry_config is None else await retry_async(send, Retries(*retry_config))
        except httpx.TransportError as error:
            return self._recover(hook_ctx, None, error)
        return self._after(hook_ctx, response, is_error_status_code)
