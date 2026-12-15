# MCP v0.5.0 · Operations / 运维排障

[中文接入](go-server-mcp.md) · [English integration](go-server-mcp.en.md) · [SDK examples](../examples/mcp/)

**Breaking change:** Replace REST credentials with a separate MCP key per business. Only /mcp is needed; remove old storage probes. Keep the existing REST configuration and persistent data volume. Key creation is offline via CLI, never a public endpoint. One server per mcp.db.

升级时使用新版 Compose 模板，保留原有 REST 配置和数据卷。给每个业务创建不同用户，不能复用同一用户来区分不同业务。移除旧版状态探测，连接地址为 HTTPS 源地址加 /mcp。服务默认关闭。回滚到旧版前先关闭 MCP，避免重新开放旧鉴权。

```dotenv
GO_SERVER_MCP_ENABLED=true
GO_SERVER_MCP_REQUESTS_PER_MINUTE=600
GO_SERVER_MCP_MAX_CONCURRENT=8
GO_SERVER_MCP_GLOBAL_MAX_CONCURRENT=32
GO_SERVER_MCP_TIMEOUT_SECONDS=120
GO_SERVER_MCP_AUDIT_RETENTION_DAYS=30
```

```bash
docker compose exec go-server go-server admin mcp user create --name business-a
docker compose exec go-server go-server admin mcp key create --user business-a --name primary
docker compose exec go-server go-server admin mcp user list
docker compose exec go-server go-server admin mcp key list --user business-a
docker compose exec go-server go-server admin mcp quota set --user business-a --rpm 300 --concurrent 4
docker compose exec go-server go-server admin mcp quota clear --user business-a
```

Rotate by issuing a second key, switching the caller and revoking the old ID. Changes affect new requests immediately. All six tools are identical for every user. Disable a user to stop new requests from all their keys.

轮换时先创建新密钥，切换业务后再吊销旧 ID。禁用或吊销仅影响后续请求，不强制中止执行中的调用。

```bash
docker compose exec go-server go-server admin mcp key revoke --id OLD_KEY_ID
docker compose exec go-server go-server admin mcp user disable --name business-a
docker compose exec go-server go-server admin mcp user enable --name business-a
```

## Incident triage / 排查顺序

```bash
docker compose exec go-server go-server admin mcp usage --since 1h
docker compose exec go-server go-server admin mcp active
docker compose exec go-server go-server admin mcp logs --status interrupted
docker compose exec go-server go-server admin mcp logs --slow-ms 3000 --since 1h
docker compose exec go-server go-server admin mcp logs --user business-a --since 1h
docker compose logs --since 1h go-server
docker stats --no-stream
```

Usage ranks by response bytes. Counts include handshake requests and rejections. P95 uses completed durations. Concurrency is sampled at tool admission. Logs show up to 500 recent matches, Unix milliseconds; default lookback 30 days. Correlate X-Request-ID with logs, host CPU, memory/OOM events, storage and provider health. Response bytes are not CPU or RAM usage. Interrupted means no completion was recorded before restart, not proof of causation.

按响应字节数排序，次数包含握手及拒绝，P95 统计已记录耗时的请求。并发为工具准入时采样。日志默认最近 30 天，最多 500 条，时间为 Unix 毫秒。用 X-Request-ID 对照进程日志、宿主机 CPU、内存、OOM 事件、数据库和上游状态。重启后 interrupted 表示上次未写入结束记录，不能单独证明该业务导致崩溃。

HTTP 429: fixed minute quota or tool concurrency cap. HTTP 400: split history over 100,000 estimated buckets regardless of limit (option bars use daily estimates). Timeouts propagate cancellation; provider cancellation is cooperative. HTTP 503: check audit database and disk space.

每分钟额度按用户所有密钥合计，并发限制只计工具调用。超过十万个预估时间桶请拆分查询，limit 不缩小查询区间。审计写入失败时检查数据卷权限与磁盘空间。
