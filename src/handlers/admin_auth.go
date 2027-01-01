package handlers

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"egithubapi/config"
	"egithubapi/utils"
)

const (
	adminSessionCookie = "egithub_admin_session"
	adminCSRFHeader    = "X-CSRF-Token"
	adminCSRFCookie    = "egithub_admin_csrf"
	// adminContextKey 会话在 gin.Context 中的键
	adminContextKey = "admin_session"
)

// loginThrottle 登录失败限速：同一 IP 在窗口内失败过多则暂时拒绝。
type loginThrottle struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
}

var adminLoginThrottle = &loginThrottle{attempts: make(map[string][]time.Time)}

func init() {
	go adminLoginThrottle.cleanupRoutine()
}

const (
	loginFailWindow  = 5 * time.Minute
	loginFailMax     = 10
	loginFailLockout = 2 * time.Minute
	// maxLoginThrottleEntries 失败记录的最大 IP 数，防止大量来源撑爆内存
	maxLoginThrottleEntries = 10000
)

// allow 判断该 IP 是否允许继续尝试登录。
//
// 锁定窗口以**最近一次**失败为起点，而不是最早一次。
// 旧实现用 recent[0]+lockout 判断，若 10 次失败分散在超过 lockout（2 分钟）
// 但小于 window（5 分钟）的区间内，锁定会在写入瞬间就已过期，
// 攻击者按每 15~30 秒一次的节奏可持续爆破而永不触发锁定。
func (t *loginThrottle) allow(ip string) (bool, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	recent := t.pruneLocked(ip, now)
	if len(recent) >= loginFailMax {
		// 锁定到「最近一次失败 + 锁定时长」，保证慢速爆破也会被拦住
		last := recent[len(recent)-1]
		wait := last.Add(loginFailLockout).Sub(now)
		if wait > 0 {
			return false, int(wait.Seconds()) + 1
		}
	}
	return true, 0
}

func (t *loginThrottle) fail(ip string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()

	// 容量保护：避免大量不同 IP 的失败记录无限增长。
	// 超限时先清理窗口外的记录，仍然超限则清空整表（保留防护可用性，
	// 攻击者需要同时占用 1 万个 IP 才能触发，代价远高于收益）。
	if len(t.attempts) >= maxLoginThrottleEntries {
		t.pruneAllLocked(now)
		if len(t.attempts) >= maxLoginThrottleEntries {
			t.attempts = make(map[string][]time.Time)
		}
	}

	t.attempts[ip] = append(t.pruneLocked(ip, now), now)
}

// pruneAllLocked 清理所有 IP 的过期失败记录。
func (t *loginThrottle) pruneAllLocked(now time.Time) {
	for ip := range t.attempts {
		t.pruneLocked(ip, now)
	}
}

// cleanupRoutine 定期清理过期失败记录，避免长时间运行后内存滞留。
func (t *loginThrottle) cleanupRoutine() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		t.mu.Lock()
		t.pruneAllLocked(time.Now())
		t.mu.Unlock()
	}
}

func (t *loginThrottle) success(ip string) {
	t.mu.Lock()
	delete(t.attempts, ip)
	t.mu.Unlock()
}

