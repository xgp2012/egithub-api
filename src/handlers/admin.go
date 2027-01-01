package handlers

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pelletier/go-toml/v2"
	"egithubapi/config"
	"egithubapi/utils"
)

// adminServerStart 记录进程启动时间（由 main 注入，用于仪表盘运行时长）。
var adminServerStart = time.Now()

// SetAdminServerStart 注入服务启动时间。
func SetAdminServerStart(t time.Time) {
	adminServerStart = t
}

// adminVersion 由 main 注入版本号。
var adminVersion = "dev"

// SetAdminVersion 注入版本号。
func SetAdminVersion(v string) {
	adminVersion = v
}

// RegisterAdminRoutes 注册管理后台 API 与页面路由。
func RegisterAdminRoutes(r *gin.Engine) {
	// 公开端点：登录状态探测不需要认证，但会返回 enabled 标志
	r.GET("/api/admin/session", func(c *gin.Context) {
		cfg := config.GetConfig()
		c.Header("Cache-Control", "no-store")
		if !cfg.Admin.Enabled {
			c.JSON(http.StatusOK, gin.H{"enabled": false, "authenticated": false})
			return
		}
		authed := false
		mustChange := false
		if sid, err := c.Cookie(adminSessionCookie); err == nil && sid != "" {
			if sess := DefaultSessionStore.Get(sid); sess != nil && strings.EqualFold(sess.Username, cfg.Admin.Username) {
				authed = true
				mustChange = cfg.Admin.MustChangePassword()
			}
		}
		c.JSON(http.StatusOK, gin.H{
			"enabled":            true,
			"authenticated":      authed,
			"mustChangePassword": mustChange,
		})
	})

	r.POST("/api/admin/login", AdminLogin)
	r.POST("/api/admin/logout", AdminLogout)

	api := r.Group("/api/admin", adminAuthRequired())
	{
		api.GET("/me", AdminMe)
		api.POST("/password", AdminChangePassword)

		api.GET("/dashboard", adminDashboard)
		api.GET("/stats", adminStats)
		api.POST("/stats/reset", adminResetStats)

		api.GET("/config", adminGetConfig)
		api.PUT("/config", adminUpdateConfig)
		api.POST("/reload", adminReloadConfig)
		api.GET("/export", adminExportConfig)

		api.GET("/registries", adminListRegistries)
		api.PUT("/registries", adminUpdateRegistries)

		api.GET("/content/:kind", adminListContent)
		api.POST("/content/:kind", adminCreateContent)
		api.PUT("/content/:kind/:slug", adminUpdateContent)
		api.DELETE("/content/:kind/:slug", adminDeleteContent)

		api.GET("/cache", adminCacheStats)
		api.DELETE("/cache", adminClearCache)
	}
}

// ---------- 仪表盘 ----------

func adminDashboard(c *gin.Context) {
	cfg := config.GetConfig()
	cacheStats := utils.GlobalCache.Stats()
	reqStats := utils.GetRequestStats()

	uptime := time.Since(adminServerStart)
	if uptime < 0 {
		uptime = 0
	}

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"version":        adminVersion,
		"uptimeSeconds":  int64(uptime.Seconds()),
		"uptimeHuman":    formatDuration(uptime),
		"startedAt":      adminServerStart,
		"now":            time.Now(),
		"configPath":     config.ConfigPath(),
		"adminEnabled":   cfg.Admin.Enabled,
		"mustChange":     cfg.Admin.MustChangePassword(),
		"activeSessions": DefaultSessionStore.Count(),
		"cache": gin.H{
			"enabled": cfg.TokenCache.Enabled,
			"ttl":     time.Duration(cfg.TokenCache.DefaultTTL).String(),
			"total":   cacheStats.Total,
			"live":    cacheStats.Live,
			"expired": cacheStats.Expired,
		},
		"requests":    reqStats,
		"rateLimit":   cfg.RateLimit,
		"registries":  len(cfg.Registries),
		"nodes":       len(cfg.Nodes),
		"friendsOn":   cfg.Friends.Enabled,
		"sponsorsOn":  cfg.Sponsors.Enabled,
		"proxyConfig": cfg.Access.Proxy != "",
	})
}

