// splitRenderer: 基于 bubbletea 的 4 列真分屏 TUI, 每个面板可独立滚动。
//
// 布局 (终端宽度 ≥ 80 时):
//
//   ┌─ 🚨 War Room ─────────────────── incident=... model=... elapsed=00:12 ─┐
//   │ ┌📜 Logs─────┐ ┌📊 Metrics──┐ ┌🚀 Deploy───┐ ┌📚 History──┐         │
//   │ │ ● running  │ │ ● running  │ │ ✓ done 1.2s│ │ ● running  │         │
//   │ │ 🔧 search… │ │ 🔧 query…  │ │ FINDINGS   │ │ 🔧 find_si…│         │
//   │ │ - 14:28 O… │ │ - p95=4.3s │ │ - 14:15 v… │ │ - INC-...  │         │
//   │ │ ...        │ │ ...        │ │ ...        │ │ ...        │         │
//   │ └────────────┘ └────────────┘ └────────────┘ └────────────┘         │
//   │ ┌🧭 Commander ✓ done (12.4s)──────────────────────────────────────┐ │
//   │ │ ROOT CAUSE  14:15 部署 v2.3.0 调大 batch_size ...               │ │
//   │ └──────────────────────────────────────────────────────────────────┘ │
//   │ focus=Logs 23% • [tab] 切面板 [↑↓/jk] 滚动 [g/G] 顶/底 [q] 退出      │
//   └──────────────────────────────────────────────────────────────────────┘
//
// 滚动模型:
//   - 每个 panel 内嵌 bubbles/viewport.Model, 自己保管 YOffset
//   - 鼠标滚轮: 命中检测 → 转发 MouseMsg 给那个 viewport
//   - 键盘: Tab 切焦点; j/k/↑/↓/PgUp/PgDn/g/G 操作当前焦点 panel
//   - follow-tail: 新内容到来时, 若 panel 已在底部就 GotoBottom; 否则保持当前位置
//
// 退出后:
//   - bubbletea 自动撤销 AltScreen, 回到主屏
//   - Footer() 把每个 panel 的完整 lines 按 author 分组 dump 到 stderr
//   - 用户用终端原生 Cmd/Ctrl+↑ 即可回看所有 token、工具调用、阶段切换

package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/event"
	"trpc.group/trpc-go/trpc-agent-go/model"
	"trpc.group/trpc-go/trpc-agent-go/tool"
)

// ───────────────── 公共类型 ─────────────────

type bannerInfo struct {
	model, baseURL, incidentID, alert string
}

type panelStatus int

const (
	statusIdle panelStatus = iota
	statusRunning
	statusDone
	statusFailed
)

type panelState struct {
	name      string
	status    panelStatus
	startedAt time.Time
	dur       time.Duration
	errMsg    string
	tool      string // 当前正在调用的工具名

	// 历史: 不限大小, 完整保留
	lines   []string
	pending strings.Builder

	// 可滚动视图
	vp viewport.Model
}

// pushChunk 把一段流式 chunk 喂给 panel; 完整行进 lines, 残留在 pending。
// 返回这次新落定的完整行 (供调用方写全局 history 用)。
func (p *panelState) pushChunk(s string) []string {
	var flushed []string
	for _, ch := range s {
		if ch == '\n' {
			line := strings.TrimRight(p.pending.String(), " \t")
			if line != "" {
				p.lines = append(p.lines, line)
				flushed = append(flushed, line)
			}
			p.pending.Reset()
		} else {
			p.pending.WriteRune(ch)
		}
	}
	p.syncViewport()
	return flushed
}

// pushLine 直接落定一行 (用于 tool call / agent done 等结构化事件)。
func (p *panelState) pushLine(line string) {
	if line == "" {
		return
	}
	p.lines = append(p.lines, line)
	p.syncViewport()
}

// flushPending 把 pending 强制收尾成一行 (退出 dump 前调用)。
func (p *panelState) flushPending() string {
	if p.pending.Len() == 0 {
		return ""
	}
	line := strings.TrimRight(p.pending.String(), " \t")
	p.pending.Reset()
	if line != "" {
		p.lines = append(p.lines, line)
	}
	return line
}

