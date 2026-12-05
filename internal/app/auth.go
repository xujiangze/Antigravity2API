package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/api"
	"github.com/Mag1cFall/Antigravity2API/internal/config"
	"github.com/Mag1cFall/Antigravity2API/internal/robustio"
)

const (
	// sessionCookie 是管理会话 Cookie 名
	sessionCookie = "antigravity_admin"
	// sessionLifetime 是未选择记住登录时管理会话的有效期
	sessionLifetime = 12 * time.Hour
	// loginFailures 是同一来源一分钟内允许的登录失败次数
	loginFailures = 5
	// sessionPath 是会话接口路径，不要求已登录
	sessionPath = "/api/session"
	// sessionsFile 是运行目录中保存记住的登录的文件
	sessionsFile = "admin-sessions.json"
)

// sessionState 是 /api/session 的响应
type sessionState struct {
	// Enabled 表示开启了 ADMIN_AUTH_ENABLED
	Enabled bool `json:"enabled"`
	// Authenticated 表示当前请求能访问管理 API：回环访问或已登录
	Authenticated bool `json:"authenticated"`
	// Local 表示请求来自服务所在电脑，保存文件与在文件夹中显示作用于这台电脑
	Local bool `json:"local"`
	// RememberTimeout 是记住登录时长的秒数，0 表示不提供记住登录
	RememberTimeout int64 `json:"remember_timeout"`
	// OtherSessions 是除当前请求的会话外仍有效的管理会话数，回环访问时为全部
	OtherSessions int `json:"other_sessions"`
}

// adminSession 是一个管理会话，ctx 在退出登录、到期或登录配置变化时取消
type adminSession struct {
	ctx     context.Context
	cancel  context.CancelFunc
	expires time.Time
	// remembered 为真时是记住的登录：写入 RUNTIME_DIR/admin-sessions.json，服务重启后恢复
	remembered bool
}

// savedSession 是落盘的一个记住的登录，只记令牌的哈希与到期时间
type savedSession struct {
	Hash    string    `json:"hash"`
	Expires time.Time `json:"expires"`
}

// savedSessions 是 admin-sessions.json 的内容，记住的登录只在管理登录配置的指纹不变时读回
type savedSessions struct {
	Fingerprint string         `json:"fingerprint"`
	Sessions    []savedSession `json:"sessions"`
}

// loginAttempt 是来源地址在一分钟窗口内的失败次数
type loginAttempt struct {
	count int
	until time.Time
}

// adminAuth 保存管理登录配置、会话与登录失败计数；会话以令牌的 SHA-256 为键，内存与落盘都不保存令牌原文
type adminAuth struct {
	mu       sync.Mutex
	enabled  bool
	username string
	password string
	// remember 是记住登录时长，为 0 时不提供记住登录
	remember time.Duration
	// path 是记住的登录的落盘文件
	path     string
	sessions map[string]*adminSession
	attempts map[string]loginAttempt
}

// newAdminAuth 按启动时的管理登录配置创建认证，记住的登录保存在 runtimeDir；此时不碰落盘文件，由 restore 读回
func newAdminAuth(cfg config.Config, runtimeDir string) *adminAuth {
	return &adminAuth{
		enabled: cfg.AdminAuthEnabled, username: cfg.AdminUsername, password: cfg.AdminPassword, remember: cfg.AdminRememberTimeout,
		path: filepath.Join(runtimeDir, sessionsFile), sessions: map[string]*adminSession{}, attempts: map[string]loginAttempt{},
	}
}

