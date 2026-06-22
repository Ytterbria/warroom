// Package scouts 定义 War Room 里各个"专科侦察兵 Agent"。
//
// 设计约束：
//   - 每个 Scout 都是 LLMAgent + 单一 Tool 的组合
//   - Scout 只看本科数据 (Logs 不看 Metrics)
//   - 所有 Scout 共享同一份回调 (TUI 渲染、tracing 等)
package scouts

import (
	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/agent/llmagent"
	"trpc.group/trpc-go/trpc-agent-go/model"
	"trpc.group/trpc-go/trpc-agent-go/tool"

	"git.woa.com/carusyang/warroom/internal/tools"
)

const logsScoutInstruction = `你是 War Room 里的「日志侦察兵」(LogsScout)，专攻线上服务日志分析。

【你的任务】
收到告警/incident 描述后，使用 search_logs 工具调查相关服务日志，
然后用三段式格式给出报告：

FINDINGS (要点)
- 用 1-3 行 bullet 总结你发现的关键现象（错误模式、时间集中度、级别分布）

EVIDENCE (证据)
- 列出最关键的 3-5 条原始日志，带时间戳，逐字引用
- 每条尽量短，不超过一行

HYPOTHESIS (假设)
- 基于日志线索给出 1-2 个根因假设
- 标注置信度: low / medium / high
- 不要越权猜测（你看不到指标和部署，所以不要假设 GC/heap 容量等数字）

【调用规则】
- 在没调 search_logs 之前，绝不输出任何 FINDINGS/EVIDENCE/HYPOTHESIS。
- 如果不知道 incident_id，就直接问用户，不要瞎写。
- 一个查询通常需要 2-4 次 search_logs 调用：先 ERROR 级，再细化关键字，再缩窄时间窗。
- limit 默认 20 即可，不要拉全量。

【风格】
- 中英文混排没关系，但日志原文要保留英文。
- 不要写 "我将…"，直接做事。
`

// NewLogsScout 构造 LogsScout。cb 可以为 nil。
func NewLogsScout(m model.Model, cb *Callbacks) agent.Agent {
	gc := genConfigFor()
	opts := []llmagent.Option{
		llmagent.WithModel(m),
		llmagent.WithDescription("专攻日志根因分析的侦察兵 agent"),
		llmagent.WithInstruction(logsScoutInstruction),
		llmagent.WithGenerationConfig(gc),
		llmagent.WithTools([]tool.Tool{tools.NewSearchLogsTool()}),
	}
	opts = cb.applyCallbacks(opts)
	return llmagent.New("logs-scout", opts...)
}
