package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"egithubapi/config"
)

// TestBuildConfigViewJSONUsesCamelCaseKeys 回归测试：管理后台配置视图必须输出
// 前端读取的 camelCase 键，而不是 Go 字段名。缺少 json 标签时前端会在
// undefined.trim() 处崩溃。
func TestBuildConfigViewJSONUsesCamelCaseKeys(t *testing.T) {
	// 必须提供至少一个 Registry：修复 Y5 后 registries 不再与默认值合并，
	// 空配置会得到空 map，从而看不到 upstream/authHost/authType 这三个键。
	newAdminTestRouter(t, `
[registries."ghcr.io"]
upstream = "ghcr.io"
authHost = "ghcr.io/token"
authType = "github"
enabled = true
`)

	raw, err := json.Marshal(buildConfigView(config.GetConfig()))
	if err != nil {
		t.Fatalf("marshal config view: %v", err)
	}
	body := string(raw)

	// 前端依赖的 camelCase 键（带冒号匹配避免子串误判，如 host / authHost）
	required := []string{
		"host", "port", "fileSize", "enableH2C", "enableFrontend",
		"requestLimit", "periodHours",
		"whiteList", "blackList", "proxy",
		"maxImages",
		"enabled", "defaultTTL",
		"upstream", "authHost", "authType",
		"nodes", "registries",
		"friends", "sponsors", "dataDir",
	}
	for _, key := range required {
		if !strings.Contains(body, `"`+key+`":`) {
			t.Errorf("config view JSON missing camelCase key %q:\n%s", key, body)
		}
	}

	// Go 默认的 PascalCase 键不应出现在响应中
	forbidden := []string{
		"Host", "Port", "FileSize", "EnableH2C", "EnableFrontend",
		"RequestLimit", "PeriodHours",
		"WhiteList", "BlackList", "Proxy",
		"MaxImages",
		"Enabled", "DefaultTTL",
		"Upstream", "AuthHost", "AuthType",
		"Nodes", "Registries", "Friends", "Sponsors", "DataDir",
	}
	for _, key := range forbidden {
		if strings.Contains(body, `"`+key+`":`) {
			t.Errorf("config view JSON leaked PascalCase key %q:\n%s", key, body)
		}
	}
}

// TestAdminConfigJSONRedactsPasswords 保护 AdminConfig 的密码字段不被 JSON 序列化输出。
func TestAdminConfigJSONRedactsPasswords(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Admin.Password = "plain-secret-password"
	cfg.Admin.PasswordHash = "hashed-secret-password"

	raw, err := json.Marshal(cfg.Admin)
	if err != nil {
		t.Fatalf("marshal admin config: %v", err)
	}
	body := string(raw)
	for _, secret := range []string{"plain-secret-password", "hashed-secret-password"} {
		if strings.Contains(body, secret) {
			t.Errorf("admin config JSON leaked secret %q: %s", secret, body)
		}
	}
	for _, key := range []string{"password", "passwordHash"} {
		if strings.Contains(body, `"`+key+`":`) {
			t.Errorf("admin config JSON should not contain %q: %s", key, body)
		}
	}
	for _, key := range []string{"enabled", "username", "sessionHours", "rememberDays"} {
		if !strings.Contains(body, `"`+key+`":`) {
			t.Errorf("admin config JSON missing camelCase key %q: %s", key, body)
		}
	}
}
