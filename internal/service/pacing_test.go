package service

import (
	"testing"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/auth"
	"github.com/Mag1cFall/Antigravity2API/internal/balancer"
	"github.com/Mag1cFall/Antigravity2API/internal/requestdb"
)

// TestPacingOverride 验证账户的配速设置转为账户池的覆盖：自定义带回落速率、停派水位与恢复水位，关闭与跟随全局只带模式
func TestPacingOverride(t *testing.T) {
	for name, item := range map[string]struct {
		record auth.Account
		want   balancer.PacingOverride
	}{
		"跟随全局": {auth.Account{PacingRate: 2, PacingStop: 30, PacingResume: 10}, balancer.PacingOverride{Mode: balancer.PacingInherit}},
		"自定义":  {auth.Account{PacingMode: auth.PacingCustom, PacingRate: 2, PacingStop: 30, PacingResume: 10}, balancer.PacingOverride{Mode: balancer.PacingCustom, Rate: 2, Stop: 30, Resume: 10}},
		"关闭":   {auth.Account{PacingMode: auth.PacingOff}, balancer.PacingOverride{Mode: balancer.PacingOff}},
	} {
		if got := pacingOverride(item.record); got != item.want {
			t.Errorf("%s: 覆盖 = %+v，期望 %+v", name, got, item.want)
		}
	}
}

// TestQuotaReads 验证账本中的额度快照按读取时刻还原为额度摘要：时间升序，同一次读取的桶归入同一份摘要
func TestQuotaReads(t *testing.T) {
	first, second := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC), time.Date(2026, 12, 3, 12, 15, 0, 0, time.UTC)
	reset := first.Add(7 * 24 * time.Hour)
	snapshot := func(at time.Time, id string, fraction float64) requestdb.QuotaSnapshot {
		return requestdb.QuotaSnapshot{Time: at, Account: "a", BucketID: id, Window: "weekly", RemainingFraction: fraction, ResetTime: &reset}
	}
	reads := quotaReads([]requestdb.QuotaSnapshot{
		snapshot(first, "gemini-weekly", 1), snapshot(first, "3p-weekly", 1),
		snapshot(second, "gemini-weekly", 0.9), snapshot(second, "3p-weekly", 0.5),
	})
	if len(reads) != 2 || !reads[0].At.Equal(first) || !reads[1].At.Equal(second) || len(reads[1].Summary.Groups) != 2 {
		t.Fatalf("还原的读取 = %+v", reads)
	}
	var fractions []float64
	for _, group := range reads[1].Summary.Groups {
		for _, bucket := range group.Buckets {
			fractions = append(fractions, bucket.RemainingFraction)
			if bucket.ResetTime != reset.Format(time.RFC3339) {
				t.Fatalf("重置时刻 = %q", bucket.ResetTime)
			}
		}
	}
	if len(fractions) != 2 || fractions[0]+fractions[1] != 1.4 {
		t.Fatalf("第二次读取的剩余比例 = %v", fractions)
	}
}
