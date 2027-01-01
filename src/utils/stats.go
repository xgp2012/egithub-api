package utils

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

// RequestStats 进程内请求统计快照（自启动以来累计，重启清零）。
type RequestStats struct {
	Total        int64            `json:"total"`
	Success      int64            `json:"success"` // 2xx/3xx
	ClientError  int64            `json:"clientError"`
	ServerError  int64            `json:"serverError"`
	Blocked      int64            `json:"blocked"` // 限流 403/429
	StartedAt    time.Time        `json:"startedAt"`
	LastRequest  time.Time        `json:"lastRequest"`
	ByCategory   map[string]int64 `json:"byCategory"`
	TopPaths     []PathCount      `json:"topPaths"`
	AvgLatencyMs float64          `json:"avgLatencyMs"`
}

// PathCount 路径访问计数
type PathCount struct {
	Path  string `json:"path"`
	Count int64  `json:"count"`
}

const statsTopPathsLimit = 10

// StatsCollector 并发安全的请求统计收集器。
type StatsCollector struct {
	total       atomic.Int64
	success     atomic.Int64
	clientError atomic.Int64
	serverError atomic.Int64
	blocked     atomic.Int64
	latencySum  atomic.Int64 // 纳秒累计

	mu         sync.Mutex
	startedAt  time.Time
	last       time.Time
	categories map[string]int64
	paths      map[string]int64
}

var globalStats = newStatsCollector()

func newStatsCollector() *StatsCollector {
	return &StatsCollector{
		startedAt:  time.Now(),
		categories: make(map[string]int64),
		paths:      make(map[string]int64),
	}
}

// GetRequestStats 返回当前请求统计快照。
func GetRequestStats() RequestStats {
	return globalStats.snapshot()
}

// ResetRequestStats 重置请求统计（保留启动时间）。
func ResetRequestStats() {
	globalStats.reset()
}

func (s *StatsCollector) record(category, path string, status int, latency time.Duration) {
	s.total.Add(1)
	switch {
	case status >= 500:
		s.serverError.Add(1)
	case status >= 400:
		s.clientError.Add(1)
	default:
		s.success.Add(1)
	}
	if status == 403 || status == 429 {
		s.blocked.Add(1)
	}
	s.latencySum.Add(int64(latency))

	s.mu.Lock()
	s.last = time.Now()
	s.categories[category]++
	s.paths[path]++
	s.mu.Unlock()
}

func (s *StatsCollector) snapshot() RequestStats {
	total := s.total.Load()
	stats := RequestStats{
		Total:        total,
		Success:      s.success.Load(),
		ClientError:  s.clientError.Load(),
		ServerError:  s.serverError.Load(),
		Blocked:      s.blocked.Load(),
		StartedAt:    s.startedAt,
		ByCategory:   map[string]int64{},
		TopPaths:     []PathCount{},
		AvgLatencyMs: 0,
	}
	if total > 0 {
		stats.AvgLatencyMs = float64(s.latencySum.Load()) / float64(total) / float64(time.Millisecond)
	}

	s.mu.Lock()
	stats.LastRequest = s.last
	for k, v := range s.categories {
		stats.ByCategory[k] = v
	}
	// 取访问量最高的前 N 个路径
	paths := make([]PathCount, 0, len(s.paths))
	for p, c := range s.paths {
		paths = append(paths, PathCount{Path: p, Count: c})
	}
	s.mu.Unlock()

	// 简单选择排序取 TopN，路径数量通常很小
	for i := 0; i < len(paths) && i < statsTopPathsLimit; i++ {
		maxIdx := i
		for j := i + 1; j < len(paths); j++ {
			if paths[j].Count > paths[maxIdx].Count {
				maxIdx = j
			}
		}
		paths[i], paths[maxIdx] = paths[maxIdx], paths[i]
	}
	if len(paths) > statsTopPathsLimit {
		paths = paths[:statsTopPathsLimit]
	}
	stats.TopPaths = paths
	return stats
}

func (s *StatsCollector) reset() {
	s.total.Store(0)
	s.success.Store(0)
	s.clientError.Store(0)
	s.serverError.Store(0)
	s.blocked.Store(0)
	s.latencySum.Store(0)
	s.mu.Lock()
	s.categories = make(map[string]int64)
	s.paths = make(map[string]int64)
	s.last = time.Time{}
	s.mu.Unlock()
}

// classifyPath 将请求路径归类为业务类别，用于仪表盘分布统计。
func classifyPath(path string) string {
	switch {
	case path == "/ready":
		return "health"
	case path == "/v2" || strings.HasPrefix(path, "/v2/"), path == "/token" || strings.HasPrefix(path, "/token/"):
		return "docker"
	case strings.HasPrefix(path, "/api/image/"):
		return "image_tar"
	case strings.HasPrefix(path, "/api/search"), strings.HasPrefix(path, "/api/tags/"):
		return "search"
	case strings.HasPrefix(path, "/api/admin/"):
		return "admin"
	case strings.HasPrefix(path, "/api/"):
		return "api"
	case strings.HasPrefix(path, "/assets/"), path == "/favicon.ico":
		return "static"
	case path == "/" || path == "/images" || path == "/search" || path == "/links" || strings.HasPrefix(path, "/admin"):
		return "frontend"
	default:
		return "proxy"
	}
}

// RequestStatsMiddleware 记录每个请求的状态码、耗时与路径统计。
// 注意：分类在 c.Next() 之前读取原始路径，避免被下游改写。
func RequestStatsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		category := classifyPath(path)
		// 用 defer 记录：handler panic 时 c.Next() 后续代码不会执行，
		// 该请求会被漏统计（recovery 仍会写 500，数据却缺失）。
		defer func() {
			status := c.Writer.Status()
			// 统计时折叠动态路径，避免路径基数爆炸
			globalStats.record(category, normalizeStatsPath(path), status, time.Since(start))
		}()

		c.Next()
	}
}

func normalizeStatsPath(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/tags/"):
		return "/api/tags/*"
	case path == "/token" || strings.HasPrefix(path, "/token/"):
		// token 请求的查询串不进 path，但 path 本身可能带任意后缀
		return "/token"
	case strings.HasPrefix(path, "/v2/"):
		// /v2/<image>/manifests/<ref> 等，只保留 API 类型
		if idx := strings.Index(path, "/manifests/"); idx != -1 {
			return "/v2/*/manifests/*"
		}
		if idx := strings.Index(path, "/blobs/"); idx != -1 {
			return "/v2/*/blobs/*"
		}
		if strings.HasSuffix(path, "/tags/list") {
			return "/v2/*/tags/list"
		}
		return "/v2/*"
	case strings.HasPrefix(path, "/api/image/"):
		return path
	default:
		return path
	}
}
