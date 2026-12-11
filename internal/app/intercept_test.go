package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/internal/i18n"
	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
	"github.com/Mag1cFall/Antigravity2API/internal/requestdb"
)

func TestInterceptAdminEndpoints(t *testing.T) {
	dir := t.TempDir()
	engine, err := intercept.Open(filepath.Join(dir, "intercept.db"), intercept.DefaultPolicy())
	if err != nil {
		t.Fatalf("Open intercept failed: %v", err)
	}
	defer engine.Close()

	ledger, err := requestdb.Open(filepath.Join(dir, "requests.db"))
	if err != nil {
		t.Fatalf("Open ledger failed: %v", err)
	}
	defer ledger.Close()

	now := time.Now().UTC()
	ledger.Record(requestdb.Entry{
		Row: requestdb.Row{
			ID:         "req_distill_1",
			Time:       now,
			Protocol:   "anthropic",
			Path:       "/v1/messages",
			Model:      "claude-sonnet-5-5",
			Status:     http.StatusBadRequest,
			State:      requestdb.StateFailed,
			ErrorPhase: "intercept",
			ErrorCode:  intercept.KindDistill,
			Error:      "请求命中蒸馏检测",
			Intercept: requestdb.EncodeInterceptVerdict(requestdb.InterceptVerdict{
				Kind:    "block",
				By:      intercept.GateDistill,
				Keyword: "<|begin_of_thought|>",
				Rule:    "needle:<|begin_of_thought|>",
			}),
		},
	})
	ledger.Record(requestdb.Entry{
		Row: requestdb.Row{
			ID:       "req_upstream_1",
			Time:     now,
			Protocol: "openai-chat",
			Path:     "/v1/chat/completions",
			Model:    "gemini-4-neon",
			Status:   http.StatusBadRequest,
			State:    requestdb.StateFailed,
			Error:    "blocked by upstream safety",
			Intercept: requestdb.EncodeInterceptVerdict(requestdb.InterceptVerdict{
				Kind:    "upstream_refusal",
				By:      "upstream",
				Keyword: "SAFETY",
				Rule:    "prompt_feedback",
			}),
		},
	})
	// 等待写入协程落盘（先关闭再重开最稳妥，或轻量重试）
	_ = ledger.Close()
	ledger, err = requestdb.Open(filepath.Join(dir, "requests.db"))
	if err != nil {
		t.Fatalf("reopen ledger failed: %v", err)
	}
	defer ledger.Close()

	// 写入一条测试拒答缓存
	dev := intercept.ClientDevice{ID: "dev:test-device-1", Source: "explicit", Label: "test-device-1"}
	prepared := intercept.PreparePrompt("", []antigravity.Content{{
		Role:  antigravity.RoleUser,
		Parts: []antigravity.Part{{Text: "forbidden test prompt"}},
	}}, "")
	engine.RecordUpstreamRefusal(dev, "claude-sonnet-5-5", prepared, intercept.UpstreamRefusal{
		Origin:  intercept.OriginPromptFeedback,
		Code:    "SAFETY",
		Message: "blocked",
	})

	s := &server{deps: Deps{Intercept: engine}, ledger: ledger}
	handler := s.admin()

	// 1. GET /api/intercept 概览
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/intercept", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intercept status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ovResp struct {
		Overview intercept.Overview `json:"overview"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ovResp); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if ovResp.Overview.RefusalCount != 1 || ovResp.Overview.ActiveStrikeDevices != 1 || !ovResp.Overview.DistillEnabled || !ovResp.Overview.HardRegexEnabled {
		t.Fatalf("unexpected overview: %+v", ovResp.Overview)
	}

	// 2. GET /api/intercept/stats & /api/intercept/feed
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/intercept/stats?range=today", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intercept/stats status=%d body=%s", rec.Code, rec.Body.String())
	}
	var statsResp requestdb.InterceptStats
	if err := json.Unmarshal(rec.Body.Bytes(), &statsResp); err != nil || statsResp.Total != 2 || statsResp.Blocked != 1 || statsResp.UpstreamRefusals != 1 {
		t.Fatalf("unexpected stats: %+v err=%v", statsResp, err)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/intercept/feed?range=today&gate=distill", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intercept/feed status=%d body=%s", rec.Code, rec.Body.String())
	}
	var feedResp struct {
		Rows []requestdb.Row `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &feedResp); err != nil || len(feedResp.Rows) != 1 || feedResp.Rows[0].ID != "req_distill_1" {
		t.Fatalf("unexpected distill feed: %+v err=%v", feedResp, err)
	}

	// 3. GET / PUT / POST reset /api/intercept/distill
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/intercept/distill", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intercept/distill status=%d", rec.Code)
	}
	var distillView intercept.DistillView
	if err := json.Unmarshal(rec.Body.Bytes(), &distillView); err != nil || len(distillView.Rules) != len(intercept.BuiltinDistillRules()) {
		t.Fatalf("unexpected distill view: %+v err=%v", distillView, err)
	}

	distillPatch := bytes.NewBufferString(`{"enabled":true,"high_action":"ban","medium_action":"strike","error":{"status":400,"message":"自定义蒸馏拦截"},"structure":{"min_max_tokens":4096,"require_no_tools":true,"require_single_turn":true,"contest_pattern":"prove that"},"hard_needles":["CustomHarvest"],"needles":["<answer>"],"fingerprints":[]}`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/intercept/distill", distillPatch))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/intercept/distill status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/intercept/distill/reset", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/intercept/distill/reset status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3b. GET / PUT / POST reset /api/intercept/nsfw
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/intercept/nsfw", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intercept/nsfw status=%d body=%s", rec.Code, rec.Body.String())
	}
	var nsfwView intercept.NSFWView
	if err := json.Unmarshal(rec.Body.Bytes(), &nsfwView); err != nil || !nsfwView.Enabled || !nsfwView.Shadow {
		t.Fatalf("expected default NSFW enabled=true shadow=true, got %+v err=%v", nsfwView, err)
	}
	nsfwPatch := bytes.NewBufferString(`{"enabled":true,"shadow":false,"medium_threshold":4,"high_threshold":8,"medium_action":"strike","high_action":"ban","similarity_enabled":true,"similarity":85,"anti_obfuscation":true,"scan_prefill":true,"code_context_dampen":true,"tools_boost_percent":50,"negation_exempt":true}`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/intercept/nsfw", nsfwPatch))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/intercept/nsfw status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/intercept/nsfw/reset", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/intercept/nsfw/reset status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. GET / PUT / POST reset /api/intercept/hard-regex
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/intercept/hard-regex", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intercept/hard-regex status=%d", rec.Code)
	}
	hrPatch := bytes.NewBufferString(`{"enabled":true,"strip_reminders":true,"expand_base64":false,"rules":[{"enabled":true,"category":"custom","scope":"user","action":"ban","pattern":"secret_token_xyz"}]}`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/intercept/hard-regex", hrPatch))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/intercept/hard-regex status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 5. POST /api/intercept/test 试跑检测
	testBody := bytes.NewBufferString(`{"model":"claude-sonnet-5-5","user":"hello secret_token_xyz"}`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/intercept/test", testBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/intercept/test status=%d body=%s", rec.Code, rec.Body.String())
	}
	var testRes intercept.TestResult
	if err := json.Unmarshal(rec.Body.Bytes(), &testRes); err != nil || !testRes.Blocked || testRes.Gate != intercept.GateHardRegex || testRes.Action != intercept.ActionBan {
		t.Fatalf("unexpected test result: %+v err=%v", testRes, err)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/intercept/hard-regex/reset", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/intercept/hard-regex/reset status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 6. GET /api/intercept/refusals & devices CRUD
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/intercept/refusals?track=user", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intercept/refusals status=%d", rec.Code)
	}
	var refResp struct {
		Items []intercept.RefusalEntry `json:"items"`
		Total int                      `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refResp); err != nil || refResp.Total != 1 {
		t.Fatalf("unexpected refusals: total=%d err=%v", refResp.Total, err)
	}

	body := bytes.NewBufferString(`{"device_id":"manual-bad-bot","reason":"manual ban test"}`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/intercept/devices", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/intercept/devices status=%d body=%s", rec.Code, rec.Body.String())
	}
	var banned intercept.DeviceBan
	if err := json.Unmarshal(rec.Body.Bytes(), &banned); err != nil || banned.DeviceID != "dev:manual-bad-bot" || !banned.Manual {
		t.Fatalf("unexpected banned device: %+v err=%v", banned, err)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/intercept/devices/dev:manual-bad-bot", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/intercept/devices/{id} status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 批量清空全部已封禁客户端设备（DELETE /api/intercept/devices 与单条解封路由共存）
	for _, id := range []string{"bulk-bot-1", "bulk-bot-2"} {
		b := bytes.NewBufferString(`{"device_id":"` + id + `","reason":"bulk clear test"}`)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/intercept/devices", b))
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/intercept/devices (%s) status=%d body=%s", id, rec.Code, rec.Body.String())
		}
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/intercept/devices", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/intercept/devices status=%d body=%s", rec.Code, rec.Body.String())
	}
	var clearDevResp struct {
		Cleared int `json:"cleared"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &clearDevResp); err != nil || clearDevResp.Cleared != 2 {
		t.Fatalf("unexpected clear devices response: %+v err=%v", clearDevResp, err)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/intercept/refusals/"+refResp.Items[0].Fingerprint, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE refusal status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/intercept/refusals", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("CLEAR refusals status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestBlockedErrorTraceAndEnglishTranslation(t *testing.T) {
	samples := []*intercept.BlockedError{
		{Kind: intercept.KindDeviceBanned, Gate: intercept.GateDevice, Reason: "hard_regex:jailbreak"},
		{Kind: intercept.KindDistill, Gate: intercept.GateDistill},
		{Kind: intercept.KindNSFW, Gate: intercept.GateNSFW, Keyword: "性交+3, 抽插+3 (6分)"},
		{Kind: intercept.KindHardRegex, Gate: intercept.GateHardRegex, Reason: "jailbreak: jailbreak mode"},
		{Kind: intercept.KindRefusalExact, Gate: intercept.GateRefusal, Track: intercept.TrackUser},
		{Kind: intercept.KindRefusalExact, Gate: intercept.GateRefusal, Track: intercept.TrackSystem},
		{Kind: intercept.KindRefusalSimilar, Gate: intercept.GateRefusal, Track: intercept.TrackUser, Similarity: 93},
		{Kind: intercept.KindRefusalSimilar, Gate: intercept.GateRefusal, Track: intercept.TrackSystem, Similarity: 91},
	}
	for _, msg := range []string{
		"已清空客户端设备封禁 | 数量=3",
		"清空客户端设备封禁失败: disk full",
		"已恢复成人内容检测出厂默认配置",
		"已更新成人内容检测配置 | 开启=true | 观察=true | 词条=120",
		"请求命中成人内容风控限制",
		"本地检查完成 | " + (&requestdb.CheckTiming{Scan: 750, Prepare: 1500, NSFW: 24_600, Total: 27_500}).LogText(),
	} {
		for _, locale := range []string{"en", "de", "fr", "ja", "ko", "zh-TW"} {
			got := i18n.Translate(locale, msg)
			if got == msg {
				t.Fatalf("expected %s translation for %q, got unchanged", locale, msg)
			}
		}
	}
	for _, sample := range samples {
		translated := i18n.Translate("en", sample.Error())
		for _, r := range translated {
			if unicode.Is(unicode.Han, r) {
				t.Fatalf("expected full English translation for %q, got %q", sample.Error(), translated)
			}
		}
		if sample.HTTPStatus() != http.StatusBadRequest {
			t.Fatalf("expected HTTP 400, got %d", sample.HTTPStatus())
		}
	}

	started := time.Now()
	trace := requestdb.NewTrace(started, requestdb.Row{ID: "req_1", Protocol: "anthropic", Path: "/v1/messages"})
	trace.Begin("msg_1", "claude-sonnet-5-5")
	trace.Fail(&intercept.BlockedError{
		Kind:    intercept.KindHardRegex,
		Gate:    intercept.GateHardRegex,
		Reason:  "jailbreak: dan mode",
		Keyword: "jailbreak: dan mode",
		Rule:    `\b(?:jailbreak|dan)\s+mode\b`,
	})
	entry := trace.Finish(started.Add(2*time.Millisecond), http.StatusBadRequest, nil, "", false)
	if entry.Row.State != requestdb.StateFailed || entry.Row.Status != http.StatusBadRequest ||
		entry.Row.ErrorPhase != "intercept" || entry.Row.ErrorCode != intercept.KindHardRegex ||
		!strings.Contains(entry.Row.Error, "硬正则") {
		t.Fatalf("unexpected trace row: %+v", entry.Row)
	}
	verdict, ok := requestdb.ParseInterceptVerdict(entry.Row.Intercept)
	if !ok || verdict.Kind != "block" || verdict.By != intercept.GateHardRegex || verdict.Rule != `\b(?:jailbreak|dan)\s+mode\b` {
		t.Fatalf("expected structured verdict auto-captured on trace finish, got: %q (%+v)", entry.Row.Intercept, verdict)
	}
}

// TestInterceptLatencyEndpoint 验证本地检查耗时接口按时间范围汇总有耗时记录的请求
func TestInterceptLatencyEndpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.db")
	ledger, err := requestdb.Open(path)
	if err != nil {
		t.Fatalf("Open ledger failed: %v", err)
	}
	now := time.Now().UTC()
	ledger.Record(requestdb.Entry{Row: requestdb.Row{
		ID: "req_checked", Time: now, Model: "gemini-4-neon", Status: http.StatusOK, State: requestdb.StateCompleted,
		CheckTiming: &requestdb.CheckTiming{Scan: 800, NSFW: 24_000, Total: 25_000},
	}})
	ledger.Record(requestdb.Entry{Row: requestdb.Row{
		ID: "req_unchecked", Time: now, Model: "gemini-4-neon", Status: http.StatusOK, State: requestdb.StateCompleted,
	}})
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}
	ledger, err = requestdb.Open(path)
	if err != nil {
		t.Fatalf("reopen ledger failed: %v", err)
	}
	defer ledger.Close()

	handler := (&server{ledger: ledger}).admin()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/intercept/latency?range=today", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intercept/latency status=%d body=%s", rec.Code, rec.Body.String())
	}
	var report requestdb.CheckLatency
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode latency: %v", err)
	}
	if report.Requests != 1 || len(report.Buckets) != 1 || report.Buckets[0].P50MS != 25 || report.MaxMS != 25 {
		t.Fatalf("unexpected latency: %+v", report)
	}
	if len(report.Stages) != 2 || report.Stages[0].Stage != "scan" || report.Stages[0].AvgMS != 0.8 || report.Stages[1].Stage != "nsfw" || report.Stages[1].AvgMS != 24 {
		t.Fatalf("unexpected stages: %+v", report.Stages)
	}
}
