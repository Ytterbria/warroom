# War Room — Architecture Spec

> 给 Go 新手的第一份"超出 hello-world"的架构评审稿。读完即可决定是否动手写代码。
> 模型后端：Claude 4.8（通过 Anthropic 协议代理）；框架：trpc-agent-go。

---

## 1. Vision（≤3 句）

**War Room** 是一个"AI 事件指挥官"演示项目：用户输入一条线上告警，一位 Commander Agent 立即并行派出 4 个侦察兵 Agent（Logs / Metrics / Deploy / History），15 秒内汇出带证据链与置信度的根因报告。**Wow Moment**：4 个 Scout 在终端里同时滚动思考，最后 Commander 把时间线上的孤立线索串成一条"部署 → GC 抖动 → OOM 日志 → 延迟尖刺"的因果链。它的意义在于：用一个真实运维场景，把 trpc-agent-go 11 个 MUST 级特性（多 Agent、并行、Tool、Session、Callback、流式、Tracing…）全部跑一遍，作为团队进入 Agent 工程化的标准切片。

---

## 2. Demo Experience

### 命令行入口（4 个子命令）

```bash
./warroom replay checkout-regression-2026-06   # 主推：复现剧本，60 秒电梯演示
./warroom interactive                          # 自由对话模式
./warroom dispatch '<alert text>'              # 一次性派单
./warroom list-incidents                       # 列出内置剧本
```

### 60 秒电梯脚本（`replay` 模式）

| 时间 | 屏幕事件 |
|---|---|
| 0–2s | Banner + 模型 / Session ID |
| 2–5s | Alert 面板：`checkout p95: 120ms → 2.1s (17.5x)` |
| 5–8s | Commander：“Dispatch scouts. Parallel investigation.” |
| 8–30s | **4 个 Scout 同屏并行流式输出**（关键 wow） |
| 30–45s | Commander 综合：时间线 + 证据链 + **94% 置信度** |
| 45–55s | 缓解方案：①回滚 batch_size ②扩堆 512MB；ETA 3–5min |
| 55–60s | 报告路径输出，结束 |

剧本固定 5 个：`checkout-regression`、`cascading-timeout`、`memory-leak`、`db-pool-exhausted`、`cache-stampede`。**全部用 fixture 喂数据**，不依赖任何真实后端，演示零外部依赖。

---

## 3. Agent Topology

### 选型决策：**LLMAgent (Commander) + ParallelAgent (4 Scouts)** 混合

```
                    ┌──────────────────────────┐
   user alert ───►  │  Commander  (LLMAgent)   │  ◄── Claude 4.8
                    │  - 解析告警 / 决定派单   │
                    │  - 综合报告 / 输出结论   │
                    └──────────┬───────────────┘
                               │ AgentTool 调用
                               ▼
                    ┌──────────────────────────┐
                    │  ScoutSquad              │
                    │  (ParallelAgent)         │
                    └──┬────┬────┬────┬────────┘
                       │    │    │    │
              ┌────────┘    │    │    └────────┐
              ▼             ▼    ▼             ▼
         ┌────────┐   ┌────────┐ ┌────────┐ ┌────────┐
         │ Logs   │   │Metrics │ │Deploy  │ │History │
         │ Scout  │   │ Scout  │ │ Scout  │ │ Scout  │
         │(LLM+   │   │(LLM+   │ │(LLM+   │ │(LLM+   │
         │ tool)  │   │ tool)  │ │ tool)  │ │ tool)  │
         └────────┘   └────────┘ └────────┘ └────────┘
              │           │          │          │
              └───────────┴──────────┴──────────┘
                           ▼
                   fixtures/*.jsonl  (本地数据)
```

### 为什么这么选

| 候选方案 | 评价 |
|---|---|
| 纯 ParallelAgent（永远派全部 4 个） | ✅ 演示效果最炸；✅ 实现简单；⚠️ 缺少“指挥官决策感” |
| LLMAgent + 4 Scout 当 Tool（Commander 决定派谁） | ✅ 最像真实运维；⚠️ 在 demo 里可能只派 2 个，并行视觉效果打折 |
| **混合：Commander → ParallelAgent(4)**（推荐） | ✅ 兼顾决策感（Commander 的开场分析 + 收尾综合）和并行视觉震撼 |

**置信度**：高。`examples/multiagent/parallel/main.go:135` 已有可直接抄的样板。Commander 把 ParallelAgent 当一个 sub-agent 调用即可，不需要手写 goroutine。

---

## 4. Module Layout

