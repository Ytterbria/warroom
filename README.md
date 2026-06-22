# 🚨 War Room — AI 事件指挥官

> 一个基于 [trpc-agent-go](https://git.woa.com/trpc-go/trpc-agent-go) 的多 Agent 协作演示项目。
> 把一条线上告警丢给 Commander Agent，它**并行**派出 4 个 Scout（Logs / Metrics / Deploy / History），
> 15 秒内汇出带证据链与置信度的根因报告。

---

## 演示一帧

```
$ warroom replay checkout-regression-2026-06

   _      __           ____
  | | /| / /__ _____/ __ \___  ___  __ _
  | |/ |/ / _ '/ __/ /_/ / _ \/ _ \/  ' \
  |__/|__/\_,_/_/ /_____/\___/\___/_/_/_/

 🚨 incident dispatch
   Model    : claude-opus-4-8
   Incident : checkout-regression-2026-06
   Alert    : checkout 服务 p95 延迟从 120ms 飙到 2100ms ...

🧭 [Commander] 启动…
   ↳ 🔧 scout-squad({"alert":"...","incident_id":"checkout-..."})
🛰 [ScoutSquad] 启动…
📜 [Logs]    启动…           ┐
📊 [Metrics] 启动…           ├─ 4 个 Scout 真并行
🚀 [Deploy]  启动…           │
📚 [History] 启动…           ┘
📜 [Logs]    FINDINGS — 14:28 起 OOM 集中爆发 …
📊 [Metrics] FINDINGS — jvm.gc_pause_ms 从 5 涨到 268 …
🚀 [Deploy]  FINDINGS — 14:15 部署 v2.3.0 调大 batch_size …
📚 [History] FINDINGS — INC-2025-1120 同模式 …
📜 [Logs]    ✓ 完成 (4.1s)
🚀 [Deploy]  ✓ 完成 (2.6s)
📊 [Metrics] ✓ 完成 (3.8s)
📚 [History] ✓ 完成 (5.2s)
🛰 [ScoutSquad] ✓ 完成 (5.3s)
🧭 [Commander] ROOT CAUSE
   14:15 部署 v2.3.0 把 OrderProcessor.batch_size 从 100 改到 500, 
   导致批处理内存峰值翻 5 倍, JVM 进入 Full GC 死循环, 14:28 触发 OOM 雪崩。

   EVIDENCE CHAIN
   - 14:15 [DeployScout] checkout v2.3.0 上线 (sha=abc1234, batch_size:100->500)
   - 14:25 [MetricsScout] jvm.gc_pause_ms 89ms (基线 5ms, 涨 ~18x)
   - 14:28 [LogsScout]    首条 OutOfMemoryError, heap=94.2%
   - 14:30 [MetricsScout] p95 latency 4356ms (基线 120ms, 涨 ~35x)
   - 类比 [HistoryScout]  INC-2025-1120 同模式 (batch_size 引发 OOM)

   CONFIDENCE
   94% (4 个 Scout 全部指向同一时间窗的因果链)

   MITIGATION
   - 立即: 回滚到 v2.2.8 (sha=3b9d2e1)  ← on-call 已经在 14:32 执行
   - 短期: 保留 batch_size=500 但同时把 -Xmx 从 2G 提到 3G
   - 长期: 批处理配置项加自动化 OOM regression test

🧭 [Commander] ✓ 完成 (12.4s)
═══════════════════════════════════════════════════════════
 📍 调查结束  total=18.2s
    ↳ 报告已保存: /Users/you/.warroom/reports/checkout-...md
```

---

## 框架特性覆盖

| 特性 | 用在哪 |
|---|---|
| **LLMAgent** | Commander + 4 个 Scout 都是 LLMAgent |
| **ParallelAgent** | 4 个 Scout 包装在 ParallelAgent 里真并发 |
| **Function Tool** | search_logs / query_metrics / list_deploys / find_similar 4 个 |
| **Agent as Tool** | ParallelAgent 通过 agenttool 包装注入 Commander |
| **Agent Callbacks** | BeforeAgent / AfterAgent 在 TUI 里画"启动 / 完成"动画 |
| **Tool Callbacks** | BeforeTool / AfterTool 在 TUI 里渲染"🔧 调用工具" |
| **流式输出** | 4 个 Scout 同屏并行打字, 用 event.Author 路由到对应面板 |
| **Generation config** | Scout 低温 (0.2), Commander 中温 (0.4) |
| **Cancellation** | Ctrl-C / 5 分钟超时通过 context 传递 |
| **go:embed** | 5 个剧本的所有 fixture 编译进单二进制 |

---

## 项目结构

```
warroom/
├── cmd/warroom/
│   ├── main.go              入口 + 子命令路由
│   ├── report.go            Commander 输出截取 + 落盘 markdown
│   └── selftest.go          离线自检
├── internal/
│   ├── commander/           Commander LLMAgent + scout-squad 装配
│   ├── scouts/              4 个 Scout LLMAgent 构造器
│   ├── tools/               4 个 Function Tool 实现
│   ├── tui/                 终端渲染 (Callback 驱动)
│   ├── incidents/           剧本元数据
│   └── fixtures/            //go:embed 数据
│       └── data/<id>/{logs,metrics,deploys}.jsonl + history.md
└── ARCHITECTURE.md          项目架构稿 (建议先读)
```

---

## 快速开始

```bash
# 1. 编译
go build -o warroom ./cmd/warroom

# 2. 自检 (不调 LLM, 5 秒内)
./warroom selftest

# 3. 列出可用剧本
./warroom list-incidents

# 4. 设置模型 endpoint
read -s ANTHROPIC_API_KEY && export ANTHROPIC_API_KEY

# 5. 主推: 跑 Commander + 4 Scout 完整调查
./warroom investigate 'checkout p95 latency 暴涨 17 倍'

# 6. 复现内置剧本 (60 秒)
./warroom replay memory-leak-2026-05
```

### 环境变量

| 变量 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `ANTHROPIC_API_KEY` | ✅ | — | 模型 key |
| `ANTHROPIC_BASE_URL` | | `https://mydamoxing.cn/v1` | OpenAI 兼容 base URL |
| `WARROOM_MODEL` | | `claude-opus-4-8` | 模型名 |

---

## 5 个内置剧本

| 剧本 ID | 类型 | 故事 |
|---|---|---|
| `checkout-regression-2026-06` | 配置变更 / OOM | batch_size 100→500 → 13min 后 OOM 雪崩 |
| `cascading-timeout-2026-03` | 级联超时 | stripe-proxy v2.1 慢 1.2s → checkout 连接池打满 |
| `memory-leak-2026-05` | 内存泄漏 | recommend v1.6.4 静态 map 缓存泄漏, 8h 后 OOMKilled |
| `db-pool-exhausted-2026-04` | 数据库连接池 | 凌晨对账走主库, 占满 45/50 连接, 在线请求排队 |
| `cache-stampede-2026-02` | 缓存击穿 | sessions-v2 整点过期, 50K 用户同时回源, 压垮下游 45s |

每个剧本都有完整的 logs/metrics/deploys/history 4 份数据，故事自洽，时间戳能交叉对应。

---

## 子命令一览

```text
warroom investigate <alert>  [-incident ID]   ★ Commander+4 Scout 并行调查
warroom dispatch    <alert>  [-incident ID]   仅派 LogsScout (M1 兼容)
warroom replay      <incident-id>             复现剧本
warroom list-incidents                        列出剧本
warroom selftest                              自检 (不调 LLM)
warroom help                                  帮助
```

---

## 设计取舍

详见 [ARCHITECTURE.md](./ARCHITECTURE.md)。几个关键决策：

1. **ParallelAgent 而非 ChainAgent**：演示价值在"4 Scout 同屏滚动"。
2. **Commander 不带工具**：Commander 只综合, Scout 才取证, 边界清晰。
3. **fixture 用 //go:embed**：单二进制零外部依赖, 演示零运维。
4. **TUI 不上 bubbletea**：颜色前缀 + 增量打字已足够 wow, 复杂度可控。
5. **5 分钟超时**：单次调查最长 5 min, Ctrl-C 可立即取消。
