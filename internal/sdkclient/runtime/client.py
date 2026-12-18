from __future__ import annotations

import asyncio
import base64
import json
import time
from dataclasses import dataclass
from email.utils import parsedate_to_datetime
from functools import lru_cache
from typing import Any, AsyncIterator, Awaitable, Callable, Iterator, Mapping
from urllib.parse import quote, urlencode, urlsplit, urlunsplit

import httpx
from pydantic import TypeAdapter

from . import models

UNSET: Any = object()


@dataclass(frozen=True)
class RequestOptions:
    server_url: str | None = None
    headers: Mapping[str, str] | None = None
    timeout_ms: int | None = None
    retries: int | None = None


class APIError(Exception):
    def __init__(self, response: httpx.Response) -> None:
        super().__init__(f"HTTP {response.status_code}")
        self.status_code = response.status_code
        self.response = response
        self.headers = response.headers
        try:
            self.body = response.json()
        except ValueError:
            self.body = response.text


@lru_cache(maxsize=256)
def _adapter(typ: Any) -> TypeAdapter:
    adapter = TypeAdapter(typ)
    if not adapter.pydantic_complete:
        adapter.rebuild(_types_namespace=vars(models))
    return adapter


def _wire(value: Any, typ: Any) -> Any:
    if value is UNSET:
        return value
    adapter = _adapter(typ)
    parsed = adapter.validate_python(value)
    return adapter.dump_python(parsed, mode="python", by_alias=True, exclude_unset=True)


def _scalar(value: Any) -> str:
    return value if isinstance(value, str) else json.dumps(value, separators=(",", ":"))


def _entries(param: dict, value: Any) -> list[tuple[str, str]]:
    key, style = param["name"], param.get("style", "form")
    split = param["explode"] and param["in"] in ("query", "cookie")
    if isinstance(value, list):
        if split:
            return [(key, _scalar(v)) for v in value]
        sep = {"pipeDelimited": "|", "spaceDelimited": " "}.get(style, ",")
        return [(key, sep.join(map(_scalar, value)))]
    if isinstance(value, dict):
        if style == "deepObject":
            return [(f"{key}[{k}]", _scalar(v)) for k, v in value.items()]
        if split:
            return [(k, _scalar(v)) for k, v in value.items()]
        sep = "=" if param["explode"] else ","
        return [(key, ",".join(k + sep + _scalar(v) for k, v in value.items()))]
    return [(key, _scalar(value))]


def _body(content: dict, value: Any, headers: httpx.Headers) -> dict:
    encoding = content["encoding"]
    if encoding == "multipart":
        headers.pop("content-type", None)
        files = []
        for key, items in value.items():
            for item in items if isinstance(items, list) else [items]:
                part = (key, item) if isinstance(item, bytes) else (None, _scalar(item))
                files.append((key, part))
        return {"files": files}
    headers["content-type"] = content["media"]
    if encoding == "json":
        return {
            "content": json.dumps(value, ensure_ascii=False, separators=(",", ":"), allow_nan=False).encode()
        }
    if encoding == "form":
        pairs = [
            (key, _scalar(item))
            for key, items in value.items()
            for item in (items if isinstance(items, list) else [items])
        ]
        return {"content": urlencode(pairs).encode()}
    return {"content": value}


