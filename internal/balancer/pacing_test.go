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

// pacingPool 创建开启额度配速的账户池：每小时回落 1 个百分点，水位达到 20 个百分点停派、低于 15 个百分点恢复
func pacingPool() (*Pool, *time.Time) {
	pool, now := testPool(2)
	pool.Pacing(true, 1, 20, 15)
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

// TestPacingStopsAtStopLevelAndResumesAtResumeLevel 验证水位达到停派水位后该额度组不再被调度且不算冷却，恢复时刻按回落到恢复水位计算；恢复到停派水位以下但仍有水位时不重新停派（迟滞），再涨回停派水位才再次停派；预热绕过配速
func TestPacingStopsAtStopLevelAndResumesAtResumeLevel(t *testing.T) {
	pool, now := pacingPool()
	start := *now
	pool.Set("a", models(pacedGemini, pacedClaude))
	pacingRead(pool, now, "a", 1, 1)
	if entered := pacingRead(pool, now, "a", 0.8, 1); strings.Join(entered, ",") != antigravity.QuotaGroupGemini {
		t.Fatalf("新进入配速中的额度组 = %v，期望 gemini", entered)
	}
	read := start.Add(15 * time.Minute)
	until := read.Add(5 * time.Hour)
	var cooldown *CooldownError
	if _, err := pool.Acquire(context.Background(), pacedGemini, "", nil, false, false); !errors.As(err, &cooldown) || !cooldown.Paced || cooldown.Cooling || cooldown.ErrorCode() != "QUOTA_PACED" || !cooldown.Until.Equal(until) {
		t.Fatalf("停派中 Acquire 返回 %v，期望只因配速不可调度、%s 恢复的 CooldownError", err, until)
	}
	if !strings.Contains(cooldown.Error(), "均在配速中") {
		t.Fatalf("错误文案 = %q", cooldown.Error())
	}
	if status, _ := pool.Status("a"); len(status.Cooldown) != 0 {
		t.Fatalf("配速不是冷却，Status.Cooldown = %v", status.Cooldown)
	}
	if recover := pool.Until(pacedGemini); !recover.Equal(until) {
		t.Fatalf("Until = %s，期望配速恢复时刻 %s", recover, until)
	}
	acquire(t, pool, pacedClaude, "", nil).Release()
	if lease, err := pool.Acquire(context.Background(), pacedGemini, "", nil, false, true); err != nil || lease.ID != "a" {
		t.Fatalf("预热绕过配速时 Acquire 返回 %v，期望账户 a", err)
	} else {
		lease.Release()
	}
	status := pool.PacingStatus("a")
	if !status.Enabled || status.Rate != 1 || status.Stop != 20 || status.Resume != 15 || !status.PausedUntil.IsZero() || len(status.Groups) != 2 {
		t.Fatalf("配速状态 = %+v", status)
	}
	if group := status.Groups[antigravity.QuotaGroupGemini]; !near(group.Level, 19.75) || !group.Until.Equal(until) {
		t.Fatalf("gemini 组 = %+v，期望水位 19.75、%s 恢复", group, until)
	}
	if group := status.Groups[antigravity.QuotaGroupThirdParty]; !near(group.Level, 0) || !group.Until.IsZero() {
		t.Fatalf("3p 组 = %+v，期望没有水位", group)
	}
	*now = until
	if lease := acquire(t, pool, pacedGemini, "", nil); lease.ID != "a" {
		t.Fatalf("恢复后选中 %s，期望 a", lease.ID)
	} else {
		lease.Release()
	}
	if entered := pacingRead(pool, now, "a", 0.95, 1); len(entered) != 0 {
		t.Fatalf("水位 19.75 未到停派水位，进入配速中的额度组 = %v", entered)
	}
	acquire(t, pool, pacedGemini, "", nil).Release()
	if entered := pacingRead(pool, now, "a", 0.75, 1); strings.Join(entered, ",") != antigravity.QuotaGroupGemini {
		t.Fatalf("再次涨过停派水位后进入配速中的额度组 = %v，期望 gemini", entered)
	}
}

// TestPacingDecaysBetweenReads 验证两次读取之间水位按回落速率线性下降，闲置不积累额度
func TestPacingDecaysBetweenReads(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.9, 1)
	if level := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini].Level; !near(level, 9.75) {
		t.Fatalf("15 分钟后的水位 = %v，期望 9.75", level)
	}
	*now = now.Add(5 * time.Hour)
	if level := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini].Level; !near(level, 4.75) {
		t.Fatalf("5 小时后的水位 = %v，期望 4.75", level)
	}
	*now = now.Add(24 * time.Hour)
	if level := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini].Level; level != 0 {
		t.Fatalf("水位应回落到 0 为止 = %v", level)
	}
	if drops := pool.spends["a"][antigravity.QuotaGroupGemini]; len(drops) != 1 || !near(drops[0].amount, 10) {
		t.Fatalf("下降记录 = %+v，期望单位是百分点", drops)
	}
}

// TestPacingRebasesOnWeeklyReset 验证周额度重置后剩余比例回升只重设基线、不记负数
func TestPacingRebasesOnWeeklyReset(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.9, 1)
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.95, 1)
	if level := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini].Level; !near(level, 14.25) {
		t.Fatalf("水位 = %v，期望 14.25", level)
	}
}

