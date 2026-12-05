package requestdb

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// TestClientPromptVerdict 验证客户端识别关的判定进账本：只有错误码的旧记录归到 client-prompt 一关，拦截流水可按这一关筛选，仅记录模式计入放行与观察命中
func TestClientPromptVerdict(t *testing.T) {
	if verdict := resolveVerdict("intercept", "client_prompt_unrecognized", "客户端系统提示未被识别，已拦截，未发往上游", ""); verdict != (InterceptVerdict{Kind: "block", By: "client-prompt", Keyword: "unrecognized"}) {
		t.Fatalf("只有错误码时的判定 = %+v", verdict)
	}
	path := filepath.Join(t.TempDir(), "requests.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	now := time.Now().UTC()
	for _, entry := range []Entry{
		{Row: Row{
			ID: "r_client_prompt_block", Time: now.Add(-2 * time.Minute), Protocol: "anthropic", Path: "/v1/messages", Model: "claude-sonnet-5-5",
			Status: http.StatusBadRequest, State: StateFailed, ErrorPhase: "intercept", ErrorCode: "client_prompt_unrecognized", Error: "客户端系统提示未被识别，已拦截，未发往上游",
		}},
		{Row: Row{
			ID: "r_client_prompt_shadow", Time: now.Add(-time.Minute), Protocol: "openai-chat", Path: "/v1/chat/completions", Model: "gemini-4-neon",
			Status: http.StatusOK, State: StateCompleted,
			Intercept: EncodeInterceptVerdict(InterceptVerdict{Kind: "shadow", By: "client-prompt", Keyword: "unrecognized"}),
		}},
	} {
		store.Record(entry)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	stats, err := store.InterceptStats(ctx, now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("InterceptStats failed: %v", err)
	}
	if stats.Total != 2 || stats.Blocked != 1 || stats.Passed != 1 || stats.ShadowHits != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if len(stats.Blocks) != 1 || stats.Blocks[0].By != "client-prompt" || stats.Blocks[0].Keyword != "unrecognized" || stats.Blocks[0].Count != 1 {
		t.Fatalf("expected 1 block row for client-prompt, got: %+v", stats.Blocks)
	}
	if len(stats.Shadows) != 1 || stats.Shadows[0].By != "client-prompt" {
		t.Fatalf("expected 1 shadow row for client-prompt, got: %+v", stats.Shadows)
	}
	rows, _, err := store.InterceptFeed(ctx, now.Add(-time.Hour), "client-prompt", 50)
	if err != nil || len(rows) != 1 || rows[0].ID != "r_client_prompt_block" {
		t.Fatalf("expected the blocked row in client-prompt feed, got: %+v err=%v", rows, err)
	}
}
