// Package scouts 定义 War Room 里各个"专科侦察兵 Agent"。
// M1 只有一个：LogsScout，专门负责日志侦察。
//
// Scout 的职责约束：
//   - 输入：一段告警描述（自然语言）
//   - 输出：结构化的发现报告（自然语言）
//   - 行为：调用本科 Tool 拿原始数据，自己做归纳
//   - 不负责跨维度综合（那是 Commander 的活儿）
package scouts

import (
	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/agent/llmagent"
	"trpc.group/trpc-go/trpc-agent-go/model"
	"trpc.group/trpc-go/trpc-agent-go/tool"

	"git.woa.com/carusyang/warroom/internal/tools"
)

// 这段 prompt 是 LogsScout 的"人设"。
//
// 几个考虑：
//   - 强调"先调工具再下结论"——避免模型不调工具直接编。
//   - 要求结构化输出（用三段式 FINDINGS / EVIDENCE / HYPOTHESIS），
//     这是 War Room 后续让 Commander 综合时的"接口约定"。
//   - 限制只产出与日志直接相关的内容，避免越权猜根因。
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

// NewLogsScout 构造 LogsScout 实例。
//
// 入参 m 是已经构造好的 model.Model（OpenAI 兼容客户端），
// 由调用方注入——这样 main 可以决定具体模型、key、base url。
func NewLogsScout(m model.Model) agent.Agent {
	// 注意：Anthropic 协议要求 max_tokens 必填；OpenAI 路径下可选但推荐显式给。
	maxTokens := 2048
	temperature := 0.2 // 低温度：侦察兵要"谨慎、可复现"，不要发挥
	stream := true     // 流式：让用户能实时看到 Scout 在"想"

	genConfig := model.GenerationConfig{
		MaxTokens:   &maxTokens,
		Temperature: &temperature,
		Stream:      stream,
	}

	return llmagent.New(
		"logs-scout",
		llmagent.WithModel(m),
		llmagent.WithDescription("专攻日志根因分析的侦察兵 agent"),
		llmagent.WithInstruction(logsScoutInstruction),
		llmagent.WithGenerationConfig(genConfig),
		llmagent.WithTools([]tool.Tool{
			tools.NewSearchLogsTool(),
		}),
	)
}
