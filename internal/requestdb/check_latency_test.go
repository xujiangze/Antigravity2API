package requestdb

import (
	"context"
	"database/sql"
	"encoding/csv"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestCheckTimingEncode 验证耗时记录的编码、日志文本与解析
func TestCheckTimingEncode(t *testing.T) {
	var missing *CheckTiming
	if missing.Encode() != "" || (&CheckTiming{Total: -1}).Encode() != "" {
		t.Fatal("没有耗时时应编码为空串")
	}
	timing := &CheckTiming{Scan: 750, Prepare: 1500, NSFW: 24_600, Total: 27_500}
	if got := timing.Encode(); got != `{"scan":750,"prepare":1500,"nsfw":24600,"total":27500}` {
		t.Fatalf("编码 = %s", got)
	}
	if got := timing.LogText(); got != "删句=750µs | 预处理=1.5ms | 成人内容检测=24.6ms | 合计=27.5ms" {
		t.Fatalf("日志文本 = %s", got)
	}
	if parsed := parseCheckTiming(timing.Encode()); parsed == nil || *parsed != *timing {
		t.Fatalf("解析 = %+v", parsed)
	}
	for _, raw := range []string{"", "{}", "not json", `{"total":0}`} {
		if parsed := parseCheckTiming(raw); parsed != nil {
			t.Errorf("%q 应解析为空: %+v", raw, parsed)
		}
	}
}

// checkRow 生成一条带指定本地检查耗时的完成记录
func checkRow(id string, at time.Time, timing *CheckTiming) Row {
	return Row{
		ID: id, Time: at, Protocol: "openai-chat", Path: "/v1/chat/completions", Model: "gemini-pro",
		Status: 200, State: StateCompleted, ErrorPhase: "", Attempts: []Attempt{}, CheckTiming: timing,
	}
}

// TestCheckLatency 验证本地检查耗时的汇总：只统计有记录的请求，按时间分桶，分位数与各阶段平均耗时正确，记录首尾之间没有请求的时段保留为空档
func TestCheckLatency(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.db")
	store := openStore(t, path)
	since := time.Now().UTC().Truncate(time.Millisecond).Add(-3 * time.Hour)
	until := since.Add(time.Hour)
	store.Record(Entry{Row: checkRow("req_a1", since.Add(10*time.Minute), &CheckTiming{Scan: 100, NSFW: 500, Total: 1000})})
	store.Record(Entry{Row: checkRow("req_a2", since.Add(11*time.Minute), &CheckTiming{Scan: 100, NSFW: 500, Total: 3000})})
	store.Record(Entry{Row: checkRow("req_b", since.Add(12*time.Minute), &CheckTiming{Scan: 200, Total: 2000})})
	store.Record(Entry{Row: checkRow("req_c", since.Add(40*time.Minute), nil)})
	store.Record(Entry{Row: checkRow("req_d", since.Add(41*time.Minute), &CheckTiming{Wait: 100, Refusal: 3, Total: 4000})})
	store.Record(Entry{Row: checkRow("req_late", until.Add(time.Hour), &CheckTiming{Total: 999_000})})
	store = reopen(t, store, path)
	defer store.Close()

	report, err := store.CheckLatency(context.Background(), since, until)
	if err != nil {
		t.Fatal(err)
	}
	if report.Requests != 4 || report.BucketSeconds != 300 || !report.Since.Equal(since) || !report.Until.Equal(until) {
		t.Fatalf("汇总 = %+v", report)
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 1e-9 }
	if !near(report.AvgMS, 2.5) || !near(report.P50MS, 2) || !near(report.P95MS, 4) || !near(report.MaxMS, 4) {
		t.Fatalf("整体分布 = %+v", report)
	}
	// 各阶段平均按全部 4 条请求摊薄，没有耗时或最大耗时不足 10 微秒的阶段不列出：req_d 的拒答缓存只有 3 微秒，不列出
	want := []CheckStageLatency{
		{Stage: "scan", AvgMS: 0.1, MaxMS: 0.2},
		{Stage: "wait", AvgMS: 0.025, MaxMS: 0.1},
		{Stage: "nsfw", AvgMS: 0.25, MaxMS: 0.5},
	}
	if len(report.Stages) != len(want) {
		t.Fatalf("各阶段 = %+v", report.Stages)
	}
	for index, stage := range want {
		if got := report.Stages[index]; got.Stage != stage.Stage || !near(got.AvgMS, stage.AvgMS) || !near(got.MaxMS, stage.MaxMS) {
			t.Errorf("阶段 = %+v，期望 %+v", got, stage)
		}
	}
	// 10–15 分钟一桶 3 条请求，40–45 分钟一桶 1 条，其间的 5 桶没有请求
	if len(report.Buckets) != 7 {
		t.Fatalf("分桶数 = %d: %+v", len(report.Buckets), report.Buckets)
	}
	first, last := report.Buckets[0], report.Buckets[6]
	if !first.At.Equal(since.Add(10*time.Minute)) || first.Requests != 3 || !near(first.AvgMS, 2) || !near(first.P50MS, 2) || !near(first.P95MS, 3) || !near(first.MaxMS, 3) {
		t.Fatalf("第一桶 = %+v", first)
	}
	if len(first.Stages) != 2 || first.Stages[1].Stage != "nsfw" || !near(first.Stages[1].AvgMS, 0.3333333333) {
		t.Fatalf("第一桶各阶段 = %+v", first.Stages)
	}
	if !last.At.Equal(since.Add(40*time.Minute)) || last.Requests != 1 || !near(last.AvgMS, 4) || !near(last.P50MS, 4) || !near(last.P95MS, 4) || !near(last.MaxMS, 4) {
		t.Fatalf("最后一桶 = %+v", last)
	}
	for _, empty := range report.Buckets[1:6] {
		if empty.Requests != 0 || empty.AvgMS != 0 || len(empty.Stages) != 0 {
			t.Errorf("空档应有请求数 0: %+v", empty)
		}
	}

	// 没有记录的时间范围、倒置的范围与空的库
	empty, err := store.CheckLatency(context.Background(), until, until.Add(time.Hour))
	if err != nil || empty.Requests != 0 || len(empty.Buckets) != 0 || len(empty.Stages) != 0 {
		t.Fatalf("空范围 = %+v err=%v", empty, err)
	}
	if inverted, err := store.CheckLatency(context.Background(), until, since); err != nil || inverted.Requests != 0 {
		t.Fatalf("倒置范围 = %+v err=%v", inverted, err)
	}
	var closed *Store
	if nilReport, err := closed.CheckLatency(context.Background(), since, until); err != nil || nilReport.Requests != 0 {
		t.Fatalf("空库 = %+v err=%v", nilReport, err)
	}

	// 耗时随记录读回，CSV 导出带 check_timing 列
	ctx := context.Background()
	items, _, err := store.Records(ctx, RecordQuery{From: since, To: until, Limit: 10})
	if err != nil || len(items) != 5 {
		t.Fatalf("records = %+v err=%v", items, err)
	}
	for _, item := range items {
		if item.ID == "req_c" {
			if item.CheckTiming != nil {
				t.Fatalf("没有耗时的记录读出 %+v", item.CheckTiming)
			}
			continue
		}
		if item.CheckTiming == nil || item.CheckTiming.Total <= 0 {
			t.Fatalf("记录 %s 的耗时 = %+v", item.ID, item.CheckTiming)
		}
	}
	detail, err := store.Detail(ctx, "req_d")
	if err != nil || detail.Record.CheckTiming == nil || detail.Record.CheckTiming.Wait != 100 || detail.Record.CheckTiming.Total != 4000 {
		t.Fatalf("详情 = %+v err=%v", detail.Record.CheckTiming, err)
	}
	var output strings.Builder
	if err := store.ExportRecords(ctx, RecordQuery{From: since, To: until}, &output); err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(output.String(), "\xef\xbb\xbf"))).ReadAll()
	if err != nil || len(records) != 6 {
		t.Fatalf("csv 行数 = %d err=%v", len(records), err)
	}
	column := slices.Index(records[0], "check_timing")
	if column < 0 || len(records[0]) != len(records[1]) {
		t.Fatalf("csv 表头 = %v", records[0])
	}
	cells := []string{}
	for _, record := range records[1:] {
		cells = append(cells, record[column])
	}
	if !slices.Contains(cells, `{"wait":100,"refusal":3,"total":4000}`) || !slices.Contains(cells, "") {
		t.Fatalf("csv 的 check_timing 列 = %v", cells)
	}
}