// syncViewport: AtBottom→SetContent→GotoBottom 三步法实现 follow-tail。
func (p *panelState) syncViewport() {
	if p.vp.Width == 0 || p.vp.Height == 0 {
		return // 还没收到 WindowSizeMsg, 等 resize
	}
	wasAtBottom := p.vp.AtBottom()
	body := strings.Join(p.lines, "\n")
	if p.pending.Len() > 0 {
		if body != "" {
			body += "\n"
		}
		body += p.pending.String() + "▌"
	}
	p.vp.SetContent(body)
	if wasAtBottom {
		p.vp.GotoBottom()
	}
}

func (p *panelState) statusText() string {
	switch p.status {
	case statusRunning:
		return "● running"
	case statusDone:
		return fmt.Sprintf("✓ done (%s)", p.dur.Round(time.Millisecond))
	case statusFailed:
		return "✗ failed"
	default:
		return "○ idle"
	}
}

// ───────────────── tea.Msg ─────────────────

type tickMsg time.Time
type agentStartMsg struct{ name string }
type agentDoneMsg struct {
	name string
	err  error
}
type toolCallMsg struct {
	author   string
	toolName string
	args     string
}
type toolDoneMsg struct {
	author   string
	toolName string
	err      error
}
type streamMsg struct {
	author string
	chunk  string
}
type eventErrorMsg struct{ message string }
type eofMsg struct{}

func tickEvery() tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// ───────────────── splitModel ─────────────────

// scoutOrder 列出 4 个 scout 的固定顺序 (左→右)。
var scoutOrder = []string{"logs-scout", "metrics-scout", "deploy-scout", "history-scout"}

// focusOrder 包含所有可滚动 panel (4 个 scout + commander)。
var focusOrder = []string{"logs-scout", "metrics-scout", "deploy-scout", "history-scout", "commander"}

// panelBBox: 屏幕坐标 (含 border) — 用于鼠标命中检测。
type panelBBox struct{ x, y, w, h int }

type splitModel struct {
	banner    bannerInfo
	panels    map[string]*panelState
	cmdPanel  *panelState
	squad     *panelState // 整体状态; 不可独立滚动 (并入显示)
	width     int
	height    int
	ready     bool
	eof       bool
	exiting   bool
	errMsg    string
	startTime time.Time
	cancelFn  func() // ctrl+c 时调用; 触发外部 cancel

	focusIdx int                  // 当前聚焦面板在 focusOrder 中的下标
	bbox     map[string]panelBBox // 鼠标命中检测用; resize 时刷新
}

func newSplitModel(b bannerInfo, cancel func(),
	panels map[string]*panelState, cmd *panelState, squad *panelState) splitModel {
	return splitModel{
		banner:    b,
		panels:    panels,
		cmdPanel:  cmd,
		squad:     squad,
		startTime: time.Now(),
		cancelFn:  cancel,
		focusIdx:  len(focusOrder) - 1, // 默认聚焦 Commander
		bbox:      map[string]panelBBox{},
	}
}

func (m splitModel) findPanel(name string) *panelState {
	if p, ok := m.panels[name]; ok {
		return p
	}
	switch name {
	case "commander":
		return m.cmdPanel
	case "scout-squad":
		return m.squad
	}
	return nil
}

func (m splitModel) focusedName() string  { return focusOrder[m.focusIdx] }
func (m splitModel) focused() *panelState { return m.findPanel(m.focusedName()) }

func (m splitModel) Init() tea.Cmd { return tickEvery() }

// ───────────────── 布局算法 (与 hitTest 共用) ─────────────────

const (
	headerH  = 2  // 标题 + 分隔条
	cmdBoxH  = 10 // commander 区高度
	statusH  = 2  // 底部状态栏行数 (含一行空)
	colsYTop = 3  // 4 列起始 Y (header 2 行 + 1 空行)
	colGap   = 1  // JoinHorizontal 用的 1 列空格
)

