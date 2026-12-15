package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/api"
	"github.com/Mag1cFall/Antigravity2API/internal/auth"
	"github.com/Mag1cFall/Antigravity2API/internal/config"
	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
	"github.com/Mag1cFall/Antigravity2API/internal/logging"
	"github.com/Mag1cFall/Antigravity2API/internal/prompt"
	"github.com/Mag1cFall/Antigravity2API/internal/requestdb"
	"github.com/Mag1cFall/Antigravity2API/internal/service"
	"github.com/Mag1cFall/Antigravity2API/rules"
)

// newClientPromptServer 创建带风控引擎、账本、日志与服务的管理端：配置经 prepare 修改后写入临时目录里的 .env 再读入运行配置；返回的函数把一份未获准的身份记入待审清单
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
		if _, err := engine.Admit(time.Now().UTC(), intercept.ClientDevice{ID: "dev:kilo-user", Source: "explicit", Label: "kilo-user (10.0.0.8)"}, "gemini-4-pro", system); err == nil {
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

	// 试算：太短的句子不能作为身份，完整句子命中；试算不保存任何配置
	code, _ = call(http.MethodPost, "/api/intercept/client-prompt/test", `{"fingerprint":"`+fingerprint+`","sentences":["are Kilo"]}`)
	if code != http.StatusBadRequest {
		t.Fatalf("短于 10 个字符的身份句应返回 400: %d", code)
	}
	code, payload = call(http.MethodPost, "/api/intercept/client-prompt/test", `{"fingerprint":"`+fingerprint+`","sentences":["  You are Kilo,   a skilled engineer. "]}`)
	if code != http.StatusOK || payload["recognized"] != true {
		t.Fatalf("试算 = %d %s", code, payload)
	}
	if view := s.deps.Intercept.GetClientIdentities(); view.Customized {
		t.Fatal("试算不应保存白名单")
	}
	for _, sentences := range []string{`[""]`, `["   "]`} {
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

// TestAllowClientPrompt 验证放行：选中的句子加入身份白名单并立即生效，记录变为已能识别；删句配置不受影响
func TestAllowClientPrompt(t *testing.T) {
	const rejected = "[system]\nYou are ZCode, an interactive agent\n\n[user]\nFollow the Roo workflow"
	s, record := newClientPromptServer(t, intercept.ClientPromptEnforce, func(cfg *config.Config) {
		cfg.RejectedRules = rejected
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
	view := s.deps.Intercept.GetClientIdentities()
	if !view.Customized || len(view.Identities) != len(intercept.BuiltinClientIdentities())+1 {
		t.Fatalf("白名单应增加一条: %+v", view)
	}
	added := view.Identities[len(view.Identities)-1]
	if added.Name != "Kilo" || added.Sentence != "You are Kilo, a skilled engineer." {
		t.Fatalf("加入的身份 = %+v", added)
	}
	if rules := s.live.Load().RejectedRules; rules != rejected {
		t.Fatalf("放行不应改动删句规则: %q", rules)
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

	// 身份白名单不受 REJECTED_RULES 的环境变量锁定影响
	t.Setenv("REJECTED_RULES", "[system]\nYou are Env Agent")
	t.Run("env does not lock allowlist", func(t *testing.T) {
		s, record := newClientPromptServer(t, intercept.ClientPromptEnforce, nil)
		fingerprint := record("You are Roo, a skilled engineer with a big toolbelt.")
		request := httptest.NewRequest(http.MethodPost, "/api/intercept/client-prompt/allow", strings.NewReader(`{"fingerprint":"`+fingerprint+`","sentences":["You are Roo, a skilled engineer with a big toolbelt."]}`))
		request.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.admin().ServeHTTP(rec, request)
		if rec.Code != http.StatusOK {
			t.Fatalf("环境变量锁定的删句规则不应影响白名单: %d %s", rec.Code, rec.Body.String())
		}
		if view := s.deps.Intercept.GetClientIdentities(); !view.Customized || len(view.Identities) != len(intercept.BuiltinClientIdentities())+1 {
			t.Fatalf("白名单应加入一条: %+v", view)
		}
	})
}

// TestClientIdentitiesUABypassAPI 验证准入 UA 豁免的读取、局部保存、白名单试匹配（含空系统提示）与全关试跑接口
func TestClientIdentitiesUABypassAPI(t *testing.T) {
	const hubUA = "antigravity/hub/2.39.0 (aidev_client; os_type=windows; arch=amd64; cl=1038497264)"
	s, _ := newClientPromptServer(t, intercept.ClientPromptEnforce, nil)
	handler := s.admin()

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

	// 初始视图：默认关闭，预置 You are
	code, payload := call(http.MethodGet, "/api/intercept/client-identities", "")
	if code != http.StatusOK || payload["customized"] != false || payload["ua_bypass_customized"] != false {
		t.Fatalf("初始视图 = %d %s", code, payload)
	}
	bypass, _ := payload["ua_bypass"].(map[string]any)
	keywords, _ := bypass["keywords"].([]any)
	if bypass["enabled"] != false || len(keywords) != 1 || keywords[0] != "You are" {
		t.Fatalf("默认 ua_bypass = %+v", bypass)
	}

	// 空 PUT 应返回 400
	if code, _ := call(http.MethodPut, "/api/intercept/client-identities", `{}`); code != http.StatusBadRequest {
		t.Fatalf("空 PUT 应返回 400: %d", code)
	}

	// 仅更新 ua_bypass，不改动 identities
	code, payload = call(http.MethodPut, "/api/intercept/client-identities", `{"ua_bypass":{"enabled":true,"keywords":["You are","你是"]}}`)
	if code != http.StatusOK || payload["customized"] != false || payload["ua_bypass_customized"] != true {
		t.Fatalf("仅更新 ua_bypass 后的视图 = %d %s", code, payload)
	}

	// 仅更新 identities，保留已保存的 ua_bypass
	code, payload = call(http.MethodPut, "/api/intercept/client-identities", `{"identities":[{"name":"Kilo","sentence":"You are Kilo, a skilled engineer."}]}`)
	if code != http.StatusOK || payload["customized"] != true {
		t.Fatalf("仅更新 identities 后的视图 = %d %s", code, payload)
	}
	bypass, _ = payload["ua_bypass"].(map[string]any)
	if bypass["enabled"] != true {
		t.Fatalf("更新 identities 不应重置 ua_bypass: %+v", bypass)
	}

	// 试匹配：标准 UA + 空系统提示 → UA 豁免跳过准入
	code, payload = call(http.MethodPost, "/api/intercept/client-identities/test", `{"user_agent":"`+hubUA+`","system":""}`)
	if code != http.StatusOK || payload["admitted"] != true || payload["ua_bypassed"] != true || payload["matched"] != false || payload["ua_matched"] != true {
		t.Fatalf("标准 UA + 空系统提示试匹配 = %d %s", code, payload)
	}

	// 试匹配：标准 UA + 含触发词的未知身份 → 回落白名单后未命中
	code, payload = call(http.MethodPost, "/api/intercept/client-identities/test", `{"user_agent":"`+hubUA+`","system":"You are Roo, a skilled engineer."}`)
	if code != http.StatusOK || payload["admitted"] != false || payload["ua_bypassed"] != false || payload["trigger_keyword"] != "You are" {
		t.Fatalf("标准 UA 命中触发词试匹配 = %d %s", code, payload)
	}

	// 试匹配：标准 UA + 含触发词的已知身份 → 回落白名单后命中 Kilo
	code, payload = call(http.MethodPost, "/api/intercept/client-identities/test", `{"user_agent":"`+hubUA+`","system":"You are Kilo, a skilled engineer. Follow the plan."}`)
	identity, _ := payload["identity"].(map[string]any)
	if code != http.StatusOK || payload["admitted"] != true || payload["matched"] != true || payload["ua_bypassed"] != false || payload["trigger_keyword"] != "You are" || identity["name"] != "Kilo" {
		t.Fatalf("标准 UA 回落命中白名单 = %d %s", code, payload)
	}

	// 全关试跑接口：带 user_agent 命中 UA 豁免
	code, payload = call(http.MethodPost, "/api/intercept/test", `{"model":"gemini-4-pro","user_agent":"`+hubUA+`","system":"","user":"hello","has_tools":false}`)
	if code != http.StatusOK || payload["blocked"] != false {
		t.Fatalf("全关试跑 UA 豁免 = %d %s", code, payload)
	}
	steps, _ := payload["steps"].([]any)
	lastStep, _ := steps[len(steps)-1].(map[string]any)
	if lastStep["gate"] != intercept.GateClientPrompt || lastStep["status"] != "passed" || lastStep["detail"] != "ua-bypass" {
		t.Fatalf("全关试跑第 6 步 = %+v", lastStep)
	}
}

// TestPublicHTTPAdmissionUABypass 验证公开 HTTP 入口经 recordPublic -> ResolveDevice -> Generate -> Admit 的端到端 UA 豁免链路
func TestPublicHTTPAdmissionUABypass(t *testing.T) {
	const hubUA = "antigravity/hub/2.39.0 (aidev_client; os_type=windows; arch=amd64; cl=1038497264)"
	s, _ := newClientPromptServer(t, intercept.ClientPromptEnforce, nil)
	if _, err := s.deps.Intercept.SaveClientUABypass(intercept.ClientUABypass{Enabled: true, Keywords: []string{"You are"}}); err != nil {
		t.Fatal(err)
	}
	public := s.recordPublic(api.NewHandler(recordingService{Service: s.deps.Service, server: s}, api.Options{
		APIKeys: func() []string { return nil },
	}))

	send := func(ua, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		rec := httptest.NewRecorder()
		public.ServeHTTP(rec, req)
		return rec
	}

	// 1) 标准 Antigravity UA + 无 system 消息 → 跳过客户端准入（后续因测试池无账户返回非 400 的 503，而不是客户端准入 400）
	rec := send(hubUA, `{"model":"gemini-2.5-flash","messages":[{"role":"user","content":"hello"}]}`)
	if rec.Code == http.StatusBadRequest {
		t.Fatalf("标准 UA + 空系统提示应跳过客户端准入，不应被 400 拦下: %d %s", rec.Code, rec.Body.String())
	}

	// 2) 标准 Antigravity UA + 第三方 system 消息含 "You are" → 回落白名单被 400 拦下
	rec = send(hubUA, `{"model":"gemini-2.5-flash","messages":[{"role":"system","content":"You are Kilo, a skilled engineer."},{"role":"user","content":"hello"}]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("标准 UA 命中触发词 You are 应回落白名单返回 400: %d %s", rec.Code, rec.Body.String())
	}

	// 3) 非标准 UA + 无 system 消息 → 不豁免，被 400 拦下
	rec = send("curl/8.7.1", `{"model":"gemini-2.5-flash","messages":[{"role":"user","content":"hello"}]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非标准 UA + 空系统提示应被客户端准入返回 400: %d %s", rec.Code, rec.Body.String())
	}
}
