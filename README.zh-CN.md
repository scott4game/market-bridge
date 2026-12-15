# market-bridge

[English](README.md) | **简体中文** | [更新日志](CHANGELOG.md) | [go-server MCP 直连指南](docs/go-server-mcp.md)

[MCP v0.5.0 · independent business keys / 独立业务密钥与负载排查](docs/mcp-operations.md)

面向量化研究、行情分析与本地回测的数据缓存网关。

market-bridge 将远程行情服务与本地分析环境分离，通过多级缓存减少重复拉取，并为 K 线图表和策略回测提供一致的数据访问入口。

```text
KLineChart / Go Strategy
          ↓
      go-client
          ↓
 Redis 热缓存 → 当前唯一启用的 ClickHouse（近 1825 天）
          ↓
      go-server
          ↓
 Market Data Provider
```

## 核心组件

- **go-server**：连接行情供应商，统一处理历史数据、实时行情、数据版本和访问认证。
- **go-client**：运行在本地分析环境中，为图表和策略提供统一 API，并管理 Redis 与 Parquet 缓存。
- **Redis**：保存高频访问和超过 1825 天的按月历史缓存，可在数据丢失后自动重建。
- **ClickHouse**：保存最近 1825 天的全市场已完成规范 K 线；服务端启用时客户端本地实例自动停用，服务端关闭时由客户端实例承担存储。
- **Parquet**：保留兼容的数据集缓存，支持离线分析和回测。

项目默认提供 Mock Provider，无需配置第三方行情密钥即可运行并验证完整链路。go-client 可以部署在个人工作站，go-server 则可部署在靠近行情供应商的云服务器。

## 配置

服务端与客户端使用彼此隔离的配置，避免将供应商密钥传入本地环境：

```bash
cp .env.server.example .env.server
cp .env.client.example .env.client
chmod 600 .env.server .env.client
```

所有密钥、授权和账户配置均由环境变量注入；`.env` 已被 Git 忽略，不会复制进镜像。安装器会拒绝空值和示例占位密码。服务镜像默认从公开的 Docker Hub 仓库拉取，无需登录镜像仓库。

### 团队多账号

`GO_SERVER_TOKEN` 继续作为兼容的管理员凭据。团队成员应使用独立 API Key，以便单独撤销、设置配额和记录用量。用户、Key、个人关注列表和审计记录保存在服务端数据卷的 `auth.db`，完整 Key 只在创建时显示一次。

```bash
# 创建成员
docker compose exec go-server go-server admin user create --name alice --role member

# 为成员签发默认有效期一年的 Key
docker compose exec go-server go-server admin key create --user alice --name laptop

# 查看用户和 Key 元数据（不会显示完整 Key）
docker compose exec go-server go-server admin user list
docker compose exec go-server go-server admin key list --user alice

# 单独撤销或禁用
docker compose exec go-server go-server admin key revoke --prefix KEY_PREFIX
docker compose exec go-server go-server admin user disable --name alice
```

成员把创建时得到的 Key 配置为本地 go-client 的 `GO_CLIENT_SERVER_TOKEN`。默认 member 配额为每分钟 600 个普通请求、20 个数据集请求、2 个并发构建、3 条实时连接和合计 200 个实时标的；可使用 `go-server admin quota set` 单独覆盖。实时行情根据活跃 WebSocket 连接按需订阅，不需要在服务端预先配置代码池。

## 一键安装

### go-server

推荐在服务器上创建一个空目录并运行部署准备脚本：

```bash
mkdir -p market-bridge-deploy && cd market-bridge-deploy
curl -fsSL https://raw.githubusercontent.com/scott4game/market-bridge/dev/deploy/docker-deploy.sh | bash

# 部署脚本运行后会生成 .env；请在启动容器前检查并配置
vi .env

docker compose up -d
docker compose logs -f go-server
```

