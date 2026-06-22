# 过往事故复盘库（节选）

> 这是 War Room HistoryScout 检索的知识源。每段事故都包括症状、根因和修复方式，
> 便于 LLM 找"相似案例"作为类比证据。

---

## INC-2025-1120 — trade-api 内存压力导致 p95 抖动

**发生时间**：2025-11-20 16:00–16:45
**严重度**：S2（部分用户受影响，未全量）
**症状**：trade-api 服务 p95 延迟从 80ms 飙到 1.8s，伴随 ERROR 日志中出现 `OutOfMemoryError: Java heap space`；
GC pause duration 从 ~6ms 跳到 200ms 以上。

**根因**：当天 14:30 上线 v3.1.0，把 PriceQuoteAggregator 的 `batch_size`
配置从 50 调到 200。批量体积扩大 4 倍导致单次处理峰值堆占用接近上限，
JVM 进入频繁 Full GC 状态，引发请求积压。

**修复方式**：on-call 回滚到 v3.0.9 后 3 分钟内 latency 恢复，
后续永久修复为：保留 batch_size=200 但同时把 `-Xmx` 从 2G 提到 3G。

**教训关键词**：batch_size / OOM / GC / Java heap / 业务批处理 / 配置变更

---

## INC-2025-0915 — order-service DB 连接池耗尽

**发生时间**：2025-09-15 02:13–02:35
**严重度**：S3（夜间低峰，但报警刺眼）
**症状**：order-service 所有写接口 p99 在 30 秒内从 120ms 升到 6s，
大量 `pool exhausted, waited 5000ms` 日志；DB 自身正常。

**根因**：当晚 02:10 触发的离线对账任务通过同一连接池跑长事务，
占用了 90% 连接。在线请求被挤到队尾。

**修复方式**：把对账任务切换到只读副本 + 独立连接池，
线上池补一个 maxLifetime=30 分钟兜底。

**教训关键词**：连接池 / 长事务 / 离线任务 / pool exhausted

---

## INC-2024-1108 — search-svc 缓存击穿

**发生时间**：2024-11-08 21:00:00–21:00:45
**严重度**：S2（45 秒短促，但 5xx 占比一度 22%）
**症状**：21:00:00 整点 search-svc 的 sessions-v2 cache key 全量过期，
50K 用户瞬间击穿到下游 sessions-rpc。下游 latency 从 18ms 飙到 800ms。

**根因**：cache 用了固定 TTL（24 小时），过期时间集中在 21:00 整点。

**修复方式**：把 TTL 改为 `24h ± rand(1h)`，并加 single-flight 防止重复回源。

**教训关键词**：缓存击穿 / cache stampede / TTL / single-flight / 击穿

---

## INC-2025-0322 — payment 上游级联超时

**发生时间**：2025-03-22 17:08–17:30
**严重度**：S2
**症状**：checkout 调 payment 大量超时，但 payment 自身指标看起来正常；
checkout 的线程池被打满，新请求排队。

**根因**：payment 上游 stripe-proxy 在 17:08 发布了 v2.1，里面新加的
风控检查给单次请求加了 1.2s。payment 默认 2s timeout 还撑得住，
但下游 checkout 自己的连接池是 100，瞬间被慢请求占满。

**修复方式**：stripe-proxy 回滚；后续给 checkout → payment 加 circuit breaker。

**教训关键词**：级联超时 / cascading / circuit breaker / 上游慢
