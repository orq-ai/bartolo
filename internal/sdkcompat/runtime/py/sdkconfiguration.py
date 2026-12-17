import httpx

from . import models
from ._hooks import SDKHooks
from ._version import __user_agent__, SERVERS
from .utils.logger import get_default_logger
from .utils.url import template_url


class SDKConfiguration:
    def __init__(
        self,
        *,
        api_key=None,
        server_url=None,
        server_idx=None,
        url_params=None,
        client=None,
        async_client=None,
        retry_config=None,
        timeout_ms=None,
        debug_logger=None,
        user_agent=__user_agent__,
        security=None,
    ):
        self.server_idx = server_idx or 0
        self.server_url = server_url
        self.url_params = url_params or {}
        self.user_agent = user_agent
        self.retry_config = retry_config
        self.timeout_ms = timeout_ms
        self.debug_logger = debug_logger or get_default_logger()
        self.client_supplied = client is not None
        self.async_client_supplied = async_client is not None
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
    def client(self):
        if self._sync is None:
            self._sync = httpx.Client(follow_redirects=True)
        return self._sync

    @property
    def async_client(self):
        if self._async is None:
            self._async = httpx.AsyncClient(follow_redirects=True)
        return self._async

    def get_server_details(self):
        url = self.server_url or SERVERS[self.server_idx]
        return template_url(url, self.url_params), self.url_params

    def close(self):
        if self._sync is not None and not self.client_supplied:
            self._sync.close()
            self._sync = None

    async def aclose(self):
        self.close()
        if self._async is not None and not self.async_client_supplied:
            await self._async.aclose()
            self._async = None
