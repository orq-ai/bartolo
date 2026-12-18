import asyncio
from typing import Protocol, runtime_checkable

import httpx


@runtime_checkable
class HttpClient(Protocol):
    def send(self, request: httpx.Request, *, stream: bool = False) -> httpx.Response: ...
    def build_request(self, method: str, url: str, **kwargs) -> httpx.Request: ...
    def close(self) -> None: ...


@runtime_checkable
class AsyncHttpClient(Protocol):
    async def send(self, request: httpx.Request, *, stream: bool = False) -> httpx.Response: ...
    def build_request(self, method: str, url: str, **kwargs) -> httpx.Request: ...
    async def aclose(self) -> None: ...


class ClientOwner(Protocol):
    client: HttpClient | None
    async_client: AsyncHttpClient | None


def close_clients(owner, sync_client, sync_client_supplied, async_client, async_client_supplied):
    """Close SDK-owned clients. An async context manager also waits for completion."""
    if sync_client is not None and not sync_client_supplied:
        sync_client.close()
        owner.client = None
    if async_client is not None and not async_client_supplied:
        owner.async_client = None
        try:
            loop = asyncio.get_running_loop()
        except RuntimeError:
            asyncio.run(async_client.aclose())
        else:
            loop.create_task(async_client.aclose())
