package config

import (
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	// DefaultAdminUsername 默认管理员用户名
	DefaultAdminUsername = "admin"
	// DefaultAdminPassword 默认管理员密码；首次登录后必须修改
	DefaultAdminPassword = "admin"
	// DefaultAdminPasswordHash 默认密码的 bcrypt 哈希（cost 10），用于识别未改密的配置
	DefaultAdminPasswordHash = "$2a$10$zNwh/8oO5SmM7vIYuyLZ3.9OCBEO8h5qwemTJgghuvpLAIRoQWF4G"
)

// HashAdminPassword 生成管理员密码的 bcrypt 哈希
func HashAdminPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

// VerifyAdminPassword 校验密码是否与明文或 bcrypt 哈希匹配
func (a AdminConfig) VerifyAdminPassword(password string) bool {
	if a.PasswordHash != "" {
		return bcrypt.CompareHashAndPassword([]byte(a.PasswordHash), []byte(password)) == nil
	}
	if a.Password == "" {
		return false
	}
	return subtleCompare(a.Password, password)
}

// subtleCompare 常量时间字符串比较，避免密码比较的时序侧信道
func subtleCompare(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

// DefaultConfig 返回内置默认配置，是所有配置项默认值的唯一来源。
func DefaultConfig() *AppConfig {
	return &AppConfig{
		Server: ServerConfig{
			Host:           "0.0.0.0",
			Port:           5000,
			FileSize:       2 * 1024 * 1024 * 1024,
			EnableH2C:      false,
			EnableFrontend: true,
		},
		RateLimit: RateLimitConfig{
			RequestLimit: 500,
			PeriodHours:  3.0,
		},
		Security: SecurityConfig{
			WhiteList: []string{},
			BlackList: []string{},
		},
		Access: AccessConfig{
			WhiteList: []string{},
			BlackList: []string{},
			Proxy:     "",
		},
		Download: DownloadConfig{
			MaxImages: 10,
		},
		Registries: map[string]RegistryMapping{
			"ghcr.io": {
				Upstream: "ghcr.io",
				AuthHost: "ghcr.io/token",
				AuthType: "github",
				Enabled:  true,
			},
			"gcr.io": {
				Upstream: "gcr.io",
				AuthHost: "gcr.io/v2/token",
				AuthType: "google",
				Enabled:  true,
			},
			"quay.io": {
				Upstream: "quay.io",
				AuthHost: "quay.io/v2/auth",
				AuthType: "quay",
				Enabled:  true,
			},
			"registry.k8s.io": {
				Upstream: "registry.k8s.io",
				AuthHost: "registry.k8s.io",
				AuthType: "anonymous",
				Enabled:  true,
			},
		},
		TokenCache: TokenCacheConfig{
			Enabled:    true,
			DefaultTTL: Duration(20 * time.Minute),
		},
		Nodes: []NodeConfig{},
		Friends: ContentFeedConfig{
			Enabled: false,
			DataDir: "data/friends",
		},
		Sponsors: ContentFeedConfig{
			Enabled: false,
			DataDir: "data/sponsors",
		},
		Admin: AdminConfig{
			Enabled:      true,
			Username:     DefaultAdminUsername,
			PasswordHash: DefaultAdminPasswordHash,
			SessionHours: 24,
			RememberDays: 7,
		},
	}
}
