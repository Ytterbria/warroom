// streamRenderer: 按时间顺序往 stderr 滚动打印的 TUI 实现。
//
//   - 每个 Scout 一个固定颜色 + emoji 前缀
//   - 通过 Agent BeforeAgent/AfterAgent 回调标"启动 / 完成"
//   - 通过 Tool BeforeTool/AfterTool 回调展示工具调用
//   - 助手流式 token 走标准 Runner 事件循环
//
// 注意：ParallelAgent 内部 4 个 Scout 真并发, 它们的 callback 会乱序到来,
// 这里我们用 mutex 串行化打印, 保证终端不撕裂; 同时每条输出都自带 [scout-name] 前缀,
// 用户能用眼睛"分通道"理解。

package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/event"
	"trpc.group/trpc-go/trpc-agent-go/model"
	"trpc.group/trpc-go/trpc-agent-go/tool"
)

// ANSI 颜色代码 —— 这是 demo 的"视觉钩子"
// 给每个 Scout 一个稳定的颜色 + emoji, 用户一眼分得清。
const (
	colReset   = "\033[0m"
	colBold    = "\033[1m"
	colDim     = "\033[2m"
	colRed     = "\033[31m"
	colGreen   = "\033[32m"
	colYellow  = "\033[33m"
	colBlue    = "\033[34m"
	colMagenta = "\033[35m"
	colCyan    = "\033[36m"
	colGray    = "\033[90m"
)

// AgentStyle 描述某个 Scout 的视觉身份。
type AgentStyle struct {
	Color string // ANSI 颜色
	Icon  string // emoji
	Label string // 短标签
}

// 给已知的 Agent 名分配固定身份；未知的 Agent 用默认灰白。
var styles = map[string]AgentStyle{
	"commander":     {colCyan, "🧭", "Commander"},
	"scout-squad":   {colBold + colCyan, "🛰", "ScoutSquad"},
	"logs-scout":    {colBlue, "📜", "Logs"},
	"metrics-scout": {colGreen, "📊", "Metrics"},
	"deploy-scout":  {colYellow, "🚀", "Deploy"},
	"history-scout": {colMagenta, "📚", "History"},
}

func styleFor(name string) AgentStyle {
	if s, ok := styles[name]; ok {
		return s
	}
	return AgentStyle{colGray, "•", name}
}

// Renderer 是 TUI 的核心: 把 callback 事件和流式 token 渲染到 stderr。
// 用 stderr 是为了不污染 stdout (将来如果要把最终报告输出到管道, stdout 干净)。
//
// 渲染策略: 行缓冲 (line-buffered)。
//
// 多 Scout 真并发时, LLM 一个 chunk 往往只有几个字, 如果每来一块就立即打印,
// 会出现 "A 的句子 / B 的句子 / A 的下一片" 这种切断现象。
// 我们给每个 author 维护一个独立的行缓冲, 攒到 '\n' 才整行输出 ——
// 这样每行都是同一个 author 的完整句子, 可读性立刻提升,
// 4 个 Scout 仍然交错滚动, 并行 wow 感保留。
type streamRenderer struct {
	mu        sync.Mutex
	out       *os.File
	startTime time.Time
	// 每个 agent 维护一个未完成行缓冲。
	pending map[string]*strings.Builder
	// 每个 agent 的开始时间, 用来计算耗时。
	startedAt map[string]time.Time
	enabled   bool
}

// newStream 构造一个 streamRenderer。out 一般传 os.Stderr。
func newStream(out *os.File) *streamRenderer {
	return &streamRenderer{
		out:       out,
		pending:   make(map[string]*strings.Builder),
		startedAt: make(map[string]time.Time),
		enabled:   true,
		startTime: time.Now(),
	}
}

// OnCancel: stream 模式没有用户主动退出钩子, 这里是空操作。
func (r *streamRenderer) OnCancel(fn func()) {}

