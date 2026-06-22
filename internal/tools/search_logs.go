// Package tools 定义 4 个 Scout 共用的 Function Tool。
// 每个 Tool 都是 "LLM 通过 JSON 调用的可执行函数"。
//
// 设计原则：
//   - Tool 是无状态的（incident-id 通过参数传，不存对象里）
//   - 只读 fixture，不做任何外部 IO
//   - 输入/输出全部用 struct + json/jsonschema tag 描述给 LLM
package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"trpc.group/trpc-go/trpc-agent-go/tool"
	"trpc.group/trpc-go/trpc-agent-go/tool/function"

	"git.woa.com/carusyang/warroom/internal/fixtures"
)

// SearchLogsArgs 是 LLM 调用 search_logs 时要传的参数。
//
// 注意 struct tag 的双重身份：
//   - json:"..."        定义 JSON 字段名（LLM 实际给的 JSON）
//   - jsonschema:"..."  生成给 LLM 看的工具说明书
//
// description 写得越具体，LLM 越能正确调用。
// 这里我们故意暴露 incident_id、level、keyword、since/until 多个维度，
// 让 LLM 学会"按需筛选"，而不是无脑全量返回。
type SearchLogsArgs struct {
	IncidentID string `json:"incident_id"  jsonschema:"description=要查询的 incident id, 例如 checkout-regression-2026-06,required"`
	Level      string `json:"level"        jsonschema:"description=按日志级别过滤, 可选值: INFO/WARN/ERROR/DEBUG; 留空表示所有级别"`
	Keyword    string `json:"keyword"      jsonschema:"description=日志正文里包含的关键字, 大小写不敏感; 留空表示不过滤"`
	Since      string `json:"since"        jsonschema:"description=起始时间 (RFC3339 或 HH:MM 格式), 例如 14:25 或 2026-06-17T14:25:00Z; 留空表示不限"`
	Until      string `json:"until"        jsonschema:"description=结束时间, 同 since 格式; 留空表示不限"`
	Limit      int    `json:"limit"        jsonschema:"description=最多返回多少条, 默认 20, 超过会截断, 不要超过 50"`
}

// LogEntry 是单条日志行。
type LogEntry struct {
	Ts    string `json:"ts"`
	Level string `json:"level"`
	Svc   string `json:"svc"`
	Msg   string `json:"msg"`
}

// SearchLogsResult 是返回给 LLM 的结果。
// 包含一个统计 summary 和具体匹配条目，让 LLM 既能"宏观感知"又能"细节引用"。
type SearchLogsResult struct {
	IncidentID string     `json:"incident_id"`
	TotalLines int        `json:"total_lines"`         // 该 incident 总日志行数
	Matched    int        `json:"matched"`             // 命中过滤器的行数
	Returned   int        `json:"returned"`            // 实际返回的行数（受 limit 限制）
	Truncated  bool       `json:"truncated,omitempty"` // 是否因 limit 被截断
	Entries    []LogEntry `json:"entries"`
}

// SearchLogs 是 search_logs 工具的实现：从 fixture 里捞日志。
//
// 这个函数会被框架包装成 LLM 可见的 tool；签名必须严格符合
// `func(ctx, In) (Out, error)`，否则 function.NewFunctionTool 编译报错。
func SearchLogs(ctx context.Context, args SearchLogsArgs) (SearchLogsResult, error) {
	if args.IncidentID == "" {
		return SearchLogsResult{}, fmt.Errorf("incident_id is required")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	raw, err := fixtures.LoadLogs(args.IncidentID)
	if err != nil {
		return SearchLogsResult{}, err
	}

	wantLevel := strings.ToUpper(strings.TrimSpace(args.Level))
	wantKeyword := strings.ToLower(strings.TrimSpace(args.Keyword))
	since := strings.TrimSpace(args.Since)
	until := strings.TrimSpace(args.Until)

	res := SearchLogsResult{IncidentID: args.IncidentID}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	// 默认 64KB 行缓冲对我们够用，不调整。

	for scanner.Scan() {
		res.TotalLines++
		line := scanner.Bytes()

		var e LogEntry
		if err := json.Unmarshal(line, &e); err != nil {
			// 跳过坏行，不让一个脏数据搅乱整个调用。
			continue
		}
		if !matches(e, wantLevel, wantKeyword, since, until) {
			continue
		}
		res.Matched++
		if res.Returned < limit {
			res.Entries = append(res.Entries, e)
			res.Returned++
		}
	}
	if err := scanner.Err(); err != nil {
		return SearchLogsResult{}, fmt.Errorf("scan logs: %w", err)
	}

	res.Truncated = res.Matched > res.Returned
	return res, nil
}

// matches 用来判断单条日志是否符合 LLM 给的过滤条件。
func matches(e LogEntry, level, keyword, since, until string) bool {
	if level != "" && !strings.EqualFold(e.Level, level) {
		return false
	}
	if keyword != "" && !strings.Contains(strings.ToLower(e.Msg), keyword) {
		return false
	}
	if since != "" && timeBefore(e.Ts, since) {
		return false
	}
	if until != "" && timeAfter(e.Ts, until) {
		return false
	}
	return true
}

// timeBefore / timeAfter 做最朴素的字符串比较：
// fixture 里的时间戳是 ISO 格式且字典序 == 时间序，
// 而且我们允许 LLM 传 "14:25" 这种简短形式，做后缀比较。
//
// 这里是 demo 取巧；正经项目应该用 time.Parse。
func timeBefore(ts, threshold string) bool {
	return cmpTime(ts, threshold) < 0
}

func timeAfter(ts, threshold string) bool {
	return cmpTime(ts, threshold) > 0
}

// cmpTime 把 fixture 时间戳和 LLM 给的阈值变成可比对的字符串。
// 思路：如果 LLM 只给了 "HH:MM"，就把 fixture 时间戳里的 HH:MM 部分截出来比。
func cmpTime(ts, threshold string) int {
	if len(threshold) <= 5 && strings.Contains(threshold, ":") {
		// HH:MM 形式
		hhmm := extractHHMM(ts)
		return strings.Compare(hhmm, threshold)
	}
	// 否则按完整字符串字典序比较（ISO 8601 自然有序）
	return strings.Compare(ts, threshold)
}

// extractHHMM 从 "2026-06-17T14:25:06.512Z" 抽出 "14:25"。
func extractHHMM(ts string) string {
	// 找 T 或空格分隔符
	for i := 0; i < len(ts); i++ {
		if ts[i] == 'T' || ts[i] == ' ' {
			if i+5 < len(ts) {
				return ts[i+1 : i+6]
			}
			break
		}
	}
	if len(ts) >= 5 {
		return ts[:5]
	}
	return ts
}

// NewSearchLogsTool 把 SearchLogs 函数包装成 tool.Tool，注册给 Agent 用。
//
// 这是框架要求的"声明工具"步骤：
//   - 函数被泛型推断成 (args In) -> (Out, error)
//   - WithName 决定 LLM 调用时使用的函数名
//   - WithDescription 是 LLM 看到的"用法说明书"，写得越清楚召回越准
func NewSearchLogsTool() tool.Tool {
	return function.NewFunctionTool(
		SearchLogs,
		function.WithName("search_logs"),
		function.WithDescription(
			"在某个 incident 的日志里搜索匹配条目。"+
				"支持按 level / keyword / 时间范围过滤。"+
				"用于调查告警的根因。"+
				"调用前请先确认 incident_id；其余参数按需传，不要全量拉取。",
		),
	)
}
