# go-server MCP · v0.5.0

[English](go-server-mcp.en.md) | [简体中文](go-server-mcp.md)

## 快速接入

每个业务独立领取 mcp_ 密钥，共用 HTTPS 地址和相同六个工具。无需 go-client。从 v0.4.0 升级时必须换发密钥，原管理员和 mbk_ 凭据不再适用于 MCP。

```bash
# Bash
export MB_ORIGIN=https://stock.example.com
read -rsp 'MCP key: ' MB_KEY
export MB_KEY
# 运行下方任一示例验证连接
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

示例查询 NVDA 日线。示例在分页前有 5 根 K 线，请按实际可用范围选择日期。

## 连接与协议

使用 Streamable HTTP。每次 POST /mcp 都带以下请求头，密钥只在服务端保存。

```http
Authorization: Bearer <MCP key>
Content-Type: application/json
Accept: application/json, text/event-stream
MCP-Protocol-Version: 2025-11-25
```

完整 curl 流程见上方脚本。发送 initialize，使用协商版本，再发 notifications/initialized（202 无正文），tools/list 和 tools/call。无状态 JSON 响应，不依赖会话 ID。每个请求计入MCP 用户配额。

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_bars","arguments":{"symbol":"NVDA","interval":"1d","from":"2026-08-03T00:00:00Z","to":"2026-08-10T00:00:00Z","limit":1000}}}
```

先检查 HTTP 状态、JSON-RPC error 和 result.isError，再读 result.structuredContent；旧客户端可解析 result.content 中的 JSON 文本。

## 工具参考

所有用户可调用同样的工具。除特别注明外参数为字符串；可选过滤条件默认不限。实际行情取决于数据源。

服务端 MCP 行情和期权的 source 统一使用展示别名 nasdq，不表示实际供应商或交易所。provider 和 plan 仍为空字符串。按 us、hk、ashare、index、crypto、options、options_live、news、live 和 history_policy 查看状态；providers 映射为空。部分数据警告保留错误码与重试信息。

| Tool | 必填 / Required | 可选 / Optional |
|---|---|---|
| get_bars | symbol, interval, from, to (RFC3339) | session (market default), adjustment=auto, limit:int=100 |
| get_recent_trades | symbol (US, HK, SH, SZ) | limit:int=100 |
| get_news | — | symbols:string[] (all US), kinds:string[] (stock_news, press_release), before_sequence:int64=0, after_sequence:int64=0, limit:int=50 |
| get_option_contracts | underlying (US) | type (call/put), expiration_from, expiration_to, as_of (YYYY-MM-DD), strike_gte:number, strike_lte:number, offset:int=0, limit:int=100 |
| get_option_bars | contract (O: OCC), from, to (YYYY-MM-DD / RFC3339) | limit:int=100 |
| get_provider_status | — | — |

以下为每个工具的 arguments → structuredContent 节选，数值仅作示例。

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

## 行情与分页

- 美股 NVDA：regular，默认 split_adjusted，可选 extended 时段及 raw、forward_adjusted。港股 700.HK、A 股 600519.SH / 000001.SZ：regular，默认 forward_adjusted，也可 raw。BTCUSDT.BINANCE：continuous、raw。
- 使用 UTC、左闭右开时间区间，日期按 UTC 零点。周期 1m,3m,5m,10m,15m,30m,1h,2h,3h,4h,1d,1w,1mo,1y 受数据源限制。期权沿用上游粒度。
- limit 范围 1–1000，新闻 1–500。K 线按时间升序保留最近 N 根，truncated=true 时将 to 移到最早返回时间继续向前查询。limit 只限制返回量；大区间应分段。合约按 ticker 排序，使用 next_offset。
- 新闻向前翻页使用 next_before_sequence 作为 before_sequence；增量查询使用 after_sequence，两个游标互斥。逐笔、新闻和期权各自需要相应的数据服务。
- 价格字符串用十进制解析。检查时间戳、completed、warning 和 complete=false；缓存或延迟行情并非实时保证，部分数据不能当作完整样本。

## 部署与升级

按[服务端部署指南](server-operations.md)初始化服务。使用 [当前部署模板](../deploy/compose.server.yaml)，在已有环境文件设置下列值；旧 Compose 必须补传开关。原生进程也读取相同开关，默认关闭。

```dotenv
MARKET_BRIDGE_SERVER_IMAGE=docker.io/otsgame/market-bridge-server
# 新模板默认 latest；旧模板请显式设置 MARKET_BRIDGE_VERSION=latest。固定版本时取消下一行注释。
# MARKET_BRIDGE_VERSION=v0.5.0
GO_SERVER_MCP_ENABLED=true
```

每个业务创建一次用户，可签发多把密钥。所有命令均在已部署的 Compose 目录执行。

```bash
docker compose pull go-server
docker compose up -d --force-recreate go-server
docker compose exec go-server go-server admin mcp user create --name research
docker compose exec go-server go-server admin mcp key create --user research --name assistant
```
密钥仅显示一次，只存哈希。持久化 /data，每个实例独占一个 mcp.db。仅代理以下路径，转发鉴权头：
密钥只显示一次。保留原鉴权数据库。开关关闭后重新创建容器可撤下两个新增路由。HTTPS 网关的 server 块示例（同机，替换实际内部端口，保留原有路由）：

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

## 迁移与排障

仅使用 /mcp，移除旧版 /v1/storage/status 探测，改用 initialize → notifications/initialized → ping → tools/list。所有业务使用相同接口；同一用户所有密钥共享限额。参见[运维排障](mcp-operations.md)。

- 401：检查独立 MCP 密钥是否已吊销、用户是否停用及代理鉴权头。
- 404：检查版本、开关和路径；不要重复追加 /mcp。避免重定向。
- 429：按 Retry-After 等待。协议失败检查 Accept、初始化版本和代理；超时先缩短查询区间。
- 工具报错：核对参数及 get_provider_status，检查订阅和数据源配置。上游失败不能解释为零成交。