脚本会下载 `compose.yaml` 和 `.env.example`，随后生成可直接编辑的 `.env` 和随机 `GO_SERVER_TOKEN`，并询问 Massive API Key；输入 Key 会自动启用 Massive Provider，直接回车则以 Mock Provider 启动。请保管好 `.env` 中的 `GO_SERVER_TOKEN`：它是兼容旧部署的系统级管理员票据，不应分发给普通成员。团队成员连接 go-server 时应使用管理员为其签发的个人 API Key。`docker compose` 会自动读取当前目录中的 `.env`。

如果服务启动后再次修改 `.env`，需要重新创建容器才能应用新配置：

```bash
docker compose up -d --force-recreate
```

已有服务端部署在升级镜像前也应刷新 Compose 模板，否则新版本增加的环境变量不会传入
容器。下面的脚本会保留现有 `.env`、校验新模板并备份旧 `compose.yaml`：

```bash
curl -fsSL \
  https://raw.githubusercontent.com/scott4game/market-bridge/dev/deploy/refresh-server-compose.sh |
  bash
docker compose pull
docker compose up -d --force-recreate go-server
```

镜像直接从 `docker.io/otsgame/market-bridge-server:latest` 拉取，不需要下载源码或本机编译。端口仅绑定 `127.0.0.1:17601`，由宿主机 Nginx 提供公网 HTTPS/WSS。

部署模板中 MARKET_BRIDGE_VERSION 未设置或为空时默认使用 latest。安装和升级脚本的 --version 优先于 .env。需要固定版本时，部署完成后把 `.env` 中的 `MARKET_BRIDGE_VERSION` 改为发布标签，例如 `v0.2.0`，再执行 `docker compose up -d`。

服务端可连接宿主机或内网 Redis，集中承担所有客户端原有的 K 线热缓存。Docker 部署连接
宿主机 Redis 时可使用：

```dotenv
GO_SERVER_REDIS_ENABLED=true
GO_SERVER_REDIS_ADDRESS=host.docker.internal:6379
GO_SERVER_REDIS_USERNAME=massive_go
GO_SERVER_REDIS_PASSWORD=使用随机长密码
GO_SERVER_REDIS_DB=0
GO_SERVER_REDIS_TTL=24h
```

go-client 探测到服务端 Redis 后会停止本地 Redis 读写；远端 Redis 故障时由 go-server
直接回源 ClickHouse/Provider，不自动切回本地 Redis。

原有的 systemd 安装方式仍可使用：

```bash
sudo ./scripts/install-server.sh --env .env.server --version v0.1.0
```

尚未发布 Release 时，可从当前源码构建：

```bash
sudo ./scripts/install-server.sh --env .env.server --local-build
```

安装目录默认为 `/opt/market-bridge`。Linux systemd 可用时会安装并启用 `market-bridge-server.service`，系统重启后自动恢复 Compose stack。服务仅发布到宿主机 `127.0.0.1:17601`，不启动 Caddy，也不要求 `MARKET_DOMAIN`；公网 HTTPS/WSS 由宿主机 Nginx 提供。

Nginx 站点可将请求反向代理到：

```nginx
location / {
    proxy_pass http://127.0.0.1:17601;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
}
```

升级与卸载：

```bash
sudo ./scripts/upgrade-server.sh --version v0.2.0
sudo ./scripts/uninstall-server.sh
sudo ./scripts/uninstall-server.sh --purge-data  # 同时删除配置和 Docker volumes
```

升级失败时会恢复之前的 `.env` 版本并尝试重新启动旧镜像。普通卸载保留配置和数据。

### go-client

推荐在笔记本或其他客户端机器上安装 Docker Desktop（或 Docker Engine + Compose v2），创建空目录后通过部署准备脚本生成 `compose.yaml`、`.env.example` 和 `.env`。默认只启动 go-client，Redis 和本地 ClickHouse 均关闭；镜像会自动选择与机器匹配的 `linux/amd64` 或 `linux/arm64` 架构：

```bash
mkdir -p market-bridge-client-deploy && cd market-bridge-client-deploy
curl -fsSL https://raw.githubusercontent.com/scott4game/market-bridge/dev/deploy/docker-client-deploy.sh | bash

# 填写 go-server 地址和个人 API Key（单用户兼容模式也可使用 GO_SERVER_TOKEN）
vi .env

docker compose pull
docker compose up -d
docker compose ps
```

