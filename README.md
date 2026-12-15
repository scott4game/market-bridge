# market-bridge

**English** | [简体中文](README.zh-CN.md) | [Changelog](CHANGELOG.md) | [Direct go-server MCP access](docs/go-server-mcp.en.md)

[MCP v0.5.0 · independent business keys / 独立业务密钥与负载排查](docs/mcp-operations.md)

A market-data caching gateway for quantitative research, chart analysis, and local backtesting.

market-bridge separates remote provider access from the local analysis environment. It reduces repeated downloads through layered caching and gives charts, strategies, and AI agents a consistent data interface.

```text
KLineChart / Go Strategy / AI Agent
                 |
             go-client
                 |
  Redis hot cache + active ClickHouse (recent 1,825 days)
                 |
             go-server
                 |
       Market Data Providers
```

## Components

- **go-server** connects to market-data providers and handles historical data, live feeds, data versions, authentication, quotas, and audit records.
- **go-client** runs in the local analysis environment and exposes the chart UI, REST API, and MCP endpoint while managing local caches.
- **Redis** stores hot data and monthly archive cache entries older than 1,825 days. Cache entries can be rebuilt from the source data.
- **ClickHouse** stores completed canonical bars for the most recent 1,825 days. Only one ClickHouse instance is active: the server-side instance takes precedence over the client-side instance.
- **Parquet** provides a compatible dataset cache for offline analysis and backtesting.

A mock provider is enabled by default, so the complete request path can be tested without third-party credentials. A typical deployment runs go-client on a workstation and go-server close to the upstream providers.

## Configuration

Server and client settings are kept in separate files so provider credentials do not need to be copied to local clients:

```bash
cp .env.server.example .env.server
cp .env.client.example .env.client
chmod 600 .env.server .env.client
```

Secrets, authorization data, and account settings are injected through environment variables. `.env` is ignored by Git and is not copied into container images. The installers reject empty values and example passwords.

### Multiple users

`GO_SERVER_TOKEN` remains available as a legacy administrator credential. Team members should use individual API keys so access can be revoked, metered, and audited independently. Users, keys, personal watchlists, and audit records are stored in `auth.db` in the server data volume. A complete API key is shown only once, when it is created.

```bash
# Create a member
docker compose exec go-server go-server admin user create --name alice --role member

# Issue a key with the default one-year lifetime
docker compose exec go-server go-server admin key create --user alice --name laptop

# List users and key metadata (complete keys are never displayed)
docker compose exec go-server go-server admin user list
docker compose exec go-server go-server admin key list --user alice

# Revoke a key or disable a user
docker compose exec go-server go-server admin key revoke --prefix KEY_PREFIX
docker compose exec go-server go-server admin user disable --name alice
```

Set the issued key as `GO_CLIENT_SERVER_TOKEN` on the member's machine. Default member quotas are 600 ordinary requests per minute, 20 dataset requests per minute, two concurrent builds, three live connections, and 200 live symbols in total. Override them with `go-server admin quota set`.

## Install go-server

Create an empty deployment directory and run the preparation script:

```bash
mkdir -p market-bridge-deploy && cd market-bridge-deploy
curl -fsSL https://raw.githubusercontent.com/scott4game/market-bridge/dev/deploy/docker-deploy.sh | bash

# Review the generated file and configure provider credentials before startup
vi .env

docker compose up -d
docker compose logs -f go-server
```

The script downloads `compose.yaml` and `.env.example`, generates an editable `.env` with a random `GO_SERVER_TOKEN`, and asks for a Massive API key. Supplying a key enables Massive; pressing Enter starts the mock provider. Keep `GO_SERVER_TOKEN` private and issue individual API keys to ordinary users.

When `.env` changes, recreate the container so Compose loads the new values:

```bash
docker compose up -d --force-recreate
```

Before upgrading an existing deployment, refresh the Compose template while preserving `.env`:

```bash
curl -fsSL \
  https://raw.githubusercontent.com/scott4game/market-bridge/dev/deploy/refresh-server-compose.sh |
  bash
docker compose pull
docker compose up -d --force-recreate go-server
```

The server image is `docker.io/otsgame/market-bridge-server:latest`. It binds to `127.0.0.1:17601`; expose it through an HTTPS/WSS reverse proxy when remote clients need access.

```nginx
location / {
    proxy_pass http://127.0.0.1:17601;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
}
```

Deployment templates use latest when MARKET_BRIDGE_VERSION is unset or empty. An explicit --version overrides the .env setting. To pin a release, set `MARKET_BRIDGE_VERSION` in `.env`, for example `v0.2.0`, and recreate the container.

The systemd installer is also available:

```bash
sudo ./scripts/install-server.sh --env .env.server --version v0.1.0
# Or build the current source before a release exists:
sudo ./scripts/install-server.sh --env .env.server --local-build
```

