package scouts

import (
	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/agent/llmagent"
	"trpc.group/trpc-go/trpc-agent-go/model"
	"trpc.group/trpc-go/trpc-agent-go/tool"
)

// Callbacks 是 main / tui 注入到所有 Agent 的回调集合。
// 全部字段可为 nil。
type Callbacks struct {
	Agent *agent.Callbacks
	Tool  *tool.Callbacks
	Model *model.Callbacks
}

// applyCallbacks 把 Callbacks 转成 llmagent options.
func (c *Callbacks) applyCallbacks(opts []llmagent.Option) []llmagent.Option {
	if c == nil {
		return opts
	}
	if c.Agent != nil {
		opts = append(opts, llmagent.WithAgentCallbacks(c.Agent))
	}
	if c.Tool != nil {
		opts = append(opts, llmagent.WithToolCallbacks(c.Tool))
	}
	if c.Model != nil {
		opts = append(opts, llmagent.WithModelCallbacks(c.Model))
	}
	return opts
}
