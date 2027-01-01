package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// newOriginCtx 构造带指定请求头与来源地址的 gin.Context
func newOriginCtx(origin, referer, host, xfh, remoteAddr string) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest(http.MethodPost, "/api/admin/config", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if xfh != "" {
		req.Header.Set("X-Forwarded-Host", xfh)
	}
	if host != "" {
		req.Host = host
	}
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	c.Request = req
	return c
}

func TestSameOriginDirect(t *testing.T) {
	c := newOriginCtx("https://example.com", "", "example.com", "", "203.0.113.5:1234")
	if !sameOrigin(c) {
		t.Fatal("直连同源应通过")
	}
}

func TestSameOriginDirectMismatch(t *testing.T) {
	c := newOriginCtx("https://evil.com", "", "example.com", "", "203.0.113.5:1234")
	if sameOrigin(c) {
		t.Fatal("跨站来源应被拒绝")
	}
}

func TestSameOriginNoOriginHeader(t *testing.T) {
	// curl 等非浏览器客户端不带 Origin，交由 CSRF Token 校验
	c := newOriginCtx("", "", "example.com", "", "203.0.113.5:1234")
	if !sameOrigin(c) {
		t.Fatal("缺少 Origin/Referer 应放行（依赖 CSRF Token）")
	}
}

// TestSameOriginBehindReverseProxy 反向代理：Request.Host 是内网地址，
// 浏览器 Origin 是公网域名；来自可信私网的请求应采信 X-Forwarded-Host。
func TestSameOriginBehindReverseProxy(t *testing.T) {
	c := newOriginCtx(
		"https://blog.example.com",
		"",
		"172.18.0.5:5000",           // 容器内地址
		"blog.example.com",           // Nginx 写入的公网域名
		"172.18.0.1:54321",           // 来自私网反代
	)
	if !sameOrigin(c) {
		t.Fatal("反代场景应通过（X-Forwarded-Host 与 Origin 一致）")
	}
}

// TestSameOriginForwardedHostIgnoredFromUntrusted 公网直连伪造 X-Forwarded-Host 不应被采信
func TestSameOriginForwardedHostIgnoredFromUntrusted(t *testing.T) {
	c := newOriginCtx(
		"https://evil.com",
		"",
		"example.com",
		"evil.com",
		"203.0.113.5:1234", // 公网来源，不可信
	)
	if sameOrigin(c) {
		t.Fatal("不可信来源的 X-Forwarded-Host 不应被采信")
	}
}

// TestSameOriginIgnoresPortDifference 端口差异不应导致误拒
func TestSameOriginIgnoresPortDifference(t *testing.T) {
	cases := []struct{ origin, host string }{
		{"https://example.com", "example.com:443"},
		{"http://example.com", "example.com:80"},
		{"http://example.com:8080", "example.com"},
	}
	for _, tc := range cases {
		c := newOriginCtx(tc.origin, "", tc.host, "", "203.0.113.5:1234")
		if !sameOrigin(c) {
			t.Fatalf("origin=%q host=%q 应视为同源", tc.origin, tc.host)
		}
	}
}

// TestSameOriginMultipleForwardedHosts 多级反代：X-Forwarded-Host 为逗号分隔列表
func TestSameOriginMultipleForwardedHosts(t *testing.T) {
	c := newOriginCtx(
		"https://outer.example.com",
		"",
		"10.0.0.2:5000",
		"outer.example.com, inner.example.com",
		"10.0.0.1:1234",
	)
	if !sameOrigin(c) {
		t.Fatal("多级反代应取第一个 X-Forwarded-Host")
	}
}

// TestSameOriginIPv6 字面量 IPv6 主机名比较
func TestSameOriginIPv6(t *testing.T) {
	c := newOriginCtx("https://[::1]:5000", "", "[::1]:5000", "", "127.0.0.1:1234")
	if !sameOrigin(c) {
		t.Fatal("IPv6 同源应通过")
	}
}

// TestSameOriginRefererFallback 无 Origin 时回退到 Referer
func TestSameOriginRefererFallback(t *testing.T) {
	c := newOriginCtx("", "https://example.com/admin", "example.com", "", "203.0.113.5:1234")
	if !sameOrigin(c) {
		t.Fatal("应回退比较 Referer")
	}
}

// TestHostWithoutPort 主机名规范化
func TestHostWithoutPort(t *testing.T) {
	cases := []struct{ in, want string }{
		{"example.com:443", "example.com"},
		{"example.com", "example.com"},
		{"EXAMPLE.COM", "example.com"},
		{"[::1]:8080", "::1"},
		{"[::1]", "::1"},
		{"10.0.0.1:5000", "10.0.0.1"},
		{"", ""},
	}
	for _, c := range cases {
		if got := hostWithoutPort(c.in); got != c.want {
			t.Errorf("hostWithoutPort(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
