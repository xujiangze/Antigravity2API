package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Mag1cFall/Antigravity2API/internal/auth"
	"github.com/Mag1cFall/Antigravity2API/internal/config"
	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
	"github.com/Mag1cFall/Antigravity2API/internal/logging"
	"github.com/Mag1cFall/Antigravity2API/internal/prompt"
	"github.com/Mag1cFall/Antigravity2API/internal/requestdb"
	"github.com/Mag1cFall/Antigravity2API/internal/service"
	"github.com/Mag1cFall/Antigravity2API/rules"
)

// newClientPromptServer 创建带风控引擎、账本、日志与服务的管理端：配置经 prepare 修改后写入临时目录里的 .env 再读入运行配置；返回的函数把一份未被识别的系统提示记入待审清单
func newClientPromptServer(t *testing.T, mode string, prepare func(*config.Config)) (*server, func(string) string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	cfg := config.Default()
	cfg.RuntimeDir, cfg.AuthDir = filepath.Join(dir, "runtime"), filepath.Join(dir, "auth")
	if prepare != nil {
		prepare(&cfg)
	}
	if err := cfg.Save(config.File); err != nil {
		t.Fatalf("save config failed: %v", err)
	}
	cfg, err := config.Load(config.File)
	if err != nil {
		t.Fatalf("load config failed: %v", err)
	}
	live := &atomic.Pointer[config.Config]{}
	live.Store(&cfg)
	policy := cfg.InterceptPolicy()
	policy.ClientPrompt = mode
	engine, err := intercept.Open(":memory:", policy)
	if err != nil {
		t.Fatalf("Open intercept failed: %v", err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	ledger, err := requestdb.Open(filepath.Join(dir, "requests.db"))
	if err != nil {
		t.Fatalf("Open ledger failed: %v", err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	logger, err := logging.New(filepath.Join(dir, "logs"), "info", "text", false, 10)
	if err != nil {
		t.Fatalf("new logger failed: %v", err)
	}
	store, err := auth.Open(cfg.AuthDir, nil)
	if err != nil {
		t.Fatalf("open auth store failed: %v", err)
	}
	svc, err := service.New(store, service.Options{Live: live, Ledger: ledger, Intercept: engine})
	if err != nil {
		t.Fatalf("new service failed: %v", err)
	}
	s := &server{
		live: live, boot: cfg, ledger: ledger, auth: newAdminAuth(cfg, dir), events: newHub(),
		deps: Deps{Intercept: engine, Ledger: ledger, Logger: logger, Service: svc},
	}
	s.rejected = newRejectedFeed(s)
	t.Cleanup(func() {
		if builtin, err := prompt.ParseRejected(string(rules.Rejected)); err == nil {
			prompt.SetRejected(builtin)
		}
	})
	record := func(system string) string {
		t.Helper()
		if _, err := engine.Check(intercept.CheckInput{
			Device:          intercept.ClientDevice{ID: "dev:kilo-user", Source: "explicit", Label: "kilo-user (10.0.0.8)"},
			Model:           "gemini-4-pro",
			ClientPrompt:    &intercept.ClientPrompt{System: system},
			SanitizedSystem: system,
		}); err == nil {
			t.Fatalf("系统提示 %q 应被拦截", system)
		}
		items, _ := engine.ListPromptMisses("", "", 10, 0)
		if len(items) != 1 {
			t.Fatalf("待审清单应有 1 条: %+v", items)
		}
		return items[0].Fingerprint
	}
	return s, record
}

// TestClientPromptEndpoints 验证待审清单接口：列表、单条全文、试算、删除与清空
func TestClientPromptEndpoints(t *testing.T) {
	s, record := newClientPromptServer(t, intercept.ClientPromptEnforce, nil)
	handler := s.admin()
	fingerprint := record("You are Kilo, a skilled engineer. Follow the plan.")
	if prompt.Recognized("You are Kilo, a skilled engineer. Follow the plan.") {
		t.Fatal("默认规则不应识别这份系统提示")
	}

	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		var request *http.Request
		if body == "" {
			request = httptest.NewRequest(method, path, nil)
		} else {
			request = httptest.NewRequest(method, path, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s %s 返回的不是 JSON: %d %s", method, path, rec.Code, rec.Body.String())
		}
		return rec.Code, payload
	}

	code, payload := call(http.MethodGet, "/api/intercept/client-prompt", "")
	items, _ := payload["items"].([]any)
	if code != http.StatusOK || payload["total"] != float64(1) || len(items) != 1 {
		t.Fatalf("列表 = %d %s", code, payload)
	}
	item, _ := items[0].(map[string]any)
	if item["fingerprint"] != fingerprint || item["recognized"] != false || item["hit_count"] != float64(1) || item["caller"] != "kilo-user (10.0.0.8)" {
		t.Fatalf("列表项 = %s", item)
	}
	if _, leaked := item["prompt"]; leaked {
		t.Fatalf("列表不应带系统提示全文: %s", item)
	}
	if _, refreshing := payload["refreshing"]; !refreshing {
		t.Fatalf("列表应带 refreshing: %s", payload)
	}

	code, payload = call(http.MethodGet, "/api/intercept/client-prompt/"+fingerprint, "")
	if code != http.StatusOK || payload["text"] != "You are Kilo, a skilled engineer. Follow the plan." {
		t.Fatalf("单条 = %d %s", code, payload)
	}
	if sentences, _ := payload["sentences"].([]any); len(sentences) != 2 || sentences[0] != "You are Kilo, a skilled engineer." {
		t.Fatalf("开头的几句 = %s", payload["sentences"])
	}
	if code, _ := call(http.MethodGet, "/api/intercept/client-prompt/missing", ""); code != http.StatusNotFound {
		t.Fatalf("不存在的记录应返回 404: %d", code)
	}

	// 试算：只选半句时识别不了，选整句后能识别并删去这一句；试算不保存任何配置
	code, payload = call(http.MethodPost, "/api/intercept/client-prompt/test", `{"fingerprint":"`+fingerprint+`","sentences":["are Kilo"]}`)
	if code != http.StatusOK || payload["recognized"] != false {
		t.Fatalf("短于 11 个字符的命中不算识别: %d %s", code, payload)
	}
	code, payload = call(http.MethodPost, "/api/intercept/client-prompt/test", `{"fingerprint":"`+fingerprint+`","sentences":["  You are Kilo,   a skilled engineer. "]}`)
	dropped, _ := payload["dropped"].([]any)
	if code != http.StatusOK || payload["recognized"] != true || len(dropped) != 1 || dropped[0] != "You are Kilo, a skilled engineer." {
		t.Fatalf("试算 = %d %s", code, payload)
	}
	if prompt.Recognized("You are Kilo, a skilled engineer. Follow the plan.") || s.live.Load().RejectedRules != config.Default().RejectedRules {
		t.Fatal("试算不应改动生效的规则或已保存的配置")
	}
	for _, sentences := range []string{`["! comment"]`, `["/regex/"]`, `["   "]`} {
		if code, _ := call(http.MethodPost, "/api/intercept/client-prompt/test", `{"fingerprint":"`+fingerprint+`","sentences":`+sentences+`}`); code != http.StatusBadRequest {
			t.Fatalf("句子 %s 应返回 400: %d", sentences, code)
		}
	}
	if code, _ := call(http.MethodPost, "/api/intercept/client-prompt/test", `{"fingerprint":"missing","sentences":["You are Kilo, a skilled engineer"]}`); code != http.StatusNotFound {
		t.Fatalf("试算不存在的记录应返回 404: %d", code)
	}

	code, payload = call(http.MethodDelete, "/api/intercept/client-prompt", "")
	if code != http.StatusOK || payload["cleared"] != float64(1) {
		t.Fatalf("清空 = %d %s", code, payload)
	}
	code, _ = call(http.MethodDelete, "/api/intercept/client-prompt/"+fingerprint, "")
	if code != http.StatusNotFound {
		t.Fatalf("删除不存在的记录应返回 404: %d", code)
	}
	fingerprint = record("You are Kilo, a skilled engineer. Follow the plan.")
	if code, payload = call(http.MethodDelete, "/api/intercept/client-prompt/"+fingerprint, ""); code != http.StatusOK || payload["deleted"] != true {
		t.Fatalf("删除 = %d %s", code, payload)
	}
}

// TestAllowClientPrompt 验证放行：选中的句子加进自定义规则的 [system] 节并立即生效，记录变为已能识别；规则由环境变量决定时拒绝
func TestAllowClientPrompt(t *testing.T) {
	s, record := newClientPromptServer(t, intercept.ClientPromptEnforce, func(cfg *config.Config) {
		cfg.RejectedRules = "[system]\nYou are ZCode, an interactive agent\n\n[user]\nFollow the Roo workflow"
	})
	handler := s.admin()
	const system = "You are Kilo, a skilled engineer. Follow the plan.\nFollow the Roo workflow."
	fingerprint := record(system)

	post := func(body string) (int, map[string]any) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/intercept/client-prompt/allow", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("返回的不是 JSON: %d %s", rec.Code, rec.Body.String())
		}
		return rec.Code, payload
	}

	code, payload := post(`{"fingerprint":"` + fingerprint + `","sentences":["  You are Kilo,   a skilled engineer.",""],"label":" Kilo "}`)
	if code != http.StatusOK || payload["recognized"] != true {
		t.Fatalf("放行 = %d %s", code, payload)
	}
	want := "[system]\nYou are ZCode, an interactive agent\n\n! Kilo\nYou are Kilo, a skilled engineer.\n[user]\nFollow the Roo workflow"
	if rules := s.live.Load().RejectedRules; rules != want {
		t.Fatalf("自定义规则 = %q，应为 %q", rules, want)
	}
	// 系统提示同时按 [system] 与 [user] 规则删句：放行加入的那句与原本就在 [user] 节的那句都被删去
	cleaned, _ := prompt.Sanitize(system, nil)
	if !prompt.Recognized(system) || cleaned != "Follow the plan.\n" {
		t.Fatalf("放行后应立即识别并删去加入的那句: recognized=%t cleaned=%q", prompt.Recognized(system), cleaned)
	}
	saved, err := config.Load(config.File)
	if err != nil || saved.RejectedRules != want {
		t.Fatalf(".env 中的自定义规则 = %q err=%v", saved.RejectedRules, err)
	}
	if _, err := os.Stat(config.File); err != nil {
		t.Fatalf(".env 应已写入: %v", err)
	}
	items, _ := s.deps.Intercept.ListPromptMisses("", "recognized", 10, 0)
	if len(items) != 1 || items[0].Fingerprint != fingerprint {
		t.Fatalf("记录应已变为可识别: %+v", items)
	}
	if code, _ := post(`{"fingerprint":"` + fingerprint + `","sentences":["   "]}`); code != http.StatusBadRequest {
		t.Fatalf("没有可加入的句子应返回 400: %d", code)
	}
	if code, _ := post(`{"fingerprint":"missing","sentences":["You are Kilo, a skilled engineer."]}`); code != http.StatusNotFound {
		t.Fatalf("放行不存在的记录应返回 404: %d", code)
	}

	// REJECTED_RULES 由进程环境变量决定时不能修改
	t.Setenv("REJECTED_RULES", "[system]\nYou are Env Agent")
	t.Run("env locked", func(t *testing.T) {
		s, record := newClientPromptServer(t, intercept.ClientPromptEnforce, nil)
		fingerprint := record("You are Roo, a skilled engineer with a toolbelt.")
		request := httptest.NewRequest(http.MethodPost, "/api/intercept/client-prompt/allow", strings.NewReader(`{"fingerprint":"`+fingerprint+`","sentences":["You are Roo, a skilled engineer with a toolbelt."]}`))
		request.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.admin().ServeHTTP(rec, request)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "REJECTED_RULES") {
			t.Fatalf("环境变量锁定时应返回 400: %d %s", rec.Code, rec.Body.String())
		}
		if _, total := s.deps.Intercept.ListPromptMisses("", "", 10, 0); total != 1 {
			t.Fatalf("规则未变，记录应仍未识别: %d", total)
		}
	})
}
