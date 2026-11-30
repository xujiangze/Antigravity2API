package requestdb

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestInterceptStatsAndFeedWithLegacyFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	now := time.Now().UTC()
	entries := []Entry{
		{
			Row: Row{
				ID:         "r_block_distill",
				Time:       now.Add(-3 * time.Minute),
				Protocol:   "anthropic",
				Path:       "/v1/messages",
				Model:      "claude-sonnet-5-5",
				Status:     http.StatusBadRequest,
				State:      StateFailed,
				ErrorPhase: "intercept",
				ErrorCode:  "distill_blocked",
				Error:      "请求命中蒸馏检测",
				Intercept:  EncodeInterceptVerdict(InterceptVerdict{Kind: "block", By: "distill", Keyword: "<answer>", Rule: "needle:<answer>"}),
			},
		},
		{
			Row: Row{
				ID:         "r_legacy_hard",
				Time:       now.Add(-2 * time.Minute),
				Protocol:   "openai-chat",
				Path:       "/v1/chat/completions",
				Model:      "gemini-4-neon",
				Status:     http.StatusBadRequest,
				State:      StateFailed,
				ErrorPhase: "intercept",
				ErrorCode:  "hard_rule",
				Error:      "请求命中本地风控硬规则: jailbreak: dan mode",
			},
		},
		{
			Row: Row{
				ID:        "r_pass_clean",
				Time:      now.Add(-time.Minute),
				Protocol:  "openai-chat",
				Path:      "/v1/chat/completions",
				Model:     "gemini-4-neon",
				Status:    http.StatusOK,
				State:     StateCompleted,
				Intercept: EncodeInterceptVerdict(InterceptVerdict{Kind: "pass", By: "clean"}),
			},
		},
		{
			Row: Row{
				ID:        "r_nsfw_shadow",
				Time:      now.Add(-45 * time.Second),
				Protocol:  "openai-chat",
				Path:      "/v1/chat/completions",
				Model:     "gemini-4-neon",
				Status:    http.StatusOK,
				State:     StateCompleted,
				Intercept: EncodeInterceptVerdict(InterceptVerdict{Kind: "shadow", By: "nsfw", Keyword: "性交+3, 抽插+3 (6分)", Rule: "score:6/4:性交"}),
			},
		},
		{
			Row: Row{
				ID:        "r_upstream_refusal",
				Time:      now.Add(-30 * time.Second),
				Protocol:  "anthropic",
				Path:      "/v1/messages",
				Model:     "claude-opus-5-5",
				Status:    http.StatusBadRequest,
				State:     StateFailed,
				Error:     "usage policy violation",
				Intercept: EncodeInterceptVerdict(InterceptVerdict{Kind: "upstream_refusal", By: "upstream", Keyword: "USAGE_POLICY", Rule: "usage_policy"}),
			},
		},
	}
	for _, entry := range entries {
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
	if stats.Total != 5 || stats.Blocked != 2 || stats.Passed != 3 || stats.ShadowHits != 1 || stats.UpstreamRefusals != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if len(stats.Shadows) != 1 || stats.Shadows[0].By != "nsfw" || stats.Shadows[0].Count != 1 {
		t.Fatalf("expected 1 shadow hit row for nsfw, got: %+v", stats.Shadows)
	}
	if len(stats.Blocks) != 2 {
		t.Fatalf("expected 2 block buckets (distill + legacy hard-regex), got: %+v", stats.Blocks)
	}

	allBlocked, _, err := store.InterceptFeed(ctx, now.Add(-time.Hour), "all", 50)
	if err != nil || len(allBlocked) != 2 {
		t.Fatalf("expected 2 blocked feed rows, got len=%d err=%v", len(allBlocked), err)
	}
	hardOnly, _, err := store.InterceptFeed(ctx, now.Add(-time.Hour), "hard-regex", 50)
	if err != nil || len(hardOnly) != 1 || hardOnly[0].ID != "r_legacy_hard" {
		t.Fatalf("expected legacy hard_rule row in hard-regex feed, got: %+v err=%v", hardOnly, err)
	}
	nsfwRows, _, err := store.InterceptFeed(ctx, now.Add(-time.Hour), "nsfw", 50)
	if err != nil || len(nsfwRows) != 1 || nsfwRows[0].ID != "r_nsfw_shadow" || !IsShadowVerdict(nsfwRows[0].Intercept) {
		t.Fatalf("expected nsfw feed to include shadow row, got: %+v err=%v", nsfwRows, err)
	}
	upstreamRows, _, err := store.InterceptFeed(ctx, now.Add(-time.Hour), "upstream", 50)
	if err != nil || len(upstreamRows) != 1 || upstreamRows[0].ID != "r_upstream_refusal" {
		t.Fatalf("expected upstream refusal feed row, got: %+v err=%v", upstreamRows, err)
	}
}