func (m *splitModel) recomputeLayout() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	// 4 列 + 3 gap; box 含 border = colW+2
	// 总占用 = 4*(colW+2) + 3*gap ≤ width  →  colW ≤ (width-11)/4
	colW := (m.width - (4*2 + 3*colGap)) / 4
	if colW < 16 {
		colW = 16
	}
	colH := m.height - headerH - cmdBoxH - statusH - 2 // -2: cmd 区上下各留 1 空行
	if colH < 6 {
		colH = 6
	}

	// 4 列的内容区
	contentW := colW - 2 // border 占 2 列
	contentH := colH - 3 // border(2) + title 行(1)
	for i, name := range scoutOrder {
		p := m.findPanel(name)
		if p == nil {
			continue
		}
		p.vp.Width = contentW
		p.vp.Height = contentH
		p.syncViewport()
		x := i * (colW + 2 + colGap)
		m.bbox[name] = panelBBox{x: x, y: colsYTop, w: colW + 2, h: colH + 2}
	}

	// Commander 区
	cmdW := m.width - 2 // border 占 2
	cmdContentW := cmdW - 2
	cmdContentH := cmdBoxH - 3
	m.cmdPanel.vp.Width = cmdContentW
	m.cmdPanel.vp.Height = cmdContentH
	m.cmdPanel.syncViewport()
	cmdY := colsYTop + colH + 2 + 1 // +2 border, +1 空行
	m.bbox["commander"] = panelBBox{x: 0, y: cmdY, w: cmdW + 2, h: cmdBoxH + 2}
}

func (m splitModel) hitTest(x, y int) string {
	for _, name := range focusOrder {
		b, ok := m.bbox[name]
		if !ok {
			continue
		}
		if x >= b.x && x < b.x+b.w && y >= b.y && y < b.y+b.h {
			return name
		}
	}
	return ""
}

// ───────────────── Update ─────────────────

func (m splitModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.ready = true
		m.recomputeLayout()
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tickMsg:
		return m, tickEvery()

	case agentStartMsg:
		if p := m.findPanel(msg.name); p != nil {
			p.status = statusRunning
			p.startedAt = time.Now()
		}
	case agentDoneMsg:
		if p := m.findPanel(msg.name); p != nil {
			if !p.startedAt.IsZero() {
				p.dur = time.Since(p.startedAt)
			}
			p.tool = ""
			if msg.err != nil {
				p.status = statusFailed
				p.errMsg = msg.err.Error()
			} else {
				p.status = statusDone
			}
		}
	case toolCallMsg:
		if p := m.findPanel(msg.author); p != nil {
			p.tool = msg.toolName
			p.pushLine(fmt.Sprintf("🔧 %s(%s)", msg.toolName, msg.args))
		}
	case toolDoneMsg:
		if p := m.findPanel(msg.author); p != nil {
			p.tool = ""
			if msg.err != nil {
				p.pushLine(fmt.Sprintf("✗ %s 失败: %v", msg.toolName, msg.err))
			} else {
				p.pushLine(fmt.Sprintf("✓ %s 返回", msg.toolName))
			}
		}
	case streamMsg:
		if p := m.findPanel(msg.author); p != nil {
			p.pushChunk(msg.chunk)
		}
	case eventErrorMsg:
		m.errMsg = msg.message
	case eofMsg:
		m.eof = true
		return m, nil
	}
	return m, nil
}

func (m splitModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		if m.cancelFn != nil {
			m.cancelFn()
		}
		m.exiting = true
		return m, tea.Quit
	case "q":
		if m.eof {
			return m, tea.Quit
		}
	case "tab":
		m.focusIdx = (m.focusIdx + 1) % len(focusOrder)
		return m, nil
	case "shift+tab":
		m.focusIdx = (m.focusIdx - 1 + len(focusOrder)) % len(focusOrder)
		return m, nil
	case "1", "2", "3", "4":
		m.focusIdx = int(msg.String()[0] - '1')
		return m, nil
	case "5":
		m.focusIdx = 4 // commander
		return m, nil
	}
	// 滚动键: 转发给当前聚焦 panel 的 viewport
	if p := m.focused(); p != nil {
		switch msg.String() {
		case "up", "k":
			p.vp.LineUp(1)
		case "down", "j":
			p.vp.LineDown(1)
		case "pgup", "b":
			p.vp.HalfPageUp()
		case "pgdown", " ", "f":
			p.vp.HalfPageDown()
		case "g", "home":
			p.vp.GotoTop()
		case "G", "end":
			p.vp.GotoBottom()
		}
	}
	return m, nil
}