// formatDuration 将时长格式化为人类可读文本（与 main 包中的实现保持一致）。
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d秒", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d分钟%d秒", int(d.Minutes()), int(d.Seconds())%60)
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d小时%d分钟", int(d.Hours()), int(d.Minutes())%60)
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	return fmt.Sprintf("%d天%d小时", days, hours)
}

func adminStats(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, utils.GetRequestStats())
}

func adminResetStats(c *gin.Context) {
	utils.ResetRequestStats()
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---------- 配置 ----------

// configView 是返回给管理后台的配置视图（不含任何密码/哈希）。
type configView struct {
	Server     config.ServerConfig               `json:"server"`
	RateLimit  config.RateLimitConfig            `json:"rateLimit"`
	Security   config.SecurityConfig             `json:"security"`
	Access     config.AccessConfig               `json:"access"`
	Download   config.DownloadConfig             `json:"download"`
	Registries map[string]config.RegistryMapping `json:"registries"`
	TokenCache tokenCacheView                    `json:"tokenCache"`
	Nodes      []config.NodeConfig               `json:"nodes"`
	Friends    config.ContentFeedConfig          `json:"friends"`
	Sponsors   config.ContentFeedConfig          `json:"sponsors"`
	Admin      adminView                         `json:"admin"`
}

type tokenCacheView struct {
	Enabled    bool   `json:"enabled"`
	DefaultTTL string `json:"defaultTTL"`
}

type adminView struct {
	Enabled          bool   `json:"enabled"`
	Username         string `json:"username"`
	SessionHours     int    `json:"sessionHours"`
	RememberDays     int    `json:"rememberDays"`
	MustChange       bool   `json:"mustChangePassword"`
	HasPassword      bool   `json:"hasPassword"`
	EnvPassword      bool   `json:"envPasswordOverride"`
	DataDirFriends   string `json:"friendsDataDir"`
	DataDirSponsors  string `json:"sponsorsDataDir"`
	PasswordHashHint string `json:"passwordHint"`
}

func buildConfigView(cfg *config.AppConfig) configView {
	view := configView{
		Server:     cfg.Server,
		RateLimit:  cfg.RateLimit,
		Security:   cfg.Security,
		Access:     cfg.Access,
		Download:   cfg.Download,
		Registries: cfg.Registries,
		TokenCache: tokenCacheView{
			Enabled:    cfg.TokenCache.Enabled,
			DefaultTTL: time.Duration(cfg.TokenCache.DefaultTTL).String(),
		},
		Nodes:   cfg.Nodes,
		Friends: cfg.Friends,
		Sponsors: cfg.Sponsors,
		Admin: adminView{
			Enabled:          cfg.Admin.Enabled,
			Username:         cfg.Admin.Username,
			SessionHours:     cfg.Admin.SessionHours,
			RememberDays:     cfg.Admin.RememberDays,
			MustChange:       cfg.Admin.MustChangePassword(),
			HasPassword:      cfg.Admin.Password != "" || cfg.Admin.PasswordHash != "",
			EnvPassword:      strings.TrimSpace(os.Getenv("ADMIN_PASSWORD")) != "",
			DataDirFriends:   cfg.Friends.DataDir,
			DataDirSponsors:  cfg.Sponsors.DataDir,
			PasswordHashHint: "已设置（不显示）",
		},
	}
	// 保证切片非 nil 以便前端渲染
	if view.Security.WhiteList == nil {
		view.Security.WhiteList = []string{}
	}
	if view.Security.BlackList == nil {
		view.Security.BlackList = []string{}
	}
	if view.Access.WhiteList == nil {
		view.Access.WhiteList = []string{}
	}
	if view.Access.BlackList == nil {
		view.Access.BlackList = []string{}
	}
	if view.Nodes == nil {
		view.Nodes = []config.NodeConfig{}
	}
	if view.Registries == nil {
		view.Registries = map[string]config.RegistryMapping{}
	}
	return view
}

func adminGetConfig(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, buildConfigView(config.GetConfig()))
}