准备脚本会下载客户端 Compose 和配置模板。默认只需填写：

```dotenv
GO_CLIENT_SERVER_URL=https://stock.example.com
GO_CLIENT_SERVER_TOKEN=管理员为当前用户签发的完整_API_Key
```

如需在客户端启用本地 Redis 和 ClickHouse，再显式配置：

```dotenv
COMPOSE_PROFILES=local-redis,clickhouse
GO_CLIENT_REDIS_ENABLED=true
GO_CLIENT_CLICKHOUSE_ENABLED=true
REDIS_PASSWORD=替换为随机长密码
CLICKHOUSE_PASSWORD=替换为随机长密码
REDIS_MAXMEMORY=1gb
CLICKHOUSE_MEMORY_LIMIT=2g
CLICKHOUSE_CPUS=2
```

使用客户端本地 ClickHouse 时，服务端应设置 `GO_SERVER_CLICKHOUSE_ENABLED=false`；如果服务端已经启用 ClickHouse，go-client 会自动停止本地 ClickHouse 的业务读写，避免两侧双写。客户端仅在页面或 API 存在活跃订阅时接收并保存实时数据。

启动成功后打开 <http://127.0.0.1:17600>，也可以检查容器日志和实际存储模式：

```bash
docker compose logs -f go-client
curl -fsS http://127.0.0.1:17600/v1/storage/status
```

Docker Hub 镜像为 `docker.io/otsgame/market-bridge-client:latest`。go-client、Redis 和 ClickHouse 端口均只绑定本机或 Compose 内部网络；ClickHouse HTTP 接口默认是 `127.0.0.1:18123`。

`REDIS_MAXMEMORY` 控制 Redis 容器内存上限，默认是 `1gb`；`CLICKHOUSE_MEMORY_LIMIT` 默认是 `2g`。内存较小的笔记本可以分别改为 `256mb` 和 `1g`，同时把 `CLICKHOUSE_CPUS` 改为 `1`。修改 `.env` 后必须重新创建容器才能应用，单纯执行 `docker compose restart` 不会重新读取配置：

```bash
docker compose up -d --force-recreate redis clickhouse go-client

# 1gb 应返回 1073741824
docker compose exec redis sh -c \
  'redis-cli -a "$REDIS_PASSWORD" CONFIG GET maxmemory'
```

Redis 达到上限后使用 `allkeys-lru` 淘汰较少访问的缓存；Parquet 磁盘缓存不受该内存上限影响。页面和 `/v1/storage/status` 会分别显示实际使用的 ClickHouse 主存储与 Redis 热缓存位于本地还是远端。

已有客户端部署需要更新 Compose 和镜像时，保留现有 `.env`，在部署目录执行：

```bash
curl -fsSL \
  https://raw.githubusercontent.com/scott4game/market-bridge/dev/deploy/compose.client.yaml \
  -o compose.yaml
docker compose pull
docker compose up -d
```

需要从当前源码构建 Docker 模式时，仍可使用仓库内安装器：

```bash
./scripts/install-client.sh --env .env.client --mode docker --local-build
```

不使用 Docker 时，可以安装经过 SHA-256 校验的原生 Release：

```bash
./scripts/install-client.sh --env .env.client --version v0.1.0 --mode native
```

原生 Linux 使用 systemd user service，macOS 使用 LaunchAgent；下载的 GitHub Release 二进制必须通过 `SHA256SUMS` 校验后才会安装。

升级与卸载：

```bash
./scripts/upgrade-client.sh --version v0.2.0
./scripts/uninstall-client.sh
./scripts/uninstall-client.sh --purge-data
```

安装成功后打开 <http://127.0.0.1:17600>。普通卸载保留 Parquet 缓存和 `.env`。

### 交互式 K 线与公式指标

本地页面还提供 Massive 量能与资金流代理：成交额来自聚合 K 线 VWAP，资金方向按收盘价在高低区间的位置估算，并明确标记为代理而非真实主买/主卖。全市场 SIC 榜使用完成日线，最多 200 只股票的命名概念篮子只保存在本机 go-client SQLite，盘中缺失数据按配额后台补齐。