func (m splitModel) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if msg.Action != tea.MouseActionPress {
		return m, nil
	}
	name := m.hitTest(msg.X, msg.Y)
	if name == "" {
		return m, nil
	}
	// 鼠标点击/滚动也顺带切焦点 (用户期望)
	for i, n := range focusOrder {
		if n == name {
			m.focusIdx = i
			break
		}
	}
	if p := m.findPanel(name); p != nil {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			p.vp.LineUp(p.vp.MouseWheelDelta)
		case tea.MouseButtonWheelDown:
			p.vp.LineDown(p.vp.MouseWheelDelta)
		}
	}
	return m, nil
}

// ───────────────── styles ─────────────────

var (
	clrCommander = lipgloss.Color("51")  // cyan
	clrLogs      = lipgloss.Color("39")  // blue
	clrMetrics   = lipgloss.Color("42")  // green
	clrDeploy    = lipgloss.Color("214") // yellow/orange
	clrHistory   = lipgloss.Color("177") // magenta
	clrDim       = lipgloss.Color("245") // gray
	clrRed       = lipgloss.Color("196")

	styDim = lipgloss.NewStyle().Foreground(clrDim)
	styRed = lipgloss.NewStyle().Foreground(clrRed)
)

type panelMeta struct {
	name  string
	title string
	color lipgloss.Color
}

var panelMetas = []panelMeta{
	{"logs-scout", "📜 Logs", clrLogs},
	{"metrics-scout", "📊 Metrics", clrMetrics},
	{"deploy-scout", "🚀 Deploy", clrDeploy},
	{"history-scout", "📚 History", clrHistory},
}

func colorFor(name string) lipgloss.Color {
	switch name {
	case "commander", "scout-squad":
		return clrCommander
	case "logs-scout":
		return clrLogs
	case "metrics-scout":
		return clrMetrics
	case "deploy-scout":
		return clrDeploy
	case "history-scout":
		return clrHistory
	}
	return clrDim
}

func labelFor(name string) string {
	switch name {
	case "commander":
		return "🧭 Commander"
	case "scout-squad":
		return "🛰 ScoutSquad"
	case "logs-scout":
		return "📜 Logs"
	case "metrics-scout":
		return "📊 Metrics"
	case "deploy-scout":
		return "🚀 Deploy"
	case "history-scout":
		return "📚 History"
	}
	return name
}

// ───────────────── View ─────────────────

func (m splitModel) View() string {
	if !m.ready {
		return "🚨 War Room 启动中…\n"
	}
	if m.width < 80 {
		return styRed.Render(fmt.Sprintf(
			"终端太窄 (需要 ≥ 80 列, 当前 %d)。\n请放大终端窗口, 或 export WARROOM_TUI=stream 用滚动模式。\n",
			m.width))
	}
	var b strings.Builder
	b.WriteString(m.renderHeader())
	b.WriteString("\n")
	b.WriteString(m.renderColumns())
	b.WriteString("\n")
	b.WriteString(m.renderCommanderArea())
	b.WriteString("\n")
	b.WriteString(m.renderStatus())
	if m.errMsg != "" {
		b.WriteString("\n" + styRed.Render("❌ "+m.errMsg))
	}
	return b.String()
}

func (m splitModel) renderHeader() string {
	title := lipgloss.NewStyle().Foreground(clrCommander).Bold(true).Render("🚨 War Room")
	info := fmt.Sprintf("incident=%s  model=%s  elapsed=%s",
		m.banner.incidentID, m.banner.model, fmtDur(time.Since(m.startTime)))
	bar := strings.Repeat("─", m.width)
	return title + "  " + styDim.Render(info) + "\n" + styDim.Render(bar)
}

