# go-server 部署、验证与故障排查

[MCP 独立用户、限流与崩溃排查](mcp-operations.md)

本文面向只部署 `go-server` 的运维场景，覆盖 Docker Compose、Nginx/OpenResty、历史数据接口、Longbridge/Binance 实时行情和常见故障排查。示例域名统一使用 `stock.example.com`，执行前请替换成实际域名。

## 镜像版本与升级

使用[部署模板](../deploy/compose.server.yaml)时，删除或留空 `MARKET_BRIDGE_VERSION` 即使用 `latest`。如需固定版本，在 .env 设置 `MARKET_BRIDGE_VERSION=v0.5.0`。安装和升级脚本显式传入的 `--version` 优先。若旧模板仍要求版本，先把镜像标签部分改为 `${MARKET_BRIDGE_VERSION:-latest}`，或保留 `MARKET_BRIDGE_VERSION=latest`。

`latest` 会随 dev 构建和正式发布更新。运行中的容器不会自动替换。在部署目录按需执行：

```bash
docker compose config --images
docker compose pull go-server
docker compose up -d go-server
```

## 1. Provider 分工

`go-server` 的历史数据与实时行情由两组独立配置控制：

```dotenv
# 美股和期货历史数据：mock 或 massive
GO_SERVER_PROVIDER=massive
MASSIVE_API_KEY=...

# 指数历史数据独立选择；默认 disabled
GO_SERVER_INDEX_PROVIDER=longbridge

# 可选：FMP 股票新闻和公司公告，独立于历史行情 Provider
GO_SERVER_NEWS_PROVIDER=fmp
FMP_API_KEY=...
FMP_NEWS_POLL_INTERVAL=60s

# 港股/A 股历史和实时行情
GO_SERVER_LONGBRIDGE_HISTORY_ENABLED=true
LONGBRIDGE_APP_KEY=...
LONGBRIDGE_APP_SECRET=...
LONGBRIDGE_ACCESS_TOKEN=...

# Binance Spot 历史和实时公共行情（不需要 Binance API Key）
GO_SERVER_BINANCE_ENABLED=true

# 同时运行多个实时源
GO_SERVER_LIVE_PROVIDERS=longbridge,binance
```

不要把 `GO_SERVER_PROVIDER` 设置为 `longbridge` 或 `binance`。它只选择裸代码美股和 `F:` 期货的基础历史 Provider；`I:` 指数由 `GO_SERVER_INDEX_PROVIDER=disabled|longbridge|fmp|massive|mock` 独立选择，默认关闭且不会自动回退。服务根据代码后缀把 `.HK/.SH/.SZ` 路由到 Longbridge，把 `.BINANCE` 路由到 Binance。旧配置 `GO_SERVER_LIVE_PROVIDER=longbridge` 仍可用；需要多个实时源时使用复数配置。

默认不开启 Longbridge 深度订阅，以减少权限和订阅额度要求。如账号已有深度权限，可设置 `GO_SERVER_LONGBRIDGE_DEPTH_ENABLED=true`；Web 页面会在 K 线右侧显示逐笔成交和盘口，并在该开关关闭时明确提示。Longbridge 单次历史接口最多返回 1000 根，服务会自动分页；供应商的频率、市场权限和每月标的额度仍然适用。

### 1.1 市场代码和默认参数

| 市场 | 示例 | 默认 session | 页面 / API `auto` adjustment |
| --- | --- | --- | --- |
| 美股 | `AAPL` 或 `AAPL.US` | `regular` | `forward_adjusted` / `split_adjusted` |
| 美国指数 | `I:VIX`、`I:NDX` | `regular` | `raw` |
| 香港指数 | `I:HSI`、`I:HSTECH` | `regular` | `raw` |
| 美国期货合约 | `F:MNQZ6`、`F:ESZ6` | `continuous` | `raw` |
| 港股 | `700.HK` | `regular` | `forward_adjusted` |
| 沪市 | `600519.SH` | `regular` | `forward_adjusted` |
| 深市 | `000001.SZ` | `regular` | `forward_adjusted` |
| Binance Spot | `BTCUSDT.BINANCE` | `continuous` | `raw` |

一个 dataset 不能把连续交易品种与 regular-session 品种混在一起。页面对美股显式发送 `forward_adjusted`；API 为兼容已有调用，省略 adjustment 或传 `auto` 时，美股仍解析为 `split_adjusted`。港股/A 股的 `auto` 为 `forward_adjusted`，指数、期货和 Binance 为 `raw`。

