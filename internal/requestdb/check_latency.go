package requestdb

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
)

// checkStages 是出站前本地检查的各阶段：JSON 键与日志里的名称，顺序即执行顺序
var checkStages = [...]struct{ key, label string }{
	{"scan", "删句"},
	{"prepare", "预处理"},
	{"wait", "等锁"},
	{"distill", "蒸馏检测"},
	{"nsfw", "成人内容检测"},
	{"hard", "硬正则"},
	{"refusal", "拒答缓存"},
	{"client", "客户端识别"},
}

// CheckTiming 是出站前本地检查各阶段的耗时（微秒），对应 requests.check_timing 列的 JSON
type CheckTiming struct {
	// Scan 是删去拒绝句的正则扫描
	Scan int64 `json:"scan,omitempty"`
	// Prepare 是风控检查的文本预处理
	Prepare int64 `json:"prepare,omitempty"`
	// Wait 是等待风控引擎锁的时间，各道关卡在同一把锁下依次执行
	Wait int64 `json:"wait,omitempty"`
	// Distill、NSFW、Hard、Refusal 依次是蒸馏检测、成人内容检测、硬正则与拒答缓存四关的耗时；Client 是客户端准入的耗时
	Distill int64 `json:"distill,omitempty"`
	NSFW    int64 `json:"nsfw,omitempty"`
	Hard    int64 `json:"hard,omitempty"`
	Refusal int64 `json:"refusal,omitempty"`
	Client  int64 `json:"client,omitempty"`
	// Total 是从开始客户端准入到各关检查结束的总耗时，含各阶段之间的零散开销
	Total int64 `json:"total"`
}

