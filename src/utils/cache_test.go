package utils

import (
	"testing"
	"time"
)

func TestUniversalCacheSetGetAndExpire(t *testing.T) {
	cache := &UniversalCache{}

	cache.Set("k", []byte("v"), "text/plain", map[string]string{"X-Test": "1"}, time.Minute)
	if got := cache.Get("k"); got == nil || string(got.Data) != "v" || got.Headers["X-Test"] != "1" {
		t.Fatalf("cache hit mismatch: %#v", got)
	}

	cache.Set("expired", []byte("v"), "", nil, -time.Second)
	if got := cache.Get("expired"); got != nil {
		t.Fatalf("expired item returned: %#v", got)
	}
}

func TestTokenCacheHelpers(t *testing.T) {
	cache := &UniversalCache{}
	cache.SetToken("token", `{"token":"abc"}`, time.Minute)

	if got := cache.GetToken("token"); got != `{"token":"abc"}` {
		t.Fatalf("GetToken = %q", got)
	}
}

func TestExtractTTLFromResponse(t *testing.T) {
	ttl := ExtractTTLFromResponse([]byte(`{"expires_in":3600}`))
	if ttl != 55*time.Minute {
		t.Fatalf("TTL = %s, want 55m", ttl)
	}

	if ttl := ExtractTTLFromResponse([]byte(`{}`)); ttl != 30*time.Minute {
		t.Fatalf("default TTL = %s", ttl)
	}

	// 回归 Y14：expires_in 小于安全余量时，旧实现会回退到 30 分钟默认值，
	// 把即将过期的令牌缓存半小时，导致后续拉取认证失败。
	// 核心不变量：缓存时长绝不能超过上游声明的有效期。
	shortCases := []struct {
		expiresIn int
		maxTTL    time.Duration
	}{
		{10, 10 * time.Second},
		{60, 60 * time.Second},
		{120, 120 * time.Second},
		{300, 300 * time.Second},
		{600, 300 * time.Second},
	}
	for _, c := range shortCases {
		body := []byte(`{"expires_in":` + itoa(c.expiresIn) + `}`)
		got := ExtractTTLFromResponse(body)
		if got <= 0 {
			t.Fatalf("expires_in=%d 得到非正 TTL %s", c.expiresIn, got)
		}
		if got > time.Duration(c.expiresIn)*time.Second {
			t.Fatalf("expires_in=%d 时 TTL=%s 超过有效期，会缓存过期令牌", c.expiresIn, got)
		}
		if c.expiresIn <= 600 && got > c.maxTTL {
			t.Fatalf("expires_in=%d 时 TTL=%s, 期望 <= %s", c.expiresIn, got, c.maxTTL)
		}
	}
}

// itoa 是测试内的小工具，避免为此引入 strconv 造成导入噪音。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestBuildCacheKeyStable(t *testing.T) {
	a := BuildCacheKey("p", "query")
	b := BuildCacheKey("p", "query")
	c := BuildCacheKey("p", "other")
	if a != b || a == c {
		t.Fatalf("unexpected keys: %q %q %q", a, b, c)
	}
}