指数对外统一使用 `I:` 代码，但各 Provider 会转换为自己的原生代码。Longbridge 支持 `I:NDX/I:SPX/I:VIX/I:IXIC/I:DJI/I:HSI/I:HSCEI/I:HSTECH`；FMP 支持 `I:VIX/I:NDX/I:SPX/I:IXIC/I:DJI/I:HSI`，并复用 `FMP_API_KEY/FMP_BASE_URL`。选择 FMP 不要求启用 FMP 新闻，选择 Longbridge 也不要求开启港股/A 股历史。未被所选 Provider 支持的指数会直接报错，不会换源或用 ETF 代替。

长桥美国指数原生代码带前导点：`I:NDX`（纳斯达克 100）映射为 `.NDX.US`，`I:SPX`（标普 500）映射为 `.SPX.US`，`I:VIX` 映射为 `.VIX.US`。`I:IXIC` 是纳斯达克综合指数，与纳斯达克 100 不同。客户端仍使用 `I:` 代码，服务端统一转换；指数使用 `raw`，无须复权。部分指数的成交额或成交量可能为零，不应视为行情缺失。

`go-server` 要求配置 `LONGBRIDGE_APP_KEY/LONGBRIDGE_APP_SECRET/LONGBRIDGE_ACCESS_TOKEN`，不会读取 `longbridge auth login` 保存的 CLI OAuth 登录。CLI 验证时，当前目录 `.env` 中的空长桥凭据可能导致 `401001: token empty`；可从不含该 `.env` 的目录运行 CLI。CLI 调用成功不代表服务端凭据已配置。

可通过 `GO_SERVER_INDEX_ROUTES` 为单个指数指定历史源，例如：

```dotenv
GO_SERVER_INDEX_PROVIDER=disabled
GO_SERVER_INDEX_ROUTES=I:HSI=longbridge,I:HSCEI=longbridge,I:HSTECH=longbridge,I:IXIC=longbridge,I:DJI=longbridge,I:VIX=longbridge,I:NDX=longbridge,I:SPX=longbridge
```

精确配置优先于默认来源，未匹配指数使用 `GO_SERVER_INDEX_PROVIDER`；默认关闭时未匹配指数报错。路由值支持 `longbridge/fmp/massive/mock/disabled`，显式 `disabled` 可覆盖已启用的默认源。代码和来源忽略大小写及两端空白；重复代码、非法代码、未知来源以及长桥/FMP适配器不支持的显式映射会使服务启动失败。所有被引用的来源均需提供凭据，长桥连接和 Massive 配额统计与现有功能共享。权限不足、限流或上游故障不会触发换源。

修改后需重启服务；启动日志和状态接口的 `index.routes` 展示实际配置及各路由历史年限，`provider` 字段仍表示默认源。路由配置会进入数据集和持久化历史缓存版本，避免读取旧源数据；仅调整配置顺序不会改变版本。此配置只影响历史 K 线，不启用指数实时订阅。

启用 ClickHouse 时，启动会创建 `index_history` 表，以数据版本作为排序键的一部分隔离指数历史；旧 `kline_1m` 数据不删除，指数首次请求会重新取数。新表按时间保留 1825 天。指数与非指数混合请求走 Provider/Redis 缓存；纯指数请求可使用版本化 ClickHouse 缓存。新源取数失败不会读取旧版本指数数据。

Massive 的 Stocks、Indices 和 Futures 是三个独立产品。选择 `GO_SERVER_INDEX_PROVIDER=massive` 时，需要在同一个 Massive 账号中另行启用 Indices Basic 或对应付费套餐。Massive 指数沿用 `/v2/aggs`；期货走 `/futures/v1/aggs`，本服务额外使用 `F:` 区分资产类型，且必须填写带到期月份/年份的实际合约代码，例如 `F:MNQZ6`，不能只写产品代码 `MNQ`。

美股 `regular` 的 `1h/2h/3h/4h` 统一从 Massive 30 分钟母线按纽约时间 `09:30` 锚定聚合，最后不足完整周期的 K 线仍返回。美股 `forward_adjusted` 使用拆股调整行情叠加累计分红因子；Stocks Basic 只支持最近两年，超出范围需升级 Massive 套餐或改用 `split_adjusted`。浏览器不提供起止时间控件，会按周期分块加载并在左拖时补齐至少两年；REST 接口仍要求显式 `from/to`。