// restore 读回上次运行时记住的登录，启动时在写日志就绪后调用：落盘时的管理登录配置与现在一致才恢复，不一致时落盘的会话作废并把文件改写为当前配置下的空列表，之后配置改回原值也不会再被恢复；文件不存在时没有记住的登录，读不出或内容无效时当作没有
func (auth *adminAuth) restore() {
	data, err := os.ReadFile(auth.path)
	if os.IsNotExist(err) {
		return
	}
	var saved savedSessions
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	auth.mu.Lock()
	var saveErr error
	if err == nil {
		if saved.Fingerprint == auth.fingerprint() {
			now := time.Now()
			for _, item := range saved.Sessions {
				if item.Hash == "" || !now.Before(item.Expires) {
					continue
				}
				ctx, cancel := context.WithDeadline(context.Background(), item.Expires)
				auth.sessions[item.Hash] = &adminSession{ctx: ctx, cancel: cancel, expires: item.Expires, remembered: true}
			}
		} else {
			saveErr = auth.save()
		}
	}
	auth.mu.Unlock()
	if err != nil {
		slog.Warn(fmt.Sprintf("读取记住的登录失败 | 错误=%v", err), "source", "service")
	}
	warnUnsaved(context.Background(), saveErr)
}

// fingerprint 返回管理登录配置的指纹，落盘的记住的登录只在指纹不变时恢复，调用方持有 mu
func (auth *adminAuth) fingerprint() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%t\n%s\n%s\n%d", auth.enabled, auth.username, auth.password, auth.remember)))
	return hex.EncodeToString(sum[:])
}

// tokenHash 返回会话令牌的哈希，会话在内存与落盘时都以它为键
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// update 应用新的管理登录配置，开关、用户名、密码或记住登录时长变化时撤销全部会话，并把落盘文件改写为新配置下的空列表，免得已作废的记住的登录在配置改回原值后复活
func (auth *adminAuth) update(cfg config.Config) {
	auth.mu.Lock()
	if auth.enabled == cfg.AdminAuthEnabled && auth.username == cfg.AdminUsername && auth.password == cfg.AdminPassword && auth.remember == cfg.AdminRememberTimeout {
		auth.mu.Unlock()
		return
	}
	auth.enabled, auth.username, auth.password, auth.remember = cfg.AdminAuthEnabled, cfg.AdminUsername, cfg.AdminPassword, cfg.AdminRememberTimeout
	for key := range auth.sessions {
		auth.remove(key)
	}
	var err error
	if _, statErr := os.Stat(auth.path); statErr == nil {
		err = auth.save()
	}
	auth.mu.Unlock()
	warnUnsaved(context.Background(), err)
}

// save 清掉已到期的会话，把仍有效的记住的登录与当前指纹经临时文件原子写入，调用方持有 mu
func (auth *adminAuth) save() error {
	now := time.Now()
	for key, session := range auth.sessions {
		if !now.Before(session.expires) {
			auth.remove(key)
		}
	}
	saved := savedSessions{Fingerprint: auth.fingerprint(), Sessions: []savedSession{}}
	for key, session := range auth.sessions {
		if session.remembered {
			saved.Sessions = append(saved.Sessions, savedSession{Hash: key, Expires: session.expires})
		}
	}
	data, err := json.Marshal(saved)
	if err == nil {
		temporary := auth.path + ".tmp"
		if err = os.WriteFile(temporary, data, 0o600); err == nil {
			if err = robustio.Rename(temporary, auth.path); err != nil {
				os.Remove(temporary)
			}
		}
	}
	return err
}

// warnUnsaved 记住的登录写盘失败时告警：会话在本次运行内照常有效，服务重启后失效
func warnUnsaved(ctx context.Context, err error) {
	if err != nil {
		slog.WarnContext(ctx, fmt.Sprintf("保存记住的登录失败 | 错误=%v", err), "source", "service")
	}
}