func fmtDur(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%02d s", int(d.Seconds()))
	}
	mm := int(d / time.Minute)
	s := int((d % time.Minute) / time.Second)
	return fmt.Sprintf("%02d:%02d", mm, s)
}

func (m splitModel) renderColumns() string {
	colW := (m.width - 11) / 4
	if colW < 16 {
		colW = 16
	}
	colH := m.height - headerH - cmdBoxH - statusH - 2
	if colH < 6 {
		colH = 6
	}
	cols := make([]string, 0, 4)
	focusName := m.focusedName()
	for _, meta := range panelMetas {
		p := m.findPanel(meta.name)
		focused := meta.name == focusName
		cols = append(cols, m.renderPanel(meta.title, meta.color, p, colW, colH, focused))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top,
		cols[0], " ", cols[1], " ", cols[2], " ", cols[3])
}

func (m splitModel) renderPanel(title string, color lipgloss.Color, p *panelState, w, h int, focused bool) string {
	border := lipgloss.NormalBorder()
	if focused {
		border = lipgloss.ThickBorder()
	}
	box := lipgloss.NewStyle().
		Border(border).
		BorderForeground(color).
		Width(w).
		Height(h).
		Padding(0, 1)

	innerW := w - 2
	if innerW < 8 {
		innerW = 8
	}
	titleStyled := lipgloss.NewStyle().Foreground(color).Bold(true).Render(title)
	status := styDim.Render(p.statusText())
	if p.tool != "" {
		status += styDim.Render(" · " + truncate(p.tool, innerW-12))
	}
	// 滚动指示
	scrollHint := scrollIndicator(p, innerW)

	headLine := titleStyled + " " + status
	if scrollHint != "" {
		headLine += "  " + scrollHint
	}
	body := headLine + "\n" + p.vp.View()
	return box.Render(body)
}

func (m splitModel) renderCommanderArea() string {
	w := m.width - 2
	focusName := m.focusedName()
	focused := focusName == "commander"
	border := lipgloss.NormalBorder()
	if focused {
		border = lipgloss.ThickBorder()
	}
	box := lipgloss.NewStyle().
		Border(border).
		BorderForeground(clrCommander).
		Width(w).
		Padding(0, 1)

	innerW := w - 2
	title := lipgloss.NewStyle().Foreground(clrCommander).Bold(true).Render("🧭 Commander")
	status := styDim.Render(m.cmdPanel.statusText())
	scrollHint := scrollIndicator(m.cmdPanel, innerW)
	headLine := title + "  " + status
	if scrollHint != "" {
		headLine += "  " + scrollHint
	}
	body := headLine + "\n" + m.cmdPanel.vp.View()
	return box.Render(body)
}

// scrollIndicator 给出当前 panel 的滚动位置提示。
//   - 完全在底部 → 空串 (干净)
//   - 否则      → "↕ 23%" 或 "↑ 50/120"
func scrollIndicator(p *panelState, _ int) string {
	if p.vp.Height <= 0 {
		return ""
	}
	if p.vp.AtBottom() && p.vp.AtTop() {
		return ""
	}
	if p.vp.AtBottom() {
		return styDim.Render("▼ 末尾")
	}
	pct := int(p.vp.ScrollPercent() * 100)
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return styDim.Render(fmt.Sprintf("▲ %d%%", pct))
}

func (m splitModel) renderStatus() string {
	if m.exiting {
		return styDim.Render("退出中…")
	}
	focusName := labelFor(m.focusedName())
	help := "[tab] 切面板  [↑↓/jk] 滚动  [pgup/pgdn] 翻页  [g/G] 顶/底  [1-5] 直跳  [ctrl+c] 取消"
	if m.eof {
		help = "[q] 退出 (退出后 scrollback 保留完整历史)  " + help
	}
	line := lipgloss.NewStyle().Foreground(clrCommander).Bold(true).Render("focus="+focusName) +
		"  " + styDim.Render(help)
	if m.eof {
		line = lipgloss.NewStyle().Foreground(clrCommander).Bold(true).Render("✓ 调查完成 ") + line
	}
	return line
}