## 2. Docker Compose 运维

### 2.1 Compose V2/V5 安装

推荐使用插件形式的 Compose，命令为 `docker compose`。Ubuntu/Debian 在配置了 Docker 官方软件源后可安装：

```bash
apt-get update
apt-get install -y docker-compose-plugin
docker compose version
```

如果 APT 找不到 `docker-compose-plugin`，可以只安装 CLI 插件，不升级或重启 Docker Engine。下面以 Linux x86-64 和固定版本为例：

```bash
mkdir -p /usr/local/lib/docker/cli-plugins
curl -fSL \
  https://github.com/docker/compose/releases/download/v5.5.0/docker-compose-linux-x86_64 \
  -o /usr/local/lib/docker/cli-plugins/docker-compose
chmod +x /usr/local/lib/docker/cli-plugins/docker-compose
docker compose version
```

安装 Compose 插件不会停止 Docker daemon 或现有容器。原来的 `docker-compose` V1 可以继续共存。

### 2.2 Compose V1 兼容

旧版 `docker-compose` 遇到以下错误：

```text
'name' does not match any of the regexes: '^x-'
```

说明它不支持 Compose Specification 的顶层 `name`；它通常也不支持 `pull_policy`。暂时只能使用 V1 时：

1. 删除顶层 `name:`。
2. 删除服务中的 `pull_policy:`。
3. 添加顶层 `version: "3.8"`。
4. 用 `-p market-bridge-server` 固定项目名。
5. 用独立的 `pull` 命令实现每次拉取镜像。

```bash
docker-compose -p market-bridge-server pull
docker-compose -p market-bridge-server up -d
```

### 2.3 配置校验、拉取与启动

```bash
cd ~/market-bridge

# 成功时没有输出
docker compose config --quiet

# 只下载镜像，不停止或重建容器
docker compose pull

# 创建或更新当前 Compose 项目
docker compose up -d
```

`docker compose ps` 只显示当前 Compose 项目的容器，`docker ps` 显示整台机器上所有运行中的容器：

```bash
docker compose ps
docker compose ps -a
docker ps
docker ps -a
```

执行 `docker compose pull` 只会拉取镜像，不会创建容器。`docker compose up -d` 只管理当前项目，不会重启其他独立项目的容器；但当当前服务的镜像或配置发生变化时，它可能重建当前服务。单实例部署会因此产生短暂中断。

### 2.4 修改 `.env` 后重新加载

`docker compose restart` 不会重新读取 `.env`。修改 `.env` 后必须重建：

```bash
docker compose up -d --force-recreate go-server
docker compose ps
docker compose logs --tail=100 go-server
```

只是在配置未变化时重启进程，才使用：

```bash
docker compose restart go-server
```

如果 `.env` 中已经存在变量，但 `docker compose config` 和容器环境中都没有该变量，说明
部署目录的 `compose.yaml` 版本较旧。保留 `.env` 并刷新服务端模板：

```bash
curl -fsSL \
  https://raw.githubusercontent.com/scott4game/market-bridge/dev/deploy/refresh-server-compose.sh |
  bash
docker compose up -d --force-recreate go-server
```

刷新脚本会先使用现有 `.env` 校验下载的模板，并把原文件备份为带时间戳的
`compose.yaml.backup.*`。刷新后可以确认新增变量已进入容器：

```bash
docker compose config | grep GO_SERVER_LONGBRIDGE_HISTORY_ENABLED
docker inspect "$(docker compose ps -q go-server)" \
  --format '{{range .Config.Env}}{{println .}}{{end}}' |
  grep '^GO_SERVER_LONGBRIDGE_HISTORY_ENABLED='
```

#### 2.4.1 从 ClickHouse 日分区表升级

旧版 `market.kline_1m` 按日期分区，一次回填多年历史数据可能触发 ClickHouse
`TOO_MANY_PARTS`。更新镜像后，先停止所有写入同一 ClickHouse 的服务，再删除旧 K 线表：

```sql
DROP TABLE IF EXISTS market.kline_1m SYNC;
```

随后启动更新后的 go-server：

```bash
docker compose up -d --force-recreate go-server
docker compose logs --tail=100 go-server
```

