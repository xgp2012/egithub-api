package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"egithubapi/config"
	"egithubapi/utils"
)

// newAdminTestRouter 构造仅含管理后台路由的测试引擎，并加载临时配置文件。
func newAdminTestRouter(t *testing.T, configBody string) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(configBody), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", path)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}
	// 清空可能残留的会话，避免测试互相影响
	DefaultSessionStore.DeleteAll()
	adminLoginThrottle.mu.Lock()
	adminLoginThrottle.attempts = make(map[string][]time.Time)
	adminLoginThrottle.mu.Unlock()

	r := gin.New()
	r.Use(utils.RequestStatsMiddleware())
	RegisterAdminRoutes(r)
	RegisterContentRoutes(r)
	return r, path
}

type adminClient struct {
	t       *testing.T
	router  *gin.Engine
	cookies []*http.Cookie
	csrf    string
}

func (a *adminClient) do(method, path, body string) *httptest.ResponseRecorder {
	a.t.Helper()
	var reader *bytes.Reader
	if body != "" {
		reader = bytes.NewReader([]byte(body))
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.RemoteAddr = "203.0.113.10:12345"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, ck := range a.cookies {
		req.AddCookie(ck)
	}
	if a.csrf != "" {
		req.Header.Set("X-CSRF-Token", a.csrf)
	}
	w := httptest.NewRecorder()
	a.router.ServeHTTP(w, req)
	// 记录响应中的 Set-Cookie
	for _, ck := range w.Result().Cookies() {
		a.setCookie(ck)
	}
	return w
}

func (a *adminClient) setCookie(ck *http.Cookie) {
	for i, existing := range a.cookies {
		if existing.Name == ck.Name {
			if ck.MaxAge < 0 {
				a.cookies = append(a.cookies[:i], a.cookies[i+1:]...)
				return
			}
			a.cookies[i] = ck
			return
		}
	}
	if ck.MaxAge >= 0 {
		a.cookies = append(a.cookies, ck)
	}
}

func (a *adminClient) login(username, password string) *httptest.ResponseRecorder {
	a.t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
	w := a.do(http.MethodPost, "/api/admin/login", body)
	if w.Code == http.StatusOK {
		var got struct {
			CSRFToken string `json:"csrfToken"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err == nil {
			a.csrf = got.CSRFToken
		}
	}
	return w
}

// loginAndChangePassword 完成首次登录并改密，返回可正常访问全部管理 API 的客户端。
func loginAndChangePassword(t *testing.T, router *gin.Engine) *adminClient {
	t.Helper()
	c := &adminClient{t: t, router: router}
	if w := c.login("admin", "admin"); w.Code != http.StatusOK {
		t.Fatalf("login status = %d, body=%s", w.Code, w.Body.String())
	}
	w := c.do(http.MethodPost, "/api/admin/password", `{"currentPassword":"admin","newPassword":"NewPass123"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("change password status = %d, body=%s", w.Code, w.Body.String())
	}
	var got struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err == nil && got.CSRFToken != "" {
		c.csrf = got.CSRFToken
	}
	return c
}

func TestAdminDisabledReturns404(t *testing.T) {
	router, _ := newAdminTestRouter(t, `
[admin]
enabled = false
`)
	c := &adminClient{t: t, router: router}
	w := c.do(http.MethodGet, "/api/admin/session", "")
	if w.Code != http.StatusOK {
		t.Fatalf("session status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("session body = %s", w.Body.String())
	}
	w = c.do(http.MethodPost, "/api/admin/login", `{"username":"admin","password":"admin"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("login when disabled = %d, want 404", w.Code)
	}
}

func TestAdminLoginWrongCredentials(t *testing.T) {
	router, _ := newAdminTestRouter(t, "")
	c := &adminClient{t: t, router: router}
	if w := c.login("admin", "wrong-password"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want 401", w.Code)
	}
	if w := c.login("root", "admin"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong username status = %d, want 401", w.Code)
	}
}

func TestAdminFirstLoginMustChangePassword(t *testing.T) {
	router, path := newAdminTestRouter(t, "")
	c := &adminClient{t: t, router: router}

	w := c.login("admin", "admin")
	if w.Code != http.StatusOK {
		t.Fatalf("login status = %d, body=%s", w.Code, w.Body.String())
	}
	var loginResp struct {
		MustChangePassword bool   `json:"mustChangePassword"`
		CSRFToken          string `json:"csrfToken"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &loginResp); err != nil {
		t.Fatal(err)
	}
	if !loginResp.MustChangePassword || loginResp.CSRFToken == "" {
		t.Fatalf("login response = %s", w.Body.String())
	}

	// 未改密前：/me 可访问，但其它管理接口被拒绝
	if w := c.do(http.MethodGet, "/api/admin/me", ""); w.Code != http.StatusOK {
		t.Fatalf("me status = %d", w.Code)
	}
	w = c.do(http.MethodGet, "/api/admin/config", "")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "PASSWORD_CHANGE_REQUIRED") {
		t.Fatalf("config before password change = %d %s", w.Code, w.Body.String())
	}

	// 弱密码被拒绝
	w = c.do(http.MethodPost, "/api/admin/password", `{"currentPassword":"admin","newPassword":"short"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("weak password status = %d, want 400", w.Code)
	}

	// 改密成功并写回配置文件（bcrypt 哈希）
	w = c.do(http.MethodPost, "/api/admin/password", `{"currentPassword":"admin","newPassword":"NewPass123"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("change password status = %d, body=%s", w.Code, w.Body.String())
	}
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(onDisk), "passwordHash") || strings.Contains(string(onDisk), "NewPass123") {
		t.Fatalf("config.toml should contain bcrypt hash, not plaintext:\n%s", onDisk)
	}
	if !strings.Contains(string(onDisk), "$2a$") && !strings.Contains(string(onDisk), "$2b$") {
		t.Fatalf("config.toml missing bcrypt hash:\n%s", onDisk)
	}

	// 改密后立即生效：旧密码不可登录，新密码可登录，且不再强制改密
	c2 := &adminClient{t: t, router: router}
	if w := c2.login("admin", "admin"); w.Code != http.StatusUnauthorized {
		t.Fatalf("old password still works: %d", w.Code)
	}
	w = c2.login("admin", "NewPass123")
	if w.Code != http.StatusOK {
		t.Fatalf("new password login = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"mustChangePassword":true`) {
		t.Fatalf("mustChangePassword should be false after change: %s", w.Body.String())
	}
	if w := c2.do(http.MethodGet, "/api/admin/config", ""); w.Code != http.StatusOK {
		t.Fatalf("config after change = %d %s", w.Code, w.Body.String())
	}
}

func TestAdminRequiresAuthAndCSRF(t *testing.T) {
	router, _ := newAdminTestRouter(t, "")
	anon := &adminClient{t: t, router: router}
	for _, path := range []string{"/api/admin/dashboard", "/api/admin/config", "/api/admin/cache", "/api/admin/me"} {
		if w := anon.do(http.MethodGet, path, ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s without session = %d, want 401", path, w.Code)
		}
	}

	c := loginAndChangePassword(t, router)
	// 缺少 CSRF 头的写请求被拒绝
	saved := c.csrf
	c.csrf = ""
	w := c.do(http.MethodPut, "/api/admin/config", `{"download":{"maxImages":3}}`)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "CSRF_FAILED") {
		t.Fatalf("write without CSRF = %d %s", w.Code, w.Body.String())
	}
	// 错误 CSRF 也被拒绝
	c.csrf = "wrong-token"
	w = c.do(http.MethodPut, "/api/admin/config", `{"download":{"maxImages":3}}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("write with wrong CSRF = %d", w.Code)
	}
	// 正确 CSRF 放行
	c.csrf = saved
	w = c.do(http.MethodPut, "/api/admin/config", `{"download":{"maxImages":3}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("write with valid CSRF = %d %s", w.Code, w.Body.String())
	}
}

func TestAdminConfigUpdatePersistsAndAppliesImmediately(t *testing.T) {
	router, path := newAdminTestRouter(t, "")
	c := loginAndChangePassword(t, router)

	body := `{
		"rateLimit": {"requestLimit": 42, "periodHours": 1.5},
		"security": {"whiteList": ["10.0.0.1", " 10.0.0.2 ", ""], "blackList": ["192.168.1.0/24"]},
		"access": {"whiteList": ["nginx"], "blackList": ["bad/*"], "proxy": ""},
		"download": {"maxImages": 7},
		"tokenCache": {"enabled": false, "defaultTTL": "45m"},
		"server": {"fileSize": "1GB"},
		"nodes": [{"name": "节点A", "url": "https://a.example.com"}],
		"friends": {"enabled": true, "dataDir": "data/friends"},
		"sponsors": {"enabled": true, "dataDir": "data/sponsors"}
	}`
	w := c.do(http.MethodPut, "/api/admin/config", body)
	if w.Code != http.StatusOK {
		t.Fatalf("update config = %d %s", w.Code, w.Body.String())
	}

	cfg := config.GetConfig()
	if cfg.RateLimit.RequestLimit != 42 || cfg.RateLimit.PeriodHours != 1.5 {
		t.Fatalf("rateLimit not applied: %+v", cfg.RateLimit)
	}
	if len(cfg.Security.WhiteList) != 2 || cfg.Security.WhiteList[1] != "10.0.0.2" {
		t.Fatalf("security whitelist not sanitized/applied: %+v", cfg.Security.WhiteList)
	}
	if cfg.Download.MaxImages != 7 || cfg.TokenCache.Enabled {
		t.Fatalf("download/tokenCache not applied: %+v %+v", cfg.Download, cfg.TokenCache)
	}
	if time.Duration(cfg.TokenCache.DefaultTTL).String() != "45m0s" {
		t.Fatalf("tokenCache ttl = %v", time.Duration(cfg.TokenCache.DefaultTTL))
	}
	if cfg.Server.FileSize != config.ByteSize(1_000_000_000) {
		t.Fatalf("fileSize = %d", cfg.Server.FileSize)
	}
	if len(cfg.Nodes) != 1 || cfg.Nodes[0].Name != "节点A" {
		t.Fatalf("nodes = %+v", cfg.Nodes)
	}
	if !cfg.Friends.Enabled || !cfg.Sponsors.Enabled {
		t.Fatalf("content switches not applied")
	}
	// dataDir 应解析为基于配置文件目录的绝对路径
	if !filepath.IsAbs(cfg.Friends.DataDir) || !strings.HasSuffix(filepath.ToSlash(cfg.Friends.DataDir), "/data/friends") {
		t.Fatalf("friends dataDir = %q", cfg.Friends.DataDir)
	}

	// 写回磁盘并生成备份
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(onDisk), "requestLimit = 42") || !strings.Contains(string(onDisk), "maxImages = 7") {
		t.Fatalf("config.toml not updated:\n%s", onDisk)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}

	// 非法配置被拒绝且不影响当前快照
	w = c.do(http.MethodPut, "/api/admin/config", `{"rateLimit":{"requestLimit":0,"periodHours":1}}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid config = %d, want 400", w.Code)
	}
	if config.GetConfig().RateLimit.RequestLimit != 42 {
		t.Fatalf("invalid update should not change snapshot")
	}
}

func TestAdminReloadPicksUpDiskChanges(t *testing.T) {
	router, path := newAdminTestRouter(t, "")
	c := loginAndChangePassword(t, router)

	// 外部修改磁盘配置
	onDisk, _ := os.ReadFile(path)
	updated := strings.Replace(string(onDisk), "requestLimit = 500", "requestLimit = 77", 1)
	if updated == string(onDisk) {
		// 默认模板可能没有写出该字段，直接追加
		updated = strings.Replace(string(onDisk), "[rateLimit]", "[rateLimit]\nrequestLimit = 77", 1)
	}
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}

	w := c.do(http.MethodPost, "/api/admin/reload", "")
	if w.Code != http.StatusOK {
		t.Fatalf("reload = %d %s", w.Code, w.Body.String())
	}
	if got := config.GetConfig().RateLimit.RequestLimit; got != 77 {
		t.Fatalf("requestLimit after reload = %d, want 77", got)
	}
}

func TestAdminExportRedactsCredentials(t *testing.T) {
	router, _ := newAdminTestRouter(t, "")
	c := loginAndChangePassword(t, router)

	w := c.do(http.MethodGet, "/api/admin/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export = %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "$2a$") || strings.Contains(body, "$2b$") || strings.Contains(body, "NewPass123") {
		t.Fatalf("export leaked credentials:\n%s", body)
	}
	if !strings.Contains(body, "[server]") || !strings.Contains(body, "maxImages") {
		t.Fatalf("export missing config sections:\n%s", body)
	}
}

func TestAdminContentCRUD(t *testing.T) {
	router, _ := newAdminTestRouter(t, `
[friends]
enabled = true
dataDir = "data/friends"

[sponsors]
enabled = true
dataDir = "data/sponsors"
`)
	c := loginAndChangePassword(t, router)

	// 新增友链
	w := c.do(http.MethodPost, "/api/admin/content/friends", `{"slug":"alpha","name":"Alpha 站点","url":"https://alpha.example.com","description":"简介"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create friend = %d %s", w.Code, w.Body.String())
	}
	// 重复 slug 冲突
	w = c.do(http.MethodPost, "/api/admin/content/friends", `{"slug":"alpha","name":"Dup","url":"https://dup.example.com"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate slug = %d, want 409", w.Code)
	}
	// 非法 URL 被拒绝
	w = c.do(http.MethodPost, "/api/admin/content/friends", `{"slug":"bad","name":"Bad","url":"ftp://bad"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid url = %d, want 400", w.Code)
	}
	// 路径穿越 slug 被拒绝
	w = c.do(http.MethodPost, "/api/admin/content/friends", `{"slug":"../evil","name":"Evil","url":"https://evil.example.com"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("traversal slug = %d, want 400", w.Code)
	}

	// 列表
	w = c.do(http.MethodGet, "/api/admin/content/friends", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list friends = %d %s", w.Code, w.Body.String())
	}
	var list struct {
		Items []contentItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Name != "Alpha 站点" {
		t.Fatalf("items = %+v", list.Items)
	}

	// 公开 API 立即可见（缓存已失效）
	w = c.do(http.MethodGet, "/api/friends", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Alpha 站点") {
		t.Fatalf("public friends = %d %s", w.Code, w.Body.String())
	}

	// 更新
	w = c.do(http.MethodPut, "/api/admin/content/friends/alpha", `{"name":"Alpha 改名","url":"https://alpha.example.com","description":"新简介"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update friend = %d %s", w.Code, w.Body.String())
	}
	w = c.do(http.MethodGet, "/api/admin/content/friends", "")
	if !strings.Contains(w.Body.String(), "Alpha 改名") {
		t.Fatalf("update not reflected: %s", w.Body.String())
	}

	// 删除
	w = c.do(http.MethodDelete, "/api/admin/content/friends/alpha", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete friend = %d %s", w.Code, w.Body.String())
	}
	w = c.do(http.MethodGet, "/api/admin/content/friends", "")
	if !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("items after delete = %s", w.Body.String())
	}

	// 赞助商：tier 排序
	for _, body := range []string{
		`{"slug":"z","name":"Z","url":"https://z.example.com","tier":2}`,
		`{"slug":"a","name":"A","url":"https://a.example.com","tier":1}`,
	} {
		if w := c.do(http.MethodPost, "/api/admin/content/sponsors", body); w.Code != http.StatusOK {
			t.Fatalf("create sponsor = %d %s", w.Code, w.Body.String())
		}
	}
	w = c.do(http.MethodGet, "/api/admin/content/sponsors", "")
	var sl struct {
		Items []contentItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &sl); err != nil {
		t.Fatal(err)
	}
	if len(sl.Items) != 2 || sl.Items[0].Slug != "a" || sl.Items[1].Slug != "z" {
		t.Fatalf("sponsor order = %+v", sl.Items)
	}
}

func TestAdminContentDisabledFeature(t *testing.T) {
	router, _ := newAdminTestRouter(t, "")
	c := loginAndChangePassword(t, router)

	w := c.do(http.MethodGet, "/api/admin/content/friends", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("disabled list = %d %s", w.Code, w.Body.String())
	}
	w = c.do(http.MethodPost, "/api/admin/content/friends", `{"name":"A","url":"https://a.example.com"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("create when disabled = %d, want 400", w.Code)
	}
}

func TestAdminCacheStatsAndClear(t *testing.T) {
	router, _ := newAdminTestRouter(t, "")
	c := loginAndChangePassword(t, router)

	utils.GlobalCache.Clear()
	utils.GlobalCache.Set("admin-test-key", []byte("value"), "text/plain", nil, 1_000_000_000_000)

	w := c.do(http.MethodGet, "/api/admin/cache", "")
	if w.Code != http.StatusOK {
		t.Fatalf("cache stats = %d %s", w.Code, w.Body.String())
	}
	var stats struct {
		Total int `json:"total"`
		Live  int `json:"live"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Total < 1 || stats.Live < 1 {
		t.Fatalf("cache stats = %+v", stats)
	}

	w = c.do(http.MethodDelete, "/api/admin/cache", "")
	if w.Code != http.StatusOK {
		t.Fatalf("clear cache = %d %s", w.Code, w.Body.String())
	}
	if utils.GlobalCache.Stats().Total != 0 {
		t.Fatalf("cache not cleared: %+v", utils.GlobalCache.Stats())
	}
}

func TestAdminDashboardAndStats(t *testing.T) {
	router, _ := newAdminTestRouter(t, "")
	c := loginAndChangePassword(t, router)

	w := c.do(http.MethodGet, "/api/admin/dashboard", "")
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard = %d %s", w.Code, w.Body.String())
	}
	var dash map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &dash); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"version", "uptimeSeconds", "cache", "requests", "rateLimit", "registries"} {
		if _, ok := dash[key]; !ok {
			t.Fatalf("dashboard missing %q: %s", key, w.Body.String())
		}
	}

	w = c.do(http.MethodGet, "/api/admin/stats", "")
	if w.Code != http.StatusOK {
		t.Fatalf("stats = %d %s", w.Code, w.Body.String())
	}
	var st utils.RequestStats
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Total == 0 {
		t.Fatalf("stats total should be > 0 after admin requests")
	}
	if st.ByCategory["admin"] == 0 {
		t.Fatalf("stats should classify admin requests: %+v", st.ByCategory)
	}

	w = c.do(http.MethodPost, "/api/admin/stats/reset", "")
	if w.Code != http.StatusOK {
		t.Fatalf("reset stats = %d", w.Code)
	}
	// 重置请求本身会在中间件收尾时被记录一次，因此总数最多为 1
	if got := utils.GetRequestStats().Total; got > 1 {
		t.Fatalf("stats not reset: total = %d", got)
	}
}

func TestAdminLogoutInvalidatesSession(t *testing.T) {
	router, _ := newAdminTestRouter(t, "")
	c := loginAndChangePassword(t, router)

	if w := c.do(http.MethodPost, "/api/admin/logout", ""); w.Code != http.StatusOK {
		t.Fatalf("logout = %d", w.Code)
	}
	if w := c.do(http.MethodGet, "/api/admin/me", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d, want 401", w.Code)
	}
}

func TestAdminRegistriesUpdate(t *testing.T) {
	router, _ := newAdminTestRouter(t, "")
	c := loginAndChangePassword(t, router)

	body := `{"registries":{"ghcr.io":{"upstream":"ghcr.io","authHost":"ghcr.io/token","authType":"github","enabled":true},"my.registry":{"upstream":"my.registry","authHost":"","authType":"","enabled":false}}}`
	w := c.do(http.MethodPut, "/api/admin/registries", body)
	if w.Code != http.StatusOK {
		t.Fatalf("update registries = %d %s", w.Code, w.Body.String())
	}
	regs := config.GetConfig().Registries
	if len(regs) != 2 {
		t.Fatalf("registries = %+v", regs)
	}
	if regs["my.registry"].AuthType != "anonymous" {
		t.Fatalf("empty authType should default to anonymous: %+v", regs["my.registry"])
	}
	// 上游为空被校验拒绝
	w = c.do(http.MethodPut, "/api/admin/registries", `{"registries":{"bad.io":{"upstream":"","enabled":true}}}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid registry = %d, want 400", w.Code)
	}
}