// Banner 打印开场。
func (r *streamRenderer) Banner(model, baseURL, incidentID, alert string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	bar := strings.Repeat("═", 60)
	fmt.Fprintln(r.out)
	fmt.Fprintf(r.out, "%s%s%s\n", colBold+colCyan, bar, colReset)
	fmt.Fprintf(r.out, `%s   _      __           ____                       %s
%s  | | /| / /__ _____/ __ \___  ___  __ _    %s
%s  | |/ |/ / _ '/ __/ /_/ / _ \/ _ \/  ' \   %s
%s  |__/|__/\_,_/_/ /_____/\___/\___/_/_/_/   %s
`,
		colCyan, colReset,
		colCyan, colReset,
		colCyan, colReset,
		colCyan, colReset)
	fmt.Fprintf(r.out, "%s 🚨 incident dispatch%s\n", colBold+colCyan, colReset)
	fmt.Fprintf(r.out, "%s%s%s\n", colDim, bar, colReset)
	fmt.Fprintf(r.out, "   %sModel   %s : %s\n", colBold, colReset, model)
	fmt.Fprintf(r.out, "   %sBaseURL %s : %s\n", colBold, colReset, baseURL)
	fmt.Fprintf(r.out, "   %sIncident%s : %s\n", colBold, colReset, incidentID)
	fmt.Fprintf(r.out, "   %sAlert   %s : %s\n", colBold, colReset, alert)
	fmt.Fprintf(r.out, "%s%s%s\n\n", colBold+colCyan, bar, colReset)
}

// Footer 打印结束语 + 总耗时。
func (r *streamRenderer) Footer(reportPath string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushPendingLocked()
	elapsed := time.Since(r.startTime)
	bar := strings.Repeat("═", 60)
	fmt.Fprintf(r.out, "\n%s%s%s\n", colBold+colCyan, bar, colReset)
	fmt.Fprintf(r.out, "%s 📍 调查结束%s  total=%s\n", colBold+colCyan, colReset, elapsed.Round(time.Millisecond))
	if reportPath != "" {
		fmt.Fprintf(r.out, "    %s↳ 报告已保存: %s%s\n", colDim, reportPath, colReset)
	}
	fmt.Fprintf(r.out, "%s%s%s\n\n", colBold+colCyan, bar, colReset)
}

// AgentCallbacks 返回挂在每个 Agent 上的 BeforeAgent/AfterAgent 回调,
// 把生命周期事件画到屏幕上。
//
// 注意：要让 ParallelAgent 里每个子 Agent 各自带这套 callback,
// 调用方需要在构造 Scout 时把 callback 装上 —— 见 main.go 拼装逻辑。
func (r *streamRenderer) AgentCallbacks() *agent.Callbacks {
	cb := agent.NewCallbacks()
	cb.RegisterBeforeAgent(func(_ context.Context, args *agent.BeforeAgentArgs) (*agent.BeforeAgentResult, error) {
		r.onAgentStart(args.Invocation.AgentName)
		return nil, nil
	})
	cb.RegisterAfterAgent(func(_ context.Context, args *agent.AfterAgentArgs) (*agent.AfterAgentResult, error) {
		r.onAgentDone(args.Invocation.AgentName, args.Error)
		return nil, nil
	})
	return cb
}

// ToolCallbacks 给 Tool 调用挂前后回调。可视化"工具调用 / 工具返回"。
func (r *streamRenderer) ToolCallbacks() *tool.Callbacks {
	cb := tool.NewCallbacks()
	cb.RegisterBeforeTool(func(_ context.Context, args *tool.BeforeToolArgs) (*tool.BeforeToolResult, error) {
		r.onToolCall(args.ToolName, args.Arguments)
		return nil, nil
	})
	cb.RegisterAfterTool(func(_ context.Context, args *tool.AfterToolArgs) (*tool.AfterToolResult, error) {
		r.onToolDone(args.ToolName, args.Error)
		return nil, nil
	})
	return cb
}

