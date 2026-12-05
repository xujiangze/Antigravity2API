package app

import (
	"testing"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/auth"
	"github.com/Mag1cFall/Antigravity2API/internal/balancer"
	"github.com/Mag1cFall/Antigravity2API/internal/config"
	"github.com/Mag1cFall/Antigravity2API/internal/service"
)

// TestValidatePacing 验证账户配速设置的校验：模式为 inherit、custom 或 off，自定义的窗口与比例在范围内且比例大于全局提前量
func TestValidatePacing(t *testing.T) {
	for name, input := range map[string]pacingInput{
		"跟随全局":        {Mode: "inherit"},
		"关闭":          {Mode: "off"},
		"自定义":         {Mode: auth.PacingCustom, WindowHours: 168, Percent: 100},
		"未知模式":        {Mode: "auto"},
		"自定义窗口为零":     {Mode: auth.PacingCustom, WindowHours: 0, Percent: 20},
		"自定义窗口超过一周":   {Mode: auth.PacingCustom, WindowHours: 169, Percent: 20},
		"自定义比例为零":     {Mode: auth.PacingCustom, WindowHours: 24, Percent: 0},
		"自定义比例超过一百":   {Mode: auth.PacingCustom, WindowHours: 24, Percent: 101},
		"自定义比例不大于提前量": {Mode: auth.PacingCustom, WindowHours: 24, Percent: 2},
	} {
		err := validatePacing(input, 2)
		if valid := input.Mode == "inherit" || input.Mode == "off" || name == "自定义"; valid != (err == nil) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// TestPacingProjection 验证账户配速状态的投影：未设置的配速模式显示为跟随全局，未到期的暂停与配速中的恢复时刻带出，额度读数超过两个刷新间隔没有更新时标记过期
func TestPacingProjection(t *testing.T) {
	cfg := config.Default()
	cfg.QuotaRefreshInterval = 15 * time.Minute
	s := newAuthServer(t, cfg)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	status := service.AccountStatus{QuotaAt: now.Add(-time.Hour)}
	status.Pacing = balancer.PacingStatus{Enabled: true, Window: 24 * time.Hour, Percent: 20, Headroom: 2, PausedUntil: now.Add(30 * time.Minute), Groups: map[string]balancer.PacingGroup{
		"gemini": {Spend: 0.19, Line: 0.18, Until: reset},
		"3p":     {Spend: 0.01, Line: 0.18},
	}}
	item := s.pacing(status, now)
	if item.Mode != "inherit" || !item.Enabled || item.WindowHours != 24 || item.Percent != 20 || item.HeadroomPercent != 2 || !item.Stale {
		t.Fatalf("配速 = %+v", item)
	}
	if item.PausedUntil == nil || !item.PausedUntil.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("暂停截止 = %v", item.PausedUntil)
	}
	if group := item.Groups["gemini"]; !group.Paced || group.Until == nil || !group.Until.Equal(reset) || group.Spend != 0.19 || group.Limit != 0.18 {
		t.Fatalf("gemini 组 = %+v", group)
	}
	if group := item.Groups["3p"]; group.Paced || group.Until != nil {
		t.Fatalf("3p 组 = %+v", group)
	}
	status.PacingMode, status.QuotaAt, status.Pacing.PausedUntil = auth.PacingCustom, now.Add(-time.Minute), time.Time{}
	if item := s.pacing(status, now); item.Mode != "custom" || item.Stale || item.PausedUntil != nil {
		t.Fatalf("自定义且读数新鲜时的配速 = %+v", item)
	}
}