服务会自动创建按市场和月份分区的空表。旧 K 线不可恢复，但内部存储布局版本会自动
废弃旧覆盖记录和 Redis 查询缓存，首次查询将从 Provider 重新拉取。不要只提高
`max_partitions_per_insert_block`，这不会解决按日过度分区造成的长期性能问题。

### 2.5 团队成员与个人 API Key

多账号模式有两类凭据：

- `GO_SERVER_TOKEN`：配置在 go-server 的 `.env` 中，是兼容旧部署的系统级管理员票据。它具有管理员权限，不应分发给普通成员。
- 个人 API Key：由管理员为团队成员签发，可单独撤销、设置配额和统计用量。一个用户可以为不同设备持有多个 Key。

#### 2.5.1 配置系统管理员票据

服务端 `.env` 必须保留一个足够长的随机 Token：

```dotenv
GO_SERVER_TOKEN=replace-with-a-long-random-token
```

修改后需要重建容器才能加载新配置：

```bash
docker compose up -d --force-recreate go-server
```

#### 2.5.2 创建团队用户

新增团队成员时，不要复制管理员 Token，而应先创建独立用户：

```bash
docker compose exec go-server go-server admin user create --name alice --role member
docker compose exec go-server go-server admin user list
```

`--role` 支持 `member` 和 `admin`。普通团队成员应使用 `member`；`admin` 可以访问管理级接口，只应授予受信任的管理员。

#### 2.5.3 签发个人 API Key

为 Alice 的电脑签发默认有效期一年的 Key：

```bash
docker compose exec go-server go-server admin key create --user alice --name laptop
```

命令会输出类似下面的内容：

```text
API key (shown once): mbk_前缀.完整密钥
```

完整 Key 只显示一次，应立即通过安全方式交给用户。需要自定义有效期时使用 Go duration 格式，例如签发一个有效期 30 天的 Key：

```bash
docker compose exec go-server go-server admin key create \
  --user alice \
  --name temporary \
  --expires-in 720h
```

一个用户可以拥有多个 Key，建议按设备或用途分别签发，方便单独撤销：

```bash
docker compose exec go-server go-server admin key create --user alice --name laptop
docker compose exec go-server go-server admin key create --user alice --name server
```

#### 2.5.4 配置用户的 go-client

成员应将自己的完整 API Key 写入其 go-client 的 `.env`，不要填写管理员的 `GO_SERVER_TOKEN`：

```dotenv
GO_CLIENT_SERVER_URL=https://stock.example.com
GO_CLIENT_SERVER_TOKEN=mbk_前缀.完整密钥
```

配置完成后更新并启动客户端：

```bash
docker compose pull
docker compose up -d
docker compose logs -f go-client
```

直接请求 go-server API 时，通过 Bearer Header 携带相同的个人 API Key：

```bash
curl \
  -H 'Authorization: Bearer mbk_前缀.完整密钥' \
  https://stock.example.com/v1/me
```

#### 2.5.5 配额管理

`member` 的默认配额为每分钟 600 个普通请求、20 个数据集请求、2 个并发数据集构建、3 条实时连接和合计 200 个实时标的。可以为指定用户覆盖默认值：

```bash
docker compose exec go-server go-server admin quota set --user alice \
  --requests-per-minute 1000 \
  --datasets-per-minute 30 \
  --concurrent-builds 3 \
  --live-connections 5 \
  --live-symbols 200
```

清除覆盖值并恢复角色默认配额：

```bash
docker compose exec go-server go-server admin quota clear --user alice
```

#### 2.5.6 查看、撤销与禁用

Key 列表只显示元数据和前缀，不会显示完整 Key：

```bash
docker compose exec go-server go-server admin key list --user alice
docker compose exec go-server go-server admin key revoke --prefix KEY_PREFIX
```

遗失完整 Key 时不能找回，应撤销旧 Key 并重新签发。需要停用成员的所有 Key 时，可以禁用整个用户：

```bash
docker compose exec go-server go-server admin user disable --name alice
docker compose exec go-server go-server admin user enable --name alice
```

撤销、到期或禁用用户后，新请求立即失败，已有 WebSocket 最迟 60 秒断开。

#### 2.5.7 数据保存与个人接口

认证数据保存在服务端数据卷的 `/data/auth.db`。备份服务端数据卷时应同时备份该文件；数据库中只保存 Key 哈希，不保存可恢复的完整 Key。

成员可通过以下接口查看自己的身份、配额和关注列表：