// ConsumeEvents 把 Runner 返回的事件流画到屏幕上。
// 这是 M4 的核心循环: 在多 agent 并行场景下, 通过 event.Author 字段把每段流式文本归到对应 scout。
func (r *streamRenderer) ConsumeEvents(events <-chan *event.Event) error {
	for ev := range events {
		if ev.Error != nil {
			r.mu.Lock()
			r.flushPendingLocked()
			fmt.Fprintf(r.out, "%s❌ Error: %s%s\n", colRed, ev.Error.Message, colReset)
			r.mu.Unlock()
			return fmt.Errorf("event error: %s", ev.Error.Message)
		}
		if ev.Response == nil || len(ev.Response.Choices) == 0 {
			continue
		}
		choice := ev.Response.Choices[0]
		author := ev.Author

		// 助手的增量 token —— 流式输出的主要数据
		if choice.Delta.Content != "" {
			r.streamChunk(author, choice.Delta.Content)
			continue
		}
		// 非流式 path: 直接拿完整 message
		if !ev.Response.IsPartial && choice.Message.Role == model.RoleAssistant && choice.Message.Content != "" {
			r.streamChunk(author, choice.Message.Content)
		}
	}
	r.mu.Lock()
	r.flushPendingLocked()
	r.mu.Unlock()
	return nil
}

// ───────────────── 内部 ─────────────────

func (r *streamRenderer) onAgentStart(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushPendingLocked()
	r.startedAt[name] = time.Now()
	s := styleFor(name)
	fmt.Fprintf(r.out, "%s%s [%s]%s 启动…\n", s.Color, s.Icon, s.Label, colReset)
}

func (r *streamRenderer) onAgentDone(name string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushPendingLocked()
	s := styleFor(name)
	dur := time.Duration(0)
	if start, ok := r.startedAt[name]; ok {
		dur = time.Since(start).Round(time.Millisecond)
	}
	if err != nil {
		fmt.Fprintf(r.out, "%s%s [%s]%s %s× 失败 (%s)%s — %v\n",
			s.Color, s.Icon, s.Label, colReset, colRed, dur, colReset, err)
		return
	}
	fmt.Fprintf(r.out, "%s%s [%s]%s %s✓ 完成%s %s(%s)%s\n",
		s.Color, s.Icon, s.Label, colReset, colGreen, colReset, colDim, dur, colReset)
}

func (r *streamRenderer) onToolCall(toolName string, args []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushPendingLocked()
	fmt.Fprintf(r.out, "%s    ↳ 🔧 %s%s%s(%s)\n", colDim, colBold, toolName, colReset+colDim, compactArgs(args, 140))
	fmt.Fprint(r.out, colReset)
}

func (r *streamRenderer) onToolDone(toolName string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		fmt.Fprintf(r.out, "%s    ↳ ✗ %s 失败: %v%s\n", colRed, toolName, err, colReset)
		return
	}
	fmt.Fprintf(r.out, "%s    ↳ ✓ %s 返回%s\n", colDim, toolName, colReset)
}

// streamChunk 把一段流式 token 喂给指定 author 的行缓冲；
// 每到 '\n' 就整行输出, 不到 '\n' 的尾部留在缓冲里等下次。
func (r *streamRenderer) streamChunk(author, chunk string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.appendToPendingLocked(author, chunk)
}

// appendToPendingLocked 把 chunk 拼到对应 author 的 buffer,
// 每遇到 '\n' 就 flush 整行 (带前缀)。
func (r *streamRenderer) appendToPendingLocked(author, chunk string) {
	if chunk == "" {
		return
	}
	buf := r.pendingFor(author)
	for _, ch := range chunk {
		if ch == '\n' {
			r.writeLineLocked(author, buf.String())
			buf.Reset()
			continue
		}
		buf.WriteRune(ch)
	}
}

// flushPendingLocked 强制 flush 所有 author 的未完成行;
// 用于 BeforeAgent / AfterAgent / ToolCall 等"明显需要换行"的边界。
func (r *streamRenderer) flushPendingLocked() {
	for name, buf := range r.pending {
		if buf.Len() > 0 {
			r.writeLineLocked(name, buf.String())
			buf.Reset()
		}
	}
}

// writeLineLocked 输出一整行 (带 author 前缀)。
func (r *streamRenderer) writeLineLocked(author, line string) {
	s := styleFor(author)
	fmt.Fprintf(r.out, "%s%s [%s]%s %s\n", s.Color, s.Icon, s.Label, colReset, line)
}

func (r *streamRenderer) pendingFor(author string) *strings.Builder {
	if b, ok := r.pending[author]; ok {
		return b
	}
	b := &strings.Builder{}
	r.pending[author] = b
	return b
}

func compactArgs(raw []byte, max int) string {
	s := strings.ReplaceAll(string(raw), "\n", " ")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}