Upgrade or uninstall a systemd deployment with:

```bash
sudo ./scripts/upgrade-server.sh --version v0.2.0
sudo ./scripts/uninstall-server.sh
sudo ./scripts/uninstall-server.sh --purge-data
```

## Install go-client

On a workstation with Docker Desktop or Docker Engine and Compose v2:

```bash
mkdir -p market-bridge-client-deploy && cd market-bridge-client-deploy
curl -fsSL https://raw.githubusercontent.com/scott4game/market-bridge/dev/deploy/docker-client-deploy.sh | bash

# Set the go-server URL and the user's API key
vi .env

docker compose pull
docker compose up -d
docker compose ps
```

By default, the stack starts only go-client. Local Redis and ClickHouse are disabled. Set these required values:

```dotenv
GO_CLIENT_SERVER_URL=https://stock.example.com
GO_CLIENT_SERVER_TOKEN=complete_personal_API_key
```

To opt in to local Redis and ClickHouse, configure them explicitly:

```dotenv
COMPOSE_PROFILES=local-redis,clickhouse
GO_CLIENT_REDIS_ENABLED=true
GO_CLIENT_CLICKHOUSE_ENABLED=true
REDIS_PASSWORD=replace-with-a-long-random-password
CLICKHOUSE_PASSWORD=replace-with-a-long-random-password
REDIS_MAXMEMORY=1gb
CLICKHOUSE_MEMORY_LIMIT=2g
CLICKHOUSE_CPUS=2
```

Open <http://127.0.0.1:17600> after startup. Check logs and the active storage topology with:

```bash
docker compose logs -f go-client
curl -fsS http://127.0.0.1:17600/v1/storage/status
```

The client image is `docker.io/otsgame/market-bridge-client:latest`. Client, Redis, and ClickHouse ports bind only to localhost or the Compose network. The default local ClickHouse HTTP port is `127.0.0.1:18123`.

After changing `.env`, recreate containers instead of using `docker compose restart`:

```bash
docker compose up -d --force-recreate redis clickhouse go-client
```

To build locally or install a verified native release:

```bash
./scripts/install-client.sh --env .env.client --mode docker --local-build
./scripts/install-client.sh --env .env.client --version v0.1.0 --mode native
```

## Local MCP server

`go-client serve` exposes the web UI, REST API, and a Streamable HTTP MCP endpoint in one process. No separate `go-mcp` program is required.

Run go-client directly on the host after configuring the upstream server and API key:

```bash
export GO_CLIENT_SERVER_URL=http://127.0.0.1:17601
export GO_CLIENT_SERVER_TOKEN=your-personal-api-key
GO_CLIENT_REDIS_ENABLED=false go run ./cmd/go-client serve
```

Configure an MCP client with:

```text
http://127.0.0.1:17600/mcp
```

For Codex, either run:

```bash
codex mcp add market_bridge --url http://127.0.0.1:17600/mcp
```

or add this to `~/.codex/config.toml`:

```toml
[mcp_servers.market_bridge]
url = "http://127.0.0.1:17600/mcp"
enabled = true
startup_timeout_sec = 10
tool_timeout_sec = 120
```

Available tools:

| Tool | Purpose |
| --- | --- |
| `get_bars` | Query bars using `symbol`, `interval`, RFC3339 `from/to`, and optional session, adjustment, and limit values. |
| `get_recent_trades` | Query recent Longbridge trades for a symbol. |
| `get_news` | Query the local news mirror using symbol/kind filters and sequence cursors. |
| `get_option_contracts` | Find US option contracts using expiry, type, strike, date, and offset filters. |
| `get_option_bars` | Query option bars for an `O:`-prefixed OCC ticker. |
| `get_provider_status` | Report upstream provider availability. |

Example `get_bars` arguments:

```json
{
  "symbol": "NVDA",
  "interval": "30m",
  "from": "2026-09-01T00:00:00Z",
  "to": "2026-09-08T00:00:00Z",
  "limit": 100
}
```

The MCP endpoint validates the peer, Host, and Origin headers. Native runs accept loopback peers only. Docker Compose sets `GO_CLIENT_MCP_ALLOW_DOCKER=true`, allowing a private Docker gateway peer only when the request Host is still `localhost` or a loopback address; the published port remains bound to host loopback. Set `GO_CLIENT_MCP_ENABLED=false` to disable the endpoint.

## Interactive charts and formula indicators

go-client embeds KLineChart `10.0.2`, so the chart does not depend on a CDN. It supports zooming, panning, crosshairs, OHLC tooltips, lazy historical loading, and one-minute Longbridge live bars.