go-client 内置并自行托管 KLineChart `10.0.2`，页面运行时不依赖外部 CDN。图表支持鼠标滚轮缩放、拖动平移、十字光标和 OHLC 提示；`1m` 周期会继续接收 Longbridge 实时 bar，其他周期只展示历史数据，避免混入错误周期的数据。页面不再要求选择起止时间：初次按周期分块加载，向左拖动时继续补更早历史，至少可追溯两年。Massive Stocks Basic 和 Mock 在两年边界停止；升级版 Massive、港股/A 股和 Binance 会继续加载，直到上游返回空数据。REST、SDK 和 CLI 的 `from/to` 参数保持不变。

页面的“管理指标”支持创建主图或副图公式，直接粘贴通达信技术指标语法，先执行参数识别和当前 K 线预览，再保存。指标在独立 Web Worker 中计算，单次最多 250000 根 K 线并有 10 秒超时，不会阻塞图表交互。系统最多保存 50 个个人指标，同时启用 18 个；公式最大 64 KiB、参数最多 32 个。

MA、EMA、BOLL、VOL、RSI 和 KDJ 是所有客户端共享的基础模板。用户可以调整模板参数、开关显示，或复制并创建自己的公式；所有配置只保存在 go-client 的本地 `/data/cache.db`，不会上传 go-server，也不会与其他用户共享。周期栏直接展开全部周期并在点击后立即切换；使用 `COLORSTICK` 的指标柱按零轴上红、零轴下绿显示。

公式支持常见行情字段、算术与逻辑表达式、EMA/MA/REF/LLV/HHV/BARSLAST 等技术函数，以及 `STICKLINE`、`DRAWTEXT` 等绘图语句。含 `REFX` 等未来函数时界面会醒目标注“历史信号可能重绘”。跨标的、选股、交易下单和公式中的外部数据源不在本功能范围；缺少参数或预览 K 线时不会保存。指标根据当前已经加载的范围计算，向左加载历史后会用合并、去重后的全部 K 线重新计算。

KLineChart 使用 Apache License 2.0；公式解析器基于固定提交的 formula-ts（MIT）并包含项目兼容补丁。版本、许可证和修改说明记录在 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)。

## 开发运行

```bash
GO_SERVER_DATA_VERSION=mock-v1 go run ./cmd/go-server
GO_CLIENT_REDIS_ENABLED=false go run ./cmd/go-client serve
```

预取和缓存管理：

```bash
GO_CLIENT_REDIS_ENABLED=false go run ./cmd/go-client fetch \
  --symbols AAPL,NVDA --interval 1m \
  --from 2025-01-02T14:30:00Z --to 2025-01-02T16:00:00Z

go run ./cmd/go-client cache list
go run ./cmd/go-client cache prune --expired
go run ./cmd/go-client cache refresh DATASET_ID
```

## Docker

Dockerfile 提供两个独立 target：

```bash
docker build --target go-server -t market-bridge-server:local .
docker build --target go-client -t market-bridge-client:local .
make docker
```

开发 Compose：

```bash
docker compose --profile server up --build
docker compose --profile local up --build
```

生产安装器分别使用 `deploy/compose.server.yaml` 和 `deploy/compose.client.yaml`。两个镜像都使用非 root UID/GID `10001`，数据目录为 `/data`。

## 供应商

