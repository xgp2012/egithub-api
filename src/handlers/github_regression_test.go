package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestGitHubURLNormalization 回归 G1。
//
// 旧实现先匹配 "http:/" 再匹配 "http://"，导致 http://github.com/u/r
// 被归一化成 https:///github.com/u/r（三斜杠），正则不匹配直接 403。
func TestGitHubURLNormalization(t *testing.T) {
	cases := []struct {
		in   string
		want string // 期望被 CheckGitHubURL 匹配到，空表示应拒绝
	}{
		{"https://github.com/owner/repo/releases/download/v1/a.tar.gz", "owner/repo"},
		{"http://github.com/owner/repo/releases/download/v1/a.tar.gz", "owner/repo"},
		{"github.com/owner/repo/releases/download/v1/a.tar.gz", "owner/repo"},
		{"https:/github.com/owner/repo/archive/main.zip", "owner/repo"},
		{"http:/github.com/owner/repo/archive/main.zip", "owner/repo"},
	}

	for _, tc := range cases {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		// 请求路径是 /<原始 URL>
		c.Request = httptest.NewRequest(http.MethodGet, "/"+tc.in, nil)

		// 复刻 GitHubProxyHandler 的归一化逻辑后直接校验
		normalized := normalizeGitHubPath(c.Request.URL.RequestURI())
		if strings.Contains(normalized, ":///") {
			t.Errorf("%q 归一化为 %q，出现了三斜杠", tc.in, normalized)
		}
		matches := CheckGitHubURL(normalized)
		if tc.want == "" {
			if matches != nil {
				t.Errorf("%q 应被拒绝，实际匹配 %v", tc.in, matches)
			}
			continue
		}
		if matches == nil {
			t.Errorf("%q 归一化为 %q 后未被匹配", tc.in, normalized)
			continue
		}
		if got := matches[0] + "/" + matches[1]; got != tc.want {
			t.Errorf("%q 解析出 %q, want %q", tc.in, got, tc.want)
		}
	}
}

// normalizeGitHubPath 提取 GitHubProxyHandler 中的归一化步骤，便于测试。
// 与 handler 内实现保持一致。
func normalizeGitHubPath(requestURI string) string {
	rawPath := strings.TrimPrefix(requestURI, "/")
	for strings.HasPrefix(rawPath, "/") {
		rawPath = strings.TrimPrefix(rawPath, "/")
	}
	switch {
	case strings.HasPrefix(rawPath, "https://"):
	case strings.HasPrefix(rawPath, "http://"):
		rawPath = "https://" + strings.TrimPrefix(rawPath, "http://")
	case strings.HasPrefix(rawPath, "https:/"):
		rawPath = "https://" + strings.TrimPrefix(rawPath, "https:/")
	case strings.HasPrefix(rawPath, "http:/"):
		rawPath = "https://" + strings.TrimPrefix(rawPath, "http:/")
	default:
		rawPath = "https://" + rawPath
	}
	return strings.Replace(rawPath, ":///", "://", 1)
}

