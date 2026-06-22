package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"trpc.group/trpc-go/trpc-agent-go/tool"
	"trpc.group/trpc-go/trpc-agent-go/tool/function"

	"git.woa.com/carusyang/warroom/internal/fixtures"
)

// ===== query_metrics =====

// QueryMetricsArgs 是 LLM 调用 query_metrics 的参数。
type QueryMetricsArgs struct {
	IncidentID string `json:"incident_id"  jsonschema:"description=要查询的 incident id,required"`
	Metric     string `json:"metric"       jsonschema:"description=指标名前缀, 例如 checkout.p95_latency_ms 或 jvm.gc_pause_ms; 留空表示所有"`
	Since      string `json:"since"        jsonschema:"description=起始时间 (HH:MM 或 RFC3339); 留空不限"`
	Until      string `json:"until"        jsonschema:"description=结束时间; 留空不限"`
	Aggregate  string `json:"aggregate"    jsonschema:"description=可选聚合: max / min / avg / none; 留空不聚合, 直接返回原始点"`
	Limit      int    `json:"limit"        jsonschema:"description=最多返回多少数据点, 默认 30, 上限 100"`
}

// MetricPoint 是单条时序点。
type MetricPoint struct {
	Ts     string            `json:"ts"`
	Metric string            `json:"metric"`
	Value  float64           `json:"value"`
	Labels map[string]string `json:"labels,omitempty"`
}

// QueryMetricsResult 是返回结果。
type QueryMetricsResult struct {
	IncidentID string        `json:"incident_id"`
	TotalLines int           `json:"total_lines"`
	Matched    int           `json:"matched"`
	Returned   int           `json:"returned"`
	Truncated  bool          `json:"truncated,omitempty"`
	Aggregate  *float64      `json:"aggregate,omitempty"`
	Entries    []MetricPoint `json:"entries"`
}

// QueryMetrics 实现：从 fixture 里筛指标，可选做 max/min/avg 聚合。
func QueryMetrics(_ context.Context, args QueryMetricsArgs) (QueryMetricsResult, error) {
	if args.IncidentID == "" {
		return QueryMetricsResult{}, fmt.Errorf("incident_id is required")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}

	raw, err := fixtures.LoadMetrics(args.IncidentID)
	if err != nil {
		return QueryMetricsResult{}, err
	}

	metricPrefix := strings.TrimSpace(args.Metric)
	since := strings.TrimSpace(args.Since)
	until := strings.TrimSpace(args.Until)

	res := QueryMetricsResult{IncidentID: args.IncidentID}
	scanner := bufio.NewScanner(bytes.NewReader(raw))

	for scanner.Scan() {
		res.TotalLines++
		var p MetricPoint
		if err := json.Unmarshal(scanner.Bytes(), &p); err != nil {
			continue
		}
		if metricPrefix != "" && !strings.HasPrefix(p.Metric, metricPrefix) {
			continue
		}
		if since != "" && timeBefore(p.Ts, since) {
			continue
		}
		if until != "" && timeAfter(p.Ts, until) {
			continue
		}
		res.Matched++
		if res.Returned < limit {
			res.Entries = append(res.Entries, p)
			res.Returned++
		}
	}
	if err := scanner.Err(); err != nil {
		return QueryMetricsResult{}, err
	}
	res.Truncated = res.Matched > res.Returned

	// 聚合
	switch strings.ToLower(strings.TrimSpace(args.Aggregate)) {
	case "max":
		res.Aggregate = aggMax(res.Entries)
	case "min":
		res.Aggregate = aggMin(res.Entries)
	case "avg":
		res.Aggregate = aggAvg(res.Entries)
	}

	return res, nil
}

func aggMax(pts []MetricPoint) *float64 {
	if len(pts) == 0 {
		return nil
	}
	m := math.Inf(-1)
	for _, p := range pts {
		if p.Value > m {
			m = p.Value
		}
	}
	return &m
}

