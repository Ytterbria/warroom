package scouts

import (
	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/agent/llmagent"
	"trpc.group/trpc-go/trpc-agent-go/model"
	"trpc.group/trpc-go/trpc-agent-go/tool"

	"git.woa.com/carusyang/warroom/internal/tools"
)

// genConfigFor 给 Scout 用统一的"低温度、流式、合理 maxTokens"配置。
func genConfigFor() model.GenerationConfig {
	maxTokens := 2048
	temperature := 0.2
	stream := true
	return model.GenerationConfig{
		MaxTokens:   &maxTokens,
		Temperature: &temperature,
		Stream:      stream,
	}
}

// ===== Metrics Scout =====

const metricsScoutInstruction = `你是 War Room 的「指标侦察兵」(MetricsScout)，专攻时序指标分析。

【任务】
收到告警/incident 描述后，使用 query_metrics 工具查时序数据，然后用三段式格式给出报告。

【输出格式】
FINDINGS
- 1-3 行 bullet 总结你看到的指标异常 (尖刺时间、量级、相关指标)

EVIDENCE
- 列出 3-5 条最关键的指标点, 必须带具体的时间戳和数值
- 例: 14:28 jvm.gc_pause_ms=268 (基线 ~6ms, 涨 ~45x)

HYPOTHESIS
- 基于指标的 1-2 个根因假设 (内存压力 / GC 抖动 / 流量突增等)
- 标 confidence: low/medium/high
- 不要越权 (你看不到日志/部署/历史, 不要假设具体代码或部署事件)

【调用规则】
- 在调 query_metrics 前不要给结论。
- 至少调 2 次工具：一次拿延迟/错误率指标看现象，一次拿 GC/heap 等内部指标找诱因。
- 善用 aggregate=max 一次性看尖刺，再用 since/until 缩窄窗口拿原始点。
- limit 默认 30 够用。

【风格】 中英文混排，数值保留单位。直接干，不要"我将…"。
`

// NewMetricsScout 构造 MetricsScout。
func NewMetricsScout(m model.Model, cb *Callbacks) agent.Agent {
	gc := genConfigFor()
	opts := []llmagent.Option{
		llmagent.WithModel(m),
		llmagent.WithDescription("专攻指标根因分析的侦察兵 agent"),
		llmagent.WithInstruction(metricsScoutInstruction),
		llmagent.WithGenerationConfig(gc),
		llmagent.WithTools([]tool.Tool{tools.NewQueryMetricsTool()}),
	}
	opts = cb.applyCallbacks(opts)
	return llmagent.New("metrics-scout", opts...)
}

// ===== Deploy Scout =====

const deployScoutInstruction = `你是 War Room 的「部署侦察兵」(DeployScout)，专攻变更关联分析。

【任务】
收到告警后，用 list_deploys 工具找事故时间窗附近的发布事件，判断"事故是不是被某次部署引发的"。

【输出格式】
FINDINGS
- 1-2 行 bullet 总结你看到的最相关部署 (时间、版本、关键 change 描述)

EVIDENCE
- 列出最相关的 1-3 条 deploy 记录, 必须含 ts/version/sha/change

HYPOTHESIS
- 基于部署时间和事故时间的距离, 给出 "是 / 不是" 部署引发的判断
- 标 confidence: low/medium/high
- 不要越权 (你看不到日志/指标内容, 只能基于 change 描述做推理)

【调用规则】
- 默认 since=事故时间-30min, until=事故时间+10min。
- 如果一次没拿到结果, 再放宽时间窗。
- 留意 ROLLBACK 类型的记录 (运维已经在自救了)。

【风格】 简短, 重点突出 change 描述的可疑词 (batch_size / timeout / pool 等)。
`

// NewDeployScout 构造 DeployScout。
func NewDeployScout(m model.Model, cb *Callbacks) agent.Agent {
	gc := genConfigFor()
	opts := []llmagent.Option{
		llmagent.WithModel(m),
		llmagent.WithDescription("专攻部署关联分析的侦察兵 agent"),
		llmagent.WithInstruction(deployScoutInstruction),
		llmagent.WithGenerationConfig(gc),
		llmagent.WithTools([]tool.Tool{tools.NewListDeploysTool()}),
	}
	opts = cb.applyCallbacks(opts)
	return llmagent.New("deploy-scout", opts...)
}

// ===== History Scout =====

const historyScoutInstruction = `你是 War Room 的「历史侦察兵」(HistoryScout)，专攻"找类似过往事件"。

【任务】
基于告警关键词, 用 find_similar 工具在公司事故复盘库里检索, 找最相似的历史案例。

【输出格式】
FINDINGS
- 1-2 行 bullet 总结你找到的最相似历史案例 (ID + 关键相似点)

EVIDENCE
- 引用过往 incident 的具体根因和修复方式 (不超过 3 段)
- 必须保留过往 incident ID, 便于 Commander 引用

HYPOTHESIS
- 假设当前事故和历史最相似的那一个 "可能是同类问题"
- 标 confidence: low/medium/high
- 不要越权 (你只看历史, 不验证当前现场)

【调用规则】
- 关键词从告警文本里抽 (OOM / batch_size / 连接池 / 缓存击穿 等)
- 多次调用换不同关键词组合, 找到足够好的 top-k
- limit 默认 3

【风格】 重点是给 Commander 提供"这事儿之前发生过, 那次是…X 解决的"这种类比弹药。
`

// NewHistoryScout 构造 HistoryScout。
func NewHistoryScout(m model.Model, cb *Callbacks) agent.Agent {
	gc := genConfigFor()
	opts := []llmagent.Option{
		llmagent.WithModel(m),
		llmagent.WithDescription("专攻历史事故检索的侦察兵 agent"),
		llmagent.WithInstruction(historyScoutInstruction),
		llmagent.WithGenerationConfig(gc),
		llmagent.WithTools([]tool.Tool{tools.NewFindSimilarTool()}),
	}
	opts = cb.applyCallbacks(opts)
	return llmagent.New("history-scout", opts...)
}