// configUpdateRequest 管理后台提交的可编辑配置字段（全部可选，按字段覆盖）。
//
// 约定：非指针字段表示「整体替换该段」，指针字段表示「仅在该字段出现时覆盖」。
// 列表与代理这类安全相关项必须用指针，否则只提交 whiteList 会把 blackList
// 静默清空（安全防护失效），只提交 enabled 会关掉功能。
type configUpdateRequest struct {
	Server     *serverUpdate               `json:"server"`
	RateLimit  *config.RateLimitConfig     `json:"rateLimit"`
	Security   *securityUpdate             `json:"security"`
	Access     *accessUpdate               `json:"access"`
	Download   *config.DownloadConfig      `json:"download"`
	TokenCache *tokenCacheUpdate           `json:"tokenCache"`
	Nodes      *[]config.NodeConfig        `json:"nodes"`
	Friends    *contentFeedUpdate          `json:"friends"`
	Sponsors   *contentFeedUpdate          `json:"sponsors"`
	Admin      *adminUpdate                `json:"admin"`
}

// securityUpdate IP 层黑白名单，nil 表示本次不修改该字段。
type securityUpdate struct {
	WhiteList *[]string `json:"whiteList"`
	BlackList *[]string `json:"blackList"`
}

// accessUpdate 仓库层黑白名单与出站代理，nil 表示本次不修改该字段。
type accessUpdate struct {
	WhiteList *[]string `json:"whiteList"`
	BlackList *[]string `json:"blackList"`
	Proxy     *string   `json:"proxy"`
}

// contentFeedUpdate 内容功能开关，nil 表示本次不修改该字段。
type contentFeedUpdate struct {
	Enabled *bool   `json:"enabled"`
	DataDir *string `json:"dataDir"`
}

type serverUpdate struct {
	FileSize       *string `json:"fileSize"`
	EnableH2C      *bool   `json:"enableH2C"`
	EnableFrontend *bool   `json:"enableFrontend"`
	Host           *string `json:"host"`
	Port           *int    `json:"port"`
}

type tokenCacheUpdate struct {
	Enabled    *bool   `json:"enabled"`
	DefaultTTL *string `json:"defaultTTL"`
}

type adminUpdate struct {
	Enabled      *bool   `json:"enabled"`
	Username     *string `json:"username"`
	SessionHours *int    `json:"sessionHours"`
	RememberDays *int    `json:"rememberDays"`
}