```
warroom/
├── cmd/warroom/
│   ├── main.go                # 入口：解析子命令、初始化 Runner
│   └── trpc_go.yaml           # tRPC 服务配置
├── internal/
│   ├── commander/             # 总指挥 LLMAgent + 系统提示词
│   ├── scouts/
│   │   ├── logs.go            # LogsScout 构造器
│   │   ├── metrics.go
│   │   ├── deploy.go
│   │   └── history.go
│   ├── tools/                 # 4 个 Scout 共用的 Function Tool
│   │   ├── search_logs.go     # 读 fixtures/logs.jsonl
│   │   ├── query_metrics.go   # 读 fixtures/metrics.jsonl
│   │   ├── list_deploys.go    # 读 fixtures/deploys.jsonl
│   │   └── find_similar.go    # 读 fixtures/history.md
│   ├── tui/                   # 终端 UI：banner / 进度条 / 综合面板
│   │   ├── render.go
│   │   └── callback.go        # 把 Agent Callback 事件画到屏幕上
│   ├── incidents/             # 5 个剧本的 loader
│   │   └── loader.go
│   └── fixtures/              # //go:embed 内嵌假数据
│       ├── embed.go
│       └── data/*.jsonl
├── go.mod
└── README.md
```

### 依赖图

```
cmd/warroom
    └─► internal/commander ─► internal/scouts/* ─► internal/tools/* ─► internal/fixtures
                  │                  │
                  └──► internal/tui ◄┘   (Callback 事件流)
            internal/incidents ──► fixtures
```

**约束**：Scout 之间**不互相 import**；共享只能通过 `tools/` 或 Session。这是给新手强制立的规矩。

---

## 5. Data & Fixtures

### 每个 Scout 的输入

| Scout | 数据源 | 格式 | 规模 |
|---|---|---|---|
| Logs | `fixtures/data/logs.jsonl` | 每行一条结构化日志 `{ts, level, svc, msg}` | ~500 行/剧本 |
| Metrics | `fixtures/data/metrics.jsonl` | 时序点 `{ts, metric, value, labels}` | ~200 点/剧本 |
| Deploy | `fixtures/data/deploys.jsonl` | 部署记录 `{ts, service, version, sha, diff_summary}` | ~10 条/剧本 |
| History | `fixtures/data/history.md` | Markdown 知识库（过往事故复盘） | 5–10 KB |

### 选择 JSONL + Markdown 的理由

- **JSONL**：流式友好、`grep` 友好、Tool 可逐行过滤；比单文件 JSON 数组更像“真日志”。
- **Markdown for History**：演示 RAG-lite 体验，`find_similar` Tool 做关键词检索就够，不上向量库。
- **`//go:embed`**：编译进二进制，单文件分发，演示零外部依赖。

> **不确定项**：`tools-fixture-strategy` 子代理报告**因限流缺失**。本节是基于其他报告推断的合理默认值，M2 写第一个 Tool 时会立即验证。

---

## 6. Display & Observability

### 用户看到的“并行思考”是怎么实现的

trpc-agent-go 的 Runner 输出**事件流**（Event channel）。我们挂三类 Callback：

| Callback | 用途 | 屏幕表现 |
|---|---|---|
| `BeforeAgent` | 4 个 Scout 启动时触发 | 同时点亮 4 个 spinner |
| `AfterModel` (流式 chunk) | 每个 Scout 的 LLM token 流 | 各自面板里增量打字 |
| `AfterAgent` | Scout 完成 | spinner → ✅，输出 FINDINGS 卡片 |

由于 ParallelAgent 真并发，4 个 Callback 流在一个 select loop 里被 TUI 模块路由到对应面板，**视觉上就是 4 列同时滚**。

### Tracing（OpenTelemetry，stretch）

M5 接 OTel stdout exporter；终端结束后打印一张耗时小表：

```
Commander    │██░░░░░░│ 1.8s
LogsScout    │█████░░░│ 4.2s
MetricsScout │████░░░░│ 3.5s
DeployScout  │██░░░░░░│ 1.6s
HistoryScout │██████░░│ 5.1s   ← 关键路径
```

> **不确定项**：`observability-and-progress` 子代理报告**因限流缺失**。Callback 三件套是基于框架文档的合理推断，M3 实装时会在 examples/ 下找具体 API 形态。

---

## 7. Framework Coverage

| Feature | Tier | 落点 |
|---|---|---|
| LLMAgent | **MUST** | Commander + 4 Scout 全是 |
| ParallelAgent | **MUST** | ScoutSquad |
| Function Tool | **MUST** | tools/ 下 4 个 |
| Session (in-memory) | **MUST** | 多轮对话 + Scout 间共享 alert 上下文 |
| Agent / Model / Tool Callbacks | **MUST** | tui/callback.go 的核心 |
| 流式输出 (streaming) | **MUST** | 4 列并行打字的根本 |
| Generation config (temp/max_tokens) | **MUST** | Scout 低温、Commander 中温 |
| Cancellation / timeout | **MUST** | 单 Scout >10s 自动放弃 |
| `trpc.NewServer` + `trpc_go.yaml` | **MUST** | cmd/warroom 标配 |
| OpenTelemetry tracing | **MUST** | M5 stdout exporter |
| Structured logging | **MUST** | tlog，全程 |
| ChainAgent | SHOULD | M6 stretch：把 Commander 拆成 Plan → Synthesize |
| CycleAgent | SHOULD | 不做（场景不契合） |
| Planner (ReAct) | SHOULD | Commander 可选启用 |
| Memory（跨 Session） | SHOULD | 不做（演示用 in-memory Session 够了） |
| Knowledge / RAG | SHOULD | History Scout 用关键词检索冒充 |
| MCP Tools | STRETCH | 不做 |
| GraphAgent | STRETCH | 复杂度收益比不划算，**SKIP** |
| A2A 跨服务 | STRETCH | **SKIP**：单进程更适合演示 |
| AGUI Web 前端 | STRETCH | **SKIP**：CLI 已足够炸 |
| CodeExecutor | SKIP | 与场景无关 |
| Polaris 服务发现 | SKIP | 单进程 |
| Multi-modal | SKIP | 与场景无关 |

