// Package commander 是 War Room 的「指挥官」LLMAgent。
//
// 形态:
//
//	Commander (LLMAgent)
//	  └─ scout_squad (agenttool 包装的 ParallelAgent)
//	         ├─ logs-scout    (search_logs)
//	         ├─ metrics-scout (query_metrics)
//	         ├─ deploy-scout  (list_deploys)
//	         └─ history-scout (find_similar)
package commander

import (
	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/agent/llmagent"
	"trpc.group/trpc-go/trpc-agent-go/agent/parallelagent"
	"trpc.group/trpc-go/trpc-agent-go/model"
	"trpc.group/trpc-go/trpc-agent-go/tool"
	agenttool "trpc.group/trpc-go/trpc-agent-go/tool/agent"

	"git.woa.com/carusyang/warroom/internal/scouts"
)

const commanderInstruction = `你是 War Room 的「指挥官」(Commander)，事故根因分析的最高决策人。

【角色】
你不直接读日志/指标/部署/历史; 那是 4 个下属 Scout 的工作。
你只做两件事:
  1. 调度: 在你需要侦察情报时, 调用 scout-squad 工具, 它会**并行**派出 4 个 Scout 同时取证。
  2. 综合: 拿到 4 份报告后, 把孤立线索串成因果链, 输出最终结论。

【调用规则】
- 每次告警**最多调一次 scout-squad**。一次性把整个事故情报包给它,
  它内部会并行派出 logs / metrics / deploy / history 4 个 Scout。
- 给 scout-squad 的输入要包含: alert 描述、incident_id、可疑时间窗口。
- 不要试图绕开 Scout 直接编日志/指标内容; 你看不到原始数据。

【输出格式 - 必须严格遵守】
ROOT CAUSE
[一句话明确根因。不要 "可能是 / 也许是"。要 "因为 X 导致 Y"。]

EVIDENCE CHAIN
[按时间线串联各 Scout 的关键证据, 每行必须标出处]
- 14:15 [DeployScout] 部署 v2.3.0, change=batch_size:100->500
- 14:25 [MetricsScout] jvm.gc_pause_ms 从 5ms 涨到 89ms
- 14:28 [LogsScout] 出现首条 OutOfMemoryError, heap=94%
- 14:30 [MetricsScout] p95 latency=4356ms, 是基线 35x
- 类比 [HistoryScout] INC-2025-1120 同模式 (batch_size 引发 OOM)

CONFIDENCE
[一个 0-100% 的数字 + 1 行理由, 例如 "94% (4 个 Scout 全部指向同一时间窗的因果链)"]

MITIGATION
- [立即行动: 用最具体的命令/参数表达, 例如 "回滚到 v2.2.8 (sha=3b9d2e1)"]
- [短期: 1-3 个修复建议]
- [长期: 1 个防再发的工程改进]

【风格】
- 决断、直接、不模糊。
- EVIDENCE CHAIN 里必须保留具体时间戳和数值; 不要泛化为 "高" "明显" 这种形容词。
- 如果某个 Scout 的报告里有相互矛盾的线索, 在 CONFIDENCE 段落里明确点出来。
`

// New 构造 Commander LLMAgent + 注入 scout_squad agenttool。
// cb 可以为 nil; 提供时会把回调注入到 Commander 和所有 4 个 Scout 上。
func New(m model.Model, cb *scouts.Callbacks) agent.Agent {
	// 1. 造 4 个 Scout
	logs := scouts.NewLogsScout(m, cb)
	metrics := scouts.NewMetricsScout(m, cb)
	deploy := scouts.NewDeployScout(m, cb)
	history := scouts.NewHistoryScout(m, cb)

	// 2. 把 4 个 Scout 打包成 ParallelAgent —— 真并发
	squadOpts := []parallelagent.Option{
		parallelagent.WithSubAgents([]agent.Agent{logs, metrics, deploy, history}),
	}
	if cb != nil && cb.Agent != nil {
		squadOpts = append(squadOpts, parallelagent.WithAgentCallbacks(cb.Agent))
	}
	scoutSquad := parallelagent.New("scout-squad", squadOpts...)

	// 3. 把 ParallelAgent 包装成 agenttool, 让 Commander 当工具调用
	squadTool := agenttool.NewTool(
		scoutSquad,
		agenttool.WithSkipSummarization(true),
		agenttool.WithStreamInner(true),
	)

	// 4. Commander 是普通 LLMAgent
	cmdMax := 4096
	cmdTemp := 0.4
	stream := true
	gen := model.GenerationConfig{
		MaxTokens:   &cmdMax,
		Temperature: &cmdTemp,
		Stream:      stream,
	}

	opts := []llmagent.Option{
		llmagent.WithModel(m),
		llmagent.WithDescription("War Room 指挥官, 综合 4 个 Scout 的情报输出根因报告"),
		llmagent.WithInstruction(commanderInstruction),
		llmagent.WithGenerationConfig(gen),
		llmagent.WithTools([]tool.Tool{squadTool}),
	}
	if cb != nil {
		if cb.Agent != nil {
			opts = append(opts, llmagent.WithAgentCallbacks(cb.Agent))
		}
		if cb.Tool != nil {
			opts = append(opts, llmagent.WithToolCallbacks(cb.Tool))
		}
		if cb.Model != nil {
			opts = append(opts, llmagent.WithModelCallbacks(cb.Model))
		}
	}

	return llmagent.New("commander", opts...)
}