class _Decoder:
    def __init__(self, media: dict, typ: Any):
        self.media = media
        self.typ = typ
        self.data: list[str] = []
        self.event: str | None = None
        self.id: str | None = None
        self.retry: int | None = None
        self.done = False

    def feed(self, line: str) -> Any:
        value: Any
        if self.media["encoding"] == "json-lines":
            if not line.strip():
                return UNSET
            self.data.append(line)
        elif line:
            key, _, value = line.partition(":")
            value = value.removeprefix(" ")
            if key == "data":
                self.data.append(value)
            elif key == "event":
                self.event = value
            elif key == "id" and "\0" not in value:
                self.id = value
            elif key == "retry" and value.isascii() and value.isdigit():
                self.retry = int(value)
            return UNSET
        if not self.data:
            self.event = None
            return UNSET
        raw = "\n".join(self.data)
        self.data.clear()
        if raw == self.media.get("sentinel"):
            self.done = True
            return UNSET
        try:
            value = json.loads(raw)
        except ValueError:
            if self.media["encoding"] == "json-lines":
                raise
            value = raw
        event, self.event = self.event, None
        if self.media.get("envelope"):
            frame: dict[str, Any] = {"data": value}
            if event:
                frame["event"] = event
            if self.id:
                frame["id"] = self.id
            if self.retry is not None:
                frame["retry"] = self.retry
            value = frame
        return _adapter(self.typ).validate_python(value, context={"sdk_response": True})

    def read(self, response: httpx.Response) -> Iterator:
        try:
            for line in response.iter_lines():
                value = self.feed(line)
                if self.done:
                    return
                if value is not UNSET:
                    yield value
            value = self.feed("")
            if value is not UNSET:
                yield value
        finally:
            response.close()

    async def read_async(self, response: httpx.Response) -> AsyncIterator:
        try:
            async for line in response.aiter_lines():
                value = self.feed(line)
                if self.done:
                    return
                if value is not UNSET:
                    yield value
            value = self.feed("")
            if value is not UNSET:
                yield value
        finally:
            await response.aclose()


def _result(op: dict, types: dict, response: httpx.Response) -> tuple[dict, Any]:
    status = str(response.status_code)
    if status not in types:
        status = "2XX"
    return op["results"].get(status) or {}, types.get(status)


def _decode(response: httpx.Response, media: dict, typ: Any) -> Any:
    if not response.is_success:
        raise APIError(response)
    if not media or response.status_code == 204 or response.request.method == "HEAD":
        return None
    if media["encoding"] == "json":
        return _adapter(typ).validate_json(response.content, context={"sdk_response": True})
    if media["encoding"] == "text":
        return response.text
    return response.content


def _retry_delay(response: httpx.Response, attempt: int) -> float | None:
    if response.status_code not in (408, 429, 500, 502, 503, 504):
        return None
    header = response.headers.get("retry-after", "").strip()
    if header:
        try:
            if header.isascii() and header.isdigit():
                delay = float(header)
            else:
                delay = parsedate_to_datetime(header).timestamp() - time.time()
            return None if delay > 60 else max(0, delay)
        except (ValueError, TypeError, OverflowError, OSError):
            pass
    return min(0.1 * 2 ** min(attempt, 6), 5)


