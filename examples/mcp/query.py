# MB_KEY: independent mcp_ credential for one business (v0.5.0+).
"""uv run --python 3.12 --with 'mcp>=1.23,<2' query.py"""
import asyncio
import json
import os

from mcp import ClientSession
from mcp.client.streamable_http import streamablehttp_client


async def main():
    origin = os.environ["MB_ORIGIN"].rstrip("/")
    headers = {"Authorization": "Bearer " + os.environ["MB_KEY"]}
    async with streamablehttp_client(origin + "/mcp", headers=headers) as (read, write, _):
        async with ClientSession(read, write) as session:
            await session.initialize()
            print([tool.name for tool in (await session.list_tools()).tools])
            result = await session.call_tool("get_bars", {
                "symbol": "NVDA", "interval": "1d", "limit": 1000,
                "from": "2026-08-03T00:00:00Z", "to": "2026-08-10T00:00:00Z",
            })
            if result.isError:
                raise RuntimeError(result.content)
            data = result.structuredContent or json.loads(result.content[0].text)
            print(data["source"], len(data["bars"]), data.get("warning"))
            print(data["bars"][-1:])


if __name__ == "__main__":
    asyncio.run(main())