func adminUpdateConfig(c *gin.Context) {
	var req configUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	next := config.GetConfig().Clone()

	if req.Server != nil {
		if req.Server.Host != nil {
			next.Server.Host = strings.TrimSpace(*req.Server.Host)
		}
		if req.Server.Port != nil {
			next.Server.Port = *req.Server.Port
		}
		if req.Server.FileSize != nil {
			var size config.ByteSize
			if err := size.UnmarshalText([]byte(strings.TrimSpace(*req.Server.FileSize))); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "server.fileSize 非法: " + err.Error()})
				return
			}
			next.Server.FileSize = size
		}
		if req.Server.EnableH2C != nil {
			next.Server.EnableH2C = *req.Server.EnableH2C
		}
		if req.Server.EnableFrontend != nil {
			next.Server.EnableFrontend = *req.Server.EnableFrontend
		}
	}

	if req.RateLimit != nil {
		next.RateLimit = *req.RateLimit
	}
	if req.Security != nil {
		// 只在字段出现时覆盖，避免「只提交 whiteList 就把 blackList 清空」
		if req.Security.WhiteList != nil {
			next.Security.WhiteList = config.SanitizeList(*req.Security.WhiteList)
		}
		if req.Security.BlackList != nil {
			next.Security.BlackList = config.SanitizeList(*req.Security.BlackList)
		}
	}
	if req.Access != nil {
		if req.Access.WhiteList != nil {
			next.Access.WhiteList = config.SanitizeList(*req.Access.WhiteList)
		}
		if req.Access.BlackList != nil {
			next.Access.BlackList = config.SanitizeList(*req.Access.BlackList)
		}
		if req.Access.Proxy != nil {
			// 显式传空串表示清除代理
			next.Access.Proxy = strings.TrimSpace(*req.Access.Proxy)
		}
	}
	if req.Download != nil {
		next.Download = *req.Download
	}
	if req.TokenCache != nil {
		if req.TokenCache.Enabled != nil {
			next.TokenCache.Enabled = *req.TokenCache.Enabled
		}
		if req.TokenCache.DefaultTTL != nil {
			var d config.Duration
			if err := d.UnmarshalText([]byte(strings.TrimSpace(*req.TokenCache.DefaultTTL))); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "tokenCache.defaultTTL 非法: " + err.Error()})
				return
			}
			next.TokenCache.DefaultTTL = d
		}
	}
	if req.Nodes != nil {
		nodes := make([]config.NodeConfig, 0, len(*req.Nodes))
		for _, n := range *req.Nodes {
			nodes = append(nodes, config.NodeConfig{
				Name: strings.TrimSpace(n.Name),
				URL:  strings.TrimSpace(n.URL),
			})
		}
		next.Nodes = nodes
	}
	if req.Friends != nil {
		if req.Friends.Enabled != nil {
			next.Friends.Enabled = *req.Friends.Enabled
		}
		// 允许显式传空串清空 dataDir（旧实现会忽略空值，无法清除错误配置）
		if req.Friends.DataDir != nil {
			next.Friends.DataDir = strings.TrimSpace(*req.Friends.DataDir)
		}
	}
	if req.Sponsors != nil {
		if req.Sponsors.Enabled != nil {
			next.Sponsors.Enabled = *req.Sponsors.Enabled
		}
		if req.Sponsors.DataDir != nil {
			next.Sponsors.DataDir = strings.TrimSpace(*req.Sponsors.DataDir)
		}
	}
	if req.Admin != nil {
		if req.Admin.Enabled != nil {
			next.Admin.Enabled = *req.Admin.Enabled
		}
		if req.Admin.Username != nil {
			next.Admin.Username = strings.TrimSpace(*req.Admin.Username)
		}
		if req.Admin.SessionHours != nil {
			next.Admin.SessionHours = *req.Admin.SessionHours
		}
		if req.Admin.RememberDays != nil {
			next.Admin.RememberDays = *req.Admin.RememberDays
		}
	}

	warnings, err := config.Save(next)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "warnings": warnings})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"ok":       true,
		"warnings": warnings,
		"config":   buildConfigView(config.GetConfig()),
	})
}

func adminReloadConfig(c *gin.Context) {
	warnings, err := config.Reload()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "warnings": warnings})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"ok":       true,
		"warnings": warnings,
		"config":   buildConfigView(config.GetConfig()),
	})
}

func adminExportConfig(c *gin.Context) {
	data, err := config.ExportTOML()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "导出失败: " + err.Error()})
		return
	}
	c.Header("Content-Disposition", `attachment; filename="config.toml"`)
	c.Data(http.StatusOK, "application/toml; charset=utf-8", data)
}

// ---------- Registry 映射 ----------

func adminListRegistries(c *gin.Context) {
	cfg := config.GetConfig()
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"registries": cfg.Registries})
}

