"""Runtime checks using mock transports. No API credentials or server needed."""

import asyncio
import json
from urllib.parse import parse_qs

import httpx
from pydantic import ValidationError
from demo_sdk import APIError, Demo, models
from forms_sdk import FormsClient


def handle_form(req: httpx.Request) -> httpx.Response:
    calls.append(req)
    assert req.headers.get("X-Key") == key
    assert parse_qs(req.content.decode()) == {"meta": ['{"k":"v"}'], "list": ["a", "b"]}
    return httpx.Response(204)


for key in (None, "K"):
    calls = []
    with httpx.Client(transport=httpx.MockTransport(handle_form)) as transport:
        with FormsClient(client=transport, server_url="https://local.invalid", api_key=key) as forms:
            valid = {"meta": {"k": "v"}, "list_": ["a", "b"]}
            for bad in [
                {"list_": []},
                {"list_": ["a", "b", "c"]},
                {"list_": ["42"]},
                {"str_": "x"},
                {"str_": "toolong"},
                {"str_": None},
                {"extra": True},
                {"meta": {"k": 3}},
            ]:
                try:
                    forms.forms.submit(body={**valid, **bad})
                except ValidationError:
                    continue
                raise AssertionError(f"unvalidated request field {bad}")
            for n in (0, 3, 8, 2.5):
                try:
                    forms.forms.submit(body=valid, attempts=n)
                except ValidationError:
                    continue
                raise AssertionError(f"unvalidated query parameter {n}")
            assert not calls
            forms.forms.submit(body=valid, attempts=2)

attempts = 0
limited = 0
widget = {
    "id": "x",
    "kind": "gizmo",
    "shape": {"type": "circle", "radius": 2},
    "from": "wire",
    "future": "ok",
}


def handle(req: httpx.Request) -> httpx.Response:
    global attempts, limited
    if req.url.path == "/v1/widgets/malformed":
        return httpx.Response(200, json={**widget, "shape": {"type": "circle", "radius": "wide"}})
    if req.url.raw_path == b"/v1/widgets/a%2Fb?verbose=yes":
        assert "Authorization" not in req.headers
        return httpx.Response(200, json=widget)
    assert req.headers["authorization"] == "Bearer fake"
    if req.url.path == "/v1/widgets/x/events":
        assert req.headers["accept"] == "text/event-stream"
        return httpx.Response(
            200, text='event: message\r\ndata: {"type":"ready"}\r\n\r\ndata: [DONE]\n\ndata: {}\n\n'
        )
    if req.url.path == "/v1/files":
        assert b'name="file"' in req.content and b"test contents" in req.content
        return httpx.Response(200, text='{"type":"a"}\n{"type":"b"}')
    assert req.url.path == "/v1/widgets"
    if req.method == "POST":
        assert json.loads(req.content) == {"name": "demo", "webhook_url": "https://local.invalid/"}
        return httpx.Response(201, json=widget)
    if req.url.params.get("limit") == "0":
        return httpx.Response(422, json={"message": "invalid"})
    if req.url.params.get("limit") == "99":
        limited += 1
        return httpx.Response(429, json={"message": "slow down"}, headers={"retry-after": "100000"})
    if req.url.params.get("limit") == "1":
        assert req.url.params["tags"] == "a,b"
        return httpx.Response(
            200, json={"data": [widget], "has_more": req.url.params.get("starting_after") != "x"}
        )
    assert req.url.params["starting_after"] == "a+b" and req.url.params["tags"] == "a,b"
    attempts += 1
    if attempts == 1:
        return httpx.Response(503)
    return httpx.Response(200, json={"data": [widget], "has_more": False})


options = {"api_key": "fake", "server_url": "https://local.invalid/v1"}
with httpx.Client(transport=httpx.MockTransport(handle)) as http:
    with Demo(client=http, **options) as client:
        assert not hasattr(client.widgets.get, "__deprecated__")
        for method in (
            client.widget_admin.delete_widgets_widget_id,
            client.widget_admin.delete_widgets_widget_id_async,
        ):
            assert "deprecated" in method.__deprecated__
        try:
            client.widgets.get(widget_id="malformed", verbose="yes")
        except ValidationError as error:
            assert "radius" in str(error)
        else:
            raise AssertionError("unvalidated response")
        page = client.widgets.list(starting_after="a+b", tags=["a", "b"])
        assert attempts == 2 and isinstance(page, models.ListWidgetsResponse)
        assert not page.has_more and page.data[0].source == "wire" and page.data[0].future == "ok"
        assert isinstance(page.data[0].shape, models.Circle)
        assert [p.has_more for p in client.widgets.list_pages(limit=1, tags=["a", "b"])] == [True, False]
        try:
            client.widgets.list(limit=99)
        except APIError as exc:
            assert exc.status_code == 429 and limited == 1
        else:
            raise AssertionError("expected rate limit")
        body: models.WidgetInputTypedDict = {"name": "demo", "webhook_url": "https://local.invalid/"}
        assert client.widgets.create_one(body=body).id == "x"
        assert client.widgets.get(widget_id="a/b", verbose="yes").kind == "gizmo"
        assert [x.type for x in client.widgets.events.stream(widget_id="x")] == ["ready"]
        assert [x.type for x in client.files.upload(body={"file": b"test contents"})] == ["a", "b"]
        try:
            client.widgets.list(limit=0)
        except APIError as exc:
            assert exc.status_code == 422 and exc.body == {"message": "invalid"}
        else:
            raise AssertionError("expected APIError")
    assert not http.is_closed


async def run():
    async with httpx.AsyncClient(transport=httpx.MockTransport(handle)) as http:
        async with Demo(async_client=http, **options) as client:
            page = await client.widgets.list_async(starting_after="a+b", tags=["a", "b"])
            assert page.data[0].source == "wire"
            pages = client.widgets.list_pages_async(limit=1, tags=["a", "b"])
            assert [p.has_more async for p in pages] == [True, False]
            events = await client.widgets.events.stream_async(widget_id="x")
            assert [x.type async for x in events] == ["ready"]
        assert not http.is_closed


asyncio.run(run())