```text
GET /v1/me
GET /v1/me/usage
GET /v1/me/watchlist
PUT /v1/me/watchlist
GET /v1/providers/status
```

`GET /v1/providers/massive/usage` 只允许 admin 使用。个人 Watchlist 只是收藏列表；实时代码由活跃 WebSocket 连接按需订阅，并受账户实时标的额度约束。

## 3. Nginx/OpenResty 反向代理

如果域名专用于 `go-server`，整个域名应直接代理到 `17601`，不需要额外增加 `/api` 前缀，也不需要前端服务或 Authelia 配置：

```nginx
server {
    listen      443 ssl;
    server_name stock.example.com;

    charset utf-8;
    access_log /data/log/stock.example.com.access.log;
    error_log  /data/log/stock.example.com.error.log;

    # SSL 证书配置按当前环境保留

    location / {
        proxy_pass http://GO_SERVER_IP:17601;
        proxy_http_version 1.1;

        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $http_host;
        proxy_set_header X-Forwarded-Uri $request_uri;
        proxy_set_header X-Forwarded-Ssl on;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;

        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";

        proxy_redirect off;
        proxy_next_upstream error timeout invalid_header http_500 http_502 http_503;
        proxy_buffers 64 256k;
        client_body_buffer_size 128k;

        send_timeout 5m;
        proxy_read_timeout 600s;
        proxy_send_timeout 600s;
        proxy_connect_timeout 60s;
    }
}
```

如果 OpenResty 与 `go-server` 在同一台机器，优先使用：

```nginx
proxy_pass http://127.0.0.1:17601;
```

当前生产 Compose 默认只发布 `127.0.0.1:17601`。跨机器反向代理时，应使用受保护的内网链路，或调整端口监听并通过防火墙仅放行反向代理服务器。

检查并平滑重载：

```bash
openresty -t
systemctl reload openresty
```

## 4. 快速验证

以下示例先设置公共地址，并从部署目录中的 `.env` 加载 Token：

```bash
cd ~/market-bridge
export MARKET_BRIDGE_URL=https://stock.example.com
set -a
. ./.env
set +a
```

不要把 `.env` 或 Token 输出到日志、工单和聊天记录。

### 4.1 健康检查

```bash
curl -i "$MARKET_BRIDGE_URL/healthz"
```

预期：

```http
HTTP/1.1 200 OK
Content-Type: application/json

{"status":"ok"}
```

`/healthz` 只表示 HTTP 进程可用，不代表 Massive 或 Longbridge 上游已经连接成功。

### 4.2 鉴权检查

受保护的 `/v1/*` 接口需要 Bearer Token：

```bash
curl -i \
  -H "Authorization: Bearer $GO_SERVER_TOKEN" \
  "$MARKET_BRIDGE_URL/v1/providers/massive/usage"
```

未携带或携带错误 Token 时应返回 `401`。未启用 Massive 时，使用正确 Token 访问用量接口会返回 `404`。

### 4.3 创建历史数据集

下面请求 AAPL 的一小时 1 分钟 K 线。`GO_SERVER_PROVIDER=massive` 时数据来自 Massive；设置为 `mock` 时只会返回模拟数据。

```bash
response="$(curl -fsS -X POST \
  -H "Authorization: Bearer $GO_SERVER_TOKEN" \
  -H 'Content-Type: application/json' \
  "$MARKET_BRIDGE_URL/v1/datasets" \
  -d '{
    "symbols":["AAPL"],
    "interval":"1m",
    "from":"2025-01-02T14:30:00Z",
    "to":"2025-01-02T15:30:00Z",
    "session":"regular",
    "adjustment":"split_adjusted"
  }')"
printf '%s\n' "$response"
```

响应中的 `state` 为 `building` 或 `ready`。安装了 `jq` 时可以继续查询：

```bash
dataset_id="$(printf '%s' "$response" | jq -r .dataset_id)"

curl -fsS \
  -H "Authorization: Bearer $GO_SERVER_TOKEN" \
  "$MARKET_BRIDGE_URL/v1/datasets/$dataset_id" | jq

curl -fsS \
  -H "Authorization: Bearer $GO_SERVER_TOKEN" \
  "$MARKET_BRIDGE_URL/v1/datasets/$dataset_id/manifest" | jq
```

状态变成 `ready` 后，从 manifest 的 `partitions[].name` 取得文件名并下载：