The indicator manager accepts TongdaXin-style technical formulas. Formulas are parsed and previewed before saving, then evaluated in a dedicated Web Worker. A calculation is limited to 250,000 bars and ten seconds. Each client may store up to 50 personal indicators and enable up to 18 simultaneously.

Built-in templates include MA, EMA, BOLL, VOL, RSI, and KDJ. Common price fields, arithmetic and logical expressions, technical functions such as EMA/MA/REF/LLV/HHV/BARSLAST, and drawing statements such as `STICKLINE` and `DRAWTEXT` are supported. Formulas containing future functions such as `REFX` are marked because historical signals may repaint.

KLineChart is licensed under Apache License 2.0. The formula parser is based on a pinned formula-ts commit under the MIT license with project compatibility patches. See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## Development

Run both processes with the mock provider:

```bash
GO_SERVER_DATA_VERSION=mock-v1 go run ./cmd/go-server
GO_CLIENT_REDIS_ENABLED=false go run ./cmd/go-client serve
```

Prefetch data and manage the cache:

```bash
GO_CLIENT_REDIS_ENABLED=false go run ./cmd/go-client fetch \
  --symbols AAPL,NVDA --interval 1m \
  --from 2025-01-02T14:30:00Z --to 2025-01-02T16:00:00Z

go run ./cmd/go-client cache list
go run ./cmd/go-client cache prune --expired
go run ./cmd/go-client cache refresh DATASET_ID
```

Build and test:

```bash
go test ./...
go build ./cmd/go-server ./cmd/go-client
```

The Dockerfile contains separate targets:

```bash
docker build --target go-server -t market-bridge-server:local .
docker build --target go-client -t market-bridge-client:local .
make docker
```

The local UI also provides Massive volume and money-flow proxies. Turnover uses aggregate-bar VWAP; flow direction is estimated from the close's position within the high/low range, rather than actual buyer/seller-initiated trades. Market-wide SIC rankings use completed daily bars. Named concept baskets of up to 200 symbols remain in local go-client SQLite storage; missing intraday data is backfilled subject to quotas.

## Providers and symbols

