package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"egithubapi/config"
)

// TestAdminPartialUpdateKeepsOtherFields 回归 Y10。
//
// 接口约定是「按字段覆盖」，但旧实现把 security/access 整段替换：
// 只提交 whiteList 会把 blackList 清空（安全防护失效），
// 只提交 enabled 会关掉内容功能。
func TestAdminPartialUpdateKeepsOtherFields(t *testing.T) {
	router, _ := newAdminTestRouter(t, `
[security]
whiteList = ["10.0.0.1"]
blackList = ["192.168.1.0/24"]

[access]
whiteList = ["a/b"]
blackList = ["bad/user"]
proxy = "socks5://127.0.0.1:1080"
`)
	c := loginAndChangePassword(t, router)

	// 只改 security.whiteList，blackList 必须保留
	w := c.do(http.MethodPut, "/api/admin/config", `{"security":{"whiteList":["10.0.0.9"]}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update security = %d %s", w.Code, w.Body.String())
	}

	cfg := config.GetConfig()
	if len(cfg.Security.WhiteList) != 1 || cfg.Security.WhiteList[0] != "10.0.0.9" {
		t.Fatalf("whiteList 未更新: %v", cfg.Security.WhiteList)
	}
	if len(cfg.Security.BlackList) != 1 || cfg.Security.BlackList[0] != "192.168.1.0/24" {
		t.Fatalf("blackList 被静默清空: %v", cfg.Security.BlackList)
	}

	// 只改 access.proxy，黑白名单必须保留
	w = c.do(http.MethodPut, "/api/admin/config", `{"access":{"proxy":""}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update access = %d %s", w.Code, w.Body.String())
	}
	cfg = config.GetConfig()
	if cfg.Access.Proxy != "" {
		t.Fatalf("proxy 应被清空，实际 %q", cfg.Access.Proxy)
	}
	if len(cfg.Access.WhiteList) != 1 || len(cfg.Access.BlackList) != 1 {
		t.Fatalf("access 名单被清空: white=%v black=%v", cfg.Access.WhiteList, cfg.Access.BlackList)
	}

	// 只改 friends.enabled，dataDir 必须保留
	w = c.do(http.MethodPut, "/api/admin/config", `{"friends":{"enabled":true}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update friends = %d %s", w.Code, w.Body.String())
	}
	cfg = config.GetConfig()
	if !cfg.Friends.Enabled {
		t.Fatal("friends.enabled 未生效")
	}
	if cfg.Friends.DataDir == "" {
		t.Fatal("friends.dataDir 被静默清空")
	}
}

// TestAdminCanClearDataDir 回归 G11：显式传空串应能清空 dataDir。
func TestAdminCanClearDataDir(t *testing.T) {
	router, _ := newAdminTestRouter(t, `
[friends]
enabled = false
dataDir = "data/friends"
`)
	c := loginAndChangePassword(t, router)

	w := c.do(http.MethodPut, "/api/admin/config", `{"friends":{"dataDir":""}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear dataDir = %d %s", w.Code, w.Body.String())
	}
	if got := config.GetConfig().Friends.DataDir; got != "" {
		t.Fatalf("dataDir 应被清空，实际 %q", got)
	}
}

// TestAdminConfigViewKeysStayCamelCase 确保指针改造没有改变响应结构。
func TestAdminConfigViewKeysStayCamelCase(t *testing.T) {
	router, _ := newAdminTestRouter(t, "")
	c := loginAndChangePassword(t, router)

	w := c.do(http.MethodGet, "/api/admin/config", "")
	if w.Code != http.StatusOK {
		t.Fatalf("get config = %d", w.Code)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, section := range []string{"server", "rateLimit", "security", "access", "download", "tokenCache", "nodes", "friends", "sponsors", "admin"} {
		if _, ok := got[section]; !ok {
			t.Errorf("响应缺少配置段 %q", section)
		}
	}
}