func (t *loginThrottle) pruneLocked(ip string, now time.Time) []time.Time {
	list := t.attempts[ip]
	kept := list[:0]
	for _, at := range list {
		if now.Sub(at) < loginFailWindow {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(t.attempts, ip)
		return nil
	}
	t.attempts[ip] = kept
	return kept
}

func isHTTPSRequest(c *gin.Context) bool {
	if c.Request.TLS != nil {
		return true
	}
	proto := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")))
	return proto == "https"
}

func setAdminCookies(c *gin.Context, sessionID, csrf string, maxAge int) {
	secure := isHTTPSRequest(c)
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     adminSessionCookie,
		Value:    sessionID,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	// CSRF Cookie 需要被前端 JS 读取后放入请求头（双提交校验的辅助）
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     adminCSRFCookie,
		Value:    csrf,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearAdminCookies(c *gin.Context) {
	setAdminCookies(c, "", "", -1)
}

// hostWithoutPort 去掉 host 的端口，仅保留主机名（小写）。
// 反代场景下 Origin 常带默认端口（:443/:80）或省略，而 Request.Host 可能是内网地址。
func hostWithoutPort(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		return strings.ToLower(h)
	}
	// 无端口的 IPv6 字面量形如 [::1]，统一去掉方括号
	return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
}

// requestHostCandidates 返回判定「同源」时可接受的 host 列表。
//
// 反向代理（Nginx/Caddy/CDN）下 c.Request.Host 可能是内网地址或容器名，
// 而浏览器上报的 Origin 是站点域名。优先采信反代写入的
// X-Forwarded-Host；仅当直连来源属于可信私网段时才信任该头，
// 避免攻击者伪造。
func requestHostCandidates(c *gin.Context) []string {
	candidates := []string{c.Request.Host}

	if isTrustedProxyPeer(c) {
		if xfh := c.GetHeader("X-Forwarded-Host"); xfh != "" {
			// 多级反代时可能是逗号分隔列表，取第一个（最外层）
			if idx := strings.Index(xfh, ","); idx != -1 {
				xfh = xfh[:idx]
			}
			candidates = append(candidates, strings.TrimSpace(xfh))
		}
	}

	return candidates
}

// isTrustedProxyPeer 判断 TCP 直连对端是否为可信反代（私网/本机）。
//
// 必须用 RemoteAddr 而非 c.ClientIP()：后者已被 gin 按 X-Forwarded-For
// 解析成「真实客户端 IP」（公网地址），用它判断会把正常的反向代理误判为
// 不可信来源，导致 X-Forwarded-Host 被忽略、管理后台 CSRF 误报跨站。
func isTrustedProxyPeer(c *gin.Context) bool {
	if c.Request == nil {
		return false
	}
	peer := c.Request.RemoteAddr
	if peer == "" {
		// 测试或 Unix socket 场景下可能为空，按不可信处理
		return false
	}
	host, _, err := net.SplitHostPort(peer)
	if err != nil {
		host = peer
	}
	return utils.IsTrustedProxySource(host)
}

// sameOrigin 校验 Origin/Referer（若存在）与站点 host 一致，防止跨站请求伪造。
//
// 兼容反向代理：比较时忽略端口差异，并可接受 X-Forwarded-Host 声明的域名。
// CSRF Token 校验仍是主要防线，此处只做纵深防御。
func sameOrigin(c *gin.Context) bool {
	origin := c.GetHeader("Origin")
	if origin == "" {
		origin = c.GetHeader("Referer")
	}
	if origin == "" {
		// 非浏览器客户端（curl 等）不携带 Origin，交由 CSRF Token 校验
		return true
	}

	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}

	originHost := hostWithoutPort(u.Host)
	if originHost == "" {
		return false
	}

	for _, candidate := range requestHostCandidates(c) {
		if hostWithoutPort(candidate) == originHost {
			return true
		}
	}
	return false
}

// adminAuthRequired 管理 API 认证中间件：
//   - 校验会话 Cookie；
//   - 强制首次改密（mustChangePassword 时仅放行 /me、/password、/logout）；
//   - 对写请求校验 CSRF Token 与同源。
func adminAuthRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := config.GetConfig()
		if !cfg.Admin.Enabled {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "管理后台未启用", "code": "ADMIN_DISABLED"})
			return
		}

		sessionID, err := c.Cookie(adminSessionCookie)
		if err != nil || sessionID == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "未登录或会话已过期", "code": "UNAUTHORIZED"})
			return
		}
		sess := DefaultSessionStore.Get(sessionID)
		if sess == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "未登录或会话已过期", "code": "UNAUTHORIZED"})
			return
		}

		// 用户名变更或管理员被禁用后，旧会话立即失效
		if !strings.EqualFold(sess.Username, cfg.Admin.Username) {
			DefaultSessionStore.Delete(sess.ID)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "会话已失效，请重新登录", "code": "UNAUTHORIZED"})
			return
		}

		// 凭据轮换后旧会话立即失效。
		// 覆盖「直接编辑 config.toml 的 password 后点重载」「环境变量 ADMIN_PASSWORD
		// 变更」等不经过 AdminChangePassword 的路径——否则密码泄露后轮换，
		// 攻击者已持有的会话仍可继续使用。
		if fp := credentialFingerprint(AdminCredential{
			Password:     cfg.Admin.Password,
			PasswordHash: cfg.Admin.PasswordHash,
		}); sess.CredentialHash != fp {
			DefaultSessionStore.Delete(sess.ID)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "凭据已变更，请重新登录",
				"code":  "CREDENTIAL_CHANGED",
			})
			return
		}

		// 写请求：CSRF Token 必须与会话内令牌一致，且 Origin 同源
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead && c.Request.Method != http.MethodOptions {
			if !sameOrigin(c) {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "跨站请求被拒绝", "code": "CSRF_FAILED"})
				return
			}
			provided := c.GetHeader(adminCSRFHeader)
			if subtle.ConstantTimeCompare([]byte(provided), []byte(sess.CSRFToken)) != 1 {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "CSRF 校验失败，请刷新页面后重试", "code": "CSRF_FAILED"})
				return
			}
		}

		// 首次登录强制改密：除查看会话、改密、登出外全部拒绝
		if cfg.Admin.MustChangePassword() {
			path := c.Request.URL.Path
			allowed := path == "/api/admin/me" || path == "/api/admin/password" || path == "/api/admin/logout"
			if !allowed {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
					"error": "首次登录必须修改默认密码",
					"code":  "PASSWORD_CHANGE_REQUIRED",
				})
				return
			}
		}

		c.Set(adminContextKey, sess)
		c.Next()
	}
}

