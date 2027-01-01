package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"sync"
	"time"
)

const (
	// SessionCookieName 会话 Cookie 名称
	SessionCookieName = "egithub_admin_session"
	// csrfCookieName 双提交 CSRF Cookie 名称
	csrfCookieName = "egithub_admin_csrf"
	// csrfHeaderName 前端携带 CSRF Token 的请求头
	csrfHeaderName = "X-CSRF-Token"
	// sessionIdleTTL 会话空闲过期时间：超过该时间无活动即失效
	sessionIdleTTL = 12 * time.Hour
	// rememberIdleTTL 「记住我」会话的空闲过期时间。
	// 必须大于 sessionIdleTTL，否则 rememberDays=7 的承诺被 12h 空闲限制架空。
	rememberIdleTTL = 7 * 24 * time.Hour
	// maxSessions 会话数量上限，超出时淘汰最久未活跃的会话
	maxSessions = 256
)

// session 表示一次管理员登录会话。
type session struct {
	ID        string
	Username  string
	CSRFToken string
	Remember  bool
	// CredentialHash 创建会话时的管理员凭据指纹（密码哈希的 SHA-256）。
	// 用于在密码被外部修改（改 config.toml 后重载、环境变量变更）时
	// 使旧会话立即失效，而不只依赖显式的 DeleteByUsername。
	CredentialHash string
	CreatedAt time.Time
	ExpiresAt time.Time
	LastSeen  time.Time
	IP        string
	UserAgent string
}

// idleTTL 返回该会话适用的空闲过期时长。
func (s *session) idleTTL() time.Duration {
	if s.Remember {
		return rememberIdleTTL
	}
	return sessionIdleTTL
}

// credentialFingerprint 计算管理员凭据指纹。
//
// 取密码哈希/明文密码的 SHA-256，而非直接存哈希本身，避免把可做离线爆破的
// bcrypt 串复制到会话对象与内存快照里。指纹变化即代表凭据已轮换。
func credentialFingerprint(cfg AdminCredential) string {
	secret := cfg.PasswordHash
	if secret == "" {
		secret = cfg.Password
	}
	if secret == "" {
		// 未设置密码时用固定标记，保证仍可比较
		return "none"
	}
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// AdminCredential 是凭据指纹计算所需的最小字段集，
// 由调用方从配置快照填充，避免本文件直接依赖 config 包。
type AdminCredential struct {
	Password     string
	PasswordHash string
}

// SessionStore 内存会话存储（进程重启后全部失效）。
type SessionStore struct {
	mu       sync.Mutex
	sessions map[string]*session
}

// NewSessionStore 创建会话存储。
func NewSessionStore() *SessionStore {
	return &SessionStore{sessions: make(map[string]*session)}
}

// DefaultSessionStore 进程级会话存储。
var DefaultSessionStore = NewSessionStore()

func randomToken(bytesLen int) (string, error) {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func init() {
	go DefaultSessionStore.cleanupRoutine()
}

// Create 创建新会话；remember=true 时使用 rememberDays 有效期，否则使用 sessionHours。
// credentialHash 用于绑定创建时的管理员凭据，凭据变更后旧会话自动失效。
func (s *SessionStore) Create(username, credentialHash, ip, userAgent string, remember bool, sessionHours, rememberDays int) (*session, error) {
	id, err := randomToken(32)
	if err != nil {
		return nil, err
	}
	csrf, err := randomToken(32)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	ttl := time.Duration(sessionHours) * time.Hour
	if remember {
		ttl = time.Duration(rememberDays) * 24 * time.Hour
	}
	sess := &session{
		ID:             id,
		Username:       username,
		CSRFToken:      csrf,
		Remember:       remember,
		CredentialHash: credentialHash,
		CreatedAt:      now,
		ExpiresAt:      now.Add(ttl),
		LastSeen:       now,
		IP:             ip,
		UserAgent:      userAgent,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked(now)
	if len(s.sessions) >= maxSessions {
		// 淘汰最久未活跃的会话
		var oldestID string
		var oldest time.Time
		for id, existing := range s.sessions {
			if oldestID == "" || existing.LastSeen.Before(oldest) {
				oldestID, oldest = id, existing.LastSeen
			}
		}
		if oldestID != "" {
			delete(s.sessions, oldestID)
		}
	}
	s.sessions[id] = sess
	return sess, nil
}

// Get 查找有效会话；过期则删除并返回 nil。
//
// 空闲超时按会话类型区分：普通会话 12 小时，勾选「记住我」的会话放宽到
// rememberIdleTTL，避免 rememberDays=7 被 12h 空闲限制架空。
func (s *SessionStore) Get(id string) *session {
	if id == "" {
		return nil
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return nil
	}
	if now.After(sess.ExpiresAt) || now.Sub(sess.LastSeen) > sess.idleTTL() {
		delete(s.sessions, id)
		return nil
	}
	sess.LastSeen = now
	return sess
}

// Delete 删除指定会话（登出）。
func (s *SessionStore) Delete(id string) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

// DeleteByUsername 删除某用户的全部会话（改密/禁用后强制下线），返回删除数量。
func (s *SessionStore) DeleteByUsername(username string) int {
	return s.DeleteByUsernameExcept(username, "")
}

// DeleteByUsernameExcept 删除某用户的会话，但保留 keepID 指定的会话。
//
// 改密场景需要「保留刚签发的新会话、清掉其它旧会话」，
// 而新会话的 Username 与旧会话相同，因此必须按 ID 排除。
func (s *SessionStore) DeleteByUsernameExcept(username, keepID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, sess := range s.sessions {
		if sess.Username == username && id != keepID {
			delete(s.sessions, id)
			n++
		}
	}
	return n
}

// DeleteAll 清空全部会话，返回删除数量。
func (s *SessionStore) DeleteAll() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.sessions)
	s.sessions = make(map[string]*session)
	return n
}

// Count 返回当前有效会话数量（会顺带清理过期会话）。
func (s *SessionStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked(time.Now())
	return len(s.sessions)
}

func (s *SessionStore) cleanupLocked(now time.Time) {
	for id, sess := range s.sessions {
		if now.After(sess.ExpiresAt) || now.Sub(sess.LastSeen) > sess.idleTTL() {
			delete(s.sessions, id)
		}
	}
}

// cleanupRoutine 定期清理过期会话。
func (s *SessionStore) cleanupRoutine() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.mu.Lock()
		s.cleanupLocked(time.Now())
		s.mu.Unlock()
	}
}
