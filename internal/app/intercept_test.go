package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	engine, err := intercept.Open(":memory:", intercept.DefaultPolicy())
	if err != nil {
		t.Fatalf("Open intercept failed: %v", err)
	}
	defer engine.Close()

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

	s := &server{deps: Deps{Intercept: engine}}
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
	if ovResp.Overview.RefusalCount != 1 || ovResp.Overview.ActiveStrikeDevices != 1 {
		t.Fatalf("unexpected overview: %+v", ovResp.Overview)
	}

	// 2. GET /api/intercept/refusals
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

	// 3. POST /api/intercept/devices 手动封禁 + DELETE 解封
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
		t.Fatalf("DELETE /api/intercept/devices status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. DELETE /api/intercept/refusals/{fingerprint}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/intercept/refusals/"+refResp.Items[0].Fingerprint, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE refusal status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 5. DELETE /api/intercept/refusals 清空
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/intercept/refusals", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("CLEAR refusals status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestBlockedErrorTraceAndEnglishTranslation(t *testing.T) {
	samples := []*intercept.BlockedError{
		{Kind: intercept.KindDeviceBanned, Reason: "hard_rule:jailbreak"},
		{Kind: intercept.KindHardRule, Reason: "jailbreak: jailbreak mode"},
		{Kind: intercept.KindRefusalExact, Track: intercept.TrackUser},
		{Kind: intercept.KindRefusalExact, Track: intercept.TrackSystem},
		{Kind: intercept.KindRefusalSimilar, Track: intercept.TrackUser, Similarity: 93},
		{Kind: intercept.KindRefusalSimilar, Track: intercept.TrackSystem, Similarity: 91},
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
	trace.Fail(&intercept.BlockedError{Kind: intercept.KindHardRule, Reason: "jailbreak: dan mode"})
	entry := trace.Finish(started.Add(2*time.Millisecond), http.StatusBadRequest, nil, "", false)
	if entry.Row.State != requestdb.StateFailed || entry.Row.Status != http.StatusBadRequest ||
		entry.Row.ErrorPhase != "intercept" || entry.Row.ErrorCode != intercept.KindHardRule ||
		!strings.Contains(entry.Row.Error, "硬规则") {
		t.Fatalf("unexpected trace row: %+v", entry.Row)
	}
}
