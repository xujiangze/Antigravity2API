package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/config"
)

// rememberSeconds 是默认的记住登录时长，即 30 天
const rememberSeconds = 30 * 24 * 3600

// newAuthServer 创建只含运行配置与管理认证的 server，记住的登录保存在临时目录
func newAuthServer(t *testing.T, cfg config.Config) *server {
	t.Helper()
	return newAuthServerIn(t, cfg, t.TempDir())
}

// newAuthServerIn 同 newAuthServer，记住的登录保存在 dir，用于验证服务重启后的恢复
func newAuthServerIn(t *testing.T, cfg config.Config, dir string) *server {
	t.Helper()
	live := &atomic.Pointer[config.Config]{}
	live.Store(&cfg)
	return &server{live: live, boot: cfg, auth: newAdminAuth(cfg, dir)}
}

// authHandler 挂载会话接口与一个占位的管理接口
func authHandler(s *server) http.Handler {
	admin := http.NewServeMux()
	admin.HandleFunc("GET /api/session", s.getSession)
	admin.HandleFunc("POST /api/session", s.login)
	admin.HandleFunc("DELETE /api/session", s.logout)
	admin.HandleFunc("DELETE /api/sessions", s.logoutOthers)
	admin.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	return s.requireAdmin(admin)
}