func adminUpdateRegistries(c *gin.Context) {
	var req struct {
		Registries map[string]config.RegistryMapping `json:"registries"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}
	if req.Registries == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 registries 字段"})
		return
	}

	next := config.GetConfig().Clone()
	clean := make(map[string]config.RegistryMapping, len(req.Registries))
	for domain, mapping := range req.Registries {
		domain = strings.ToLower(strings.TrimSpace(domain))
		if domain == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Registry 域名不能为空"})
			return
		}
		if strings.ContainsAny(domain, " /\\") {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Registry 域名 %q 非法（不能包含空白或斜杠）", domain)})
			return
		}
		mapping.Upstream = strings.TrimSpace(mapping.Upstream)
		mapping.AuthHost = strings.TrimSpace(mapping.AuthHost)
		mapping.AuthType = strings.TrimSpace(mapping.AuthType)
		if mapping.AuthType == "" {
			mapping.AuthType = "anonymous"
		}
		clean[domain] = mapping
	}
	next.Registries = clean

	warnings, err := config.Save(next)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "warnings": warnings})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"ok":         true,
		"warnings":   warnings,
		"registries": config.GetConfig().Registries,
	})
}

// ---------- 内容（友链 / 赞助商） ----------

// contentKind 校验并返回内容类型对应的配置键名。
func contentKindParam(c *gin.Context) (string, bool) {
	kind := c.Param("kind")
	if kind != "friends" && kind != "sponsors" {
		c.JSON(http.StatusNotFound, gin.H{"error": "未知的内容类型"})
		return "", false
	}
	return kind, true
}

// contentItem 是后台统一的内容条目 DTO。
type contentItem struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
	Logo        string `json:"logo,omitempty"`
	Tier        int    `json:"tier,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

func adminListContent(c *gin.Context) {
	kind, ok := contentKindParam(c)
	if !ok {
		return
	}
	cfg := config.GetConfig()
	feed := cfg.Friends
	if kind == "sponsors" {
		feed = cfg.Sponsors
	}

	c.Header("Cache-Control", "no-store")
	if !feed.Enabled {
		c.JSON(http.StatusOK, gin.H{
			"kind":     kind,
			"enabled":  false,
			"dataDir":  feed.DataDir,
			"items":    []contentItem{},
			"warnings": []string{"该功能未启用，开启后前台才会展示"},
		})
		return
	}

	dir := strings.TrimSpace(feed.DataDir)
	items := make([]contentItem, 0)
	if dir == "" {
		c.JSON(http.StatusOK, gin.H{"kind": kind, "enabled": true, "dataDir": "", "items": items})
		return
	}

	if kind == "friends" {
		for _, it := range readContentDir(dir, parseFriendLink) {
			items = append(items, contentItem{
				Slug: it.Slug, Name: it.Name, URL: it.URL, Description: it.Description, Avatar: it.Avatar,
				UpdatedAt: contentFileModTime(dir, it.Slug).Format(time.RFC3339),
			})
		}
	} else {
		list := readContentDir(dir, parseSponsor)
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Tier != list[j].Tier {
				return list[i].Tier < list[j].Tier
			}
			return list[i].Slug < list[j].Slug
		})
		for _, it := range list {
			items = append(items, contentItem{
				Slug: it.Slug, Name: it.Name, URL: it.URL, Description: it.Description, Logo: it.Logo, Tier: it.Tier,
				UpdatedAt: contentFileModTime(dir, it.Slug).Format(time.RFC3339),
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{"kind": kind, "enabled": true, "dataDir": dir, "items": items})
}

func adminContentDir(c *gin.Context, kind string) (string, bool) {
	dir, ok := contentDir(kind)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该功能未启用或数据目录未配置，请先在配置中开启"})
		return "", false
	}
	return dir, true
}

func adminCreateContent(c *gin.Context) {
	kind, ok := contentKindParam(c)
	if !ok {
		return
	}
	dir, ok := adminContentDir(c, kind)
	if !ok {
		return
	}

	var req contentItem
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}
	req.Slug = strings.ToLower(strings.TrimSpace(req.Slug))
	if req.Slug == "" {
		req.Slug = autoSlug(req.Name)
	}
	if err := validateContentSlug(req.Slug); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if contentFileExists(dir, req.Slug) {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("条目 %q 已存在，请更换标识", req.Slug)})
		return
	}

	if err := validateContentEntry("内容", req.Slug, req.Name, req.URL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	data, err := encodeContentEntry(kind, req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "序列化条目失败: " + err.Error()})
		return
	}
	invalidate := func() {
		if kind == "friends" {
			friendLoader.invalidate()
		} else {
			sponsorLoader.invalidate()
		}
	}
	if err := writeContentFile(dir, req.Slug, data, invalidate); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "slug": req.Slug})
}