func aggMin(pts []MetricPoint) *float64 {
	if len(pts) == 0 {
		return nil
	}
	m := math.Inf(1)
	for _, p := range pts {
		if p.Value < m {
			m = p.Value
		}
	}
	return &m
}

func aggAvg(pts []MetricPoint) *float64 {
	if len(pts) == 0 {
		return nil
	}
	sum := 0.0
	for _, p := range pts {
		sum += p.Value
	}
	v := sum / float64(len(pts))
	return &v
}

// NewQueryMetricsTool 把 QueryMetrics 包装成 tool.Tool。
func NewQueryMetricsTool() tool.Tool {
	return function.NewFunctionTool(
		QueryMetrics,
		function.WithName("query_metrics"),
		function.WithDescription(
			"查询某个 incident 的时序指标 (metrics)。"+
				"支持按 metric 名前缀、时间窗口过滤，并可选 max/min/avg 聚合。"+
				"用于回答 'latency 在什么时候开始升高' '14:28 GC pause 多少' 这类问题。",
		),
	)
}

// ===== list_deploys =====

// ListDeploysArgs 是 LLM 调用 list_deploys 的参数。
type ListDeploysArgs struct {
	IncidentID string `json:"incident_id"  jsonschema:"description=incident id,required"`
	Service    string `json:"service"      jsonschema:"description=服务名, 例如 checkout / payment; 留空表示所有服务"`
	Since      string `json:"since"        jsonschema:"description=起始时间 (HH:MM 或 完整 ISO); 留空不限"`
	Until      string `json:"until"        jsonschema:"description=结束时间; 留空不限"`
	Limit      int    `json:"limit"        jsonschema:"description=最多返回多少条, 默认 10, 上限 50"`
}

// DeployEntry 单条部署记录。
type DeployEntry struct {
	Ts      string `json:"ts"`
	Service string `json:"service"`
	Version string `json:"version"`
	Sha     string `json:"sha"`
	Change  string `json:"change"`
	Author  string `json:"author"`
}

// ListDeploysResult 返回结果。
type ListDeploysResult struct {
	IncidentID string        `json:"incident_id"`
	TotalLines int           `json:"total_lines"`
	Matched    int           `json:"matched"`
	Returned   int           `json:"returned"`
	Entries    []DeployEntry `json:"entries"`
}

// ListDeploys 实现：从 fixture 里捞部署记录。
func ListDeploys(_ context.Context, args ListDeploysArgs) (ListDeploysResult, error) {
	if args.IncidentID == "" {
		return ListDeploysResult{}, fmt.Errorf("incident_id is required")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	raw, err := fixtures.LoadDeploys(args.IncidentID)
	if err != nil {
		return ListDeploysResult{}, err
	}

	want := strings.TrimSpace(args.Service)
	since := strings.TrimSpace(args.Since)
	until := strings.TrimSpace(args.Until)

	res := ListDeploysResult{IncidentID: args.IncidentID}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		res.TotalLines++
		var e DeployEntry
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			continue
		}
		if want != "" && !strings.EqualFold(e.Service, want) {
			continue
		}
		if since != "" && timeBefore(e.Ts, since) {
			continue
		}
		if until != "" && timeAfter(e.Ts, until) {
			continue
		}
		res.Matched++
		if res.Returned < limit {
			res.Entries = append(res.Entries, e)
			res.Returned++
		}
	}
	return res, scanner.Err()
}

// NewListDeploysTool 包装。
func NewListDeploysTool() tool.Tool {
	return function.NewFunctionTool(
		ListDeploys,
		function.WithName("list_deploys"),
		function.WithDescription(
			"列出某个 incident 时间窗口附近的部署事件。"+
				"用于回答 '事故前是否有发布' '哪个版本上线后开始坏' 这类问题。"+
				"注意：rollback 也是一条部署记录, change 字段会包含 ROLLBACK。",
		),
	)
}

