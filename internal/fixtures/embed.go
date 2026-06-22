// Package fixtures 把 demo 用到的"假"日志/指标/部署等数据，
// 在编译期内嵌进二进制。这样 demo 不依赖任何外部文件，
// 单二进制即可分发演示。
//
// 数据按 "incident-id" 分目录组织。M1 只用 checkout-regression-2026-06。
package fixtures

import (
	"embed"
	"fmt"
	"io/fs"
)

// 把整个 data/ 目录嵌进二进制。
// 注意：路径相对于本 .go 文件，data/** 这种 glob 由编译器解析。
//
//go:embed all:data
var dataFS embed.FS

// LoadLogs 返回指定 incident 的日志原文（jsonl）。
// 调用方拿到的是只读的字节切片，自己用 strings.Split 或 bufio.Scanner 切行。
func LoadLogs(incidentID string) ([]byte, error) {
	path := fmt.Sprintf("data/%s/logs.jsonl", incidentID)
	b, err := fs.ReadFile(dataFS, path)
	if err != nil {
		return nil, fmt.Errorf("load logs for %q: %w", incidentID, err)
	}
	return b, nil
}

// ListIncidents 返回所有可用的 incident-id 列表，用于 list-incidents 子命令。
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