// truncate 用 rune 切, 避免把中文从中间切坏。
func truncate(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}

// ───────────────── splitRenderer ─────────────────

type splitRenderer struct {
	out       *os.File
	program   *tea.Program
	cancelFn  func()
	startOnce sync.Once
	doneCh    chan struct{}
	exitErr   error
	dumpOnce  sync.Once
	banner    bannerInfo
	startTime time.Time

	// 与 splitModel 共享, dump 时直接读
	panels   map[string]*panelState
	cmdPanel *panelState
	squad    *panelState
}

func newSplit(out *os.File) *splitRenderer {
	r := &splitRenderer{
		out:       out,
		doneCh:    make(chan struct{}),
		startTime: time.Now(),
		panels:    map[string]*panelState{},
	}
	for _, n := range scoutOrder {
		r.panels[n] = &panelState{name: n, vp: viewport.New(0, 0)}
	}
	r.cmdPanel = &panelState{name: "commander", vp: viewport.New(0, 0)}
	r.squad = &panelState{name: "scout-squad", vp: viewport.New(0, 0)}
	return r
}

func (r *splitRenderer) OnCancel(fn func()) { r.cancelFn = fn }

func (r *splitRenderer) Banner(model, baseURL, incidentID, alert string) {
	r.banner = bannerInfo{model: model, baseURL: baseURL, incidentID: incidentID, alert: alert}
	r.ensureStarted()
}

func (r *splitRenderer) ensureStarted() {
	r.startOnce.Do(func() {
		m := newSplitModel(r.banner, r.cancelFn, r.panels, r.cmdPanel, r.squad)
		r.program = tea.NewProgram(m,
			tea.WithOutput(r.out),
			tea.WithInput(os.Stdin),
			tea.WithAltScreen(),
			tea.WithMouseCellMotion(), // 鼠标滚轮 + 点击; 不会触发 motion 上报
		)
		go func() {
			_, err := r.program.Run()
			r.exitErr = err
			close(r.doneCh)
		}()
	})
}

func (r *splitRenderer) waitExit() {
	<-r.doneCh
}

func (r *splitRenderer) AgentCallbacks() *agent.Callbacks {
	cb := agent.NewCallbacks()
	cb.RegisterBeforeAgent(func(_ context.Context, args *agent.BeforeAgentArgs) (*agent.BeforeAgentResult, error) {
		r.ensureStarted()
		r.program.Send(agentStartMsg{args.Invocation.AgentName})
		return nil, nil
	})
	cb.RegisterAfterAgent(func(_ context.Context, args *agent.AfterAgentArgs) (*agent.AfterAgentResult, error) {
		r.ensureStarted()
		r.program.Send(agentDoneMsg{name: args.Invocation.AgentName, err: args.Error})
		return nil, nil
	})
	return cb
}

func (r *splitRenderer) ToolCallbacks() *tool.Callbacks {
	cb := tool.NewCallbacks()
	cb.RegisterBeforeTool(func(ctx context.Context, args *tool.BeforeToolArgs) (*tool.BeforeToolResult, error) {
		r.ensureStarted()
		r.program.Send(toolCallMsg{
			author:   authorFromCtx(ctx),
			toolName: args.ToolName,
			args:     compactArgs(args.Arguments, 80),
		})
		return nil, nil
	})
	cb.RegisterAfterTool(func(ctx context.Context, args *tool.AfterToolArgs) (*tool.AfterToolResult, error) {
		r.ensureStarted()
		r.program.Send(toolDoneMsg{author: authorFromCtx(ctx), toolName: args.ToolName, err: args.Error})
		return nil, nil
	})
	return cb
}

// authorFromCtx: 框架里 tool 调用 ctx 没有标准 agent name 字段,
// 简化决策: 工具调用归到 commander 区。
func authorFromCtx(_ context.Context) string {
	return "commander"
}

