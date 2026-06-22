// Package fixtures 把 demo 用到的"假"日志/指标/部署等数据，
// 在编译期内嵌进二进制。这样 demo 不依赖任何外部文件，
// 单二进制即可分发演示。
//
// 数据按 "incident-id" 分目录组织。每个 incident 含 4 类文件：
//   - logs.jsonl    应用日志
//   - metrics.jsonl 时序指标
//   - deploys.jsonl 部署事件
//   - history.md    过往事故知识库（多个 incident 复用同一份）
package fixtures

import (
	"embed"
	"fmt"
	"io/fs"
)

// 把整个 data/ 目录嵌进二进制。
// 注意：路径相对于本 .go 文件，all: 前缀让所有文件（含 .开头）都打进去。
//
//go:embed all:data
var dataFS embed.FS

// LoadLogs 返回指定 incident 的日志原文（jsonl）。
func LoadLogs(incidentID string) ([]byte, error) {
	return loadFile(incidentID, "logs.jsonl")
}

// LoadMetrics 返回指定 incident 的指标数据（jsonl）。
func LoadMetrics(incidentID string) ([]byte, error) {
	return loadFile(incidentID, "metrics.jsonl")
}

// LoadDeploys 返回指定 incident 的部署记录（jsonl）。
func LoadDeploys(incidentID string) ([]byte, error) {
	return loadFile(incidentID, "deploys.jsonl")
}

// LoadHistory 返回指定 incident 的过往事故 markdown 知识库。
func LoadHistory(incidentID string) ([]byte, error) {
	return loadFile(incidentID, "history.md")
}

func loadFile(incidentID, name string) ([]byte, error) {
	path := fmt.Sprintf("data/%s/%s", incidentID, name)
	b, err := fs.ReadFile(dataFS, path)
	if err != nil {
		return nil, fmt.Errorf("load %s for %q: %w", name, incidentID, err)
	}
	return b, nil
}

// ListIncidents 返回所有可用的 incident-id 列表。
func ListIncidents() ([]string, error) {
	entries, err := fs.ReadDir(dataFS, "data")
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}
