package utils

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"egithubapi/config"
)

// CachedItem 通用缓存项
type CachedItem struct {
	Data        []byte
	ContentType string
	Headers     map[string]string
	ExpiresAt   time.Time
}

// UniversalCache 通用缓存
type UniversalCache struct {
	cache sync.Map
}

var GlobalCache = &UniversalCache{}

// maxCacheEntries 缓存条目上限，防止被大量不同 key 撑爆内存
const maxCacheEntries = 20000

// CacheStats 缓存统计信息
type CacheStats struct {
	Total   int `json:"total"`
	Live    int `json:"live"`
	Expired int `json:"expired"`
}

// Stats 统计缓存条目总数、有效条目与已过期但尚未清理的条目
func (c *UniversalCache) Stats() CacheStats {
	now := time.Now()
	var stats CacheStats
	c.cache.Range(func(key, value interface{}) bool {
		stats.Total++
		if item, ok := value.(*CachedItem); ok && now.Before(item.ExpiresAt) {
			stats.Live++
		} else {
			stats.Expired++
		}
		return true
	})
	return stats
}

// Clear 清空全部缓存条目，返回被清除的数量
func (c *UniversalCache) Clear() int {
	count := 0
	c.cache.Range(func(key, _ interface{}) bool {
		if _, loaded := c.cache.LoadAndDelete(key); loaded {
			count++
		}
		return true
	})
	return count
}

// Get 获取缓存项
func (c *UniversalCache) Get(key string) *CachedItem {
	if v, ok := c.cache.Load(key); ok {
		if cached := v.(*CachedItem); time.Now().Before(cached.ExpiresAt) {
			return cached
		}
		c.cache.Delete(key)
	}
	return nil
}

func (c *UniversalCache) Set(key string, data []byte, contentType string, headers map[string]string, ttl time.Duration) {
	// 容量保护：manifest/token 缓存的 key 含镜像引用与查询串，
	// 都可被请求方构造出大量不同值。没有上限时长期运行会持续增长直至 OOM。
	if c.count() >= maxCacheEntries {
		c.evictExpired()
		if c.count() >= maxCacheEntries {
			// 仍然超限：整体清空。manifest/token 都是可重新获取的派生数据，
			// 清空的代价（一次回源）远低于 OOM。
			c.Clear()
		}
	}
	c.cache.Store(key, &CachedItem{
		Data:        data,
		ContentType: contentType,
		Headers:     headers,
		ExpiresAt:   time.Now().Add(ttl),
	})
}

// count 返回当前条目数。
func (c *UniversalCache) count() int {
	n := 0
	c.cache.Range(func(_, _ interface{}) bool {
		n++
		return true
	})
	return n
}

// evictExpired 删除所有已过期条目。
func (c *UniversalCache) evictExpired() {
	now := time.Now()
	c.cache.Range(func(key, value interface{}) bool {
		if item, ok := value.(*CachedItem); ok && now.After(item.ExpiresAt) {
			c.cache.Delete(key)
		}
		return true
	})
}

func (c *UniversalCache) GetToken(key string) string {
	if item := c.Get(key); item != nil {
		return string(item.Data)
	}
	return ""
}

func (c *UniversalCache) SetToken(key, token string, ttl time.Duration) {
	c.Set(key, []byte(token), "application/json", nil, ttl)
}

// BuildCacheKey 构建稳定的缓存key
func BuildCacheKey(prefix, query string) string {
	return fmt.Sprintf("%s:%x", prefix, md5.Sum([]byte(query)))
}

func BuildTokenCacheKey(query string) string {
	return BuildCacheKey("token", query)
}

func BuildManifestCacheKey(imageRef, reference string) string {
	key := fmt.Sprintf("%s:%s", imageRef, reference)
	return BuildCacheKey("manifest", key)
}

func GetManifestTTL(reference string) time.Duration {
	cfg := config.GetConfig()
	defaultTTL := 30 * time.Minute
	if cfg.TokenCache.DefaultTTL > 0 {
		defaultTTL = time.Duration(cfg.TokenCache.DefaultTTL)
	}

	if strings.HasPrefix(reference, "sha256:") {
		return 24 * time.Hour
	}

	if reference == "latest" || reference == "main" || reference == "master" ||
		reference == "dev" || reference == "develop" {
		return 10 * time.Minute
	}

	return defaultTTL
}

const (
	// tokenTTLDefault 上游未给出 expires_in 时的兜底缓存时长
	tokenTTLDefault = 30 * time.Minute
	// tokenTTLMargin 提前过期的安全余量，避免边界时刻用到刚失效的令牌
	tokenTTLMargin = 5 * time.Minute
	// tokenTTLMin 最小缓存时长；低于此值不如不缓存
	tokenTTLMin = 30 * time.Second
)

// ExtractTTLFromResponse 从 token 响应中提取缓存时长。
//
// 规则：ttl = clamp(expires_in - margin, tokenTTLMin, tokenTTLDefault)
//
// 历史实现的问题：当 expires_in <= margin（如 60s 或 300s）时，
// safeTTL <= 0 会被当作「没有 expires_in」而回退到 30 分钟默认值，
// 于是把很快过期的令牌缓存半小时，后续命中缓存时拿到已过期令牌，
// 导致 Docker 拉取认证失败直到缓存自然过期。
//
// 正确做法是按 expires_in 保守截断，而不是放大到默认值。
func ExtractTTLFromResponse(responseBody []byte) time.Duration {
	var tokenResp struct {
		ExpiresIn int `json:"expires_in"`
	}

	if json.Unmarshal(responseBody, &tokenResp) != nil || tokenResp.ExpiresIn <= 0 {
		return tokenTTLDefault
	}

	raw := time.Duration(tokenResp.ExpiresIn) * time.Second
	ttl := raw - tokenTTLMargin

	// 上游给的时限本身很短：宁可短暂缓存也不能超过其有效期（不能放大到默认值）
	if ttl < tokenTTLMin {
		if raw < tokenTTLMin {
			return raw
		}
		return tokenTTLMin
	}
	return ttl
}

func WriteTokenResponse(c *gin.Context, cachedBody string) {
	c.Header("Content-Type", "application/json")
	c.String(200, cachedBody)
}

func WriteCachedResponse(c *gin.Context, item *CachedItem) {
	if item.ContentType != "" {
		c.Header("Content-Type", item.ContentType)
	}

	for key, value := range item.Headers {
		c.Header(key, value)
	}

	c.Data(200, item.ContentType, item.Data)
}

// IsCacheEnabled 检查缓存是否启用
func IsCacheEnabled() bool {
	cfg := config.GetConfig()
	return cfg.TokenCache.Enabled
}

// IsTokenCacheEnabled 检查token缓存是否启用
func IsTokenCacheEnabled() bool {
	return IsCacheEnabled()
}

// 定期清理过期缓存
func init() {
	go func() {
		ticker := time.NewTicker(20 * time.Minute)
		defer ticker.Stop()

		for range ticker.C {
			now := time.Now()
			expiredKeys := make([]string, 0)

			GlobalCache.cache.Range(func(key, value interface{}) bool {
				if cached := value.(*CachedItem); now.After(cached.ExpiresAt) {
					expiredKeys = append(expiredKeys, key.(string))
				}
				return true
			})

			for _, key := range expiredKeys {
				GlobalCache.cache.Delete(key)
			}
		}
	}()
}