**口径**：MUST = 不实现就不算 War Room；SHOULD = 时间允许就加；STRETCH = 二期；SKIP = 明确不做。

---

## 8. Model Backend

### 协议结论

trpc-agent-go **原生支持 Anthropic 协议**（`model/anthropic` 包），无需翻译层。

```go
import "trpc.group/trpc-go/trpc-agent-go/model/anthropic"

m := anthropic.New(
    "claude-opus-4-8",
    anthropic.WithBaseURL("https://mydamoxing.cn"),
    anthropic.WithAPIKey(os.Getenv("ANTHROPIC_API_KEY")),
)
```

### ⚠️ 写代码前必做的验证步骤

在 M1 第一行 Go 代码之前，先跑这条 curl，**确认代理真的实现 Anthropic 原生协议**：

```bash
curl -X POST https://mydamoxing.cn/v1/messages \
  -H "Authorization: Bearer $ANTHROPIC_API_KEY" \
  -H "anthropic-version: 2023-06-01" \
  -d '{"model":"claude-opus-4-8","max_tokens":64,
       "messages":[{"role":"user","content":"hi"}]}'
```

| 返回形态 | 含义 | 行动 |
|---|---|---|
| 200 + `{"content":[{"type":"text",...}]}` | Anthropic 原生 | 用 `model/anthropic` |
| 200 + `{"choices":[...]}` | 实际是 OpenAI 形态 | 用 `model/openai` + 可能换模型名 |
| 4xx `model not found` | 模型名不对 | 找代理方要可用 model id |
| 4xx `unsupported header` | 不支持 Anthropic | 退回 OpenAI 协议 |

**这是 §10 第一个 Open Question。**

---

## 9. Milestone Plan

> 每个 M 独立可跑、独立 demo、独立 commit。新手可以在任意 M 暂停回看。

| M | 目标 | 交付物 | 教学点 | LOC 累计 |
|---|---|---|---|---|
| **M1** ⭐ | **跑通 Anthropic 协议 + 单 Scout** | `cmd/warroom/main.go` + 1 个 LogsScout + 1 个 search_logs Tool + fixtures/logs.jsonl | Model 初始化、Function Tool、Runner 事件循环 | ~250 |
| M2 | 加上 Commander + 第 2、3、4 个 Scout（**串行**先跑通） | scouts/ 全集、commander/ 雏形 | 多 Agent 组合、Session 共享 | ~600 |
| M3 | **切换 ParallelAgent**，4 个 Scout 真并行 | ScoutSquad 重构 | ParallelAgent、并发安全 | ~750 |
| M4 | TUI 渲染 + Callback 接线，**4 列同屏滚动** | tui/、callback.go | Agent/Model Callback、流式渲染 | ~1100 |
| M5 | 5 个 Incident 剧本 + `replay` 子命令 + OTel tracing | incidents/、cmd 子命令 | 配置驱动、Observability | ~1400 |
| M6 | 抛光：超时取消、置信度计算、README + 录屏 | docs、polish | 生产级收尾 | ~1600 |

**🚀 我们从 M1 开始**。M1 的成功标志是终端能输出：“收到告警 → LogsScout 调用 search_logs Tool → 返回 5 条相关错误日志”。

---

## 10. Open Questions for User

请回答以下 4 个问题，回答后即可开 M1：

| # | 问题 | 选项 / 说明 | 默认 |
|---|---|---|---|
| **Q1** | **协议验证**：`https://mydamoxing.cn/v1/messages` 跑 §8 的 curl，返回是 Anthropic 形态还是 OpenAI 形态？ | 把 curl 输出贴回来即可 | — |
| Q2 | 模型 ID 字面量：填 `claude-opus-4-8` 还是别的？ | 取决于代理方接受的名字 | `claude-opus-4-8` |
| Q3 | 演示形态：CLI 终端为主 vs 加一个 Web UI？ | CLI 已足够，但 Web 可以截图发群 | **纯 CLI** |
| Q4 | Fixture 是否要“半真”？例如把你们某个真实服务的脱敏日志塞进 logs.jsonl，让演示更有代入感 | 是 / 否 / 之后再说 | **之后再说** |

> 两份子代理报告（`tools-fixture-strategy`、`observability-and-progress`）因接口限流缺失。已在 §5 §6 用其他报告交叉推断填补，但**这两块的具体 API 形态会在 M1/M4 实装时即时验证**——如果届时发现方案需要调整，会在对应 milestone 开一个 micro-RFC 再问你确认。

---

**📍 评审完成、Q1 给出 curl 结果后，立即开 M1。**
