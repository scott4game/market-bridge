#!/usr/bin/env bash
set -euo pipefail
: "${MB_ORIGIN:?set HTTPS origin}" "${MB_KEY:?set MCP key}"
origin=${MB_ORIGIN%/}
request() {
  printf 'Authorization: Bearer %s\n' "$MB_KEY" |
    curl --fail-with-body -sS --max-time 120 -H @- "$@"
}
rpc() {
  request -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -H 'MCP-Protocol-Version: 2025-11-25' --data "$1" "$origin/mcp"
  echo
}
rpc '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"curl-example","version":"1"}}}'
rpc '{"jsonrpc":"2.0","method":"notifications/initialized"}'
rpc '{"jsonrpc":"2.0","id":4,"method":"ping"}'
rpc '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}'
rpc '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_bars","arguments":{"symbol":"NVDA","interval":"1d","from":"2026-08-03T00:00:00Z","to":"2026-08-10T00:00:00Z","limit":1000}}}'
