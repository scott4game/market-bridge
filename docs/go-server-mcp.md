# go-server MCP · v0.4.0

[English](go-server-mcp.en.md) | [简体中文](go-server-mcp.md)

## 快速接入

外部服务 → HTTPS 网关 → go-server。无需 go-client；已有 go-client 仍可独立使用。请向管理员领取 HTTPS 源地址和专用成员 API Key。不要使用 go-client 远程令牌或供应商密钥。

```bash
# Bash
export MB_ORIGIN=https://stock.example.com
read -rsp 'API key: ' MB_KEY
export MB_KEY
curl -fsS -H @- "$MB_ORIGIN/v1/storage/status" <<<"Authorization: Bearer $MB_KEY"
```

在源码根目录运行以下任一示例。没有源码时，可下载对应链接文件；TypeScript 需同时下载同目录的 package.json。在示例目录内运行时去掉路径前缀，并将 --prefix 参数改成点号。

[curl](../examples/mcp/query.sh) · [Python SDK](../examples/mcp/query.py) · [TypeScript SDK](../examples/mcp/query.mts) · [package.json](../examples/mcp/package.json)

```bash
bash examples/mcp/query.sh
uv run --no-project --python 3.12 --with 'mcp>=1.23,<2' examples/mcp/query.py
# Node.js 24
npm install --prefix examples/mcp --ignore-scripts --no-package-lock
node examples/mcp/query.mts
```

示例查询 NVDA 日线。Mock 模式下示例区间返回 5 根，最后一根来自 mock；真实服务请按套餐选择可用日期。

## 连接与协议

使用 Streamable HTTP。每次 POST /mcp 都带以下请求头，密钥只在服务端保存。

```http
Authorization: Bearer <personal API key>
Content-Type: application/json
Accept: application/json, text/event-stream
MCP-Protocol-Version: 2025-11-25
```

