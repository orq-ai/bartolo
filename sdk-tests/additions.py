"""Verify added operations with the existing client's transport and credentials."""

import asyncio

import httpx
from orq_ai_sdk import Orq
from orq_ai_sdk.additional.models import AgentsStatusResponse


async def check():
    paths = []

    def respond(request: httpx.Request):
        assert request.headers["authorization"] == "Bearer test"
        assert request.url.host == "test.invalid"
        assert request.url.params["filter_string"] == "a+b"
        if request.headers["accept"] == "text/event-stream":
            assert request.url.path == "/v2/agents/status"
            return httpx.Response(
                200,
                text='id: 42\nevent: ready\nretry: 500\ndata: {"is_ready":true}\n\ndata: [DONE]\n\ndata: {}\n\n',
            )
        paths.append(request.url.path)
        return httpx.Response(200, json={"is_ready": True})

    transport = httpx.MockTransport(respond)
    with httpx.Client(transport=transport) as sync:
        async with httpx.AsyncClient(transport=transport) as asynchronous:
            sdk = Orq(
                server_url="https://test.invalid",
                api_key=lambda: "test",
                client=sync,
                async_client=asynchronous,
            )
            assert callable(sdk.agents.list)
            first: AgentsStatusResponse = sdk.agents.status(filter_string="a+b")
            assert isinstance(first, AgentsStatusResponse) and first.is_ready
            [event] = sdk.agents.status_stream(filter_string="a+b")
            assert event.data.is_ready and event.id == "42" and event.event == "ready" and event.retry == 500
            assert (await sdk.agents.responses.status_async(filter_string="a+b")).is_ready
            assert sdk.agents.revisions.get(filter_string="a+b").is_ready
            assert (await sdk.history.get_async(filter_string="a+b")).is_ready
            assert paths == [
                "/v2/agents/status",
                "/v2/agents.responses/status",
                "/v2/agents.revisions/get",
                "/v2/history/get",
            ]


asyncio.run(check())
