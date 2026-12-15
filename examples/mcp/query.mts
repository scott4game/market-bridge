// MB_KEY: independent mcp_ credential for one business (v0.5.0+).
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";

const { MB_KEY, MB_ORIGIN } = process.env;
if (!MB_KEY || !MB_ORIGIN) throw new Error("Set MB_KEY and MB_ORIGIN");
const client = new Client({ name: "market-example", version: "1.0.0" });
const transport = new StreamableHTTPClientTransport(new URL("/mcp", MB_ORIGIN), {
  requestInit: { headers: { Authorization: "Bearer " + MB_KEY }, redirect: "error" },
});
try {
  await client.connect(transport);
  console.log((await client.listTools()).tools.map(tool => tool.name));
  const result = await client.callTool({ name: "get_bars", arguments: {
    symbol: "NVDA", interval: "1d", limit: 1000,
    from: "2026-08-03T00:00:00Z", to: "2026-08-10T00:00:00Z",
  } });
  if (result.isError) throw new Error(JSON.stringify(result.content));
  const data = result.structuredContent;
  if (!data || !Array.isArray(data.bars)) throw new Error("Invalid bars");
  console.log(data.source, data.bars.length, data.warning, data.bars.slice(-1));
} finally {
  await client.close();
}