// Encode 把耗时记录编码为紧凑 JSON，没有记录或总耗时不大于 0 时返回空串
func (t *CheckTiming) Encode() string {
	if t == nil || t.Total <= 0 {
		return ""
	}
	encoded, err := json.Marshal(t)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// LogText 返回依次列出非零阶段与总耗时的日志文本，如“删句=750µs | 成人内容检测=24.6ms | 合计=25.8ms”
func (t CheckTiming) LogText() string {
	values := t.values()
	parts := make([]string, 0, len(checkStages)+1)
	for index, stage := range checkStages {
		if values[index] > 0 {
			parts = append(parts, stage.label+"="+formatMicros(values[index]))
		}
	}
	return strings.Join(append(parts, "合计="+formatMicros(t.Total)), " | ")
}

// formatMicros 把微秒数输出为带单位的最短耗时
func formatMicros(micros int64) string {
	return (time.Duration(micros) * time.Microsecond).String()
}

// values 返回各阶段耗时，顺序同 checkStages
func (t *CheckTiming) values() [len(checkStages)]int64 {
	return [len(checkStages)]int64{t.Scan, t.Prepare, t.Wait, t.Distill, t.NSFW, t.Hard, t.Refusal, t.Client}
}

// parseCheckTiming 解析 check_timing 列，没有记录或内容无效时返回 nil
func parseCheckTiming(raw string) *CheckTiming {
	if raw == "" {
		return nil
	}
	var timing CheckTiming
	if json.Unmarshal([]byte(raw), &timing) != nil || timing.Total <= 0 {
		return nil
	}
	return &timing
}

// checkStageFloorMicros 是各阶段列表的最小耗时：最大耗时不足它的阶段不列出
const checkStageFloorMicros = 10

// CheckStageLatency 是本地检查一个阶段的平均与最大耗时（毫秒）
type CheckStageLatency struct {
	Stage string  `json:"stage"`
	AvgMS float64 `json:"avg_ms"`
	MaxMS float64 `json:"max_ms"`
}

// CheckLatencyBucket 是一个时间段内各请求本地检查总耗时的分布（毫秒）与各阶段耗时，Stages 只列出最大耗时不少于 10 微秒的阶段
type CheckLatencyBucket struct {
	At       time.Time           `json:"at"`
	Requests int                 `json:"requests"`
	AvgMS    float64             `json:"avg_ms"`
	P50MS    float64             `json:"p50_ms"`
	P95MS    float64             `json:"p95_ms"`
	MaxMS    float64             `json:"max_ms"`
	Stages   []CheckStageLatency `json:"stages"`
}

// CheckLatency 是一段时间内出站前本地检查耗时的汇总：请求总耗时的分布、各阶段的平均耗时与按时间分桶的走势
type CheckLatency struct {
	Since         time.Time `json:"since"`
	Until         time.Time `json:"until"`
	BucketSeconds int       `json:"bucket_seconds"`
	// Requests 是有耗时记录的请求数
	Requests int                 `json:"requests"`
	AvgMS    float64             `json:"avg_ms"`
	P50MS    float64             `json:"p50_ms"`
	P95MS    float64             `json:"p95_ms"`
	MaxMS    float64             `json:"max_ms"`
	Stages   []CheckStageLatency `json:"stages"`
	// Buckets 首尾是有记录的时段，其间没有请求的时段 Requests 为 0
	Buckets []CheckLatencyBucket `json:"buckets"`
}

// checkLatencyStats 是一组请求的本地检查耗时累计，用于求平均、分位数与最大值
type checkLatencyStats struct {
	count    int
	totals   []int64
	sum      int64
	max      int64
	stageSum [len(checkStages)]int64
	stageMax [len(checkStages)]int64
}

// add 累加一条请求的耗时
func (stats *checkLatencyStats) add(timing CheckTiming) {
	stats.count++
	stats.totals = append(stats.totals, timing.Total)
	stats.sum += timing.Total
	stats.max = max(stats.max, timing.Total)
	for index, value := range timing.values() {
		stats.stageSum[index] += value
		stats.stageMax[index] = max(stats.stageMax[index], value)
	}
}

// summary 返回总耗时的平均、中位数、P95 与最大值（毫秒），分位数按最近秩法
func (stats *checkLatencyStats) summary() (avg, median, p95, peak float64) {
	if stats.count == 0 {
		return 0, 0, 0, 0
	}
	slices.Sort(stats.totals)
	quantile := func(fraction float64) float64 {
		rank := max(int(math.Ceil(fraction*float64(stats.count))), 1)
		return microsToMS(float64(stats.totals[rank-1]))
	}
	return microsToMS(float64(stats.sum) / float64(stats.count)), quantile(0.5), quantile(0.95), microsToMS(float64(stats.max))
}

// stages 返回各阶段的平均与最大耗时（毫秒），只列出最大耗时不少于 checkStageFloorMicros 的阶段
func (stats *checkLatencyStats) stages() []CheckStageLatency {
	stages := []CheckStageLatency{}
	for index, stage := range checkStages {
		if stats.stageMax[index] >= checkStageFloorMicros {
			stages = append(stages, CheckStageLatency{
				Stage: stage.key,
				AvgMS: microsToMS(float64(stats.stageSum[index]) / float64(stats.count)),
				MaxMS: microsToMS(float64(stats.stageMax[index])),
			})
		}
	}
	return stages
}

// microsToMS 把微秒数换算为毫秒
func microsToMS(micros float64) float64 {
	return micros / 1000
}

// latencyBucketOf 按时间跨度返回本地检查耗时的分桶：36 小时内 5 分钟，8 天内 30 分钟，其余 3 小时
func latencyBucketOf(span time.Duration) time.Duration {
	switch {
	case span <= 36*time.Hour:
		return 5 * time.Minute
	case span <= 8*24*time.Hour:
		return 30 * time.Minute
	default:
		return 3 * time.Hour
	}
}

// CheckLatency 汇总 since 到 until 之间出站前本地检查的耗时，只统计有耗时记录的请求
func (store *Store) CheckLatency(ctx context.Context, since, until time.Time) (CheckLatency, error) {
	since, until = since.UTC(), until.UTC()
	bucket := latencyBucketOf(until.Sub(since))
	report := CheckLatency{
		Since: since, Until: until, BucketSeconds: int(bucket / time.Second),
		Stages: []CheckStageLatency{}, Buckets: []CheckLatencyBucket{},
	}
	if store == nil || !until.After(since) {
		return report, nil
	}
	rows, err := store.db.QueryContext(ctx,
		`SELECT time, check_timing FROM requests WHERE time >= ? AND time < ? AND check_timing <> ''`,
		since.UnixMilli(), until.UnixMilli())
	if err != nil {
		return report, err
	}

	bucketMS := bucket.Milliseconds()
	startMS := since.UnixMilli()
	buckets := map[int64]*checkLatencyStats{}
	overall := &checkLatencyStats{}
	for rows.Next() {
		var at int64
		var raw string
		if err := rows.Scan(&at, &raw); err != nil {
			return report, errors.Join(err, rows.Close())
		}
		timing := parseCheckTiming(raw)
		if timing == nil {
			continue
		}
		index := max((at-startMS)/bucketMS, 0)
		if buckets[index] == nil {
			buckets[index] = &checkLatencyStats{}
		}
		buckets[index].add(*timing)
		overall.add(*timing)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return report, err
	}

	report.Requests = overall.count
	report.AvgMS, report.P50MS, report.P95MS, report.MaxMS = overall.summary()
	report.Stages = overall.stages()
	indexes := make([]int64, 0, len(buckets))
	for index := range buckets {
		indexes = append(indexes, index)
	}
	slices.Sort(indexes)
	if len(indexes) == 0 {
		return report, nil
	}
	for index := indexes[0]; ; index++ {
		item := CheckLatencyBucket{At: since.Add(time.Duration(index) * bucket), Stages: []CheckStageLatency{}}
		if stats := buckets[index]; stats != nil {
			item.Requests = stats.count
			item.AvgMS, item.P50MS, item.P95MS, item.MaxMS = stats.summary()
			item.Stages = stats.stages()
		}
		report.Buckets = append(report.Buckets, item)
		if index == indexes[len(indexes)-1] {
			break
		}
	}
	return report, nil
}
