package app

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/internal/api"
	"github.com/Mag1cFall/Antigravity2API/internal/config"
	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
	"github.com/Mag1cFall/Antigravity2API/internal/requestdb"
)

type passthroughStub struct {
	scopeStubService
	calls []antigravity.GenerateRequest
}

func (s *passthroughStub) Generate(ctx context.Context, req antigravity.GenerateRequest) (<-chan antigravity.Event, error) {
	s.calls = append(s.calls, req)
	trace := requestdb.TraceFrom(ctx)
	trace.AddAttempt(requestdb.Attempt{Status: 200, UsageUnknown: true})
	if req.Model == "failed" {
		return nil, &antigravity.UpstreamError{Status: 429, RetryAfter: "9", Body: []byte(`{"error":{"code":429,"message":"private-text","extra":42}}`)}
	}
	ch := make(chan antigravity.Event, 2)
	ch <- antigravity.Event{Kind: antigravity.EventText, Gemini: json.RawMessage(`{"candidates":[{"content":{"parts":[{"text":"private-text","future":9007199254740993}]}}],"responseId":"original"}`)}
	if req.Model == "eof" {
		ch <- antigravity.Event{Kind: antigravity.EventError, Err: antigravity.ErrIncompleteStream}
	}
	close(ch)
	return ch, nil
}

func TestGeminiPassthroughIsolatesRoutesAndNeverPersistsBodies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.db")
	ledger, err := requestdb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ledger.Close() })
	ledger.SetBodyCapture(true) // 标准模式即使显式保存正文，也不能影响透传和失败路径。
	cfg := config.Default()
	cfg.APIKeys = []string{"test-key"}
	cfg.APIKeyAccounts = map[string][]string{"test-key": {"one"}}
	cfg.InterceptClientPrompt = intercept.ClientPromptOff
	cfg.GeminiPassthrough = true
	srv := &server{live: new(atomic.Pointer[config.Config]), ledger: ledger, events: newHub()}
	srv.live.Store(&cfg)
	stub := &passthroughStub{}
	stub.modelsByAccount = map[string][]antigravity.Model{"one": {{ID: "first"}}, "two": {{ID: "hidden"}}}
	standard := cfg
	standard.GeminiPassthrough = false
	flip := false
	handler := srv.access(srv.recordPublic(api.NewHandler(recordingService{Service: stub, server: srv}, api.Options{
		APIKeys: func() []string { return srv.live.Load().APIKeys },
		WaitLaunch: func(context.Context) {
			if flip {
				srv.live.Store(&standard)
			}
		},
	})))
	var ids []string
	send := func(method, path, body, key string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if path == "/v1/models" {
			req.Header.Set("Authorization", "Bearer "+key)
		} else {
			req.Header.Set("x-goog-api-key", key)
		}
		req.Header.Set("User-Agent", "antigravity/hub/1.2.3 (aidev_client; os_type=darwin; arch=arm64; cl=42)")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		if method == "POST" && key != "" {
			ids = append(ids, w.Header().Get("X-Request-ID"))
		}
		return w
	}
	identity := intercept.BuiltinClientIdentities()[0].Sentence
	body := `{"systemInstruction":{"parts":[{"text":"` + identity + `"}]},"contents":[{"role":"user","parts":[{"text":"private-text"},{"fileData":{"fileUri":"files/not-local"}}]}],"cachedContent":"cachedContents/not-local","unknown_object":{"my_key":1},"generationConfig":{"candidateCount":2},"tools":[{"functionDeclarations":[{"name":"x","parametersJsonSchema":{"type":"object"}}]}]}`
	const generate = "/v1beta/models/first:generateContent"
	send("POST", generate, body, "", 403)
	send("GET", "/v1/models", "", "test-key", 404)
	for _, p := range []string{"/v1/chat/completions", "/v1/messages", "/v1/responses", "/v1beta/interactions", "/v1beta/cachedContents", "/upload/v1beta/files", "/v1beta/models/first:other"} {
		send("POST", p, body, "test-key", 404)
	}
	for _, p := range []string{"/v1beta/files", "/media/old", "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"} {
		send("GET", p, "", "test-key", 404)
	}
	list := send("GET", "/v1beta/models", "", "test-key", 200).Body.String()
	if strings.Contains(list, "hidden") || !strings.Contains(list, "models/first") {
		t.Fatal(list)
	}
	for _, invalid := range []string{`{}`, `{"contents":[{"role":"user","parts":[{"text":"` + identity + `"}]}]}`, `{"systemInstruction":{"parts":[{"text":"private-text"}]}}`} {
		send("POST", generate, invalid, "test-key", 400)
	}
	send("POST", "/v1beta/models/first:countTokens", "{}", "test-key", 400)
	count := send("POST", "/v1beta/models/first:countTokens", `{"generateContentRequest":`+body+`}`, "test-key", 200)
	if count.Header().Get("X-Token-Count-Source") != "local-estimate" || len(stub.calls) != 0 {
		t.Fatal("count or denied request opened an upstream generation")
	}
	failed := send("POST", "/v1beta/models/failed:generateContent", body, "test-key", 429)
	if failed.Header().Get("Retry-After") != "9" || !strings.Contains(failed.Body.String(), `"extra":42`) {
		t.Fatal(failed.Body.String())
	}
	partial := send("POST", "/v1beta/models/eof:streamGenerateContent?alt=sse", body, "test-key", 200).Body.String()
	if strings.Count(partial, "data: ") != 2 || !strings.Contains(partial, `"error"`) || strings.Contains(partial, "STOP") {
		t.Fatal(partial)
	}
	array := send("POST", "/v1/models/first:streamGenerateContent", body, "test-key", 200).Body.Bytes()
	if !json.Valid(array) || array[0] != '[' {
		t.Fatal(string(array))
	}
	flip = true
	out := send("POST", generate, body, "test-key", 200)
	if len(stub.calls) != 4 || string(stub.calls[3].Gemini.Body) != body || !stub.calls[3].Unary || !strings.Contains(out.Body.String(), `"future":9007199254740993`) {
		t.Fatalf("business data changed: %s", out.Body.String())
	}
	// 保存后新的请求恢复标准模式，原来的透传请求仍然不能被保存正文。
	if got := send("GET", "/v1/models", "", "test-key", 200); !strings.Contains(got.Body.String(), `"data"`) {
		t.Fatal("standard mode not restored")
	}
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}
	read, err := requestdb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	for _, id := range ids {
		d, err := read.Detail(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if d.Body != nil || len(d.Upstream) != 0 || strings.Contains(string(encoded), "private-text") {
			t.Fatalf("ledger retained content on %s", d.Record.Path)
		}
		if len(d.Record.Attempts) > 0 && d.Record.CostUSD != nil {
			t.Fatal("unknown usage was priced as zero")
		}
	}
}