func currentAdminSession(c *gin.Context) *session {
	v, ok := c.Get(adminContextKey)
	if !ok {
		return nil
	}
	s, _ := v.(*session)
	return s
}

// AdminLogin 处理 POST /api/admin/login。
func AdminLogin(c *gin.Context) {
	cfg := config.GetConfig()
	if !cfg.Admin.Enabled {
		c.JSON(http.StatusNotFound, gin.H{"error": "管理后台未启用", "code": "ADMIN_DISABLED"})
		return
	}

	ip := c.ClientIP()
	if ok, retryAfter := adminLoginThrottle.allow(ip); !ok {
		c.Header("Retry-After", strconv.Itoa(retryAfter))
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "登录失败次数过多，请稍后再试", "code": "TOO_MANY_ATTEMPTS"})
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	username := strings.TrimSpace(req.Username)
	usernameOK := subtle.ConstantTimeCompare([]byte(username), []byte(cfg.Admin.Username)) == 1
	passwordOK := cfg.Admin.VerifyAdminPassword(req.Password)
	if !usernameOK || !passwordOK {
		adminLoginThrottle.fail(ip)
		// 统一错误信息，避免枚举用户名
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户名或密码错误", "code": "INVALID_CREDENTIALS"})
		return
	}

	adminLoginThrottle.success(ip)
	fingerprint := credentialFingerprint(AdminCredential{
		Password:     cfg.Admin.Password,
		PasswordHash: cfg.Admin.PasswordHash,
	})
	sess, err := DefaultSessionStore.Create(
		cfg.Admin.Username, fingerprint, ip, c.GetHeader("User-Agent"),
		req.Remember, cfg.Admin.SessionHours, cfg.Admin.RememberDays,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建会话失败"})
		return
	}

	maxAge := int(time.Until(sess.ExpiresAt).Seconds())
	setAdminCookies(c, sess.ID, sess.CSRFToken, maxAge)

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"username":             cfg.Admin.Username,
		"mustChangePassword":   cfg.Admin.MustChangePassword(),
		"csrfToken":            sess.CSRFToken,
		"expiresAt":            sess.ExpiresAt,
		"sessionHours":         cfg.Admin.SessionHours,
		"rememberDays":         cfg.Admin.RememberDays,
	})
}

// AdminLogout 处理 POST /api/admin/logout。
func AdminLogout(c *gin.Context) {
	if sid, err := c.Cookie(adminSessionCookie); err == nil && sid != "" {
		DefaultSessionStore.Delete(sid)
	}
	clearAdminCookies(c)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// AdminMe 处理 GET /api/admin/me，返回当前会话信息。
func AdminMe(c *gin.Context) {
	cfg := config.GetConfig()
	sess := currentAdminSession(c)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"username":           cfg.Admin.Username,
		"mustChangePassword": cfg.Admin.MustChangePassword(),
		"csrfToken":          sess.CSRFToken,
		"expiresAt":          sess.ExpiresAt,
		"remember":           sess.Remember,
	})
}

