// Package incidents 是 War Room 内置剧本的元数据库。
// 每个剧本对应 fixtures/data/<incident-id>/ 下的 4 个文件,
// 这里只保存 "演示时用什么告警文本", 实际数据由 fixtures 包提供。
package incidents

// Scenario 描述一个内置剧本。
type Scenario struct {
	ID          string
	Title       string
	Description string
	AlertText   string // replay 模式下默认丢给 Commander 的告警文本
}

var all = map[string]Scenario{
	"checkout-regression-2026-06": {
		ID:          "checkout-regression-2026-06",
		Title:       "checkout 服务 OOM 雪崩",
		Description: "14:15 部署 v2.3.0 把 batch_size 100->500, 13 分钟后 GC 抖动 + OOM。",
		AlertText:   "checkout 服务 p95 延迟从 120ms 飙到 2100ms (17x), error_rate 18%, 持续 5 分钟",
	},
	"cascading-timeout-2026-03": {
		ID:          "cascading-timeout-2026-03",
		Title:       "上游 stripe-proxy 慢导致 checkout 线程耗尽",
		Description: "stripe-proxy v2.1 加风控检查后单请求慢 1.2s, checkout 连接池打满。",
		AlertText:   "checkout 连接池占满, 大量 upstream timeout from payment, 5xx 占比 18%",
	},
	"memory-leak-2026-05": {
		ID:          "memory-leak-2026-05",
		Title:       "recommend 服务 OOMKilled (内存泄漏)",
		Description: "v1.6.4 引入静态 map 缓存 user-profile, 8 小时 heap 从 400MB 涨到 1198MB 后崩溃。",
		AlertText:   "recommend 服务被 k8s OOMKill, heap 从启动时 400MB 长到 1.2GB",
	},
	"db-pool-exhausted-2026-04": {
		ID:          "db-pool-exhausted-2026-04",
		Title:       "夜间对账任务占满主 DB 连接池",
		Description: "backup-job 02:10 走主库, 占 45/50 连接, 在线 order 服务被挤到队尾。",
		AlertText:   "order 服务凌晨 02:13 起 p99 飙到 6.2s, 大量 connection pool exhausted",
	},
	"cache-stampede-2026-02": {
		ID:          "cache-stampede-2026-02",
		Title:       "search 缓存击穿",
		Description: "sessions-v2 cache 整点过期, 50K 用户同时回源, sessions-rpc 被压垮 45 秒。",
		AlertText:   "search 服务 21:00 整点起 5xx 占比 22%, sessions-rpc qps 从 1k 飙到 51k",
	},
}

// Get 按 id 返回剧本; 找不到返回 (Scenario{}, false)。
func Get(id string) (Scenario, bool) {
	s, ok := all[id]
	return s, ok
}

// All 返回所有剧本的拷贝。
func All() []Scenario {
	out := make([]Scenario, 0, len(all))
	for _, s := range all {
		out = append(out, s)
	}
	return out
}