```bash
partition_name="$(curl -fsS \
  -H "Authorization: Bearer $GO_SERVER_TOKEN" \
  "$MARKET_BRIDGE_URL/v1/datasets/$dataset_id/manifest" \
  | jq -r '.partitions[0].name')"

curl -fL \
  -H "Authorization: Bearer $GO_SERVER_TOKEN" \
  "$MARKET_BRIDGE_URL/v1/datasets/$dataset_id/files/$partition_name" \
  -o "$(basename "$partition_name")"
```

## 5. Longbridge 实时行情验证

### 5.1 确认容器配置

检查非敏感配置，并只报告密钥是否存在：

```bash
docker compose exec go-server sh -c '
for name in \
  GO_SERVER_LIVE_PROVIDER \
  GO_SERVER_LIVE_PROVIDERS \
  GO_SERVER_LONGBRIDGE_HISTORY_ENABLED \
  GO_SERVER_LONGBRIDGE_DEPTH_ENABLED \
  GO_SERVER_BINANCE_ENABLED \
  LONGBRIDGE_APP_KEY \
  LONGBRIDGE_APP_SECRET \
  LONGBRIDGE_ACCESS_TOKEN
do
  if [ -n "$(printenv "$name")" ]; then
    echo "$name=set"
  else
    echo "$name=MISSING"
  fi
done
'
```

日志应包含：

```text
Longbridge live provider enabled: watchlist=AAPL,NVDA
```

```bash
docker compose logs --tail=100 go-server
```

### 5.2 用 curl 验证 WebSocket 握手

`curl` 可以验证域名、HTTPS、Bearer Token、OpenResty WebSocket 转发和服务端握手，但不能方便地发送有效的 WebSocket 订阅帧：

```bash
curl --http1.1 -i -N --max-time 5 \
  -H "Authorization: Bearer $GO_SERVER_TOKEN" \
  -H "Connection: Upgrade" \
  -H "Upgrade: websocket" \
  -H "Sec-WebSocket-Version: 13" \
  -H "Sec-WebSocket-Key: SGVsbG9Xb3JsZDEyMzQ1Ng==" \
  "$MARKET_BRIDGE_URL/v1/live/ws"
```

成功时会先看到：

```http
HTTP/1.1 101 Switching Protocols
Connection: upgrade
Upgrade: websocket
```

随后出现 `curl: (28) Operation timed out` 是预期行为：服务端正在等待客户端发送订阅帧。某些网络代理还会在最前面显示 `HTTP/1.1 200 Connection established`，这也不是业务错误。

### 5.3 用 wscat 接收真实行情

macOS 或已安装 Node.js 的环境可以运行：

```bash
npx --yes wscat \
  -c "${MARKET_BRIDGE_URL/https:/wss:}/v1/live/ws" \
  -H "Authorization: Bearer $GO_SERVER_TOKEN"
```

连接成功后，在 `>` 提示符中输入：

```json
{"symbols":["AAPL"],"events":["bar","quote","trade","depth"]}
```

服务端会按连接中的 `symbols` 动态订阅，单个 member 默认最多 200 个标的。直接把这段 JSON 输入普通 shell 会被 zsh/bash 当作命令，必须在 `wscat` 或 `websocat` 的连接内发送。

macOS 也可以使用 `websocat`：

```bash
brew install websocat
websocat \
  -H="Authorization: Bearer $GO_SERVER_TOKEN" \
  "${MARKET_BRIDGE_URL/https:/wss:}/v1/live/ws"
```

真实 Longbridge 行情应包含：

```json
{"cursor":{"stream_epoch":"lb-..."},"quote":{"last_done":"103.000000","change_percent":"3.000000","source":"longbridge"}}
```

如果收到以下字段，说明仍在使用 Mock 实时源：

```json
{"cursor":{"stream_epoch":"mock"},"bar":{"source":"mock-live"}}
```

此时确认 `.env` 中设置了 `GO_SERVER_LIVE_PROVIDERS=longbridge,binance`（只用 Longbridge 时也可保留旧的单值配置），再执行：

```bash
docker compose up -d --force-recreate go-server
```

连接成功但暂时没有推送时，还需确认当前交易时段、订阅标的是否在 watchlist，以及 Longbridge 账户是否具备对应市场和数据类型的 OpenAPI 行情权限。未购买深度行情时，能收到 `bar`/`trade` 但收不到 `depth` 不代表连接失败。

