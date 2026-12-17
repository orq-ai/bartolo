import json
from typing import Generic, TypeVar

T = TypeVar("T")


class _Messages:
    def __init__(self, sentinel, required):
        self.sentinel = sentinel
        self.required = required
        self.data = []
        self.fields = {}
        self.done = False

    def feed(self, line):
        if line:
            key, _, value = line.partition(":")
            value = value.removeprefix(" ")
            if key == "data":
                self.data.append(value)
            elif key in ("event", "id"):
                self.fields[key] = value
            elif key == "retry" and value.isdigit():
                self.fields[key] = int(value)
            return None
        event, self.fields = self.fields, {}
        lines, self.data = self.data, []
        if not lines:
            return event if event and not self.required else None
        text = "\n".join(lines)
        if self.sentinel and text == self.sentinel:
            self.done = True
            return None
        if text:
            event["data"] = json.loads(text)
        return event


class EventStream(Generic[T]):
    def __init__(self, response, decoder, *, sentinel=None, client_ref=None, data_required=True):
        self.response = response
        self._client = client_ref
        self._events = self._iter(decoder, _Messages(sentinel, data_required))

    def _iter(self, decoder, messages):
        try:
            for line in self.response.iter_lines():
                value = messages.feed(line)
                if messages.done:
                    return
                if value is not None:
                    yield decoder(value)
            value = messages.feed("")
            if value is not None:
                yield decoder(value)
        finally:
            self.response.close()

    def __iter__(self):
        return self

    def __next__(self) -> T:
        return next(self._events)

    def close(self):
        self._events.close()
        self.response.close()

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        self.close()


class EventStreamAsync(Generic[T]):
    def __init__(self, response, decoder, *, sentinel=None, client_ref=None, data_required=True):
        self.response = response
        self._client = client_ref
        self._events = self._iter(decoder, _Messages(sentinel, data_required))

    async def _iter(self, decoder, messages):
        try:
            async for line in self.response.aiter_lines():
                value = messages.feed(line)
                if messages.done:
                    return
                if value is not None:
                    yield decoder(value)
            value = messages.feed("")
            if value is not None:
                yield decoder(value)
        finally:
            await self.response.aclose()

    def __aiter__(self):
        return self

    async def __anext__(self) -> T:
        return await anext(self._events)

    async def aclose(self):
        await self._events.aclose()
        await self.response.aclose()

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        await self.aclose()
