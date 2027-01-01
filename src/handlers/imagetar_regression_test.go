package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestWriteDownloadErrorClearsTarHeaders 回归 Y6。
//
// 下载流程会先设置 Content-Type: application/octet-stream 与
// Content-Disposition: attachment; filename="x.tar"。
// 若随后失败并写 JSON，客户端会把这坨 JSON 当成 .tar 保存下来，
// 解压/docker load 时报错且难以判断原因。
func TestWriteDownloadErrorClearsTarHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/image/download", nil)

	// 模拟下载流程已设置过 tar 头
	setDownloadHeaders(c, "image.tar.gz", true)
	if c.Writer.Header().Get("Content-Disposition") == "" {
		t.Fatal("前置条件失败：应已设置 Content-Disposition")
	}

	writeDownloadError(c, errString("boom"), "镜像下载失败")

	h := w.Result().Header
	if cd := h.Get("Content-Disposition"); cd != "" {
		t.Fatalf("失败时不应保留 Content-Disposition，实际 %q", cd)
	}
	if ce := h.Get("Content-Encoding"); ce != "" {
		t.Fatalf("失败时不应保留 Content-Encoding，实际 %q", ce)
	}
	ct := h.Get("Content-Type")
	if !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type 应为 JSON，实际 %q", ct)
	}
	if !strings.Contains(w.Body.String(), "error") {
		t.Fatalf("响应体应为 JSON 错误，实际 %q", w.Body.String())
	}
}

// TestWriteDownloadErrorAfterBodyStartedOnlyLogs 已开始写 body 时不得再写 JSON。
func TestWriteDownloadErrorAfterBodyStartedOnlyLogs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/image/download", nil)

	setDownloadHeaders(c, "image.tar", false)
	_, _ = c.Writer.Write([]byte("partial-tar-bytes"))

	writeDownloadError(c, errString("late failure"), "镜像下载失败")

	if strings.Contains(w.Body.String(), "error") {
		t.Fatalf("已写 body 后不应再追加 JSON: %q", w.Body.String())
	}
	if w.Body.String() != "partial-tar-bytes" {
		t.Fatalf("已写出的 tar 数据不应被修改: %q", w.Body.String())
	}
}

// TestSplitRepoTag 回归 G2：带端口与 digest 引用不能被简单按冒号切分。
func TestSplitRepoTag(t *testing.T) {
	cases := []struct {
		in       string
		wantRepo string
		wantTag  string
		wantOK   bool
	}{
		{"nginx:latest", "index.docker.io/library/nginx", "latest", true},
		{"user/app:v1", "index.docker.io/user/app", "v1", true},
		{"localhost:5000/owner/app:v2", "localhost:5000/owner/app", "v2", true},
		{"ghcr.io/owner/team/app:v3", "ghcr.io/owner/team/app", "v3", true},
		// digest 引用没有 tag
		{"ghcr.io/owner/app@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "", "", false},
		// 无 tag 时默认 latest
		{"nginx", "index.docker.io/library/nginx", "latest", true},
	}
	for _, tc := range cases {
		repo, tag, ok := splitRepoTag(tc.in)
		if ok != tc.wantOK {
			t.Errorf("splitRepoTag(%q) ok = %v, want %v", tc.in, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if repo != tc.wantRepo || tag != tc.wantTag {
			t.Errorf("splitRepoTag(%q) = (%q, %q), want (%q, %q)", tc.in, repo, tag, tc.wantRepo, tc.wantTag)
		}
	}
}

// TestRepoTagListDigestIsEmpty digest 引用不是合法 tag，RepoTags 应为空。
func TestRepoTagListDigestIsEmpty(t *testing.T) {
	got := repoTagList("ghcr.io/owner/app@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if len(got) != 0 {
		t.Fatalf("digest 引用的 RepoTags 应为空，实际 %v", got)
	}

	got = repoTagList("nginx:1.25")
	if len(got) != 1 || !strings.HasSuffix(got[0], "nginx:1.25") {
		t.Fatalf("RepoTags = %v, 期望以 nginx:1.25 结尾", got)
	}
}

// TestGetUserIDIgnoresSessionCookie 回归 Y16：防抖身份不能被客户端 cookie 伪造。
func TestGetUserIDIgnoresSessionCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newCtx := func(cookie string) *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest(http.MethodGet, "/api/image/download", nil)
		req.RemoteAddr = "203.0.113.9:1234"
		req.Header.Set("User-Agent", "test-agent")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "session_id", Value: cookie})
		}
		c.Request = req
		return c
	}

	a := getUserID(newCtx(""))
	b := getUserID(newCtx("attacker-controlled-1"))
	c2 := getUserID(newCtx("attacker-controlled-2"))

	if a != b || b != c2 {
		t.Fatalf("session_id 不应影响用户标识: %q %q %q", a, b, c2)
	}
	if strings.Contains(a, "session:") {
		t.Fatalf("不应再产生 session: 前缀的标识: %q", a)
	}
}

// TestValidatePlatformSpec 平台字符串校验。
func TestValidatePlatformSpec(t *testing.T) {
	valid := []string{"linux/amd64", "linux/arm64", "linux/arm/v7", "windows/amd64"}
	for _, p := range valid {
		if err := validatePlatformSpec(p); err != nil {
			t.Errorf("validatePlatformSpec(%q) 应通过，实际: %v", p, err)
		}
	}
	invalid := []string{"", "linux", "linux/", "/amd64", "a/b/c/d"}
	for _, p := range invalid {
		if err := validatePlatformSpec(p); err == nil {
			t.Errorf("validatePlatformSpec(%q) 应报错", p)
		}
	}
}