// adminRequest 以指定对端地址、Host、请求头与 Cookie 访问 handler 并返回状态码与错误码
func adminRequest(handler http.Handler, method, path, remote, host string, header map[string]string, body string) (int, string, *http.Response) {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr, request.Host = remote, host
	for name, value := range header {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	code := ""
	if text := recorder.Body.String(); strings.Contains(text, `"code":"`) {
		code = strings.Split(strings.Split(text, `"code":"`)[1], `"`)[0]
	}
	return recorder.Code, code, recorder.Result()
}

// remoteHost 是远程访问管理端时的 Host
const remoteHost = "proxy.example.com"

// remoteAddress 返回第 number 台远程设备的来源地址
func remoteAddress(number int) string {
	return fmt.Sprintf("203.0.113.%d:4000", number)
}

// withCookie 返回携带会话 Cookie 的请求头
func withCookie(cookie *http.Cookie) map[string]string {
	return map[string]string{"Cookie": sessionCookie + "=" + cookie.Value}
}

// loginAs 以第 number 台远程设备的身份登录，带上旧会话 old 时登录前换掉它，返回会话 Cookie 与响应中的会话状态
func loginAs(t *testing.T, handler http.Handler, number int, remember bool, old ...*http.Cookie) (*http.Cookie, sessionState) {
	t.Helper()
	body := `{"username":"admin","password":"pass"}`
	if remember {
		body = `{"username":"admin","password":"pass","remember":true}`
	}
	var header map[string]string
	if len(old) > 0 {
		header = withCookie(old[0])
	}
	status, code, response := adminRequest(handler, "POST", "/api/session", remoteAddress(number), remoteHost, header, body)
	if status != http.StatusOK || len(response.Cookies()) != 1 {
		t.Fatalf("登录 %d %s", status, code)
	}
	return response.Cookies()[0], readState(t, response)
}

// readState 解析 /api/session 的响应
func readState(t *testing.T, response *http.Response) sessionState {
	t.Helper()
	var state sessionState
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

// remoteState 返回第 number 台远程设备带会话 Cookie 读到的会话状态
func remoteState(t *testing.T, handler http.Handler, number int, cookie *http.Cookie) sessionState {
	t.Helper()
	_, _, response := adminRequest(handler, "GET", "/api/session", remoteAddress(number), remoteHost, withCookie(cookie), "")
	return readState(t, response)
}

// localState 返回本机访问读到的会话状态
func localState(t *testing.T, handler http.Handler) sessionState {
	t.Helper()
	_, _, response := adminRequest(handler, "GET", "/api/session", "127.0.0.1:5000", "127.0.0.1:8017", nil, "")
	return readState(t, response)
}

// remoteStatus 是第 number 台远程设备带会话 Cookie 访问占位的管理接口时的状态码
func remoteStatus(handler http.Handler, number int, cookie *http.Cookie) int {
	status, _, _ := adminRequest(handler, "GET", "/api/status", remoteAddress(number), remoteHost, withCookie(cookie), "")
	return status
}

// logoutOthers 退出其他设备：number 大于 0 时以该远程设备带会话 Cookie 调用，为 0 时从本机访问
func logoutOthers(handler http.Handler, number int, cookie *http.Cookie) int {
	address, host, header := "127.0.0.1:5000", "127.0.0.1:8017", map[string]string(nil)
	if number > 0 {
		address, host, header = remoteAddress(number), remoteHost, withCookie(cookie)
	}
	status, _, _ := adminRequest(handler, "DELETE", "/api/sessions", address, host, header, "")
	return status
}

// TestRemoteAdminRequiresLogin 验证非回环来源与带转发头或非回环 Host 的回环连接都需要登录，回环直连免登录，退出登录与改密后会话失效
func TestRemoteAdminRequiresLogin(t *testing.T) {
	cfg := config.Default()
	cfg.AdminAuthEnabled, cfg.AdminPassword = true, "pass"
	s := newAuthServer(t, cfg)
	admin := http.NewServeMux()
	admin.HandleFunc("POST /api/session", s.login)
	admin.HandleFunc("DELETE /api/session", s.logout)
	admin.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := s.requireAdmin(admin)
	remote := []struct {
		name, addr, host string
		header           map[string]string
	}{
		{"非回环对端", "203.0.113.5:4000", "127.0.0.1:8017", nil},
		{"X-Forwarded-For 写回环", "127.0.0.1:5000", "127.0.0.1:8017", map[string]string{"X-Forwarded-For": "127.0.0.1"}},
		{"X-Real-IP 写回环", "127.0.0.1:5000", "127.0.0.1:8017", map[string]string{"X-Real-IP": "127.0.0.1"}},
		{"Forwarded 写回环", "127.0.0.1:5000", "127.0.0.1:8017", map[string]string{"Forwarded": "for=127.0.0.1"}},
		{"非回环 Host", "127.0.0.1:5000", "admin.example.com", nil},
	}
	for _, item := range remote {
		for _, route := range [][2]string{{"GET", "/api/status"}, {"PATCH", "/api/settings"}, {"GET", "/api/events"}, {"GET", "/api/unknown"}} {
			if status, code, _ := adminRequest(handler, route[0], route[1], item.addr, item.host, item.header, ""); status != http.StatusUnauthorized || code != "admin_login_required" {
				t.Errorf("%s %s %s: %d %s", item.name, route[0], route[1], status, code)
			}
		}
	}
	if status, _, _ := adminRequest(handler, "GET", "/api/status", "[::1]:5000", "localhost:8017", nil, ""); status != http.StatusNoContent {
		t.Fatalf("回环直连 %d", status)
	}
	if status, code, _ := adminRequest(handler, "GET", "/api/status", "127.0.0.1:5000", "127.0.0.1:8017", map[string]string{"Origin": "http://evil.example"}, ""); status != http.StatusForbidden || code != "admin_origin_forbidden" {
		t.Fatalf("跨站请求 %d %s", status, code)
	}
	status, _, response := adminRequest(handler, "POST", "/api/session", "203.0.113.5:4000", remoteHost, nil, `{"username":"admin","password":"pass"}`)
	if status != http.StatusOK || len(response.Cookies()) != 1 {
		t.Fatalf("登录 %d", status)
	}
	cookie := withCookie(response.Cookies()[0])
	if status, _, _ := adminRequest(handler, "GET", "/api/status", "203.0.113.5:4000", remoteHost, cookie, ""); status != http.StatusNoContent {
		t.Fatalf("登录后访问 %d", status)
	}
	changed := cfg
	changed.AdminPassword = "changed"
	s.auth.update(changed)
	if status, _, _ := adminRequest(handler, "GET", "/api/status", "203.0.113.5:4000", remoteHost, cookie, ""); status != http.StatusUnauthorized {
		t.Fatalf("改密后旧会话 %d", status)
	}
	for range loginFailures {
		adminRequest(handler, "POST", "/api/session", "203.0.113.5:4000", remoteHost, nil, `{"username":"admin","password":"bad"}`)
	}
	if status, code, _ := adminRequest(handler, "POST", "/api/session", "203.0.113.5:4000", remoteHost, nil, `{"username":"admin","password":"changed"}`); status != http.StatusTooManyRequests {
		t.Fatalf("连续失败后登录 %d %s", status, code)
	}
	disabled := newAuthServer(t, config.Default())
	if status, code, _ := adminRequest(disabled.requireAdmin(admin), "GET", "/api/status", "203.0.113.5:4000", "127.0.0.1:8017", nil, ""); status != http.StatusUnauthorized || code != "admin_remote_disabled" {
		t.Fatalf("未开启登录的远程访问 %d %s", status, code)
	}
	if status, code, _ := adminRequest(http.HandlerFunc(s.pairAccount), "POST", "/api/pairing/accounts", "203.0.113.5:4000", remoteHost, map[string]string{"Authorization": "Bearer guess"}, "{}"); status != http.StatusUnauthorized || code != "pairing_token_invalid" {
		t.Fatalf("配对令牌错误 %d %s", status, code)
	}
}

// TestRememberLogin 验证勾选记住登录时会话按记住登录时长签发并只以哈希落盘，未勾选时仍是 12 小时的内存会话，会话状态带出记住登录时长与其他会话数
func TestRememberLogin(t *testing.T) {
	cfg := config.Default()
	cfg.AdminAuthEnabled, cfg.AdminPassword = true, "pass"
	s := newAuthServer(t, cfg)
	handler := authHandler(s)
	plain, state := loginAs(t, handler, 1, false)
	if plain.MaxAge != int(sessionLifetime.Seconds()) || state != (sessionState{Enabled: true, Authenticated: true, RememberTimeout: rememberSeconds}) {
		t.Fatalf("普通会话 Cookie=%+v 状态=%+v", plain, state)
	}
	remembered, state := loginAs(t, handler, 2, true)
	if remembered.MaxAge != rememberSeconds || state != (sessionState{Enabled: true, Authenticated: true, RememberTimeout: rememberSeconds, OtherSessions: 1}) {
		t.Fatalf("记住的登录 Cookie=%+v 状态=%+v", remembered, state)
	}
	data, err := os.ReadFile(s.auth.path)
	if err != nil {
		t.Fatal(err)
	}
	var saved savedSessions
	if err = json.Unmarshal(data, &saved); err != nil || len(saved.Sessions) != 1 || saved.Sessions[0].Hash != tokenHash(remembered.Value) {
		t.Fatalf("落盘内容 %s: %v", data, err)
	}
	if strings.Contains(string(data), remembered.Value) || time.Until(saved.Sessions[0].Expires) > 30*24*time.Hour || time.Until(saved.Sessions[0].Expires) < 29*24*time.Hour {
		t.Fatalf("落盘内容含令牌原文或到期时间不对: %s", data)
	}
	if state = remoteState(t, handler, 2, remembered); state != (sessionState{Enabled: true, Authenticated: true, RememberTimeout: rememberSeconds, OtherSessions: 1}) {
		t.Fatalf("记住的登录的会话状态 %+v", state)
	}
	if state = localState(t, handler); state != (sessionState{Enabled: true, Authenticated: true, Local: true, RememberTimeout: rememberSeconds, OtherSessions: 2}) {
		t.Fatalf("本机访问的会话状态 %+v", state)
	}
	if status, _, response := adminRequest(handler, "GET", "/api/session", remoteAddress(3), remoteHost, nil, ""); status != http.StatusOK {
		t.Fatalf("未登录时读取会话状态 %d", status)
	} else if state = readState(t, response); state != (sessionState{Enabled: true, RememberTimeout: rememberSeconds, OtherSessions: 2}) {
		t.Fatalf("未登录的会话状态 %+v", state)
	}
}

// TestRememberLoginOff 验证记住登录时长为 0 时不提供记住登录：带 remember 登录也按普通会话签发，会话状态报告时长为 0，不落盘
func TestRememberLoginOff(t *testing.T) {
	cfg := config.Default()
	cfg.AdminAuthEnabled, cfg.AdminPassword, cfg.AdminRememberTimeout = true, "pass", 0
	s := newAuthServer(t, cfg)
	cookie, state := loginAs(t, authHandler(s), 1, true)
	if cookie.MaxAge != int(sessionLifetime.Seconds()) || state != (sessionState{Enabled: true, Authenticated: true}) {
		t.Fatalf("Cookie=%+v 状态=%+v", cookie, state)
	}
	if _, err := os.Stat(s.auth.path); !os.IsNotExist(err) {
		t.Fatalf("关闭记住登录后仍有落盘文件: %v", err)
	}
}

// TestRememberLoginRestored 验证记住的登录在服务重启后恢复、未勾选的会话不恢复，管理登录配置的开关、用户名、密码或记住登录时长变化后落盘的会话整体作废
func TestRememberLoginRestored(t *testing.T) {
	cfg := config.Default()
	cfg.AdminAuthEnabled, cfg.AdminPassword = true, "pass"
	dir := t.TempDir()
	first := newAuthServerIn(t, cfg, dir)
	remembered, _ := loginAs(t, authHandler(first), 1, true)
	plain, _ := loginAs(t, authHandler(first), 2, false)
	handler := authHandler(restarted(t, cfg, dir))
	if status := remoteStatus(handler, 1, remembered); status != http.StatusNoContent {
		t.Fatalf("重启后记住的登录 %d", status)
	}
	if status := remoteStatus(handler, 2, plain); status != http.StatusUnauthorized {
		t.Fatalf("重启后未勾选的会话 %d", status)
	}
	if state := localState(t, handler); state.OtherSessions != 1 {
		t.Fatalf("重启后的会话状态 %+v", state)
	}
	changes := map[string]func(*config.Config){
		"关闭登录":     func(c *config.Config) { c.AdminAuthEnabled = false },
		"改用户名":     func(c *config.Config) { c.AdminUsername = "root" },
		"改密码":      func(c *config.Config) { c.AdminPassword = "changed" },
		"调短记住登录时长": func(c *config.Config) { c.AdminRememberTimeout = 7 * 24 * time.Hour },
		"关闭记住登录":   func(c *config.Config) { c.AdminRememberTimeout = 0 },
	}
	for name, change := range changes {
		next := cfg
		change(&next)
		server := restarted(t, next, dir)
		if len(server.auth.sessions) != 0 {
			t.Errorf("%s后恢复了 %d 个会话", name, len(server.auth.sessions))
		}
		if status := remoteStatus(authHandler(server), 1, remembered); status != http.StatusUnauthorized {
			t.Errorf("%s后记住的登录 %d", name, status)
		}
	}
}

// TestRememberLoginVoidedStaysVoided 验证管理登录配置变化后作废的记住的登录不会复活：启动时指纹不一致会把落盘文件改写为空列表，配置改回原值后重启也不再恢复；运行中改配置时即使内存里没有记住的登录，也清空落盘文件
func TestRememberLoginVoidedStaysVoided(t *testing.T) {
	cfg := config.Default()
	cfg.AdminAuthEnabled, cfg.AdminPassword = true, "pass"
	dir := t.TempDir()
	cookie, _ := loginAs(t, authHandler(newAuthServerIn(t, cfg, dir)), 1, true)
	off := cfg
	off.AdminRememberTimeout = 0
	if survives(t, off, dir, cookie) {
		t.Fatal("关闭记住登录后仍恢复了记住的登录")
	}
	if survives(t, cfg, dir, cookie) {
		t.Fatal("配置改回原值后已作废的记住的登录被恢复")
	}
	kept, _ := loginAs(t, authHandler(newAuthServerIn(t, cfg, dir)), 1, true)
	changed := cfg
	changed.AdminPassword = "changed"
	newAuthServerIn(t, cfg, dir).auth.update(changed)
	if survives(t, changed, dir, kept) || survives(t, cfg, dir, kept) {
		t.Fatal("改密后记住的登录仍被恢复")
	}
}

// restarted 在 dir 上按 cfg 新建服务并读回记住的登录
func restarted(t *testing.T, cfg config.Config, dir string) *server {
	t.Helper()
	server := newAuthServerIn(t, cfg, dir)
	server.auth.restore()
	return server
}

// TestRememberLoginRestoredDropsExpired 验证恢复时跳过已到期与没有哈希的记录，落盘文件内容无效时当作没有记住的登录
func TestRememberLoginRestoredDropsExpired(t *testing.T) {
	cfg := config.Default()
	cfg.AdminAuthEnabled, cfg.AdminPassword = true, "pass"
	dir := t.TempDir()
	s := newAuthServerIn(t, cfg, dir)
	expired, _ := loginAs(t, authHandler(s), 1, true)
	live, _ := loginAs(t, authHandler(s), 2, true)
	data, err := os.ReadFile(s.auth.path)
	if err != nil {
		t.Fatal(err)
	}
	var saved savedSessions
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	saved.Sessions = append(saved.Sessions, savedSession{Expires: time.Now().Add(time.Hour)})
	for index := range saved.Sessions {
		if saved.Sessions[index].Hash == tokenHash(expired.Value) {
			saved.Sessions[index].Expires = time.Now().Add(-time.Minute)
		}
	}
	if data, err = json.Marshal(saved); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(s.auth.path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	handler := authHandler(restarted(t, cfg, dir))
	if status := remoteStatus(handler, 1, expired); status != http.StatusUnauthorized {
		t.Fatalf("已到期的记住的登录 %d", status)
	}
	if status := remoteStatus(handler, 2, live); status != http.StatusNoContent {
		t.Fatalf("仍有效的记住的登录 %d", status)
	}
	if err = os.WriteFile(s.auth.path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler = authHandler(restarted(t, cfg, dir))
	if status := remoteStatus(handler, 2, live); status != http.StatusUnauthorized {
		t.Fatalf("落盘内容无效时仍恢复了记住的登录 %d", status)
	}
}

// survives 把 dir 中落盘的记住的登录读回到新服务，返回 cookie 是否仍能访问管理接口
func survives(t *testing.T, cfg config.Config, dir string, cookie *http.Cookie) bool {
	t.Helper()
	return remoteStatus(authHandler(restarted(t, cfg, dir)), 9, cookie) == http.StatusNoContent
}

// TestRememberLoginRevoked 验证退出登录、到期与换号登录会让记住的登录从落盘内容中移除，运行中改管理登录配置同样撤销记住的登录并写盘
func TestRememberLoginRevoked(t *testing.T) {
	cfg := config.Default()
	cfg.AdminAuthEnabled, cfg.AdminPassword = true, "pass"
	dir := t.TempDir()
	s := newAuthServerIn(t, cfg, dir)
	handler := authHandler(s)
	cookie, _ := loginAs(t, handler, 1, true)
	if status, _, _ := adminRequest(handler, "DELETE", "/api/session", remoteAddress(1), remoteHost, withCookie(cookie), ""); status != http.StatusNoContent {
		t.Fatalf("退出登录 %d", status)
	}
	if survives(t, cfg, dir, cookie) {
		t.Fatal("退出登录后记住的登录仍被恢复")
	}
	cookie, _ = loginAs(t, handler, 1, true)
	// 同一浏览器带着旧 Cookie 重新登录且不勾选时，换掉的旧会话从落盘内容中移除
	plain, _ := loginAs(t, handler, 1, false, cookie)
	if survives(t, cfg, dir, cookie) || survives(t, cfg, dir, plain) {
		t.Fatal("换号登录后被换掉的记住的登录或未勾选的会话被恢复")
	}
	first, _ := loginAs(t, handler, 2, true)
	second, _ := loginAs(t, handler, 2, true, first)
	if survives(t, cfg, dir, first) || !survives(t, cfg, dir, second) {
		t.Fatal("再次记住登录后落盘的应只有新的会话")
	}
	s.auth.mu.Lock()
	s.auth.sessions[tokenHash(second.Value)].expires = time.Now().Add(-time.Minute)
	s.auth.mu.Unlock()
	if status := remoteStatus(handler, 2, second); status != http.StatusUnauthorized {
		t.Fatalf("到期后 %d", status)
	}
	if survives(t, cfg, dir, second) {
		t.Fatal("到期后记住的登录仍被恢复")
	}
	kept, _ := loginAs(t, handler, 3, true)
	changed := cfg
	changed.AdminRememberTimeout = 0
	s.auth.update(changed)
	if status := remoteStatus(handler, 3, kept); status != http.StatusUnauthorized || survives(t, changed, dir, kept) {
		t.Fatalf("改记住登录时长后 %d", status)
	}
}

// TestLogoutOthers 验证退出其他设备撤销除当前会话外的全部会话，本机访问时撤销全部，没有其他会话时也可以调用
func TestLogoutOthers(t *testing.T) {
	cfg := config.Default()
	cfg.AdminAuthEnabled, cfg.AdminPassword = true, "pass"
	s := newAuthServer(t, cfg)
	handler := authHandler(s)
	if status := logoutOthers(handler, 0, nil); status != http.StatusNoContent {
		t.Fatalf("没有会话时退出其他设备 %d", status)
	}
	var cookies []*http.Cookie
	for index := range 4 {
		cookie, _ := loginAs(t, handler, index, index != 3)
		cookies = append(cookies, cookie)
	}
	if status := logoutOthers(handler, 1, cookies[1]); status != http.StatusNoContent {
		t.Fatalf("退出其他设备 %d", status)
	}
	for index, cookie := range cookies {
		want := http.StatusUnauthorized
		if index == 1 {
			want = http.StatusNoContent
		}
		if status := remoteStatus(handler, index, cookie); status != want {
			t.Errorf("退出其他设备后会话 %d: %d", index, status)
		}
	}
	if state := remoteState(t, handler, 1, cookies[1]); state.OtherSessions != 0 || !state.Authenticated {
		t.Fatalf("退出其他设备后的会话状态 %+v", state)
	}
	if status := logoutOthers(handler, 0, nil); status != http.StatusNoContent {
		t.Fatalf("本机退出其他设备 %d", status)
	}
	if status := remoteStatus(handler, 1, cookies[1]); status != http.StatusUnauthorized || len(s.auth.sessions) != 0 {
		t.Fatalf("本机退出其他设备后 %d，剩余会话 %d", status, len(s.auth.sessions))
	}
}