// requireAdmin 要求同源浏览器请求；回环请求直接放行，远程请求需要有效会话，未开启登录时远程请求无法登录
func (s *server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !sameOrigin(r) {
			message := "管理 API 只接受同源请求"
			if origin := r.Header.Get("Origin"); origin != "" {
				message += fmt.Sprintf("：Origin 为 %s，Host 为 %s，经反向代理访问时原样转发 Host", origin, r.Host)
			}
			writeError(w, http.StatusForbidden, "admin_origin_forbidden", message)
			return
		}
		if r.URL.Path == sessionPath || loopback(r) {
			next.ServeHTTP(w, r)
			return
		}
		session, enabled := s.auth.session(r)
		if !enabled {
			writeError(w, http.StatusUnauthorized, "admin_remote_disabled", "远程访问管理端需要开启 ADMIN_AUTH_ENABLED")
			return
		}
		if session == nil {
			writeError(w, http.StatusUnauthorized, "admin_login_required", "请登录管理端")
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		stop := context.AfterFunc(session.ctx, cancel)
		defer stop()
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// session 返回请求 Cookie 对应的有效会话与是否开启了登录
func (auth *adminAuth) session(r *http.Request) (*adminSession, bool) {
	session, enabled, err := auth.lookup(r)
	warnUnsaved(r.Context(), err)
	return session, enabled
}

// lookup 同 session，返回请求 Cookie 对应的有效会话；到期的会话在此撤销，它是记住的登录时同步写盘
func (auth *adminAuth) lookup(r *http.Request) (*adminSession, bool, error) {
	cookie, err := r.Cookie(sessionCookie)
	auth.mu.Lock()
	defer auth.mu.Unlock()
	if err != nil || !auth.enabled {
		return nil, auth.enabled, nil
	}
	key := tokenHash(cookie.Value)
	session := auth.sessions[key]
	if session != nil && !time.Now().Before(session.expires) {
		_, err = auth.drop(key)
		return nil, true, err
	}
	return session, true, nil
}

// state 返回当前请求的会话状态，session 是请求 Cookie 对应的有效会话，没有时为 nil
func (auth *adminAuth) state(r *http.Request, session *adminSession) sessionState {
	key := ""
	if session != nil {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			key = tokenHash(cookie.Value)
		}
	}
	auth.mu.Lock()
	defer auth.mu.Unlock()
	return sessionState{
		Enabled: auth.enabled, Authenticated: loopback(r) || session != nil, Local: loopback(r),
		RememberTimeout: int64(auth.remember / time.Second), OtherSessions: auth.others(key),
	}
}

// others 返回除 key 之外仍有效的管理会话数，调用方持有 mu
func (auth *adminAuth) others(key string) int {
	now, count := time.Now(), 0
	for current, session := range auth.sessions {
		if current != key && now.Before(session.expires) {
			count++
		}
	}
	return count
}

// getSession 返回当前请求的会话状态
func (s *server) getSession(w http.ResponseWriter, r *http.Request) {
	session, _ := s.auth.session(r)
	writeJSON(w, http.StatusOK, s.auth.state(r, session))
}

// login 校验用户名与密码并签发会话 Cookie，同一客户端 IP 一分钟内失败 5 次后拒绝；选择记住登录时按记住登录时长签发并落盘，未提供记住登录时按普通会话签发
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	auth, peer, now := s.auth, clientIP(r), time.Now()
	auth.mu.Lock()
	if !auth.enabled {
		auth.mu.Unlock()
		writeError(w, http.StatusBadRequest, "admin_auth_disabled", "未开启 ADMIN_AUTH_ENABLED")
		return
	}
	for address, attempt := range auth.attempts {
		if !now.Before(attempt.until) {
			delete(auth.attempts, address)
		}
	}
	if auth.attempts[peer].count >= loginFailures {
		auth.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "login_rate_limited", "登录失败次数过多，请一分钟后再试")
		return
	}
	userOK := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(input.Username)), []byte(auth.username))
	passwordOK := subtle.ConstantTimeCompare([]byte(input.Password), []byte(auth.password))
	if userOK&passwordOK != 1 {
		attempt := auth.attempts[peer]
		if attempt.count == 0 {
			attempt.until = now.Add(time.Minute)
		}
		attempt.count++
		auth.attempts[peer] = attempt
		auth.mu.Unlock()
		slog.WarnContext(r.Context(), fmt.Sprintf("管理端登录失败 | 来源=%s", peer), "source", "service")
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		return
	}
	delete(auth.attempts, peer)
	remembered := input.Remember && auth.remember > 0
	lifetime := sessionLifetime
	if remembered {
		lifetime = auth.remember
	}
	// persist 表示这次登录改变了落盘的内容：换掉的旧会话或新会话是记住的登录
	persist := remembered
	if old, err := r.Cookie(sessionCookie); err == nil {
		key := tokenHash(old.Value)
		persist = persist || (auth.sessions[key] != nil && auth.sessions[key].remembered)
		auth.remove(key)
	}
	token, expires := rand.Text(), now.Add(lifetime)
	key := tokenHash(token)
	ctx, cancel := context.WithDeadline(context.Background(), expires)
	auth.sessions[key] = &adminSession{ctx: ctx, cancel: cancel, expires: expires, remembered: remembered}
	var saveErr error
	if persist {
		saveErr = auth.save()
	}
	state := sessionState{Enabled: true, Authenticated: true, RememberTimeout: int64(auth.remember / time.Second), OtherSessions: auth.others(key)}
	auth.mu.Unlock()
	warnUnsaved(r.Context(), saveErr)
	slog.InfoContext(r.Context(), fmt.Sprintf("管理端登录 | 记住=%t | 来源=%s", remembered, peer), "source", "service")
	setSessionCookie(w, r, token, int(lifetime.Seconds()))
	writeJSON(w, http.StatusOK, state)
}

