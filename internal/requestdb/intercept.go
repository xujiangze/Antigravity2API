package requestdb

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// InterceptVerdict 是写入 requests.intercept 列的结构化风控判定记录
type InterceptVerdict struct {
	// Kind 取值：block、shadow、pass 或 upstream_refusal
	Kind string `json:"kind"`
	// By 取值：device、distill、nsfw、hard-regex、refusal（block）；nsfw（shadow）；clean、unchecked（pass）；upstream（upstream_refusal）
	By string `json:"by"`
	// Keyword 是触发的短词或原因标签（用于命中归并与展示）
	Keyword string `json:"keyword,omitempty"`
	// Rule 是命中的精确规则原文或轨道键（用于管理端「定位规则」）
	Rule string `json:"rule,omitempty"`
}

// InterceptHitRow 是按 (by, keyword, rule) 归并后的拦截命中统计行
type InterceptHitRow struct {
	By      string `json:"by"`
	Keyword string `json:"keyword"`
	Rule    string `json:"rule"`
	Count   int64  `json:"count"`
}

// InterceptPassRow 是放行出站原因分布行
type InterceptPassRow struct {
	By    string `json:"by"`
	Count int64  `json:"count"`
}

// InterceptStats 是风控审计漏斗的汇总统计
type InterceptStats struct {
	Since            time.Time          `json:"since"`
	Total            int64              `json:"total"`
	Blocked          int64              `json:"blocked"`
	Passed           int64              `json:"passed"`
	ShadowHits       int64              `json:"shadow_hits"`
	UpstreamRefusals int64              `json:"upstream_refusals"`
	Blocks           []InterceptHitRow  `json:"blocks"`
	Shadows          []InterceptHitRow  `json:"shadows"`
	Passes           []InterceptPassRow `json:"passes"`
}

// EncodeInterceptVerdict 截断字段并编码为紧凑 JSON 字符串
func EncodeInterceptVerdict(v InterceptVerdict) string {
	v.Kind = strings.TrimSpace(v.Kind)
	v.By = strings.TrimSpace(v.By)
	if v.Kind == "" && v.By == "" {
		return ""
	}
	v.Keyword = truncateRunes(strings.TrimSpace(v.Keyword), 80)
	v.Rule = truncateRunes(strings.TrimSpace(v.Rule), 200)
	encoded, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// ParseInterceptVerdict 解析 requests.intercept 列的 JSON 判定；无效或空串时返回 false
func ParseInterceptVerdict(raw string) (InterceptVerdict, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return InterceptVerdict{}, false
	}
	var v InterceptVerdict
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return InterceptVerdict{}, false
	}
	if v.Kind == "" {
		return InterceptVerdict{}, false
	}
	return v, true
}

// IsUpstreamRefusalVerdict 判断 requests.intercept 串是否标记为上游拒答漏拦
func IsUpstreamRefusalVerdict(raw string) bool {
	v, ok := ParseInterceptVerdict(raw)
	return ok && v.Kind == "upstream_refusal"
}

// IsShadowVerdict 判断 requests.intercept 串是否标记为观察模式命中（需留存正文以便排查误伤）
func IsShadowVerdict(raw string) bool {
	v, ok := ParseInterceptVerdict(raw)
	return ok && v.Kind == "shadow"
}

