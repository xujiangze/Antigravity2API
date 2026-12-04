package balancer

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
)

const (
	pacedGemini = "gemini-4-argon-high"
	pacedClaude = "claude-opus-5-5-high"
)

// weeklyQuota 生成带窗口名的额度摘要：5 小时桶满额，每周桶的剩余比例取参数
func weeklyQuota(reset time.Time, geminiWeekly, thirdPartyWeekly float64) antigravity.QuotaSummary {
	bucket := func(id, window string, fraction float64) antigravity.QuotaBucket {
		return antigravity.QuotaBucket{BucketID: id, Window: window, ResetTime: reset.Format(time.RFC3339), RemainingFraction: fraction}
	}
	return antigravity.QuotaSummary{Groups: []antigravity.QuotaGroup{
		{Buckets: []antigravity.QuotaBucket{bucket("gemini-weekly", "weekly", geminiWeekly), bucket("gemini-5h", "5h", 1)}},
		{Buckets: []antigravity.QuotaBucket{bucket("3p-weekly", "weekly", thirdPartyWeekly), bucket("3p-5h", "5h", 1)}},
	}}
}

// pacingPool 创建开启额度配速的账户池：窗口 24 小时、配速比例 20%、提前量 2%，界线为 18%
func pacingPool() (*Pool, *time.Time) {
	pool, now := testPool(2)
	pool.Pacing(true, 24*time.Hour, 20, 2)
	return pool, now
}

// pacingRead 记下账户一次额度读取并把时钟拨过 15 分钟
func pacingRead(pool *Pool, now *time.Time, id string, geminiWeekly, thirdPartyWeekly float64) []string {
	entered := pool.SetQuota(id, weeklyQuota(now.Add(7*24*time.Hour), geminiWeekly, thirdPartyWeekly))
	*now = now.Add(15 * time.Minute)
	return entered
}

// near 判断两个浮点数相等
func near(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

// TestPacingSkipsGroupWhenWindowSpendReachesLine 验证每周额度下降量累计到配速界线后该额度组不再被调度且不算冷却，其他额度组照常，恢复时刻为最早的下降滑出窗口之时；预热绕过配速
func TestPacingSkipsGroupWhenWindowSpendReachesLine(t *testing.T) {
	pool, now := pacingPool()
	start := *now
	pool.Set("a", models(pacedGemini, pacedClaude))
	pacingRead(pool, now, "a", 1, 1)
	for _, fraction := range []float64{0.90, 0.83} {
		if entered := pacingRead(pool, now, "a", fraction, 1); len(entered) != 0 {
			t.Fatalf("窗口内花费 %.2f 时进入配速的额度组 = %v，期望仍在界线之下", 1-fraction, entered)
		}
	}
	if entered := pacingRead(pool, now, "a", 0.81, 1); strings.Join(entered, ",") != antigravity.QuotaGroupGemini {
		t.Fatalf("新进入配速中的额度组 = %v，期望 gemini", entered)
	}
	until := start.Add(15 * time.Minute).Add(24 * time.Hour)
	var cooldown *CooldownError
	if _, err := pool.Acquire(context.Background(), pacedGemini, "", nil, false, false); !errors.As(err, &cooldown) || !cooldown.Paced || cooldown.Cooling || cooldown.ErrorCode() != "QUOTA_PACED" || !cooldown.Until.Equal(until) {
		t.Fatalf("配速中 Acquire 返回 %v，期望只因配速不可调度、%s 恢复的 CooldownError", err, until)
	}
	if !strings.Contains(cooldown.Error(), "均在配速中") {
		t.Fatalf("错误文案 = %q", cooldown.Error())
	}
	if status, _ := pool.Status("a"); len(status.Cooldown) != 0 {
		t.Fatalf("配速不是冷却，Status.Cooldown = %v", status.Cooldown)
	}
	if until := pool.Until(pacedGemini); !until.Equal(until) {
		t.Fatal("Until 应等于配速恢复时刻")
	}
	acquire(t, pool, pacedClaude, "", nil).Release()
	if lease, err := pool.Acquire(context.Background(), pacedGemini, "", nil, false, true); err != nil || lease.ID != "a" {
		t.Fatalf("预热绕过配速时 Acquire 返回 %v，期望账户 a", err)
	} else {
		lease.Release()
	}
	status := pool.PacingStatus("a")
	if !status.Enabled || status.Window != 24*time.Hour || status.Percent != 20 || status.Headroom != 2 || !status.PausedUntil.IsZero() || len(status.Groups) != 2 {
		t.Fatalf("配速状态 = %+v", status)
	}
	if group := status.Groups[antigravity.QuotaGroupGemini]; !near(group.Spend, 0.19) || !near(group.Line, 0.18) || !group.Until.Equal(until) {
		t.Fatalf("gemini 组 = %+v，期望花费 0.19、界线 0.18、%s 恢复", group, until)
	}
	if group := status.Groups[antigravity.QuotaGroupThirdParty]; !near(group.Spend, 0) || !group.Until.IsZero() {
		t.Fatalf("3p 组 = %+v，期望没有花费", group)
	}
	*now = until
	if lease := acquire(t, pool, pacedGemini, "", nil); lease.ID != "a" {
		t.Fatalf("恢复后选中 %s，期望 a", lease.ID)
	} else {
		lease.Release()
	}
	if group := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini]; !near(group.Spend, 0.09) || !group.Until.IsZero() {
		t.Fatalf("恢复后 gemini 组 = %+v，期望花费 0.09", group)
	}
}

