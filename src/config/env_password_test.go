package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSaveDoesNotPersistEnvPassword 回归 Y13。
//
// 环境变量 ADMIN_PASSWORD 覆盖期间，快照里的 Admin.Password 是临时密码。
// 若保存配置时照常哈希落盘，敏感环境变量会被悄悄写进 config.toml，
// 且会让「env 覆盖」的语义在保存后变得不一致。
func TestSaveDoesNotPersistEnvPassword(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	// 文件里已有原始哈希
	originalHash, err := HashAdminPassword("file-password")
	if err != nil {
		t.Fatal(err)
	}
	initial := "[admin]\nenabled = true\nusername = \"admin\"\npasswordHash = \"" + originalHash + "\"\n"
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CONFIG_PATH", path)
	t.Setenv("ADMIN_PASSWORD", "env-password")
	if err := LoadConfig(); err != nil {
		t.Fatal(err)
	}

	// 快照里应是 env 的明文
	cfg := GetConfig()
	if cfg.Admin.Password != "env-password" {
		t.Fatalf("快照 Admin.Password = %q, 期望 env-password", cfg.Admin.Password)
	}

	// 保存一次无关修改
	next := cfg.Clone()
	next.Download.MaxImages = 42
	if _, err := Save(next); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// 文件里的 passwordHash 必须仍是原始值，不能被 env 密码的哈希替换
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)

	if strings.Contains(content, "env-password") {
		t.Fatal("配置文件泄露了环境变量明码密码")
	}
	if !strings.Contains(content, originalHash) {
		t.Fatalf("原有 passwordHash 被覆盖。期望 %s\n实际:\n%s", originalHash, content)
	}
	envHash, _ := HashAdminPassword("env-password")
	if strings.Contains(content, envHash) {
		t.Fatal("环境变量密码被哈希后写入了配置文件")
	}

	// 无关修改仍应生效
	if !strings.Contains(content, "maxImages = 42") {
		t.Fatalf("maxImages 未保存:\n%s", content)
	}
}

// TestSaveHashesPlaintextPasswordWhenNoEnv 未启用 env 覆盖时，
// 明文密码应被哈希写入（并清除明文）。
func TestSaveHashesPlaintextPasswordWhenNoEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[admin]\nenabled = true\nusername = \"admin\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", path)
	t.Setenv("ADMIN_PASSWORD", "") // 确保未覆盖

	if err := LoadConfig(); err != nil {
		t.Fatal(err)
	}

	next := GetConfig().Clone()
	next.Admin.Password = "brand-new-pass"
	next.Admin.PasswordHash = ""
	if _, err := Save(next); err != nil {
		t.Fatalf("Save: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)

	if strings.Contains(content, "brand-new-pass") {
		t.Fatal("明文密码被写入配置文件")
	}
	if !strings.Contains(content, "passwordHash") {
		t.Fatalf("应写入 passwordHash:\n%s", content)
	}

	// 新密码应能通过校验
	if !GetConfig().Admin.VerifyAdminPassword("brand-new-pass") {
		t.Fatal("保存后新密码未生效")
	}
}