// InterceptStats 统计自 since 起的漏斗总量、各关归并命中与放行分布（自动兼容旧记录）
func (store *Store) InterceptStats(ctx context.Context, since time.Time) (InterceptStats, error) {
	stats := InterceptStats{
		Since:   since.UTC(),
		Blocks:  []InterceptHitRow{},
		Shadows: []InterceptHitRow{},
		Passes:  []InterceptPassRow{},
	}
	if store == nil {
		return stats, nil
	}
	rows, err := store.db.QueryContext(ctx,
		`SELECT error_phase, error_code, error, intercept FROM requests WHERE time >= ?`,
		since.UnixMilli())
	if err != nil {
		return stats, err
	}

	type hitKey struct {
		by, keyword, rule string
	}
	blockMap := make(map[hitKey]int64)
	shadowMap := make(map[hitKey]int64)
	passMap := make(map[string]int64)

	for rows.Next() {
		var errorPhase, errorCode, errText, rawVerdict string
		if err := rows.Scan(&errorPhase, &errorCode, &errText, &rawVerdict); err != nil {
			return stats, errors.Join(err, rows.Close())
		}
		stats.Total++
		verdict := resolveVerdict(errorPhase, errorCode, errText, rawVerdict)
		switch verdict.Kind {
		case "block":
			stats.Blocked++
			key := hitKey{by: verdict.By, keyword: verdict.Keyword, rule: verdict.Rule}
			blockMap[key]++
		case "shadow":
			stats.Passed++
			stats.ShadowHits++
			passMap["shadow"]++
			key := hitKey{by: verdict.By, keyword: verdict.Keyword, rule: verdict.Rule}
			shadowMap[key]++
		case "upstream_refusal":
			stats.Passed++
			stats.UpstreamRefusals++
			passMap["upstream_refusal"]++
		default:
			stats.Passed++
			passMap[cmp.Or(verdict.By, "unknown")]++
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return stats, err
	}

	sortHits := func(rows []InterceptHitRow) {
		slices.SortFunc(rows, func(a, b InterceptHitRow) int {
			if a.Count != b.Count {
				return cmp.Compare(b.Count, a.Count)
			}
			if c := cmp.Compare(a.By, b.By); c != 0 {
				return c
			}
			return cmp.Compare(a.Keyword, b.Keyword)
		})
	}

	for key, count := range blockMap {
		stats.Blocks = append(stats.Blocks, InterceptHitRow{
			By:      key.by,
			Keyword: key.keyword,
			Rule:    key.rule,
			Count:   count,
		})
	}
	sortHits(stats.Blocks)

	for key, count := range shadowMap {
		stats.Shadows = append(stats.Shadows, InterceptHitRow{
			By:      key.by,
			Keyword: key.keyword,
			Rule:    key.rule,
			Count:   count,
		})
	}
	sortHits(stats.Shadows)
	for by, count := range passMap {
		stats.Passes = append(stats.Passes, InterceptPassRow{By: by, Count: count})
	}
	slices.SortFunc(stats.Passes, func(a, b InterceptPassRow) int {
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return cmp.Compare(a.By, b.By)
	})
	return stats, nil
}

// InterceptFeed 按时间倒序返回自 since 起的拦截流水、观察模式命中或上游拒答漏拦请求记录
// gate 取值：all（全部六关实际拦截）、device、distill、nsfw（含观察模式命中）、hard-regex、refusal、client-prompt 或 upstream（上游拒答漏拦）
func (store *Store) InterceptFeed(ctx context.Context, since time.Time, gate string, limit int) ([]Row, bool, error) {
	if store == nil {
		return []Row{}, false, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	gate = strings.ToLower(strings.TrimSpace(gate))
	if gate == "" {
		gate = "all"
	}

	var query string
	switch gate {
	case "upstream":
		query = `SELECT ` + rowColumns + ` FROM requests WHERE time >= ? AND intercept LIKE '%"upstream_refusal"%' ORDER BY time DESC, id DESC LIMIT ?`
	case "nsfw":
		query = `SELECT ` + rowColumns + ` FROM requests WHERE time >= ? AND (error_phase = 'intercept' OR intercept LIKE '%"block"%' OR intercept LIKE '%"shadow"%') ORDER BY time DESC, id DESC LIMIT ?`
	default:
		query = `SELECT ` + rowColumns + ` FROM requests WHERE time >= ? AND (error_phase = 'intercept' OR intercept LIKE '%"block"%') ORDER BY time DESC, id DESC LIMIT ?`
	}

	scanLimit := limit + 1
	if gate != "all" && gate != "upstream" {
		scanLimit = max(limit*4, 200)
	}
	rows, err := store.db.QueryContext(ctx, query, since.UnixMilli(), scanLimit)
	if err != nil {
		return nil, false, err
	}

	items := make([]Row, 0, min(limit, 64))
	hasMore := false
	for rows.Next() {
		row, err := scanRow(rows)
		if err != nil {
			return nil, false, errors.Join(err, rows.Close())
		}
		verdict := resolveVerdict(row.ErrorPhase, row.ErrorCode, row.Error, row.Intercept)
		if row.Intercept == "" {
			row.Intercept = EncodeInterceptVerdict(verdict)
		}
		switch gate {
		case "upstream":
			if verdict.Kind != "upstream_refusal" {
				continue
			}
		case "nsfw":
			if (verdict.Kind != "block" && verdict.Kind != "shadow") || verdict.By != "nsfw" {
				continue
			}
		default:
			if verdict.Kind != "block" {
				continue
			}
			if gate != "all" && verdict.By != gate {
				continue
			}
		}
		if len(items) >= limit {
			hasMore = true
			break
		}
		items = append(items, row)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, false, err
	}
	return items, hasMore, nil
}

func resolveVerdict(errorPhase, errorCode, errText, rawVerdict string) InterceptVerdict {
	if parsed, ok := ParseInterceptVerdict(rawVerdict); ok {
		return parsed
	}
	if errorPhase == "intercept" {
		switch errorCode {
		case "device_banned":
			return InterceptVerdict{Kind: "block", By: "device", Keyword: "device"}
		case "distill_blocked":
			return InterceptVerdict{Kind: "block", By: "distill", Keyword: extractReasonTail(errText)}
		case "nsfw_blocked":
			return InterceptVerdict{Kind: "block", By: "nsfw", Keyword: extractReasonTail(errText)}
		case "hard_regex", "hard_rule":
			return InterceptVerdict{Kind: "block", By: "hard-regex", Keyword: extractReasonTail(errText)}
		case "refusal_exact":
			return InterceptVerdict{Kind: "block", By: "refusal", Keyword: "exact"}
		case "refusal_similar":
			return InterceptVerdict{Kind: "block", By: "refusal", Keyword: "similar"}
		case "client_prompt_unrecognized":
			return InterceptVerdict{Kind: "block", By: "client-prompt", Keyword: "unrecognized"}
		default:
			return InterceptVerdict{Kind: "block", By: "hard-regex", Keyword: cmp.Or(extractReasonTail(errText), errorCode)}
		}
	}
	return InterceptVerdict{Kind: "pass", By: "unknown"}
}

func extractReasonTail(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if _, after, ok := strings.Cut(text, ":"); ok {
		return truncateRunes(strings.TrimSpace(after), 80)
	}
	if _, after, ok := strings.Cut(text, "："); ok {
		return truncateRunes(strings.TrimSpace(after), 80)
	}
	return truncateRunes(text, 80)
}

func truncateRunes(text string, maxLen int) string {
	runes := []rune(text)
	if len(runes) <= maxLen {
		return text
	}
	return string(runes[:maxLen])
}