// TestPacingRebasesOnWeeklyReset 验证周额度重置后剩余比例回升只重设基线、不记负数，重置前的下降仍留在窗口内
func TestPacingRebasesOnWeeklyReset(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.9, 1)
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.95, 1)
	if spend := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini].Spend; !near(spend, 0.15) {
		t.Fatalf("窗口内花费 = %v，期望 0.15", spend)
	}
}

// TestPacingRollingWindowForgetsOldSpend 验证下降记录按读取时刻滑出窗口，累计花费落到界线之下即恢复
func TestPacingRollingWindowForgetsOldSpend(t *testing.T) {
	pool, now := testPool(2)
	pool.Pacing(true, time.Hour, 20, 2)
	pool.Set("a", models(pacedGemini))
	start := *now
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.9, 1)
	pacingRead(pool, now, "a", 0.8, 1)
	if lease, err := pool.Acquire(context.Background(), pacedGemini, "", nil, false, false); err == nil {
		lease.Release()
		t.Fatal("窗口内花费 0.2 时仍可调度")
	}
	until := start.Add(15 * time.Minute).Add(time.Hour)
	if group := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini]; !group.Until.Equal(until) {
		t.Fatalf("恢复时刻 = %s，期望 %s", group.Until, until)
	}
	*now = until
	if lease := acquire(t, pool, pacedGemini, "", nil); lease.ID != "a" {
		t.Fatalf("最早的下降滑出窗口后选中 %s，期望 a", lease.ID)
	}
}

// TestPacingOverrideModes 验证账户关闭配速后不再被配速，自定义窗口与比例按自己的界线计算，自定义比例不高于提前量时界线为 1%，无效的自定义按跟随全局处理
func TestPacingOverrideModes(t *testing.T) {
	pool, now := pacingPool()
	ids := []string{"off", "custom", "tight", "invalid"}
	for _, id := range ids {
		pool.Set(id, models(pacedGemini))
	}
	pool.PacingOverride("off", PacingOverride{Mode: PacingOff})
	pool.PacingOverride("custom", PacingOverride{Mode: PacingCustom, Window: time.Hour, Percent: 10})
	pool.PacingOverride("tight", PacingOverride{Mode: PacingCustom, Window: 24 * time.Hour, Percent: 2})
	pool.PacingOverride("invalid", PacingOverride{Mode: PacingCustom})
	for _, id := range ids {
		pacingRead(pool, now, id, 1, 1)
		pacingRead(pool, now, id, 0.97, 1)
	}
	for _, id := range ids {
		if paced := pool.paced(id, *now)[antigravity.QuotaGroupGemini]; paced != (id == "tight") {
			t.Errorf("%s 配速中 = %v", id, paced)
		}
	}
	if status := pool.PacingStatus("custom"); !status.Enabled || status.Window != time.Hour || status.Percent != 10 || !near(status.Groups[antigravity.QuotaGroupGemini].Line, 0.08) {
		t.Fatalf("custom 的配速状态 = %+v", status)
	}
	if status := pool.PacingStatus("off"); status.Enabled || status.Percent != 20 {
		t.Fatalf("off 的配速状态 = %+v", status)
	}
	if line := pool.PacingStatus("tight").Groups[antigravity.QuotaGroupGemini].Line; !near(line, 0.01) {
		t.Fatalf("tight 的界线 = %v，期望 0.01", line)
	}
}

