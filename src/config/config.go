package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

/*
本包提供进程级配置：config.toml → 环境变量覆盖 → 校验 → 不可变快照。

加载管线（LoadConfig 唯一入口）：
  1. DefaultConfig()          内置默认值
  2. decodeTOML               按 CONFIG_PATH（缺省 ./config.toml）解码，未知字段告警
  3. overrideFromEnv          环境变量覆盖，非法值告警并忽略
  4. validate                 启动期校验，致命错误聚合返回
  5. freeze + atomic.Store    切片/map 克隆为只读快照后发布

并发约定：GetConfig() 返回的快照在两次 LoadConfig() 之间不可变，
调用方只读使用，禁止修改返回值。
*/

var configSnapshot atomic.Pointer[AppConfig]

// configAppliedHooks 配置快照发布后的运行期钩子（如重初始化限流器、HTTP 客户端）。
// 仅在启动阶段注册，之后只读遍历，无需加锁。
var configAppliedHooks []func(*AppConfig)

// publishMu 串行化 Save / Reload / LoadConfig 的「加载 → 校验 → 发布 → 钩子」全过程。
//
// 没有它时两个并发保存会各自从同一个 GetConfig().Clone() 出发再各自 publish，
// 后写覆盖先写（丢失更新）；钩子也可能交叉执行，把组件重建到旧配置上。
var publishMu sync.Mutex

// OnConfigApplied 注册配置快照发布后的回调；回调在 LoadConfig / Save / Reload 成功后触发。
func OnConfigApplied(fn func(*AppConfig)) {
	publishMu.Lock()
	defer publishMu.Unlock()
	configAppliedHooks = append(configAppliedHooks, fn)
}

// publish 发布不可变快照并通知运行期钩子。
//
// 调用方必须已持有 publishMu（LoadConfig/Save/Reload 统一在锁内调用）。
// 顺序说明：先把钩子跑完再 Store 快照能消除「新快照 + 旧组件」的窗口，
// 但钩子内部会 GetConfig() 读取「即将生效」的配置——因此这里改成
// 先 Store 再跑钩子，同时让钩子从传入的 cfg 参数取值，避免读到旧快照。
// 组件重建完成前，请求可能短暂看到新快照配旧组件（例如新限流参数配旧限流器），
// 该窗口与旧实现一致但已被串行化，不会出现交叉覆盖。
func publish(cfg *AppConfig) {
	configSnapshot.Store(cfg)
	for _, fn := range configAppliedHooks {
		fn(cfg)
	}
}

func init() {
	// 未调用 LoadConfig 前提供合法默认快照，保证 GetConfig 永不返回 nil
	configSnapshot.Store(DefaultConfig())
}

// GetConfig 返回当前配置快照（只读，禁止修改返回值及其内部切片/map）。
func GetConfig() *AppConfig {
	return configSnapshot.Load()
}

// LoadConfig 加载配置并发布快照。
// 配置文件缺失时使用默认配置；解析或校验失败返回 error，由调用方决定是否终止启动。
func LoadConfig() error {
	publishMu.Lock()
	defer publishMu.Unlock()

	cfg, warnings, err := loadFromPath(configFilePath())
	printWarnings(warnings)
	if err != nil {
		return err
	}
	publish(cfg)
	return nil
}

// loadFromPath 走完整加载管线：默认值 → TOML → 环境变量 → 内容目录解析 → 校验 → 冻结。
func loadFromPath(path string) (*AppConfig, []string, error) {
	cfg := DefaultConfig()
	var warnings []string

	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		w, decodeErr := decodeTOML(cfg, data)
		warnings = append(warnings, w...)
		if decodeErr != nil {
			return nil, warnings, fmt.Errorf("解析配置文件 %s 失败: %w", path, decodeErr)
		}
	case os.IsNotExist(err):
		warnings = append(warnings, fmt.Sprintf("未找到配置文件 %s，使用默认配置", path))
	default:
		return nil, warnings, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}

	warnings = append(warnings, overrideFromEnv(cfg)...)

	// 内容目录（友链/赞助商）相对路径统一基于配置文件所在目录解析：
	// deb/rpm 部署 → /etc/egithubapi/data/...；Docker → /app/data/...；本地开发 → src/data/...
	// 必须在 validate 之前完成，保证快照中存储的是最终绝对路径
	resolveContentDirs(cfg, filepath.Dir(path))

	w, err := validate(cfg)
	warnings = append(warnings, w...)
	if err != nil {
		return nil, warnings, err
	}
	if cfg.Admin.Enabled && cfg.Admin.MustChangePassword() {
		warnings = append(warnings, "管理后台正在使用默认密码 admin/admin，首次登录后必须修改密码")
	}

	freeze(cfg)
	return cfg, warnings, nil
}

func printWarnings(warnings []string) {
	for _, w := range warnings {
		fmt.Printf("配置警告: %s\n", w)
	}
}

func configFilePath() string {
	if path := strings.TrimSpace(os.Getenv("CONFIG_PATH")); path != "" {
		return path
	}
	return "config.toml"
}

// ConfigPath 返回当前生效的配置文件路径（CONFIG_PATH 或 ./config.toml）。
func ConfigPath() string {
	return configFilePath()
}

// resolveContentDirs 将 friends/sponsors 的 dataDir 中的相对路径
// 转换为基于 configDir 的绝对路径；绝对路径与空值原样保留。
func resolveContentDirs(cfg *AppConfig, configDir string) {
	resolve := func(dir *string) {
		val := strings.TrimSpace(*dir)
		if val == "" || filepath.IsAbs(val) {
			*dir = val
			return
		}
		*dir = filepath.Clean(filepath.Join(configDir, val))
	}
	resolve(&cfg.Friends.DataDir)
	resolve(&cfg.Sponsors.DataDir)
}

// freeze 克隆全部可变字段，使快照与解码过程中的临时状态完全隔离
func freeze(cfg *AppConfig) {
	cfg.Security.WhiteList = append([]string(nil), cfg.Security.WhiteList...)
	cfg.Security.BlackList = append([]string(nil), cfg.Security.BlackList...)
	cfg.Access.WhiteList = append([]string(nil), cfg.Access.WhiteList...)
	cfg.Access.BlackList = append([]string(nil), cfg.Access.BlackList...)
	registries := make(map[string]RegistryMapping, len(cfg.Registries))
	for domain, mapping := range cfg.Registries {
		registries[domain] = mapping
	}
	cfg.Registries = registries
	cfg.Nodes = append([]NodeConfig(nil), cfg.Nodes...)
	cfg.Security.WhiteList = nonNilStrings(cfg.Security.WhiteList)
	cfg.Security.BlackList = nonNilStrings(cfg.Security.BlackList)
	cfg.Access.WhiteList = nonNilStrings(cfg.Access.WhiteList)
	cfg.Access.BlackList = nonNilStrings(cfg.Access.BlackList)
	if cfg.Nodes == nil {
		cfg.Nodes = []NodeConfig{}
	}
}

// nonNilStrings 保证切片非 nil，便于 JSON 输出为 [] 而不是 null。
func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