// TestPacingOverrideModes 验证账户关闭配速后不再被停派，自定义回落速率与水位按自己的界线计算，无效的自定义按跟随全局处理
func TestPacingOverrideModes(t *testing.T) {
	pool, now := pacingPool()
	ids := []string{"off", "custom", "invalid"}
	for _, id := range ids {
		pool.Set(id, models(pacedGemini))
	}
	pool.PacingOverride("off", PacingOverride{Mode: PacingOff})
	pool.PacingOverride("custom", PacingOverride{Mode: PacingCustom, Rate: 1, Stop: 10, Resume: 5})
	pool.PacingOverride("invalid", PacingOverride{Mode: PacingCustom})
	for _, id := range ids {
		pacingRead(pool, now, id, 1, 1)
		pacingRead(pool, now, id, 0.85, 1)
	}
	if paced := pool.paced("off", *now)[antigravity.QuotaGroupGemini]; paced {
		t.Fatal("关闭配速后仍被停派")
	}
	if paced := pool.paced("custom", *now)[antigravity.QuotaGroupGemini]; !paced {
		t.Fatal("自定义停派水位 10 时未被停派")
	}
	if paced := pool.paced("invalid", *now)[antigravity.QuotaGroupGemini]; paced {
		t.Fatal("无效的自定义设置应按全局停派水位 20 处理")
	}
	if status := pool.PacingStatus("custom"); !status.Enabled || status.Rate != 1 || status.Stop != 10 || status.Resume != 5 {
		t.Fatalf("custom 的配速状态 = %+v", status)
	}
	if status := pool.PacingStatus("off"); status.Enabled || status.Stop != 20 {
		t.Fatalf("off 的配速状态 = %+v", status)
	}
}

// TestPacingPauseBypassesUntilItEnds 验证暂停期间账户照常调度、暂停到期后回到停派中，暂停可落盘恢复，恢复配速立即生效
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

// TestPacingLowerLiftsStop 验证配速下调把水位一次性降低：降到恢复水位以上仍在停派中，降到恢复水位以下立即恢复调度，下调超过水位时水位为 0
func TestPacingLowerLiftsStop(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.7, 1)
	if lease, err := pool.Acquire(context.Background(), pacedGemini, "", nil, false, false); err == nil {
		lease.Release()
		t.Fatal("水位 29.75 时仍可调度")
	}
	if levels := pool.LowerPacing("a", 12); !near(levels[antigravity.QuotaGroupGemini], 17.75) {
		t.Fatalf("下调后水位 = %v，期望 17.75", levels[antigravity.QuotaGroupGemini])
	}
	if until := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini].Until; until.IsZero() {
		t.Fatal("水位 17.75 仍在恢复水位之上，应保持停派")
	}
	if levels := pool.LowerPacing("a", 10); !near(levels[antigravity.QuotaGroupGemini], 7.75) {
		t.Fatalf("再次下调后水位 = %v，期望 7.75", levels[antigravity.QuotaGroupGemini])
	}
	acquire(t, pool, pacedGemini, "", nil).Release()
	if group := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini]; !near(group.Level, 7.75) || !group.Until.IsZero() {
		t.Fatalf("下调后的 gemini 组 = %+v，期望水位 7.75 且不在停派中", group)
	}
	pool.LowerPacing("a", 30)
	if group := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini]; group.Level != 0 {
		t.Fatalf("下调超过水位时水位 = %v，期望 0", group.Level)
	}
}

// TestPacingDisabledNeverBlocks 验证全局关闭配速或从未设置配速时账户不会因水位被排除
func TestPacingDisabledNeverBlocks(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pool.Pacing(false, 1, 20, 15)
	pacingRead(pool, now, "a", 0.1, 1)
	acquire(t, pool, pacedGemini, "", nil).Release()
	if status := pool.PacingStatus("a"); status.Enabled || len(status.Groups) != 2 || !near(status.Groups[antigravity.QuotaGroupGemini].Level, 89.75) {
		t.Fatalf("关闭后的配速状态 = %+v", status)
	}
	fresh, freshNow := testPool(2)
	fresh.Set("a", models(pacedGemini))
	pacingRead(fresh, freshNow, "a", 1, 1)
	pacingRead(fresh, freshNow, "a", 0.5, 1)
	acquire(t, fresh, pacedGemini, "", nil).Release()
}

// TestReplayQuotaRebuildsLevel 验证重放账本中的额度读取重建配速水位，账户已有读数后不再重放
func TestReplayQuotaRebuildsLevel(t *testing.T) {
	pool, now := testPool(2)
	pool.Pacing(true, 1, 20, 15)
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
	if level := pool.PacingStatus("a").Groups[antigravity.QuotaGroupGemini].Level; !near(level, 19.5) {
		t.Fatalf("重放后水位 = %v，期望 19.5", level)
	}
}

// TestPacingForgetsDropsOlderThanRetention 验证超过保留时长的下降记录在下一次记下降时被丢弃
func TestPacingForgetsDropsOlderThanRetention(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "a", 0.9, 1)
	*now = now.Add(10 * 24 * time.Hour)
	pacingRead(pool, now, "a", 0.85, 1)
	if drops := pool.spends["a"][antigravity.QuotaGroupGemini]; len(drops) != 1 || !near(drops[0].amount, 5) {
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

// TestPacingBorrowsOtherAccountForStickySession 验证粘连账户停派中时会话借用其他账户
func TestPacingBorrowsOtherAccountForStickySession(t *testing.T) {
	pool, now := pacingPool()
	pool.Set("a", models(pacedGemini))
	pool.Set("b", models(pacedGemini))
	pacingRead(pool, now, "a", 1, 1)
	pacingRead(pool, now, "b", 1, 1)
	pool.Bind("cascade", "a", *now)
	pacingRead(pool, now, "a", 0.8, 1)
	if lease := acquire(t, pool, pacedGemini, "cascade", nil); lease.ID != "b" {
		t.Fatalf("粘连账户停派中时选中 %s，期望借用 b", lease.ID)
	}
}
