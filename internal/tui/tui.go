// Package tui 把多 Agent 的执行过程画到终端上。
//
// 这里只定义对外的 Renderer 接口和工厂函数；具体两种实现：
//
//   - newStream() —— 按时间顺序往 stderr 滚动打印 (兼容模式)
//   - newSplit()  —— 基于 bubbletea 的 4 列真分屏 (主推 wow 模式)
//
// 切换：环境变量 WARROOM_TUI=split (默认) 或 WARROOM_TUI=stream。
package tui

import (
	"os"

	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/event"
	"trpc.group/trpc-go/trpc-agent-go/tool"
)

// Renderer 是所有 TUI 实现共享的接口。
//
// 调用顺序约定 (cmd/warroom 遵守):
//  1. Banner(...)
//  2. AgentCallbacks() / ToolCallbacks()  挂回调
//  3. ConsumeEvents(events)               阻塞直到事件流结束
//  4. Footer(reportPath)
//
// OnCancel(fn) 用于让 TUI 在用户主动退出 (例如 Ctrl-C) 时通知调用方
// 取消 ctx, 这样 runner 不会孤儿态继续跑。可不调; 不调时 Ctrl-C 行为
// 退化为 "TUI 直接结束 + 等待 runner 自然超时"。
type Renderer interface {
	Banner(model, baseURL, incidentID, alert string)
	Footer(reportPath string)

	AgentCallbacks() *agent.Callbacks
	ToolCallbacks() *tool.Callbacks

	ConsumeEvents(events <-chan *event.Event) error

	OnCancel(fn func())
}

// New 兼容旧调用; 默认走分屏模式。
// 老调用 tui.New(os.Stderr) 也保留, 因为 stream 模式仍然有用 (CI / 管道 / pipe-to-file)。
func New(out *os.File) Renderer {
	if pickMode() == modeStream {
		return newStream(out)
	}
	return newSplit(out)
}

// NewStream 显式构造 stderr 流式 TUI。
func NewStream(out *os.File) Renderer {
	return newStream(out)
}

// NewSplit 显式构造 bubbletea 4 列分屏 TUI。
func NewSplit(out *os.File) Renderer {
	return newSplit(out)
}

type mode int

const (
	modeSplit mode = iota
	modeStream
)

// pickMode 读 env WARROOM_TUI。
// 默认 split, 但当 stdout/stderr 不是 tty (例如重定向到文件) 时自动降级到 stream。
func pickMode() mode {
	v := os.Getenv("WARROOM_TUI")
	switch v {
	case "stream":
		return modeStream
	case "split":
		return modeSplit
	}
	// 自动降级: 非 tty 时 split 没有意义。
	if !isTerminal(os.Stdout) || !isTerminal(os.Stderr) {
		return modeStream
	}
	return modeSplit
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}
