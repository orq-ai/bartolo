"""Verify added operations with the existing client's transport and credentials."""

import asyncio
import json

import httpx
from pydantic import ValidationError
from orq_ai_sdk import Orq
from orq_ai_sdk.models import (
    DeliveryOptions,
    DeliveryOptionsTypedDict,
    ResponseValidationError,
    RetrieveAgentRequestError422,
)
from orq_ai_sdk.additional import RequestOptions
from orq_ai_sdk.additional.models import AgentsStatusResponse


async def check():
    paths = []
    calls = []

    def respond(request: httpx.Request):
        assert request.headers["authorization"] == "Bearer test"
        assert request.url.host == "test.invalid"
        if request.url.path == "/v2/pii/capabilities":
            return httpx.Response(200, json={"languages": [request.url.params.get("dry_run", "default")]})
        if request.url.path == "/v2/agents/demo":
            assert request.url.params.get_list("extra_fields") == ["cost,usage"]
            return httpx.Response(422, json={"detail": "Unsupported fields"})
        if request.url.path == "/v2/deployments/invoke":
            calls.append(request)
            value = json.loads(request.content)
            assert request.url.params.get("dry_run") == ("true" if value["key"] == "demo" else None)
            assert "dry_run" not in value
            assert request.headers["x-check"] == "evolution"
            assert request.headers["x-orq-contact-id"] == "local"
            assert "environment" not in request.headers and value["context"]["environments"] == "test"
            assert value["delivery_options"] == {
                "client_tag": "alpha",
                "attemptCount": 4,
                "mode": "normal",
                "supported": {"region_entities": {"eu": {"entities": ["email"]}}},
                "labels": ["one"],
            }
            receipt = value["delivery_options"]
            if value["key"] == "invalid":
                receipt["attemptCount"] = 3
            return httpx.Response(
                200,
                json={
                    "id": "01ARZ3NDEKTSV4RRFFQ69G5FAV",
                    "created": "2025-01-01T00:00:00Z",
                    "object": "chat",
                    "model": "demo",
                    "provider": "openai",
                    "is_final": True,
                    "telemetry": {"trace_id": "t", "span_id": "s"},
                    "choices": [],
                    "delivery_receipt": receipt,
                },
            )
        assert request.url.params["filter_string"] == "a+b"
        if request.url.path in ("/v2/agents/status", "/v2/agents.responses/status"):
            assert request.headers["x-orq-contact-id"] == "local"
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
            assert sdk.pii.capabilities().languages == ["default"]
            assert (await sdk.pii.capabilities_async(dry_run=False)).languages == ["false"]
            try:
                await sdk.agents.retrieve_async(agent_key="demo", extra_fields=["cost", "usage"])
            except RetrieveAgentRequestError422 as error:
                assert error.data.detail == "Unsupported fields"
            else:
                raise AssertionError("Missing typed error")
            options: DeliveryOptionsTypedDict = {
                "client_tag": "alpha",
                "attempt_count": 4,
                "mode": "normal",
                "supported": {"region_entities": {"eu": {"entities": ["email"]}}},
                "labels": ["one"],
            }
            for bad in [
                {"client_tag": "x"},
                {"client_tag": "testvalue"},
                {"client_tag": "123"},
                {"attempt_count": 1},
                {"attempt_count": 10},
                {"attempt_count": 3},
                {"mode": "slow"},
                {"labels": []},
                {"labels": ["a", "b", "c"]},
            ]:
                try:
                    sdk.deployments.invoke(key="invalid", delivery_options={**options, **bad})
                except ValidationError:
                    continue
                raise AssertionError(f"unvalidated request field {bad}")
            assert not calls
            headers = {"x-check": "evolution", "environment": "test", "contactId": "local"}
            result = sdk.deployments.invoke(
                key="demo", delivery_options=options, dry_run=True, http_headers=headers
            )
            assert isinstance(result.delivery_receipt, DeliveryOptions)
            assert result.delivery_receipt.attempt_count == 4
            assert result.delivery_receipt.supported.region_entities["eu"].entities == ["email"]
            try:
                await sdk.deployments.invoke_async(
                    key="invalid", delivery_options=DeliveryOptions(**options), http_headers=headers
                )
            except ResponseValidationError:
                pass
            else:
                raise AssertionError("unvalidated response")
            assert len(calls) == 2
            assert callable(sdk.agents.list)
            custom = RequestOptions(headers={"contactId": "local"})
            first: AgentsStatusResponse = sdk.agents.status(filter_string="a+b", options=custom)
            assert isinstance(first, AgentsStatusResponse) and first.is_ready
            [event] = sdk.agents.status_stream(filter_string="a+b", options=custom)
            assert event.data.is_ready and event.id == "42" and event.event == "ready" and event.retry == 500
            assert (await sdk.agents.responses.status_async(filter_string="a+b", options=custom)).is_ready
            assert sdk.agents.revisions.get(filter_string="a+b").is_ready
            assert (await sdk.history.get_async(filter_string="a+b")).is_ready
            assert paths == [
                "/v2/agents/status",
                "/v2/agents.responses/status",
                "/v2/agents.revisions/get",
                "/v2/history/get",
            ]


asyncio.run(check())
