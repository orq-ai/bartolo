from __future__ import annotations

from typing import Callable

import httpx

from . import models
from ._hooks import SDKHooks
from ._version import __user_agent__, __version__, __openapi_doc_version__, __gen_version__, SERVERS
from .utils.logger import get_default_logger
from .httpclient import close_clients
from .utils.url import request_path


class SDKConfiguration:
    security: models.Security | Callable[[], models.Security] | None

    def __init__(
        self,
        client=None,
        client_supplied=None,
        async_client=None,
        async_client_supplied=None,
        debug_logger=None,
        security: models.Security | Callable[[], models.Security] | None = None,
        server_url: str | None = "",
        server_idx: int | None = 0,
        language="python",
        openapi_doc_version=__openapi_doc_version__,
        sdk_version=__version__,
        gen_version=__gen_version__,
        user_agent=__user_agent__,
        retry_config=None,
        timeout_ms=None,
        *,
        api_key: str | Callable[[], str | None] | None = None,
        url_params=None,
    ):
        self.language = language
        self.openapi_doc_version = openapi_doc_version
        self.sdk_version = sdk_version
        self.gen_version = gen_version
        self.server_idx = server_idx or 0
        self.server_url = server_url
        self.url_params = url_params or {}
        self.user_agent = user_agent
        self.retry_config = retry_config
        self.timeout_ms = timeout_ms
        self.debug_logger = debug_logger or get_default_logger()
        self.client_supplied = client is not None if client_supplied is None else client_supplied
        self.async_client_supplied = (
            async_client is not None if async_client_supplied is None else async_client_supplied
        )
        self._sync = client
        self._async = async_client
        self._hooks = SDKHooks()
        if self._hooks._init:
            self.server_url, self._sync = self._hooks.sdk_init(self.get_server_details()[0], self.client)
        if security is not None:
            self.security = security
        elif callable(api_key):
            self.security = lambda: models.Security(api_key=api_key())
        else:
            self.security = models.Security(api_key=api_key) if api_key is not None else None

    @property
    def hooks(self) -> SDKHooks:
        return self._hooks

    @property
    def client(self):
        if self._sync is None:
            self._sync = httpx.Client(follow_redirects=True)
        return self._sync

    @client.setter
    def client(self, value):
        self._sync = value

    @property
    def async_client(self):
        if self._async is None:
            self._async = httpx.AsyncClient(follow_redirects=True)
        return self._async

    @async_client.setter
    def async_client(self, value):
        self._async = value

    def get_server_details(self):
        url = self.server_url or SERVERS[self.server_idx]
        return request_path(url, self.url_params).removesuffix("/"), self.url_params

    def close(self):
        close_clients(self, self._sync, self.client_supplied, self._async, self.async_client_supplied)

    async def aclose(self):
        close_clients(self, self._sync, self.client_supplied, None, False)
        if self._async is not None and not self.async_client_supplied:
            await self._async.aclose()
            self._async = None
