"""Run unchanged against the published wheel and the replacement."""

import asyncio
import sys

from orq_ai_sdk import Orq, models


def verify(page: models.ListAgentsResponseBody):
    assert isinstance(page, models.ListAgentsResponseBody)
    assert page.object == "list" and not page.has_more and page.data == []


with Orq(server_url=sys.argv[1], api_key="test-token") as sdk:
    verify(sdk.agents.list(limit=2, starting_after="cursor+7", type_="internal"))
    search = sdk.websearch.search(provider="exa", query="test", limit=1)
    assert search.result.metadata.request_id == "r1"
    assert search.headers["x-orq-trace-id"][0] == "trace-local"


async def check():
    async with Orq(server_url=sys.argv[1], api_key="test-token") as sdk:
        verify(await sdk.agents.list_async(limit=2, starting_after="cursor+7", type_="internal"))


asyncio.run(check())
