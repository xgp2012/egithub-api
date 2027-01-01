package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// renameFile 是 os.Rename 的间接层，便于测试注入 rename 失败。
// Docker 单文件 bind mount 会让 rename 覆盖挂载点返回 EBUSY，
// 该错误难以在普通测试环境中真实构造。
var renameFile = os.Rename

// renameUnavailable 判断 rename 错误是否属于「目标不可替换」类错误
// （bind mount 的 EBUSY、跨设备的 EXDEV），这类情况应回退为原地写入。
func renameUnavailable(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, token := range []string{
		"device or resource busy",
		"invalid cross-device link",
		"cross-device",
	} {
		if strings.Contains(msg, token) {
			return true
		}
	}
	return false
}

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

	// 串行化整个「克隆 → 校验 → 写盘 → 发布」过程：
	// 并发保存时后一个会基于前一个已发布的结果，而不是同时从同一旧快照出发，
	// 避免后写覆盖先写导致部分修改丢失。
	publishMu.Lock()
	defer publishMu.Unlock()

	path := configFilePath()

	candidate := cfg.Clone()

	// 环境变量 ADMIN_PASSWORD 覆盖时，快照里的 Admin.Password 是「临时密码」。
	// 若照常落盘会给它生成哈希写入 config.toml，造成两个问题：
	//   1. 敏感环境变量被悄悄持久化到文件
	//   2. Save 不重跑 overrideFromEnv，保存后运行期密码与 env 的「覆盖」语义
	//      不一致，排障困难
	// 因此 env 覆盖期间保留磁盘上原有的 passwordHash，不把 env 值写回文件。
	envPasswordActive := strings.TrimSpace(os.Getenv("ADMIN_PASSWORD")) != ""
	if envPasswordActive {
		candidate.Admin.Password = ""
		candidate.Admin.PasswordHash = existingPasswordHash(path)
	} else if candidate.Admin.Password != "" {
		// 管理员密码只允许以 bcrypt 哈希形式落盘，避免明文写入 config.toml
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
	publishMu.Lock()
	defer publishMu.Unlock()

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

	// 临时文件优先放在同目录（保证同文件系统，rename 原子性最佳）。
	// 若该目录不可写（例如只挂载了单个 config.toml、目录只读），
	// 退化到系统临时目录——此时 rename 多半会跨设备失败，由下面的原地写入兜底。
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		tmp, err = os.CreateTemp("", "egithubapi-config-*.tmp")
		if err != nil {
			return fmt.Errorf("创建临时配置文件失败: %w", err)
		}
	}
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
	if err := renameFile(tmpName, path); err != nil {
		_ = os.Remove(tmpName)

		// 只有「目标不可替换」类错误才回退；其它错误（权限、磁盘满等）
		// 说明问题不在挂载点，应原样报出，避免掩盖真实故障。
		if !renameUnavailable(err) {
			return fmt.Errorf("替换配置文件 %s 失败: %w", path, err)
		}

		// Docker 单文件 bind mount（-v ./config.toml:/app/config.toml）无法作为
		// rename 的目标：退化为原地截断写入。已先通过校验并生成 .bak 备份，
		// 最坏情况是写入中断留下残缺文件（可由 .bak 恢复）。
		if fallbackErr := writeFileInPlace(path, content); fallbackErr != nil {
			return fmt.Errorf("配置文件 %s 是挂载点，无法原子替换（%w），原地写入也失败: %v", path, err, fallbackErr)
		}
		fmt.Printf("提示: %s 为挂载点，无法原子替换，已改为原地写入（旧文件备份为 .bak）\n", path)
		return nil
	}
	return nil
}

// writeFileInPlace 直接截断并覆写目标文件，用于 rename 不可用的场景
// （典型是 Docker 单文件 bind mount）。保留 .bak 备份由调用方完成。
func writeFileInPlace(path string, content []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// SanitizeList 去除列表条目首尾空白并丢弃空条目。
// existingPasswordHash 从磁盘上的配置文件读取已有的 passwordHash。
//
// 供「环境变量覆盖密码期间保存配置」时保留原文件凭据，
// 避免把 env 中的临时密码固化进配置文件。文件不存在或解析失败时返回空串。
func existingPasswordHash(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var probe struct {
		Admin struct {
			Password     string `toml:"password"`
			PasswordHash string `toml:"passwordHash"`
		} `toml:"admin"`
	}
	if err := toml.Unmarshal(data, &probe); err != nil {
		return ""
	}
	// 文件里若写的是明文密码，转成哈希后返回，保持「文件只存哈希」的不变量
	if probe.Admin.PasswordHash != "" {
		return probe.Admin.PasswordHash
	}
	if probe.Admin.Password != "" {
		if hash, err := HashAdminPassword(probe.Admin.Password); err == nil {
			return hash
		}
	}
	return ""
}

func SanitizeList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, item := range in {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
