"""HTTPX streaming support shared by the sync and async clients."""

import json
from dataclasses import dataclass
from typing import Any, AsyncGenerator, Callable, Generator, Generic, TypeVar

import httpx

T = TypeVar("T")


@dataclass
class ServerEvent:
    id: str | None = None
    event: str | None = None
    data: Any = None
    retry: int | None = None


class _Messages:
    """HTTPX joins split UTF-8 characters and normalizes CR, LF and CRLF."""

    def __init__(self, sentinel, required):
        self.sentinel = sentinel
        self.required = required
        self.data = []
        self.fields = {}
        self.last_id = None
        self.first = True
        self.done = False

    def feed(self, line):
        if self.first:
            line = line.removeprefix("\ufeff")
            self.first = False
        if line:
            key, _, value = line.partition(":")
            value = value.removeprefix(" ")
            if key == "data":
                self.data.append(value)
            elif key == "id" and "\x00" not in value:
                self.fields[key] = self.last_id = value
            elif key == "event":
                self.fields[key] = value
            elif key == "retry" and value.isascii() and value.isdecimal():
                self.fields[key] = int(value)
            return None

        event, self.fields = self.fields, {}
        lines, self.data = self.data, []
        if not lines and (not event or self.required):
            return None
        if self.last_id is not None:
            event["id"] = self.last_id
        if lines:
            text = "\n".join(lines)
            if self.sentinel and text == self.sentinel:
                self.done = True
                return None
            try:
                event["data"] = json.loads(text)
            except json.JSONDecodeError:
                event["data"] = text
        return json.dumps(event)


def stream_events(
    response: httpx.Response,
    decoder: Callable[[str], T],
    sentinel: str | None = None,
    data_required: bool = True,
) -> Generator[T, None, None]:
    messages = _Messages(sentinel, data_required)
    try:
        for line in response.iter_lines():
            value = messages.feed(line)
            if messages.done:
                return
            if value is not None:
                yield decoder(value)
        value = messages.feed("")
        if value is not None:
            yield decoder(value)
    finally:
        response.close()


async def stream_events_async(
    response: httpx.Response,
    decoder: Callable[[str], T],
    sentinel: str | None = None,
    data_required: bool = True,
) -> AsyncGenerator[T, None]:
    messages = _Messages(sentinel, data_required)
    try:
        async for line in response.aiter_lines():
            value = messages.feed(line)
            if messages.done:
                return
            if value is not None:
                yield decoder(value)
        value = messages.feed("")
        if value is not None:
            yield decoder(value)
    finally:
        await response.aclose()


class EventStream(Generic[T]):
    def __init__(self, response, decoder, sentinel=None, client_ref=None, data_required=True):
        self.response = response
        self.client_ref = client_ref
        self.generator = stream_events(response, decoder, sentinel, data_required)

    def __iter__(self):
        return self

    def __next__(self) -> T:
        return next(self.generator)

    def close(self):
        self.generator.close()
        if not self.response.is_closed:
            self.response.close()

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        self.close()


class EventStreamAsync(Generic[T]):
    def __init__(self, response, decoder, sentinel=None, client_ref=None, data_required=True):
        self.response = response
        self.client_ref = client_ref
        self.generator = stream_events_async(response, decoder, sentinel, data_required)

    def __aiter__(self):
        return self

    async def __anext__(self) -> T:
        return await anext(self.generator)

    async def close(self):
        await self.generator.aclose()
        if not self.response.is_closed:
            await self.response.aclose()

    async def aclose(self):
        await self.close()

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        await self.close()