// TestPacingPauseBypassesUntilItEnds 验证暂停期间账户照常调度、暂停到期后回到配速中，暂停可落盘恢复，恢复配速立即生效
func TestPacingPauseBypassesUntilItEnds(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.7, 1)
	pool.PausePacing("a", now.Add(30*time.Minute))
	if until := pool.PacingStatus("a").PausedUntil; !until.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("暂停截止 = %s", until)
	}
	acquire(t, pool, pacedGemini, "", nil).Release()
	if pauses := pool.PacingPauses(); len(pauses) != 1 {
		t.Fatalf("未到期的暂停 = %v", pauses)
	}
	*now = now.Add(31 * time.Minute)
	if lease, err := pool.Acquire(context.Background(), pacedGemini, "", nil, false, false); err == nil {
		lease.Release()
		t.Fatal("暂停到期后仍可调度")
	}
	if pauses := pool.PacingPauses(); len(pauses) != 0 {
		t.Fatalf("到期的暂停仍在列表中: %v", pauses)
	}
	pool.RestorePacingPauses(map[string]time.Time{"a": now.Add(time.Hour), "gone": now.Add(-time.Hour)})
	acquire(t, pool, pacedGemini, "", nil).Release()
	if !pool.ResumePacing("a") || pool.ResumePacing("a") {
		t.Fatal("恢复配速应只在暂停中生效一次")
	}
	if lease, err := pool.Acquire(context.Background(), pacedGemini, "", nil, false, false); err == nil {
		lease.Release()
		t.Fatal("恢复配速后仍可调度")
	}
}

// TestPacingDisabledNeverBlocks 验证全局关闭配速或从未设置配速时账户不会因下降量被排除
func TestPacingDisabledNeverBlocks(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pool.Pacing(false, 24*time.Hour, 20, 2)
	pacingRead(pool, now, "a", 0.1, 1)
	acquire(t, pool, pacedGemini, "", nil).Release()
	if status := pool.PacingStatus("a"); status.Enabled || len(status.Groups) != 2 || !near(status.Groups[antigravity.QuotaGroupGemini].Spend, 0.9) {
		t.Fatalf("关闭后的配速状态 = %+v", status)
	}
	fresh, freshNow := testPool(2)
	fresh.Set("a", models(pacedGemini))
	pacingRead(fresh, freshNow, "a", 1, 1)
	pacingRead(fresh, freshNow, "a", 0.5, 1)
	acquire(t, fresh, pacedGemini, "", nil).Release()
}

// TestReplayQuotaRebuildsSpend 验证重放账本中的额度读取重建窗口内花费，账户已有读数后不再重放
func TestReplayQuotaRebuildsSpend(t *testing.T) {
	pool, now := testPool(2)
	pool.Pacing(true, 24*time.Hour, 20, 2)
	pool.Set("a", models(pacedGemini))
	reset := now.Add(7 * 24 * time.Hour)
	reads := []QuotaRead{
		{At: *now, Summary: weeklyQuota(reset, 1, 1)},
		{At: now.Add(15 * time.Minute), Summary: weeklyQuota(reset, 0.9, 1)},
		{At: now.Add(30 * time.Minute), Summary: weeklyQuota(reset, 0.8, 1)},
	}
	*now = now.Add(45 * time.Minute)
	pool.ReplayQuota("a", reads)
	pool.ReplayQuota("a", []QuotaRead{{At: *now, Summary: weeklyQuota(reset, 0, 1)}})
	if spend := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini].Spend; !near(spend, 0.2) {
		t.Fatalf("重放后窗口内花费 = %v，期望 0.2", spend)
	}
}

// TestPacingForgetsSpendOlderThanAWeek 验证超过保留时长的下降记录在下一次记下降时被丢弃
func TestPacingForgetsSpendOlderThanAWeek(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.9, 1)
	*now = now.Add(8 * 24 * time.Hour)
	pacingRead(pool, now, "a", 0.85, 1)
	if drops := pool.spends["a"][antigravity.QuotaGroupGemini]; len(drops) != 1 || !near(drops[0].amount, 0.05) {
		t.Fatalf("下降记录 = %+v，期望只剩最近一条", drops)
	}
}

// TestPacingWithCooldownReportsBothCauses 验证账户既有冷却又有配速时错误同时说明两种原因，原因码留给上游
func TestPacingWithCooldownReportsBothCauses(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedClaude))
	pool.Set("b", models(pacedClaude))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 1, 0.7)
	pacingRead(pool, now, "b", 1, 1)
	pool.Limit("b", antigravity.QuotaGroupThirdParty, now.Add(time.Hour))
	var cooldown *CooldownError
	if _, err := pool.Acquire(context.Background(), pacedClaude, "", nil, false, false); !errors.As(err, &cooldown) || !cooldown.Paced || !cooldown.Cooling || cooldown.ErrorCode() != "" || !strings.Contains(cooldown.Error(), "冷却或配速中") {
		t.Fatalf("Acquire 返回 %v，期望同时说明冷却与配速的 CooldownError", err)
	}
}

// TestPacingBorrowsOtherAccountForStickySession 验证粘连账户配速中时会话借用其他账户
func TestPacingBorrowsOtherAccountForStickySession(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pool.Set("b", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "b", 1, 1)
	pool.Bind("cascade", "a", *now)
	pacingRead(pool, now, "a", 0.8, 1)
	if lease := acquire(t, pool, pacedGemini, "cascade", nil); lease.ID != "b" {
		t.Fatalf("粘连账户配速中时选中 %s，期望借用 b", lease.ID)
	}
}