class Runtime:
    def __init__(
        self,
        api_key: str | Callable[[], str] | None,
        server_url: str,
        user_agent: str,
        credentials: Mapping[str, str] | None,
        headers: Mapping[str, str] | None,
        timeout_ms: int | None,
        default_timeout: int,
        retries: int,
        client: httpx.Client | None,
        async_client: httpx.AsyncClient | None,
    ):
        self.api_key = api_key
        self.server_url = server_url
        self.user_agent = user_agent
        self.credentials = credentials or {}
        self.headers = headers
        self.timeout_ms = timeout_ms
        self.default_timeout = default_timeout
        self.retries = retries
        self.client = client
        self.async_client = async_client
        self.own_client = client is None
        self.own_async = async_client is None
        self.dispatch: Callable[[str, httpx.Request], httpx.Response] | None = None
        self.dispatch_async: Callable[[str, httpx.Request], Awaitable[httpx.Response]] | None = None

    def close(self) -> None:
        if self.own_client and self.client is not None:
            self.client.close()

    async def aclose(self) -> None:
        self.close()
        if self.own_async and self.async_client is not None:
            await self.async_client.aclose()

    def _prepare(self, op: dict, args: dict, options: RequestOptions | None) -> tuple[dict, int]:
        options = options or RequestOptions()
        base = urlsplit(options.server_url or self.server_url)
        if base.scheme not in ("http", "https") or not base.netloc:
            raise ValueError("Set server_url to an HTTP(S) endpoint")
        path = op["path"]
        if not path.startswith("/") or "?" in path or "#" in path:
            raise ValueError("Invalid operation path")
        headers = httpx.Headers(self.headers or {})
        headers.setdefault("User-Agent", self.user_agent)
        if op.get("accept"):
            headers["Accept"] = op["accept"]
        query = list(httpx.QueryParams(base.query).multi_items())
        cookies = []

        def put(location: str, key: str, item: str) -> None:
            nonlocal path
            if location == "path":
                if not item or item in (".", ".."):
                    raise ValueError(f"Invalid path parameter {key}")
                path = path.replace("{" + key + "}", quote(item, safe=""))
            elif location == "query":
                query.append((key, item))
            elif location == "header":
                headers[key] = item
            elif location == "cookie":
                cookies.append(key + "=" + quote(item, safe=""))

        for param in op.get("params", []):
            value = _wire(*args[param["key"]])
            if value is UNSET:
                if param.get("required"):
                    raise ValueError(f"Missing parameter {param['key']}")
                continue
            for key, item in _entries(param, value):
                put(param["in"], key, item)
        if "{" in path or "}" in path:
            raise ValueError("Unresolved path parameter")
        choices = op.get("security", [])
        for group in choices:
            if not group:
                continue
            if not all(
                c["in"] and (c["id"] in self.credentials or (len(group) == 1 and self.api_key)) for c in group
            ):
                continue
            for c in group:
                source = self.credentials.get(c["id"]) or self.api_key
                token = source() if callable(source) else source
                if not token:
                    raise ValueError("Missing credential " + c["id"])
                if c.get("scheme") == "Basic":
                    token = base64.b64encode(token.encode()).decode()
                prefix = str(c["scheme"]) + " " if c.get("scheme") else ""
                put(c["in"], c["name"], prefix + token)
            break
        else:
            if choices and [] not in choices:
                raise ValueError("Missing required credentials")
        if cookies:
            headers["Cookie"] = "; ".join(cookies)
        body = {}
        if "body" in op:
            value = _wire(*args["body"])
            if value is not UNSET:
                body = _body(op["body"], value, headers)
            elif op.get("required"):
                raise ValueError("Missing request body")
        headers.update(options.headers or {})
        timeout = options.timeout_ms if options.timeout_ms is not None else self.timeout_ms
        if timeout is None:
            timeout = op.get("timeout", self.default_timeout)
        retries = options.retries if options.retries is not None else self.retries
        if op["method"] not in ("GET", "HEAD", "OPTIONS", "PUT", "DELETE"):
            retries = 0
        url = urlunsplit((base.scheme, base.netloc, base.path.rstrip("/") + path, "", ""))
        kwargs = {
            "method": op["method"],
            "url": url,
            "headers": headers,
            "params": query,
            "timeout": timeout / 1000 if timeout else None,
            **body,
        }
        return kwargs, max(0, retries)

    def call(self, op: dict, args: dict, types: dict, options: RequestOptions | None) -> Any:
        kwargs, retries = self._prepare(op, args, options)
        if self.client is None:
            self.client = httpx.Client()
        attempt = 0
        while True:
            request = self.client.build_request(**kwargs)
            if self.dispatch is None:
                response = self.client.send(request, stream=True)
            else:
                response = self.dispatch(op["id"], request)
            delay = _retry_delay(response, attempt)
            if attempt >= retries or delay is None:
                break
            attempt += 1
            response.close()
            time.sleep(delay)
        media, typ = _result(op, types, response)
        if response.is_success and media.get("encoding") in ("event-stream", "json-lines"):
            return _Decoder(media, typ).read(response)
        try:
            response.read()
            return _decode(response, media, typ)
        finally:
            response.close()

    async def call_async(self, op: dict, args: dict, types: dict, options: RequestOptions | None) -> Any:
        kwargs, retries = self._prepare(op, args, options)
        if self.async_client is None:
            self.async_client = httpx.AsyncClient()
        attempt = 0
        while True:
            request = self.async_client.build_request(**kwargs)
            if self.dispatch_async is None:
                response = await self.async_client.send(request, stream=True)
            else:
                response = await self.dispatch_async(op["id"], request)
            delay = _retry_delay(response, attempt)
            if attempt >= retries or delay is None:
                break
            attempt += 1
            await response.aclose()
            await asyncio.sleep(delay)
        media, typ = _result(op, types, response)
        if response.is_success and media.get("encoding") in ("event-stream", "json-lines"):
            return _Decoder(media, typ).read_async(response)
        try:
            await response.aread()
            return _decode(response, media, typ)
        finally:
            await response.aclose()
