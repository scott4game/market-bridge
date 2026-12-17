# go-server MCP · v0.5.0

[English](go-server-mcp.en.md) | [简体中文](go-server-mcp.md)

## Quick start

Assign one MCP user per business. All users share the same HTTPS URL and six tools. No go-client required. Migration from v0.4.0 requires new mcp_ keys: admin and mbk_ credentials no longer work for MCP.

```bash
# Bash
export MB_ORIGIN=https://stock.example.com
read -rsp 'MCP key: ' MB_KEY
export MB_KEY
# Run any example below to verify connectivity
```

From the repository root, run any example below. Without a checkout, download the linked files (including package.json for TypeScript), omit the directory prefix and set --prefix to a dot inside the example directory.

[curl](../examples/mcp/query.sh) · [Python SDK](../examples/mcp/query.py) · [TypeScript SDK](../examples/mcp/query.mts) · [package.json](../examples/mcp/package.json)

```bash
bash examples/mcp/query.sh
uv run --no-project --python 3.12 --with 'mcp>=1.23,<2' examples/mcp/query.py
# Node.js 24
npm install --prefix examples/mcp --ignore-scripts --no-package-lock
node examples/mcp/query.mts
```

Examples query NVDA daily bars. The illustrative response contains five bars before pagination. Choose dates covered by your real subscription.

## Connection and protocol

Use Streamable HTTP. Include these headers on every POST /mcp; store the key on your backend only.

```http
Authorization: Bearer <MCP key>
Content-Type: application/json
Accept: application/json, text/event-stream
MCP-Protocol-Version: 2025-11-25
```