// AdminChangePassword 处理 POST /api/admin/password。
// 修改后写回 config.toml（bcrypt 哈希）并立即热生效；其它会话全部失效。
func AdminChangePassword(c *gin.Context) {
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	cfg := config.GetConfig()
	if !cfg.Admin.VerifyAdminPassword(req.CurrentPassword) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "当前密码不正确", "code": "INVALID_PASSWORD"})
		return
	}
	if err := validateAdminPassword(req.NewPassword); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "WEAK_PASSWORD"})
		return
	}
	if req.NewPassword == req.CurrentPassword {
		c.JSON(http.StatusBadRequest, gin.H{"error": "新密码不能与当前密码相同", "code": "SAME_PASSWORD"})
		return
	}

	hash, err := config.HashAdminPassword(req.NewPassword)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成密码哈希失败"})
		return
	}

	next := cfg.Clone()
	next.Admin.PasswordHash = hash
	next.Admin.Password = ""

	warnings, err := config.Save(next)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存配置失败: " + err.Error()})
		return
	}

	// 除当前会话外，该用户其它会话全部失效。
	//
	// 注意：必须先按新凭据指纹创建新会话，再删除旧会话（G12）。
	// 旧实现先 DeleteByUsername 再 Create，若 Create 失败会走到「返回 ok 但无新
	// Cookie」的分支，用户被登出却收到成功响应。
	sess := currentAdminSession(c)
	// 从「保存后」的配置快照取指纹，而不是用本地 hash 变量。
	// Save 内部可能对密码再做一次哈希（Password 非空时），若此处用本地 hash，
	// 指纹会与实际生效的凭据不一致，导致刚签发的新会话立即被判失效。
	savedCfg := config.GetConfig()
	newFingerprint := credentialFingerprint(AdminCredential{
		Password:     savedCfg.Admin.Password,
		PasswordHash: savedCfg.Admin.PasswordHash,
	})

	if sess != nil {
		// 先签发新会话，成功后再清理旧会话，避免中途失败把用户登出
		newSess, cerr := DefaultSessionStore.Create(
			cfg.Admin.Username, newFingerprint, c.ClientIP(), c.GetHeader("User-Agent"),
			sess.Remember, cfg.Admin.SessionHours, cfg.Admin.RememberDays,
		)
		if cerr != nil {
			// 新会话创建失败：保留旧会话可继续使用，明确返回错误
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "密码已保存，但重建会话失败，请重新登录: " + cerr.Error(),
				"code":  "SESSION_REBUILD_FAILED",
			})
			return
		}
		// 清掉该用户的其它会话，但保留刚签发的新会话
		DefaultSessionStore.DeleteByUsernameExcept(cfg.Admin.Username, newSess.ID)
		{
			maxAge := int(time.Until(newSess.ExpiresAt).Seconds())
			setAdminCookies(c, newSess.ID, newSess.CSRFToken, maxAge)
			c.JSON(http.StatusOK, gin.H{
				"ok":          true,
				"warnings":    warnings,
				"csrfToken":   newSess.CSRFToken,
				"expiresAt":   newSess.ExpiresAt,
				"envOverride": strings.TrimSpace(os.Getenv("ADMIN_PASSWORD")) != "",
			})
			return
		}
	}

	// 无当前会话（理论上不应发生）：仍清理该用户其它会话
	DefaultSessionStore.DeleteByUsername(cfg.Admin.Username)
	c.JSON(http.StatusOK, gin.H{"ok": true, "warnings": warnings, "envOverride": strings.TrimSpace(os.Getenv("ADMIN_PASSWORD")) != ""})
}

func validateAdminPassword(pw string) error {
	if utf8.RuneCountInString(pw) < 8 {
		return errString("新密码至少需要 8 个字符")
	}
	if len(pw) > 72 {
		// bcrypt 仅取前 72 字节
		return errString("新密码过长（最多 72 字节）")
	}
	var hasLetter, hasDigit bool
	for _, r := range pw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			hasLetter = true
		case r >= '0' && r <= '9':
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return errString("新密码需同时包含字母和数字")
	}
	return nil
}

type errString string

func (e errString) Error() string { return string(e) }