## 6. Longbridge `1006 unexpected EOF` 排查

以下日志表示 `go-server` 已选择 Longbridge，但上游行情连接被远端或中间网络直接断开，当前不能稳定接收真实行情：

```text
close conn, err: websocket: close 1006 (abnormal closure): unexpected EOF
start reconnecting.
reconnect success
```

按以下顺序排查：

1. 停止其他使用相同 Longbridge 凭据的程序或服务器，排除重复连接。
2. 检查 Access Token 是否过期、撤销或已经重新生成；必要时生成新 Token。
3. 如果 Longbridge 开发者后台启用了 IP 白名单，加入当前服务器出口 IP。
4. 检查服务器到 Longbridge 行情网关的网络链路。
5. 检查区域配置；非明确需要时不要强制设置 `LONGBRIDGE_REGION=cn`。

查询服务器 IPv4 出口地址：

```bash
curl -4 https://api.ipify.org
echo
```

测试到 Longbridge `.com` 行情网关的基础 WebSocket 链路：

```bash
curl --http1.1 -i -N --max-time 5 \
  -H "Connection: Upgrade" \
  -H "Upgrade: websocket" \
  -H "Sec-WebSocket-Version: 13" \
  -H "Sec-WebSocket-Key: SGVsbG9Xb3JsZDEyMzQ1Ng==" \
  "https://openapi-quote.longbridge.com?version=1&codec=1&platform=9"
```

基础链路正常时应返回 `101 Switching Protocols` 并保持到超时。响应中出现 CloudFront、CDN 或接入点响应头不代表错误。这个测试不发送 Longbridge 二进制鉴权包，因此只能证明 DNS、TLS、WebSocket 升级和基础网络路径正常，不能证明 App Key、Access Token、IP 白名单或行情权限有效。

如果这里返回 `101` 并保持到超时，但 `go-server` 仍持续出现 `1006 unexpected EOF`，优先检查重复连接、Access Token、IP 白名单和 Longbridge 开发者权限。更新 Token、白名单或网络配置后重新创建容器：

```bash
docker compose up -d --force-recreate go-server
docker compose logs -f --since=30s go-server
```

恢复后再次通过 `wscat` 验证，最终以收到 `stream_epoch: lb-...` 或 `source: longbridge` 为准。只看到启动日志或 `/healthz` 成功不足以证明实时行情已经可用。

相关官方说明：

- [Longbridge Socket 控制命令与断开原因](https://open.longbridge.com/docs/socket/control-command)
- [Longbridge 接入地址与区域选择](https://open.longbridge.com/docs/getting-started)
- [Longbridge 行情权限等级](https://open.longbridge.com/docs/quote/overview)

## 7. 常用诊断命令

```bash
# 当前 Compose 项目状态
docker compose ps

# 最近日志
docker compose logs --tail=100 go-server

# 持续日志
docker compose logs -f go-server

# 容器健康状态（避免依赖项目生成的容器名称）
container_id="$(docker compose ps -q go-server)"
docker inspect \
  --format '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' \
  "$container_id"

# 本机绕过 Nginx 检查服务
curl -i http://127.0.0.1:17601/healthz

# 公网经过 Nginx 检查服务
curl -i https://stock.example.com/healthz
```


## 从前复权v3升级到v4

1. 保留原始/split-adjusted行情和旧结果审计副本，先更新服务端，再更新客户端（无需修改股票代码或交易规则）。本次发布不自动重启已有容器。
2. 确认调整曲线版本为massive-qfq-v4；上游historical_adjustment_factor已经累计，不能再次连乘。客户端遇到旧版本会明确拒绝，而不是默默继续使用。
3. v4语义进入派生缓存键，旧数据按正常保留策略过期，不需要清空原始ClickHouse行情。外部应用自有缓存、导出文件、指标和回测输入不会自动被修改，必须使用新曲线重新生成并记录版本，避免混用。
4. 证券profiles接口重新校验旧缓存并提供excluded；从新合格名单重建调用方股票池，不能继续把旧候选数量当作合格数量。
5. 按error_details区分复权/分类、权限、限流、网络和真实空数据；遵循retry_after_seconds/Retry-After。不得为了消除缺口而改用后来更有利的成交价格。

推送dev会按现有Release workflow执行测试并发布镜像。镜像发布成功不等于运行中的服务已升级，也不等于历史回测已重建。