See the curl script for the full exchange. Send initialize, use the negotiated version, then notifications/initialized (202 without body), tools/list and tools/call. Stateless JSON responses need no session ID. Each request counts against the MCP user quota.

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_bars","arguments":{"symbol":"NVDA","interval":"1d","from":"2026-08-03T00:00:00Z","to":"2026-08-10T00:00:00Z","limit":1000}}}
```

Check HTTP status, JSON-RPC error and result.isError before reading result.structuredContent. Older consumers may parse the JSON text in result.content.

## Tool reference

All users receive the same tools. Arguments are strings unless noted; omitted filters impose no constraint. Data depends on configured feeds.

Server MCP uses nasdq as a display alias for bar and option source fields, not a vendor or exchange identifier. Provider and plan fields remain empty. Use us, hk, ashare, index, crypto, options, options_live, news, live and history_policy for availability. The providers map is empty. Warnings retain codes and retry metadata.

| Tool | 必填 / Required | 可选 / Optional |
|---|---|---|
| get_bars | symbol, interval, from, to (RFC3339) | session (market default), adjustment=auto, limit:int=100 |
| get_recent_trades | symbol (US, HK, SH, SZ) | limit:int=100 |
| get_news | — | symbols:string[] (all US), kinds:string[] (stock_news, press_release), before_sequence:int64=0, after_sequence:int64=0, limit:int=50 |
| get_option_contracts | underlying (US) | type (call/put), expiration_from, expiration_to, as_of (YYYY-MM-DD), strike_gte:number, strike_lte:number, offset:int=0, limit:int=100 |
| get_option_bars | contract (O: OCC), from, to (YYYY-MM-DD / RFC3339) | limit:int=100 |
| get_provider_status | — | — |

Sample arguments → selected structuredContent fields, with illustrative values.

```text
get_bars
{"symbol":"NVDA","interval":"1d","from":"2026-08-03T00:00:00Z","to":"2026-08-10T00:00:00Z","limit":1}
→ {"bars":[{"timestamp":"2026-08-07T00:00:00Z","close":"251.850000","completed":true,"source":"nasdq"}],"count":1,"total_count":5,"truncated":true,"source":"nasdq","spec":{"session":"regular"}}
get_recent_trades
{"symbol":"700.HK","limit":5} → {"symbol":"700.HK","trades":[]}
get_news
{"symbols":["NVDA"],"limit":10} → {"news":[{"sequence":1,"provider":""}],"latest_sequence":1}
get_option_contracts
{"underlying":"NVDA","type":"put"} → {"source":"nasdq","contracts":[{"ticker":"O:NVDA261002P00190000","source":"nasdq"}],"count":1,"total_count":1,"truncated":false}
get_option_bars
{"contract":"O:NVDA261002P00190000","from":"2026-08-27","to":"2026-08-30"} → {"source":"nasdq","bars":[{"timestamp":"2026-08-28T00:00:00Z","close":"1.300000","source":"nasdq"}],"count":1}
get_provider_status
{} → {"us":{"state":"enabled","provider":"","plan":""},"live":{"state":"disabled","provider":""},"history_policy":{"cooldown_seconds":600,"providers":{},"routes":{"us":{"provider":"","max_years":5}}}}
```

## Markets and pagination

- US NVDA: regular, split_adjusted by default; extended session, raw and forward_adjusted available. HK 700.HK and mainland 600519.SH / 000001.SZ: regular, forward_adjusted by default or raw. BTCUSDT.BINANCE: continuous, raw.
- Use UTC ranges [from,to); dates start at UTC midnight. Intervals 1m,3m,5m,10m,15m,30m,1h,2h,3h,4h,1d,1w,1mo,1y depend on the provider. Options retain native granularity.
- Limits are 1–1000, news 1–500. Bars retain the newest N in ascending order. If truncated, move the `to` boundary back to the first returned timestamp to retrieve older bars. Limit bounds output only; split large ranges. Contracts sort by ticker; follow next_offset.
- Pass next_before_sequence as before_sequence for older news or use after_sequence for updates, never both. Trades, news and options each require the corresponding feed.
- Parse price strings as decimals. Inspect timestamps, completed, warning and complete=false. Cached or delayed quotes are not guaranteed live; partial results are not complete samples.

## Deployment and upgrade

Start with the [server runbook](server-operations.md). Use the [current deployment template](../deploy/compose.server.yaml) and set these values in the existing environment file. Older Compose files must forward the new flag. Native mode reads the same flag, off by default.

```dotenv
MARKET_BRIDGE_SERVER_IMAGE=docker.io/otsgame/market-bridge-server
# Current template: omit for latest. Older templates require MARKET_BRIDGE_VERSION=latest.
# MARKET_BRIDGE_VERSION=v0.5.0
GO_SERVER_MCP_ENABLED=true
```

Create each user once and issue one or more keys in the configured Compose directory.

```bash
docker compose pull go-server
docker compose up -d --force-recreate go-server
docker compose exec go-server go-server admin mcp user create --name research
docker compose exec go-server go-server admin mcp key create --user research --name assistant
```
Keys are displayed once and stored as hashes. Persist /data and use one serving process per mcp.db. Forward Authorization in the HTTPS server block:
The key is shown once. Preserve the auth database. Disable the flag and recreate to withdraw both routes. Example inside an HTTPS server block on the same host (adjust port and retain existing routes):

```nginx
location = /mcp {
    proxy_pass http://127.0.0.1:17601;
    proxy_http_version 1.1;
    proxy_set_header Authorization $http_authorization;
    proxy_set_header Host $host;
    proxy_buffering off;
    proxy_read_timeout 130s;
}
```

## Migration and troubleshooting

Use /mcp only. Replace the old /v1/storage/status probe with initialize → notifications/initialized → ping → tools/list. Keys belonging to the same user share quotas. See the [operations guide](mcp-operations.md).

- 401: check MCP key revocation, user status and Authorization forwarding.
- 404: check version, flag and path. Do not duplicate /mcp. Avoid redirects.
- 429: respect Retry-After. For protocol errors check Accept, version negotiation and proxy settings. Shorten ranges on timeout.
- Tool errors: verify arguments, get_provider_status, subscription and provider configuration. Upstream failure does not mean zero trades.