// logout 撤销当前会话并清除 Cookie
func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		s.auth.mu.Lock()
		removed, saveErr := s.auth.drop(tokenHash(cookie.Value))
		s.auth.mu.Unlock()
		warnUnsaved(r.Context(), saveErr)
		if removed {
			slog.InfoContext(r.Context(), "管理端退出登录", "source", "service")
		}
	}
	setSessionCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// logoutOthers 撤销除当前请求的会话外的全部管理会话，回环访问时撤销全部
func (s *server) logoutOthers(w http.ResponseWriter, r *http.Request) {
	current := ""
	if !loopback(r) {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			current = tokenHash(cookie.Value)
		}
	}
	auth, removed, now := s.auth, 0, time.Now()
	auth.mu.Lock()
	persist := false
	for key, session := range auth.sessions {
		if key == current {
			continue
		}
		persist = persist || session.remembered
		if now.Before(session.expires) {
			removed++
		}
		auth.remove(key)
	}
	var saveErr error
	if persist {
		saveErr = auth.save()
	}
	auth.mu.Unlock()
	warnUnsaved(r.Context(), saveErr)
	if removed > 0 {
		slog.InfoContext(r.Context(), fmt.Sprintf("退出其他管理会话 | 数量=%d", removed), "source", "service")
	}
	w.WriteHeader(http.StatusNoContent)
}

// drop 撤销一个会话，它是记住的登录时同步写盘，返回是否有会话被撤销与落盘错误，调用方持有 mu
func (auth *adminAuth) drop(key string) (bool, error) {
	session := auth.sessions[key]
	auth.remove(key)
	if session == nil || !session.remembered {
		return session != nil, nil
	}
	return true, auth.save()
}

// remove 在持锁期间撤销会话，key 是令牌的哈希
func (auth *adminAuth) remove(key string) {
	if session := auth.sessions[key]; session != nil {
		session.cancel()
		delete(auth.sessions, key)
	}
}

// setSessionCookie 写入只供管理 API 使用的 HttpOnly 会话 Cookie
func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/api", MaxAge: age, HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	})
}

// loopback 判断请求来自本机回环：对端与 Host 都是回环地址，且没有经过反向代理
func loopback(r *http.Request) bool {
	if !net.ParseIP(clientIP(r)).IsLoopback() || !api.LoopbackHost(r.Host) {
		return false
	}
	return r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("Forwarded") == "" && r.Header.Get("X-Real-IP") == ""
}

// sameOrigin 拒绝跨站浏览器请求与 Origin 和 Host 不一致的请求
func sameOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	value := strings.TrimSpace(r.Header.Get("Origin"))
	if value == "" {
		return true
	}
	origin, err := url.Parse(value)
	return err == nil && (origin.Scheme == "http" || origin.Scheme == "https") && origin.User == nil &&
		origin.Host != "" && strings.EqualFold(origin.Host, r.Host)
}