// TestCheckTimingMigration 验证升级前建立的账本补上 check_timing 列：旧记录读出时没有耗时，新记录照常写入
func TestCheckTimingMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	// 升级前的 requests 表，止于 intercept 列
	if _, err := old.Exec(`CREATE TABLE requests (
 id TEXT PRIMARY KEY, time INTEGER NOT NULL, client_request_id TEXT NOT NULL, response_id TEXT NOT NULL,
 protocol TEXT NOT NULL, path TEXT NOT NULL, api_key TEXT NOT NULL, client_ip TEXT NOT NULL, user_agent TEXT NOT NULL,
 stream INTEGER NOT NULL, model TEXT NOT NULL, upstream_model TEXT NOT NULL, model_version TEXT NOT NULL,
 request_type TEXT NOT NULL, prompt_tier TEXT NOT NULL, cascade_id TEXT NOT NULL, step_index INTEGER NOT NULL,
 account TEXT NOT NULL, quota_group TEXT NOT NULL, status INTEGER NOT NULL, state TEXT NOT NULL,
 error_phase TEXT NOT NULL, upstream_status INTEGER NOT NULL, error_code TEXT NOT NULL,
 duration_ms INTEGER NOT NULL, first_event_ms INTEGER NOT NULL, queue_ms INTEGER NOT NULL,
 input_tokens INTEGER NOT NULL, cached_tokens INTEGER NOT NULL, reasoning_tokens INTEGER NOT NULL, reply_tokens INTEGER NOT NULL,
 tool_calls INTEGER NOT NULL, cost_usd REAL, error TEXT NOT NULL, attempts TEXT NOT NULL,
 first_output_ms INTEGER NOT NULL DEFAULT 0, intercept TEXT NOT NULL DEFAULT '');
INSERT INTO requests VALUES ('req_old', ?, '', '', '', '', '', '', '', 0, 'gemini-pro', '', '', '', '', '', 0, '', '', 200, 'completed', '', 0, '', 0, 0, 0, 0, 0, 0, 0, 0, NULL, '', '[]', 0, '')`,
		time.Now().Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	store := openStore(t, path)
	now := time.Now().UTC().Truncate(time.Millisecond)
	store.Record(Entry{Row: checkRow("req_new", now, &CheckTiming{Scan: 80, Total: 900})})
	store = reopen(t, store, path)
	defer store.Close()

	ctx := context.Background()
	items, _, err := store.Records(ctx, RecordQuery{From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 10})
	if err != nil || len(items) != 1 || items[0].ID != "req_new" || items[0].CheckTiming == nil || items[0].CheckTiming.Total != 900 {
		t.Fatalf("升级后的记录 = %+v err=%v", items, err)
	}
	legacy, err := store.Detail(ctx, "req_old")
	if err != nil || legacy.Record.CheckTiming != nil {
		t.Fatalf("升级前的记录 = %+v err=%v", legacy.Record.CheckTiming, err)
	}
	report, err := store.CheckLatency(ctx, time.UnixMilli(0), now.Add(time.Hour))
	if err != nil || report.Requests != 1 {
		t.Fatalf("耗时汇总 = %+v err=%v", report, err)
	}
	if report.BucketSeconds != int((3*time.Hour)/time.Second) || len(report.Buckets) != 1 {
		t.Fatalf("30 天跨度按 3 小时分桶: %+v", report)
	}
	// 分桶起点对齐到 1970 年起的整 3 小时
	if report.Buckets[0].At.UnixNano()%int64(3*time.Hour) != 0 {
		t.Fatalf("分桶起点没有对齐: %v", report.Buckets[0].At)
	}
}
