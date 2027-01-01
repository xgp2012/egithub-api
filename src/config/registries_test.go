package config

import (
	"strings"
	"testing"
)

// TestRegistriesNotMergedWithDefaults 回归 Y5。
//
// decodeTOML 原本把文件解码进预置了 4 个默认 Registry 的 DefaultConfig()，
// go-toml 对 map 是「合并」而非「替换」，导致：
//   - 配置文件只写 ghcr.io 时，gcr.io/quay.io/registry.k8s.io 仍然存在
//   - 管理员在后台删除默认项后，重载/重启时它们又复活，代理范围被意外扩大
func TestRegistriesNotMergedWithDefaults(t *testing.T) {
	content := `
[registries."ghcr.io"]
upstream = "ghcr.io"
authHost = "ghcr.io/token"
authType = "github"
enabled = true
`
	cfg := loadFromString(t, content)

	if got := len(cfg.Registries); got != 1 {
		names := make([]string, 0, got)
		for k := range cfg.Registries {
			names = append(names, k)
		}
		t.Fatalf("配置文件只声明 ghcr.io，实际得到 %d 个 Registry: %v（默认值不应合并）", got, names)
	}
	if _, ok := cfg.Registries["ghcr.io"]; !ok {
		t.Fatal("缺少配置文件中声明的 ghcr.io")
	}
	for _, removed := range []string{"gcr.io", "quay.io", "registry.k8s.io"} {
		if _, ok := cfg.Registries[removed]; ok {
			t.Fatalf("默认 Registry %q 不应出现（文件未声明）", removed)
		}
	}
}

// TestRegistriesEmptySectionClearsAll 显式空 map 应得到空集合，而不是默认 4 项。
func TestRegistriesEmptySectionClearsAll(t *testing.T) {
	// 仅有 [registries] 表头、无任何子项
	cfg := loadFromString(t, "[registries]\n")
	if got := len(cfg.Registries); got != 0 {
		names := make([]string, 0, got)
		for k := range cfg.Registries {
			names = append(names, k)
		}
		t.Fatalf("空 [registries] 应得到 0 项，实际 %d: %v", got, names)
	}
	if cfg.Registries == nil {
		t.Fatal("Registries 不应为 nil（避免后续 nil map 处理）")
	}
}

// TestRegistriesPartialFieldsRejected 只写部分字段时不再继承默认项的其它字段，
// 因此缺少 upstream 的配置会被校验拒绝（而不是静默沿用默认 upstream）。
//
// 这是修复后的预期行为：与其带着管理员并不知情的默认 upstream 运行，
// 不如在启动期明确报错。
func TestRegistriesPartialFieldsRejected(t *testing.T) {
	content := `
[registries."ghcr.io"]
enabled = false
`
	path := writeConfigFile(t, content)
	t.Setenv("CONFIG_PATH", path)
	err := LoadConfig()
	if err == nil {
		t.Fatal("缺少 upstream 的 registry 配置应被校验拒绝")
	}
	if !strings.Contains(err.Error(), "upstream") {
		t.Fatalf("错误信息应指出 upstream 缺失，实际: %v", err)
	}
}

// TestRegistriesDisabledEntryKeepsFileValues 完整声明时可正常关闭某个 Registry。
func TestRegistriesDisabledEntryKeepsFileValues(t *testing.T) {
	content := `
[registries."ghcr.io"]
upstream = "ghcr.io"
authHost = "ghcr.io/token"
authType = "github"
enabled = false
`
	cfg := loadFromString(t, content)
	m, ok := cfg.Registries["ghcr.io"]
	if !ok {
		t.Fatal("缺少 ghcr.io")
	}
	if m.Enabled {
		t.Fatal("enabled 应为 false")
	}
	if m.Upstream != "ghcr.io" || m.AuthHost != "ghcr.io/token" {
		t.Fatalf("字段应保留文件值: %+v", m)
	}
}

// TestRegistriesMissingFileUsesDefaults 配置文件缺失时仍应使用内置默认（保证开箱可用）。
func TestRegistriesMissingFileUsesDefaults(t *testing.T) {
	def := DefaultConfig()
	if len(def.Registries) != 4 {
		t.Fatalf("DefaultConfig 应内置 4 个 Registry，实际 %d", len(def.Registries))
	}
	for _, want := range []string{"ghcr.io", "gcr.io", "quay.io", "registry.k8s.io"} {
		if _, ok := def.Registries[want]; !ok {
			t.Fatalf("DefaultConfig 缺少 %q", want)
		}
	}
}

// TestRegistriesRoundTrip 保存后再加载，Registry 集合应保持一致（不增不减）。
func TestRegistriesRoundTrip(t *testing.T) {
	content := `
[registries."my.registry"]
upstream = "my.registry"
authHost = "my.registry/token"
authType = "anonymous"
enabled = true
`
	cfg := loadFromString(t, content)
	if len(cfg.Registries) != 1 {
		t.Fatalf("加载后应有 1 项，实际 %d", len(cfg.Registries))
	}

	data, err := MarshalTOML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "my.registry") {
		t.Fatalf("序列化结果缺少 my.registry:\n%s", data)
	}

	// 重新加载序列化结果，项数必须仍是 1
	reloaded := loadFromString(t, string(data))
	if len(reloaded.Registries) != 1 {
		t.Fatalf("重新加载后应有 1 项，实际 %d", len(reloaded.Registries))
	}
}
