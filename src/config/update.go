package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Clone 返回配置的深拷贝，供管理接口在副本上修改后再提交保存。
func (c *AppConfig) Clone() *AppConfig {
	if c == nil {
		return nil
	}
	out := *c
	out.Security.WhiteList = append([]string{}, c.Security.WhiteList...)
	out.Security.BlackList = append([]string{}, c.Security.BlackList...)
	out.Access.WhiteList = append([]string{}, c.Access.WhiteList...)
	out.Access.BlackList = append([]string{}, c.Access.BlackList...)
	out.Nodes = append([]NodeConfig{}, c.Nodes...)
	out.Registries = make(map[string]RegistryMapping, len(c.Registries))
	for domain, mapping := range c.Registries {
		out.Registries[domain] = mapping
	}
	return &out
}

// Redacted 返回脱敏副本：移除管理员明文密码与 bcrypt 哈希，用于配置导出。
func (c *AppConfig) Redacted() *AppConfig {
	out := c.Clone()
	if out == nil {
		return nil
	}
	out.Admin.Password = ""
	out.Admin.PasswordHash = ""
	return out
}

// MarshalTOML 将配置编码为 TOML 文本（带缩进与换行）。
func MarshalTOML(cfg *AppConfig) ([]byte, error) {
	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	enc.SetIndentTables(true)
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportTOML 导出当前配置为 TOML 文本；管理员凭据始终脱敏，避免哈希泄露。
func ExportTOML() ([]byte, error) {
	cfg := GetConfig().Redacted()
	// 导出文件不包含管理员密码；清空后 omitempty 会省略字段
	cfg.Admin.Password = ""
	cfg.Admin.PasswordHash = ""
	// 敏感代理凭据同样脱敏
	if cfg.Access.Proxy != "" {
		cfg.Access.Proxy = ""
	}
	data, err := MarshalTOML(cfg)
	if err != nil {
		return nil, err
	}
	header := "# EGithubAPI 配置导出（管理员凭据已脱敏，恢复后需重新设置 admin 密码）\n"
	return append([]byte(header), data...), nil
}

// Save 校验并原子写回配置文件，随后立即发布运行时快照（热生效）。
//
// 写入流程：克隆 → 校验 → 备份旧文件为 <path>.bak → 写临时文件 → 原子重命名。
// 写盘失败时不会替换运行时快照，返回 error。
func Save(cfg *AppConfig) ([]string, error) {
	if cfg == nil {
		return nil, fmt.Errorf("配置不能为空")
	}
	path := configFilePath()

	candidate := cfg.Clone()
	// 管理员密码只允许以 bcrypt 哈希形式落盘，避免明文写入 config.toml
	if candidate.Admin.Password != "" {
		if candidate.Admin.PasswordHash == "" {
			hash, err := HashAdminPassword(candidate.Admin.Password)
			if err != nil {
				return nil, fmt.Errorf("生成密码哈希失败: %w", err)
			}
			candidate.Admin.PasswordHash = hash
		}
		candidate.Admin.Password = ""
	}

	// 校验前先规范化内容目录为绝对路径（与 LoadConfig 一致）
	resolveContentDirs(candidate, filepath.Dir(path))
	warnings, err := validate(candidate)
	if err != nil {
		return warnings, err
	}
	freeze(candidate)

	data, err := MarshalTOML(candidate)
	if err != nil {
		return warnings, fmt.Errorf("编码配置失败: %w", err)
	}
	content := append([]byte("# EGithubAPI 配置文件（由管理后台保存，原文件注释已丢失；旧文件已备份为同目录下的 .bak 文件）\n"), data...)

	if err := writeFileAtomic(path, content); err != nil {
		return warnings, err
	}

	publish(candidate)
	return warnings, nil
}

// Reload 从磁盘重新读取配置文件并发布快照（环境变量覆盖仍然生效）。
func Reload() ([]string, error) {
	cfg, warnings, err := loadFromPath(configFilePath())
	if err != nil {
		return warnings, err
	}
	publish(cfg)
	return warnings, nil
}

// writeFileAtomic 备份旧文件后原子写入新内容。
func writeFileAtomic(path string, content []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}

	// 备份旧文件（存在时），备份失败不阻断保存但给出提示
	if old, err := os.ReadFile(path); err == nil {
		backup := path + ".bak"
		if werr := os.WriteFile(backup, old, 0o600); werr != nil {
			fmt.Printf("警告: 备份配置文件到 %s 失败: %v\n", backup, werr)
		}
	}

	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时配置文件失败: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	if _, err := tmp.Write(content); err != nil {
		cleanup()
		return fmt.Errorf("写入临时配置文件失败: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		// Windows 上 Chmod 语义有限，忽略失败
		_ = err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("刷新临时配置文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("关闭临时配置文件失败: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("替换配置文件 %s 失败: %w", path, err)
	}
	return nil
}

// SanitizeList 去除列表条目首尾空白并丢弃空条目。
func SanitizeList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, item := range in {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