// TestResolveRedirectLocation 回归 Y7：相对与协议相对 Location 的解析。
func TestResolveRedirectLocation(t *testing.T) {
	base := "https://github.com/owner/repo/releases/download/v1/app.tar.gz"

	cases := []struct {
		location string
		wantOK   bool
		wantHost string
	}{
		// 绝对地址
		{"https://objects.githubusercontent.com/abc", true, "objects.githubusercontent.com"},
		// 相对路径需基于请求 URL 解析
		{"/newpath/file", true, "github.com"},
		// 协议相对 URL
		{"//codeload.github.com/owner/repo/tar.gz/main", true, "codeload.github.com"},
		// 非法 scheme
		{"file:///etc/passwd", false, ""},
	}

	for _, tc := range cases {
		resp := &http.Response{Request: &http.Request{URL: mustParseURL(base)}}
		got, ok := resolveRedirectLocation(resp, tc.location, base)
		if ok != tc.wantOK {
			t.Errorf("resolveRedirectLocation(%q) ok = %v, want %v", tc.location, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		u, err := url.Parse(got)
		if err != nil {
			t.Errorf("解析结果 %q 失败: %v", got, err)
			continue
		}
		if u.Host != tc.wantHost {
			t.Errorf("resolveRedirectLocation(%q) host = %q, want %q", tc.location, u.Host, tc.wantHost)
		}
	}
}

// TestProxyRedirectPathNoProtocolRelative 回归 Y7：改写后不得出现 // 开头。
func TestProxyRedirectPathNoProtocolRelative(t *testing.T) {
	for _, in := range []string{
		"https://github.com/owner/repo/archive/main.zip",
		"//github.com/owner/repo/archive/main.zip",
		"/github.com/owner/repo/archive/main.zip",
	} {
		got := proxyRedirectPath(in)
		if strings.HasPrefix(got, "//") {
			t.Errorf("proxyRedirectPath(%q) = %q，产生了协议相对 URL", in, got)
		}
		if !strings.HasPrefix(got, "/") {
			t.Errorf("proxyRedirectPath(%q) = %q，应以 / 开头", in, got)
		}
	}
}

// TestCopyLimited 回归 Y8：流式复制必须按实际字节数限制。
func TestCopyLimited(t *testing.T) {
	// 未超限
	var sb strings.Builder
	if err := copyLimited(&sb, strings.NewReader("hello"), 10); err != nil {
		t.Fatalf("未超限时不应报错: %v", err)
	}
	if sb.String() != "hello" {
		t.Fatalf("内容 = %q", sb.String())
	}

	// 超限
	var sb2 strings.Builder
	err := copyLimited(&sb2, strings.NewReader(strings.Repeat("x", 100)), 10)
	if err == nil {
		t.Fatal("超出限制应返回错误（chunked 响应不能绕过 fileSize）")
	}
	if !strings.Contains(err.Error(), "大小限制") {
		t.Fatalf("错误信息应说明超限: %v", err)
	}

	// limit <= 0 表示不限制
	var sb3 strings.Builder
	if err := copyLimited(&sb3, strings.NewReader("abc"), 0); err != nil {
		t.Fatalf("limit=0 应不限制: %v", err)
	}
}

// TestIsValidHostHeader Host 头校验（防注入）。
func TestIsValidHostHeader(t *testing.T) {
	valid := []string{"example.com", "example.com:8080", "127.0.0.1:5000", "[::1]:443", "sub.domain.example.com"}
	for _, h := range valid {
		if !isValidHostHeader(h) {
			t.Errorf("isValidHostHeader(%q) 应通过", h)
		}
	}
	invalid := []string{"", "  ", "evil.com/path", "evil.com\\x", "evil.com a", "a\r\nInjected: 1", "x<y"}
	for _, h := range invalid {
		if isValidHostHeader(h) {
			t.Errorf("isValidHostHeader(%q) 应被拒绝", h)
		}
	}
}

// TestCopyResponseHeadersStripsHopByHop 回归 Y9：逐跳头不得转发给客户端。
func TestCopyResponseHeadersStripsHopByHop(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	src := http.Header{
		"Content-Type":      []string{"application/octet-stream"},
		"Content-Length":    []string{"123"},
		"Connection":        []string{"keep-alive"},
		"Transfer-Encoding": []string{"chunked"},
		"Keep-Alive":        []string{"timeout=5"},
		"X-Custom":          []string{"ok"},
	}
	copyResponseHeaders(c, src)

	h := c.Writer.Header()
	if h.Get("Content-Type") == "" {
		t.Error("Content-Type 应被保留")
	}
	if h.Get("X-Custom") != "ok" {
		t.Error("自定义头应被保留")
	}
	for _, hop := range []string{"Connection", "Transfer-Encoding", "Keep-Alive"} {
		if h.Get(hop) != "" {
			t.Errorf("逐跳头 %s 不应被转发，实际 %q", hop, h.Get(hop))
		}
	}
}

func mustParseURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u
}