- `GO_SERVER_PROVIDER=massive` with `MASSIVE_API_KEY` enables US stocks and Massive futures history.
- `GO_SERVER_INDEX_PROVIDER=longbridge|fmp|massive|mock` selects the default independent `I:` index-history provider.
- `GO_SERVER_INDEX_ROUTES=I:HSI=longbridge,I:VIX=fmp,I:SPX=massive` overrides the history provider per index. Unmatched indexes use the default; explicit `disabled` is supported. Restart after changes. Cache versions isolate routes, with no automatic fallback or changes to live subscriptions.
- `GO_SERVER_A_SHARE_PROVIDER=tushare` with `TUSHARE_TOKEN` enables Shanghai and Shenzhen daily, weekly, and monthly history.
- `GO_SERVER_HK_PROVIDER=longbridge` enables Hong Kong history through Longbridge.
- `GO_SERVER_NEWS_PROVIDER=fmp` with `FMP_API_KEY` enables stock news and press releases.
- `GO_SERVER_OPTIONS_PROVIDER=massive` with a dedicated `MASSIVE_OPTIONS_API_KEY` (required; no fallback to the stock key) enables US option contracts and daily option bars. For Options Developer, set `MASSIVE_OPTIONS_PLAN_NAME=options_developer`, `MASSIVE_OPTIONS_REQUESTS_PER_MINUTE=0`, and `MASSIVE_OPTIONS_REQUESTS_PER_MONTH=0` (no local call limits). The plan provides 4 years of history and 15-minute delayed market data; see [configuration and API examples](docs/local-ai-agent-api.md#31-期权合约与日线).
- `GO_SERVER_BINANCE_ENABLED=true` enables public Binance Spot data without a Binance API key.
- `GO_SERVER_LIVE_PROVIDERS=longbridge,binance` enables both securities and crypto live feeds.

Canonical symbol examples are `AAPL`, `AAPL.US`, `I:VIX`, `F:MNQZ6`, `700.HK`, `600519.SH`, `000001.SZ`, and `BTCUSDT.BINANCE`. US, Hong Kong, and A-share charts default to adjusted prices; crypto uses raw prices. US `1h`, `2h`, `3h`, and `4h` bars are anchored at 09:30 America/New_York in Futu style.

## Releases and further documentation

Creating a signed `vX.Y.Z` tag runs race tests and vet, builds Linux/macOS amd64/arm64 archives, generates checksums and a GitHub Release, and publishes multi-architecture Docker images:

```bash
./scripts/release.sh v0.1.0
```

Additional documentation is currently maintained in Chinese:

- [Architecture and acceptance plan](docs/architecture-plan.md)
- [Local go-client data API and strategy guide](docs/go-client-data-api.md)
- [Local AI Agent API](docs/local-ai-agent-api.md)
- [Server operations and troubleshooting](docs/server-operations.md)

### Longbridge US intraday tail overlay

Set `GO_SERVER_US_TAIL_ENABLED=true` with `GO_SERVER_PROVIDER=massive` and the
existing Longbridge credentials to provisionally fill the latest 30 minutes.
`GO_SERVER_US_TAIL_WINDOW=30m` is the default (maximum `1h`). Restart the server
and use the updated client. This feature is disabled by default.

Historical bar queries support minute/hour intervals through `4h`, including
pre/post-market with `session=extended` (04:00–20:00 New York, excluding overnight).
Affected candles are rebuilt from minute data starting at their full bucket
boundary. The shared in-memory minute cache lasts up to 15 seconds; failures
back off for 5 seconds. Overlay candles never enter durable history or coverage.
The client bypasses local history caches for eligible queries. Startup clears
only recent US intraday coverage metadata to retire previously cached partial
bars; older coverage and stored candles remain intact.

Responses include optional `tail` freshness metadata and `longbridge-tail` bar
sources. Failures preserve available history with a warning. Activity counters
are exposed under `us_tail.stats` in `/v1/storage/capabilities`. Daily/longer
intervals, immutable dataset exports, background universe sync and live stream
protocols are unchanged. Validate account permissions and real market freshness
on a few symbols before enabling broadly. See the Chinese README for details.
The capability response also exposes `server_version` and `build_revision` to
identify the running image; `data_version` remains the market-data schema ID.

### Longbridge US options market data

Enable current option expirations, chains, quotes and Greeks independently of stock data or Massive:

```dotenv
GO_SERVER_OPTIONS_LIVE_PROVIDER=longbridge
LONGBRIDGE_APP_KEY=...
LONGBRIDGE_APP_SECRET=...
LONGBRIDGE_ACCESS_TOKEN=...
```

The new switch defaults to `disabled`. Keep `GO_SERVER_OPTIONS_PROVIDER=massive` if historical option contracts and daily bars are needed; that existing setting still accepts only `disabled` or `massive`. Recreate the server container after changing its environment file. No data migration is needed; disable the new switch to roll back.

Run the read-only account probe:

```bash
go run ./cmd/options-probe -env-file .env.server -underlying AAPL.US
```

The explicit file overrides environment values for this process only. The probe selects a currently unexpired standard call/put pair from the returned chain, prints quote timestamps and field completeness, and exits nonzero on errors or incomplete required data. It never submits orders or verifies trading permissions. Verify freshness during market hours separately.

Server and local-client GET routes (server token requires `live:read`):

| Route | Parameters | MCP tool |
|---|---|---|
| `/v1/options/expirations` | `underlying` | `get_option_expirations` |
| `/v1/options/chain` | `underlying`, `expiration=YYYY-MM-DD` | `get_option_chain` |
| `/v1/options/quotes` | comma-separated `symbols` | `get_option_quotes` |
| `/v1/options/greeks` | comma-separated `symbols` | `get_option_greeks` |

Chains support `type=call/put`, decimal-string `strike_gte` / `strike_lte`, `offset`, and `limit` (default 100, max 500). Results sort by strike, type and symbol and include `total`. Quote/Greek requests accept up to 100 native Longbridge symbols returned by the chain, not Massive `O:` identifiers. MCP takes `symbols` as a string array.

Responses include `provider`, `cache_hit`, and `fetched_at`. Expirations/chains cache for five minutes; quotes/Greeks for two seconds, in a separate in-memory cache capped at 1,000 entries. Quote `timestamp` is upstream market time; Greek calculation time is not supplied. Decimal values are nullable strings; absent data is never replaced with zero. Batch responses list `missing_symbols`. Contract multipliers/sizes use upstream values, never a fixed 100.

Provider status adds `options_live`, showing configuration, last successful query time and last error. Configured does not mean the account has quote permissions. HTTP errors distinguish disabled (503), invalid input (400), quote permission (403), rate limit (429), timeout (504) and other upstream failures (502). No automatic Massive fallback. Trading, streaming, UI and historical option backfill are outside this feature.

### Native iOS / Swift SDK

The optional, dependency-free [MarketBridgeSDK](sdk/swift/README.md) connects to the authenticated go-client remote listener over HTTPS and WebSocket. It does not embed the Go client, Redis, ClickHouse or a database. Add `sdk/swift` as a local Swift Package; the repository root is not a remote Swift package.

Remote access / 远端接入：[配置远端端口与鉴权](docs/go-client-remote-access.md)。未配置 `GO_CLIENT_REMOTE_PORT` 时不开启远端服务。

HTTP plugins / 私有服务插件：[环境配置与路由白名单](docs/go-client-plugins.md)。未配置 `GO_CLIENT_PLUGINS` 时禁用；插件源码独立部署。