func (r *splitRenderer) ConsumeEvents(events <-chan *event.Event) error {
	r.ensureStarted()
	for ev := range events {
		if ev.Error != nil {
			r.program.Send(eventErrorMsg{ev.Error.Message})
			r.program.Send(eofMsg{})
			r.waitExit()
			return fmt.Errorf("event error: %s", ev.Error.Message)
		}
		if ev.Response == nil || len(ev.Response.Choices) == 0 {
			continue
		}
		choice := ev.Response.Choices[0]
		author := ev.Author
		if choice.Delta.Content != "" {
			r.program.Send(streamMsg{author: author, chunk: choice.Delta.Content})
			continue
		}
		if !ev.Response.IsPartial && choice.Message.Role == model.RoleAssistant && choice.Message.Content != "" {
			r.program.Send(streamMsg{author: author, chunk: choice.Message.Content})
		}
	}
	r.program.Send(eofMsg{})
	r.waitExit()
	return nil
}

// Footer: program 已退出 (AltScreen 已撤销), 把所有 panel 历史 dump 到主屏。
// 这样用户用终端原生 Cmd/Ctrl+↑ 就能完整回看 — 不依赖 TUI 内的滚动。
func (r *splitRenderer) Footer(reportPath string) {
	r.waitExit()
	r.dumpOnce.Do(func() {
		r.flushAllPending()
		r.dumpHistory()
		r.printSummary(reportPath)
	})
}

func (r *splitRenderer) flushAllPending() {
	for _, p := range r.panels {
		p.flushPending()
	}
	r.cmdPanel.flushPending()
}

// dumpHistory 把每个 panel 的完整 lines 按 "[author] line" 形式逐行打到 stderr,
// 颜色前缀帮助在 scrollback 里区分 4 个 scout + commander。
// 按 author 分组 (而非时间交错) 让阅读更连贯; 时间线信息在 lines 内部的时间戳里已经有了。
func (r *splitRenderer) dumpHistory() {
	bar := strings.Repeat("─", 60)
	fmt.Fprintln(r.out)
	fmt.Fprintln(r.out, styDim.Render(bar))
	fmt.Fprintln(r.out, lipgloss.NewStyle().Foreground(clrCommander).Bold(true).
		Render("📜 完整调查回放 (可在终端 scrollback 中 Cmd/Ctrl+↑ 往上翻)"))
	fmt.Fprintln(r.out, styDim.Render(bar))

	dumpOrder := append([]string{}, scoutOrder...)
	dumpOrder = append(dumpOrder, "commander")
	for _, name := range dumpOrder {
		p := r.panelByName(name)
		if p == nil || len(p.lines) == 0 {
			continue
		}
		prefix := lipgloss.NewStyle().Foreground(colorFor(name)).Bold(true).
			Render(fmt.Sprintf("── %s (%d 行) ──", labelFor(name), len(p.lines)))
		fmt.Fprintln(r.out, prefix)
		colored := lipgloss.NewStyle().Foreground(colorFor(name))
		for _, ln := range p.lines {
			fmt.Fprintf(r.out, "%s %s\n",
				colored.Render(fmt.Sprintf("[%-14s]", labelFor(name))),
				ln)
		}
		fmt.Fprintln(r.out)
	}
	fmt.Fprintln(r.out, styDim.Render(bar))
}

func (r *splitRenderer) panelByName(name string) *panelState {
	if p, ok := r.panels[name]; ok {
		return p
	}
	switch name {
	case "commander":
		return r.cmdPanel
	case "scout-squad":
		return r.squad
	}
	return nil
}

func (r *splitRenderer) printSummary(reportPath string) {
	elapsed := time.Since(r.startTime).Round(time.Millisecond)
	fmt.Fprintf(r.out, "📍 调查结束  total=%s\n", elapsed)
	if reportPath != "" {
		fmt.Fprintf(r.out, "   ↳ 报告: %s\n", reportPath)
	}
	fmt.Fprintln(r.out, styDim.Render("   ↳ 上面的「完整调查回放」已写入终端 scrollback, 可用滚轮/Cmd+↑ 回看"))
}