func adminUpdateContent(c *gin.Context) {
	kind, ok := contentKindParam(c)
	if !ok {
		return
	}
	dir, ok := adminContentDir(c, kind)
	if !ok {
		return
	}
	slug := strings.ToLower(strings.TrimSpace(c.Param("slug")))
	if err := validateContentSlug(slug); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !contentFileExists(dir, slug) {
		c.JSON(http.StatusNotFound, gin.H{"error": "条目不存在"})
		return
	}

	var req contentItem
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}
	req.Slug = slug
	if err := validateContentEntry("内容", slug, req.Name, req.URL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	data, err := encodeContentEntry(kind, req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "序列化条目失败: " + err.Error()})
		return
	}
	invalidate := func() {
		if kind == "friends" {
			friendLoader.invalidate()
		} else {
			sponsorLoader.invalidate()
		}
	}
	if err := writeContentFile(dir, slug, data, invalidate); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "slug": slug})
}

func adminDeleteContent(c *gin.Context) {
	kind, ok := contentKindParam(c)
	if !ok {
		return
	}
	dir, ok := adminContentDir(c, kind)
	if !ok {
		return
	}
	slug := strings.ToLower(strings.TrimSpace(c.Param("slug")))
	if err := validateContentSlug(slug); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	invalidate := func() {
		if kind == "friends" {
			friendLoader.invalidate()
		} else {
			sponsorLoader.invalidate()
		}
	}
	if err := deleteContentFile(dir, slug, invalidate); err != nil {
		if os.IsNotExist(err) {
			c.JSON(http.StatusNotFound, gin.H{"error": "条目不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除条目失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// autoSlug 由名称生成 slug：保留小写字母数字，其它字符折叠为短横线；为空时回退时间戳。
func autoSlug(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}
	if slug == "" {
		slug = "item-" + strconv.FormatInt(time.Now().Unix(), 36)
	}
	return slug
}

// encodeContentEntry 将条目编码为 TOML 文件内容。
func encodeContentEntry(kind string, it contentItem) ([]byte, error) {
	if kind == "friends" {
		return toml.Marshal(struct {
			Name        string `toml:"name"`
			URL         string `toml:"url"`
			Description string `toml:"description,omitempty"`
			Avatar      string `toml:"avatar,omitempty"`
		}{
			Name:        strings.TrimSpace(it.Name),
			URL:         strings.TrimSpace(it.URL),
			Description: strings.TrimSpace(it.Description),
			Avatar:      strings.TrimSpace(it.Avatar),
		})
	}
	return toml.Marshal(struct {
		Name        string `toml:"name"`
		URL         string `toml:"url"`
		Logo        string `toml:"logo,omitempty"`
		Description string `toml:"description,omitempty"`
		Tier        int    `toml:"tier,omitempty"`
	}{
		Name:        strings.TrimSpace(it.Name),
		URL:         strings.TrimSpace(it.URL),
		Logo:        strings.TrimSpace(it.Logo),
		Description: strings.TrimSpace(it.Description),
		Tier:        it.Tier,
	})
}

// ---------- 缓存 ----------

func adminCacheStats(c *gin.Context) {
	cfg := config.GetConfig()
	stats := utils.GlobalCache.Stats()
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"enabled": cfg.TokenCache.Enabled,
		"ttl":     time.Duration(cfg.TokenCache.DefaultTTL).String(),
		"total":   stats.Total,
		"live":    stats.Live,
		"expired": stats.Expired,
	})
}

func adminClearCache(c *gin.Context) {
	removed := utils.GlobalCache.Clear()
	c.JSON(http.StatusOK, gin.H{"ok": true, "removed": removed})
}