- `GO_SERVER_PROVIDER=massive` 与 `MASSIVE_API_KEY` 启用 Massive 股票和 `F:MNQZ6` 这类实际期货合约历史数据；期货自动改走 `/futures/v1/aggs`。`GO_SERVER_INDEX_PROVIDER=longbridge|fmp|massive|mock` 单独选择 `I:` 指数历史源，默认 `disabled` 且不会自动回退；FMP 复用 `FMP_API_KEY`。Massive 的 Stocks、Indices、Futures 权限相互独立。`split_adjusted` 只表示 Massive 拆股调整；美股 `forward_adjusted` 在此基础上叠加 Massive 分红公司的累计历史调整因子，形成 Futu 风格前复权。
- `GO_SERVER_A_SHARE_PROVIDER=tushare` 与 `TUSHARE_TOKEN` 将沪深 A 股日、周、月历史 K 线切换到 Tushare；`GO_SERVER_HK_PROVIDER=longbridge` 让港股历史继续使用 Longbridge。A 股默认前复权，分钟、小时和年线历史不由 Tushare A 股 Provider 提供。
- `GO_SERVER_NEWS_PROVIDER=fmp` 与 `FMP_API_KEY` 启用 FMP 股票新闻和公司公告。go-server 默认每 60 秒轮询，发现新文章后通过 REST/SSE/WebSocket 发出；go-client 常驻镜像并默认保留 30 天。网页右栏的“新闻”标签可查看当前股票或全市场最新内容。
- Massive 调用量会持久化到服务端数据目录的 `usage.db`。`MASSIVE_PLAN_NAME` 同时限定美股历史请求窗口：`stocks_basic` 2 年、`stocks_starter` 5 年、`stocks_developer` 10 年、`stocks_advanced` 20 年；超出窗口的起始时间会自动截断。各历史渠道另用 `MASSIVE_HISTORY_MAX_YEARS`、`LONGBRIDGE_HISTORY_MAX_YEARS`、`TUSHARE_HISTORY_MAX_YEARS`、`FMP_HISTORY_MAX_YEARS`、`BINANCE_HISTORY_MAX_YEARS` 和 `MOCK_HISTORY_MAX_YEARS` 控制请求上限，默认均为 5 年。`1h` 及以上按一年一段从新到旧拉取；某段上游失败时保留已有数据并冷却 10 分钟，期间不重复请求失败边界。免费档使用 `MASSIVE_PLAN_NAME=stocks_basic`、`MASSIVE_REQUESTS_PER_MINUTE=5`；`MASSIVE_REQUESTS_PER_MONTH=0` 表示月度不限额。通过受保护的 `GET /v1/providers/massive/usage` 或本地页面查看最近 60 秒、本月和累计调用量。
- 设置 `GO_SERVER_OPTIONS_PROVIDER=massive` 并填写独立的 `MASSIVE_OPTIONS_API_KEY` 可启用通用美股期权合约和日线接口。免费档使用 `MASSIVE_OPTIONS_PLAN_NAME=options_basic`、`MASSIVE_OPTIONS_REQUESTS_PER_MINUTE=5`；Developer 会员使用 `MASSIVE_OPTIONS_PLAN_NAME=options_developer`、`MASSIVE_OPTIONS_REQUESTS_PER_MINUTE=0`（本地不限次），支持 4 年历史和 15 分钟延迟行情；期权调用量独立保存在 `options-usage.db`，响应缓存保存在 `options-cache.db`。接口只提供市场数据，不包含交易策略。
- 设置 `GO_SERVER_LONGBRIDGE_HISTORY_ENABLED=true` 后，`700.HK`、`600519.SH`、`000001.SZ` 的历史 K 线由 Longbridge 提供；Longbridge 三项凭据仍由服务端统一保存。裸代码和 `.US` 继续走原有美股 Provider。
- 设置 `GO_SERVER_BINANCE_ENABLED=true` 后，`BTCUSDT.BINANCE` 这类代码使用 Binance Spot 公共行情，无需 Binance API Key。币种成交量同时返回精确字符串字段 `volume_decimal`。
- `GO_SERVER_LIVE_PROVIDERS=longbridge,binance` 可同时采集证券和币圈实时行情；兼容旧的单值 `GO_SERVER_LIVE_PROVIDER`。代码由活跃 WebSocket 连接按需订阅，无需服务端代码池。
- 标准代码格式为 `AAPL`/`AAPL.US`、`I:VIX`、`F:MNQZ6`、`700.HK`、`600519.SH`、`000001.SZ` 和 `BTCUSDT.BINANCE`。指数默认 `regular + raw`，期货默认 `continuous + raw`；期货必须使用带到期月/年的实际合约代码。页面中的美股、港股和 A 股默认前复权，币圈固定原始价格。美股 `1h/2h/3h/4h` 按 Futu 风格从美东 `09:30` 锚定。
- 服务端 ClickHouse 默认关闭且不随服务端部署。资源受限的 `go-server` 可以一直保持 `GO_SERVER_CLICKHOUSE_ENABLED=false`。
- 客户端可设置 `GO_CLIENT_CLICKHOUSE_ENABLED=true`。go-client 会自动探测服务端：服务端 CH 开启时只使用远端 CH，并将本地 CH 逻辑关闭；服务端明确未开启 CH 时才写本地 CH。两者不会自动双写。最近1825天进入唯一启用的 CH，超过1825天的数据绕过 CH、按需从 Provider 拉取并缓存到客户端 Redis。详细配置见 [go-client 本地数据接口与策略验证指南](docs/go-client-data-api.md#2-客户端-clickhouse-实时镜像)。

## 发布

指数历史支持 `GO_SERVER_INDEX_ROUTES=I:HSI=longbridge,I:VIX=fmp,I:SPX=massive` 按指数覆盖默认历史源；未匹配指数使用 `GO_SERVER_INDEX_PROVIDER`。支持显式 `disabled`，不自动换源。修改后需重启；缓存按路由版本隔离，仅影响历史 K 线，不改变实时订阅。详见 [服务端运维说明](docs/server-operations.md)。

推送 `vX.Y.Z` 签名 tag 后，GitHub Actions 会：

1. 执行 race test 和 vet。
2. 构建 Linux/macOS、amd64/arm64 的 client/server 压缩包。
3. 生成 `SHA256SUMS` 并创建 GitHub Release。
4. 构建并推送两个 amd64/arm64 Docker Hub 与 GHCR 镜像，同时发布版本 tag 和 `latest`。

```bash
./scripts/release.sh v0.1.0
```

完整设计与验收标准见 [docs/architecture-plan.md](docs/architecture-plan.md)。

Grok、Claude Code、Codex 等本地 Agent 通过 API 读取行情时，见
[go-client 本地 AI Agent API](docs/local-ai-agent-api.md)。缓存、ClickHouse 和策略验证的
完整说明见 [go-client 本地数据接口与策略验证指南](docs/go-client-data-api.md)。

生产部署后的 Compose 升级、Nginx/OpenResty 配置、REST/WebSocket 验证及 Longbridge 常见故障排查，见 [go-server 部署、验证与故障排查](docs/server-operations.md)。


### 本地 MCP 服务

`go-client serve` 同时提供网页、REST API 和 Streamable HTTP MCP，无需另装或启动 `go-mcp`。
在已配置好上游地址与个人 API Key 的宿主机上运行：

```bash
export GO_CLIENT_SERVER_URL=http://127.0.0.1:17601
export GO_CLIENT_SERVER_TOKEN=你的个人APIKey
GO_CLIENT_REDIS_ENABLED=false go run ./cmd/go-client serve
```

在支持 Streamable HTTP 的 AI 客户端中添加 MCP 服务，URL 填写
`http://127.0.0.1:17600/mcp`。如果修改 `GO_CLIENT_LISTEN`，同步修改端口。
无需为本地 MCP 单独设置令牌；访问 go-server 继续使用 `GO_CLIENT_SERVER_TOKEN`。
设置 `GO_CLIENT_MCP_ENABLED=false` 可关闭该路由（返回 404）。

| 工具 | 参数和行为 |
| --- | --- |
| `get_bars` | `symbol`、`interval`、RFC3339 `from/to`；可选 `session`、`adjustment`、`limit` |
| `get_recent_trades` | `symbol`、可选 `limit`；需要服务端启用 Longbridge 实时数据 |
| `get_news` | 可选 `symbols`、`kinds`、`limit`、`before_sequence` 或 `after_sequence`；查询本地新闻镜像 |
| `get_option_contracts` | `underlying`；可选 `type`、`expiration_from/to`、`strike_gte/lte`、`as_of`、`limit`、`offset` |
| `get_option_bars` | `contract`（`O:` 前缀）、`from/to`（日期或 RFC3339）、可选 `limit`；沿用服务端原生粒度 |
| `get_provider_status` | 无参数；查询服务端数据源可用状态 |

例如让 AI 调用 `get_bars`：

```json
{
  "symbol": "NVDA",
  "interval": "30m",
  "from": "2026-09-01T00:00:00Z",
  "to": "2026-09-08T00:00:00Z",
  "limit": 100
}
```

周期采用现有 API 的 `30m`、`1h`、`1d` 等写法。交易时段默认股票 `regular`、
加密货币及期货 `continuous`；复权沿用现有市场默认规则。新闻 `kinds` 支持
`stock_news`、`press_release`，默认最多 50 条、上限 500，使用返回的
`next_before_sequence` 向前翻页，或使用 `after_sequence` 获取后续新闻，两者不能并用。
其他列表默认最多 100 条、上限 1000。K 线保留指定时间范围内最近的条目并按时间升序返回；
合约按 ticker 排序，通过 `next_offset` 翻页。K 线和合约返回 `total_count`、`count`、
`truncated`，部分 K 线数据附带 `warning`。条数限制控制返回结果，不能减少现有上游接口
为指定时间范围执行的数据获取量。查询可能触发既有的数据下载和缓存流程。

MCP 会校验实际来源、Host 与 Origin。原生运行仅接受 loopback 来源；Docker Compose 默认
设置 `GO_CLIENT_MCP_ALLOW_DOCKER=true`，仅在 Host 仍为 `localhost` 或 loopback 地址时接受
私网 Docker 网关来源，映射端口仍只绑定宿主机 loopback。该版本不支持跨机器连接、实时
订阅或缓存/自选股写入操作。

### 使用 Longbridge 补齐 Massive 延迟尾部

当 Massive 套餐的最新行情延迟时，可在服务端配置：

```dotenv
GO_SERVER_PROVIDER=massive
GO_SERVER_US_TAIL_ENABLED=true
GO_SERVER_US_TAIL_WINDOW=30m
```

同时配置已有的 `LONGBRIDGE_APP_KEY`、`LONGBRIDGE_APP_SECRET` 和
`LONGBRIDGE_ACCESS_TOKEN`，重启服务端并使用更新后的客户端。功能默认关闭；
窗口允许大于 0 且不超过 1 小时。客户端能力缓存最多需要 5 分钟刷新，也可重启客户端。

`/v1/history/bars` 查询美股 `1m/3m/5m/10m/15m/30m/1h/2h/3h/4h` 时，
最近窗口内的 K 线由 Longbridge 分钟数据重建。`regular` 使用正常交易时段；
`extended` 包含纽约时间 04:00–20:00 的盘前、正常交易及盘后，不包含夜盘。
小时线重建会向前取到整根 K 线起点，而非只聚合最后 30 分钟。
日周月线、后台全市场同步、不可变数据集导出及实时推送协议不使用此覆盖。

临时行情只保存在服务端内存中，成功缓存最多 15 秒（分钟切换时刷新），失败退避 5 秒；
各周期共享分钟缓存。临时结果不写入服务端或客户端 ClickHouse、Parquet、永久 coverage。
客户端对窗口内请求直接访问服务端历史接口，避免本地长期缓存阻止更新。
开启后启动时只清理最近一天的美股日内 coverage 元数据并刷新缓存版本，保留历史 K 线。
Massive 尚未成熟的尾部继续保持可刷新，之后由 Massive 数据自然接管。

响应增加 `tail` 元数据，含覆盖区间、获取/过期时间、最新分钟时间和 `fresh/degraded` 状态；
每根临时 K 线的 `source` 为 `longbridge-tail`，未结束的 K 线 `completed=false`。
Longbridge 失败时保留可用历史并返回 `warning`，无任何可用结果时返回上游错误。
`/v1/storage/capabilities` 的 `us_tail.stats` 提供请求、失败和缓存命中计数。
`fresh` 表示本次获取成功，不保证证券每分钟有成交或账户行情一定无延迟。
该接口还返回 `server_version` 和 `build_revision`，可用于确认容器实际运行的
发布版本和 Git commit；`data_version` 仍只表示行情数据语义版本。

上线前应使用少量股票核对账户 OpenAPI 权限、标的配额、盘前盘后最新时间及重叠区间 OHLCV。
关闭 `GO_SERVER_US_TAIL_ENABLED` 并重启服务端即可停用；无需删除历史数据。

### 长桥美股期权行情

设置独立开关即可查询当前期权到期日、期权链、报价和 Greeks，无须启用股票行情或 Massive：

```dotenv
GO_SERVER_OPTIONS_LIVE_PROVIDER=longbridge
LONGBRIDGE_APP_KEY=...
LONGBRIDGE_APP_SECRET=...
LONGBRIDGE_ACCESS_TOKEN=...
```

该开关默认 `disabled`。`GO_SERVER_OPTIONS_PROVIDER` 仍只支持 `disabled` / `massive`，负责原有历史合约和日线；不要将它改成 `longbridge`。两者可以同时启用。修改实际使用的环境文件后重新创建服务容器，使 Compose 注入新变量；无需数据迁移，回滚时关闭新开关即可。

先验证账户行情权限（只读，不下单；明确指定的环境文件仅覆盖探测进程的环境变量）：

```bash
go run ./cmd/options-probe -env-file .env.server -underlying AAPL.US
```

探测动态选择最近未到期的标准 Call/Put 合约，输出各阶段数据、行情时间和字段完整性；失败或缺少必需字段时返回非零退出码。缺少 Greeks 不会被填成零。休市时可验证连通性，实时性需交易时段核验；该命令不验证交易权限。

新接口由服务端和本地客户端共同提供，需要服务端令牌拥有 `live:read`：

| HTTP GET | 查询参数 | MCP 工具 |
|---|---|---|
| `/v1/options/expirations` | `underlying=AAPL` | `get_option_expirations` |
| `/v1/options/chain` | `underlying=AAPL&expiration=YYYY-MM-DD` | `get_option_chain` |
| `/v1/options/quotes` | `symbols=合约代码1,合约代码2` | `get_option_quotes` |
| `/v1/options/greeks` | `symbols=合约代码1,合约代码2` | `get_option_greeks` |

期权链要求明确到期日，支持 `type=call/put`、十进制字符串 `strike_gte` / `strike_lte`、`offset` 和 `limit`（默认 100、最大 500），按行权价、方向、代码排序并返回 `total`。使用返回的长桥原生 `symbol` 查询报价，不接受 Massive 的 `O:` 代码。MCP 报价/Greeks 参数 `symbols` 是字符串数组；每次最多 100 个代码。

响应带 `provider`、`cache_hit` 和 `fetched_at`。期权链/到期日缓存 5 分钟，报价/Greeks 缓存 2 秒；缓存仅在服务进程内、最多 1,000 项。报价 `timestamp` 是上游行情时间，Greeks 没有上游计算时间，不能将 `fetched_at` 当作计算时间。小数以字符串返回，缺失值为 `null`，批量未返回的合约列在 `missing_symbols`；合约乘数和规模取上游实际值，不固定为 100。

`/v1/providers/status` 的 `options_live` 报告配置状态、最近成功查询时间及最近错误。`configured` 不表示已经获得行情权限。未启用返回 503，参数错误 400，行情无权限 403，上游限流 429，超时 504，其他上游错误 502；不自动切换 Massive。首期不提供期权交易、WebSocket 推送或期权历史 K 线回补。

### iOS / Swift 轻量 SDK

新增 [MarketBridgeSDK](sdk/swift/README.md)：通过 HTTPS / WebSocket 连接 go-client 的鉴权远端入口，无 Go 运行时、Redis、ClickHouse 或本地数据库。Xcode 通过本地目录 `sdk/swift` 引入；仓库根目录不作为远程 Swift Package。SDK不包含私有交易策略。

Remote access / 远端接入：[配置远端端口与鉴权](docs/go-client-remote-access.md)。未配置 `GO_CLIENT_REMOTE_PORT` 时不开启远端服务。

HTTP plugins / 私有服务插件：[环境配置与路由白名单](docs/go-client-plugins.md)。未配置 `GO_CLIENT_PLUGINS` 时禁用；插件源码独立部署。
