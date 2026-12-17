"""An import and behavior check for applications using the SDK's public helpers."""

import asyncio
import json
from decimal import Decimal

import httpx
from orq_ai_sdk import SERVERS, UNSET, InvokeDeploymentRequest, models, types, utils


assert models.InvokeDeploymentRequest is InvokeDeploymentRequest
assert SERVERS and UNSET is types.UNSET and types.current_exclude_none() is None
params = models.ListDeploymentVersionsRequest(key_or_id="demo", starting_after="cursor+7")
assert utils.get_query_params(params) == {"limit": ["10"], "starting_after": ["cursor+7"]}
assert (
    utils.generate_url("https://local/", "/deployments/{keyOrID}", params) == "https://local/deployments/demo"
)
assert utils.get_headers(params) == {}
assert utils.get_query_params(params, allow_empty_value=["ending_before"])["ending_before"] == [""]
assert utils.get_security(models.Security(api_key="Bearer s")) == ({"Authorization": "Bearer s"}, {})
assert utils.get_security(models.Security(api_key="s")) == ({"Authorization": "Bearer s"}, {})
assert utils.get_security(models.Security(api_key="s"), []) == ({}, {})
data = {"key": "demo", "inputs": {"x": 2}}
payload = utils.serialize_request_body(data, False, False, "json", InvokeDeploymentRequest)
assert payload.media_type == "application/json"
assert json.loads(payload.content) == {**data, "stream": False}
assert payload.content == utils.marshal_json(InvokeDeploymentRequest(**data), InvokeDeploymentRequest)
assert utils.unmarshal_json(payload.content, InvokeDeploymentRequest) == utils.unmarshal(
    data, InvokeDeploymentRequest
)
assert utils.serialize_decimal(True)(utils.validate_decimal(3.2)) == "3.2"
assert utils.validate_decimal("2.00") == Decimal("2.00")
assert utils.serialize_int(False)(utils.validate_int("123")) == 123
assert utils.serialize_float(True)(utils.validate_float("3.4")) == "3.4"
upload = models.CreateTranscriptionRequestBody(
    model="whisper-1",
    file={"file_name": "audio.wav", "content": b"wav", "content_type": "audio/wav"},
    timestamp_granularities=["word", "segment"],
)
form = utils.serialize_request_body(upload, False, False, "multipart", type(upload))
assert form.files == [("file", ("audio.wav", b"wav", "audio/wav"))]
assert form.data["timestamp_granularities[]"] == ["word", "segment"]
response = httpx.Response(200, json=data)
assert utils.match_response(response, ["2XX"], "application/json")
assert utils.stream_to_bytes(response) == response.content
assert utils.get_response_headers(httpx.Headers([("x-trace", "a"), ("x-trace", "b")])) == {
    "x-trace": ["a, b"]
}
policy = utils.Retries(utils.RetryConfig("backoff", utils.BackoffStrategy(1, 10, 2, 2000), False), ["503"])
attempts = iter([httpx.Response(503), response])
assert utils.retry(lambda: next(attempts), policy) is response


async def check():
    attempts = iter([httpx.Response(503), response])

    async def send():
        return next(attempts)

    assert await utils.retry_async(send, policy) is response
    assert await utils.stream_to_text_async(response) == response.text


asyncio.run(check())