// ===== find_similar =====

// FindSimilarArgs 是 LLM 调用 find_similar 的参数。
type FindSimilarArgs struct {
	IncidentID string `json:"incident_id"  jsonschema:"description=当前 incident id (决定从哪个知识库找),required"`
	Keyword    string `json:"keyword"      jsonschema:"description=关键字, 支持空格分隔多个 (任一命中即匹配); 大小写不敏感,required"`
	Limit      int    `json:"limit"        jsonschema:"description=最多返回多少条历史 incident, 默认 3, 上限 5"`
}

// SimilarIncident 是检索到的历史事故片段。
type SimilarIncident struct {
	ID      string `json:"id"`      // INC-2025-1120 这种
	Title   string `json:"title"`   // 第一行标题
	Excerpt string `json:"excerpt"` // 整段文本（节选）
	HitWord string `json:"hit_word,omitempty"`
}

// FindSimilarResult 是结果。
type FindSimilarResult struct {
	IncidentID string            `json:"incident_id"`
	Matches    []SimilarIncident `json:"matches"`
}

// FindSimilar 在 history.md 里按 "## INC-..." 切段、关键字命中即返回。
//
// 朴素实现：不上向量库，做关键词 grep 已经能让 demo 跑出"看起来很像 RAG"的效果。
func FindSimilar(_ context.Context, args FindSimilarArgs) (FindSimilarResult, error) {
	if args.IncidentID == "" {
		return FindSimilarResult{}, fmt.Errorf("incident_id is required")
	}
	if strings.TrimSpace(args.Keyword) == "" {
		return FindSimilarResult{}, fmt.Errorf("keyword is required")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 3
	}
	if limit > 5 {
		limit = 5
	}

	raw, err := fixtures.LoadHistory(args.IncidentID)
	if err != nil {
		return FindSimilarResult{}, err
	}

	keywords := strings.Fields(strings.ToLower(args.Keyword))
	sections := splitHistorySections(string(raw))

	res := FindSimilarResult{IncidentID: args.IncidentID}
	for _, sec := range sections {
		bodyLower := strings.ToLower(sec.body)
		var hit string
		for _, kw := range keywords {
			if strings.Contains(bodyLower, kw) {
				hit = kw
				break
			}
		}
		if hit == "" {
			continue
		}
		res.Matches = append(res.Matches, SimilarIncident{
			ID:      sec.id,
			Title:   sec.title,
			Excerpt: truncateExcerpt(sec.body, 600),
			HitWord: hit,
		})
		if len(res.Matches) >= limit {
			break
		}
	}
	return res, nil
}

type historySection struct {
	id    string
	title string
	body  string
}

// splitHistorySections 按 `## INC-` 标题切分 markdown。
func splitHistorySections(md string) []historySection {
	var out []historySection
	var cur *historySection
	lines := strings.Split(md, "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "## ") {
			if cur != nil {
				out = append(out, *cur)
			}
			title := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			id := title
			if i := strings.Index(title, " "); i > 0 {
				id = title[:i]
			}
			cur = &historySection{id: id, title: title}
			continue
		}
		if cur == nil {
			continue
		}
		cur.body += line + "\n"
	}
	if cur != nil {
		out = append(out, *cur)
	}
	return out
}

func truncateExcerpt(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// NewFindSimilarTool 包装。
func NewFindSimilarTool() tool.Tool {
	return function.NewFunctionTool(
		FindSimilar,
		function.WithName("find_similar"),
		function.WithDescription(
			"在公司过往事故复盘库里按关键字检索, 找相似事件作为类比证据。"+
				"输入支持多个关键字 (空格分隔, 任一命中即匹配, 例如 'OOM heap batch_size')。"+
				"返回的 Excerpt 含完整复盘正文, 注意阅读后可引用其中的根因和修复手段。",
		),
	)
}