完整 curl 流程见上方脚本。发送 initialize，使用协商版本，再发 notifications/initialized（202 无正文），tools/list 和 tools/call。无状态 JSON 响应，不依赖会话 ID。每个请求计入成员配额。

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_bars","arguments":{"symbol":"NVDA","interval":"1d","from":"2026-08-03T00:00:00Z","to":"2026-08-10T00:00:00Z","limit":1000}}}
```

先检查 HTTP 状态、JSON-RPC error 和 result.isError，再读 result.structuredContent；旧客户端可解析 result.content 中的 JSON 文本。

## 工具参考

下表列出必要参数、可选参数及默认值。无默认值的可选字段省略即不筛选。除特别注明外均为字符串。工具目录按账号权限过滤，数据可用性还取决于供应商。

| Tool / scope | 必填 / Required | 可选 / Optional |
|---|---|---|
| get_bars · history:read | symbol, interval, from, to (RFC3339) | session (market default), adjustment=auto, limit:int=100 |
| get_recent_trades · live:read | symbol (Longbridge) | limit:int=100 |
| get_news · news:read | — | symbols:string[] (all US), kinds:string[] (stock_news, press_release), before_sequence:int64=0, after_sequence:int64=0, limit:int=50 |
| get_option_contracts · history:read | underlying (US) | type (call/put), expiration_from, expiration_to, as_of (YYYY-MM-DD), strike_gte:number, strike_lte:number, offset:int=0, limit:int=100 |
| get_option_bars · history:read | contract (O: OCC), from, to (YYYY-MM-DD / RFC3339) | limit:int=100 |
| get_provider_status · profile:read | — | — |

以下为每个工具的 arguments → structuredContent 节选，数值仅作示例。

```text
get_bars
{"symbol":"NVDA","interval":"1d","from":"2026-08-03T00:00:00Z","to":"2026-08-10T00:00:00Z","limit":1}
→ {"bars":[{"timestamp":"2026-08-07T00:00:00Z","close":"251.850000","completed":true,"source":"mock"}],"count":1,"total_count":5,"truncated":true,"source":"provider","spec":{"session":"regular"}}
get_recent_trades
{"symbol":"700.HK","limit":5} → {"symbol":"700.HK","trades":[]}
get_news
{"symbols":["NVDA"],"limit":10} → {"news":[],"latest_sequence":0}
get_option_contracts
{"underlying":"NVDA","type":"put"} → {"contracts":[{"ticker":"O:NVDA261002P00190000"}],"count":1,"total_count":1,"truncated":false}
get_option_bars
{"contract":"O:NVDA261002P00190000","from":"2026-08-27","to":"2026-08-30"} → {"bars":[{"timestamp":"2026-08-28T00:00:00Z","close":"1.300000"}],"count":1}
get_provider_status
{} → {"longbridge":{"state":"disabled"}}
```

## 行情与分页

- 美股 NVDA：regular，默认 split_adjusted，可选 extended 时段及 raw、forward_adjusted。港股 700.HK、A 股 600519.SH / 000001.SZ：regular，默认 forward_adjusted，也可 raw。BTCUSDT.BINANCE：continuous、raw。
- 使用 UTC、左闭右开时间区间，日期按 UTC 零点。周期 1m,3m,5m,10m,15m,30m,1h,2h,3h,4h,1d,1w,1mo,1y 受数据源限制。期权沿用上游粒度。
- limit 范围 1–1000，新闻 1–500。K 线按时间升序保留最近 N 根，truncated=true 时将 to 移到最早返回时间继续向前查询。limit 只限制返回量；大区间应分段。合约按 ticker 排序，使用 next_offset。
- 新闻向前翻页使用 next_before_sequence 作为 before_sequence；增量查询使用 after_sequence，两个游标互斥。逐笔需要 Longbridge，新闻需要新闻源，期权需要 Massive Options。
- 价格字符串用十进制解析。检查 source、时间戳、completed、warning 和 complete=false；缓存或延迟行情并非实时保证，部分数据不能当作完整样本。

## 部署与升级

按[服务端部署指南](server-operations.md)初始化服务。使用 v0.4.0 的 deploy/compose.server.yaml，在已有环境文件设置下列值；旧 Compose 必须补传开关。原生进程也读取相同开关，默认关闭。

```dotenv
MARKET_BRIDGE_SERVER_IMAGE=docker.io/otsgame/market-bridge-server
MARKET_BRIDGE_VERSION=v0.4.0
GO_SERVER_MCP_ENABLED=true
```

在已配置的 Compose 目录执行。新用户只需创建一次。

```bash
docker compose pull go-server
docker compose up -d --force-recreate go-server
docker compose exec go-server go-server admin user create --name research --role member
docker compose exec go-server go-server admin key create --user research --name assistant
```

密钥只显示一次。保留原鉴权数据库。开关关闭后重新创建容器可撤下两个新增路由。HTTPS 网关的 server 块示例（同机，替换实际内部端口，保留原有路由）：

```nginx
location ~ ^/(mcp|v1/storage/status)$ {
    proxy_pass http://127.0.0.1:17601;
    proxy_http_version 1.1;
    proxy_set_header Authorization $http_authorization;
    proxy_set_header Host $host;
    proxy_buffering off;
    proxy_read_timeout 120s;
}
```

## 赛灵与排障

管理端 → 外部服务 → 研究与行情：填写 HTTPS 源地址（不含路径、末尾斜杠或 /mcp）及原始成员 Key（不带 Bearer），保存再测试。测试先检查 GET /v1/storage/status（profile:read），再检查握手与 get_bars 目录。另跑一次研究任务核对 bars 数组、时间和数据源。当前研究入口只调用 get_bars。

- 401：检查密钥、过期时间和网关转发；403 或工具不可见：核对 scope。
- 404：检查版本、开关和路径；不要重复追加 /mcp。避免重定向。
- 429：按 Retry-After 等待。协议失败检查 Accept、初始化版本和代理；超时先缩短查询区间。
- 工具报错：核对参数及 get_provider_status，检查订阅和数据源配置。上游失败不能解释为零成交。
