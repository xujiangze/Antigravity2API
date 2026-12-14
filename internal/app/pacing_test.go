package app

import (
	"testing"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/auth"
	"github.com/Mag1cFall/Antigravity2API/internal/balancer"
	"github.com/Mag1cFall/Antigravity2API/internal/config"
	"github.com/Mag1cFall/Antigravity2API/internal/service"
)

// TestValidatePacing 验证账户配速设置的校验：模式为 inherit、custom 或 off，自定义的回落速率、停派水位与恢复水位在范围内且恢复水位低于停派水位
func TestValidatePacing(t *testing.T) {
	valid := map[string]pacingInput{
		"跟随全局": {Mode: "inherit"},
		"关闭":   {Mode: "off"},
		"自定义":  {Mode: auth.PacingCustom, Rate: 1, StopPercent: 100, ResumePercent: 99},
		"最慢速率": {Mode: auth.PacingCustom, Rate: config.MinPacingRate, StopPercent: 20, ResumePercent: 15},
	}
	invalid := map[string]pacingInput{
		"未知模式":       {Mode: "auto"},
		"速率为零":       {Mode: auth.PacingCustom, Rate: 0, StopPercent: 20, ResumePercent: 15},
		"速率过慢":       {Mode: auth.PacingCustom, Rate: config.MinPacingRate - 0.1, StopPercent: 20, ResumePercent: 15},
		"速率过快":       {Mode: auth.PacingCustom, Rate: config.MaxPacingRate + 0.1, StopPercent: 20, ResumePercent: 15},
		"停派水位为零":     {Mode: auth.PacingCustom, Rate: 1, StopPercent: 0, ResumePercent: 0},
		"停派水位超过一百":   {Mode: auth.PacingCustom, Rate: 1, StopPercent: 101, ResumePercent: 15},
		"恢复水位为负":     {Mode: auth.PacingCustom, Rate: 1, StopPercent: 20, ResumePercent: -1},
		"恢复水位等于停派水位": {Mode: auth.PacingCustom, Rate: 1, StopPercent: 20, ResumePercent: 20},
	}
	for name, input := range valid {
		if err := validatePacing(input); err != nil {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for name, input := range invalid {
		if err := validatePacing(input); err == nil {
			t.Errorf("%s: 被接受", name)
		}
	}
}

// TestPacingProjection 验证账户配速状态的投影：未设置的配速模式显示为跟随全局，未到期的暂停与停派中的恢复时刻带出，额度读数超过两个刷新间隔没有更新时标记过期
func TestPacingProjection(t *testing.T) {
	cfg := config.Default()
	cfg.QuotaRefreshInterval = 15 * time.Minute
	s := newAuthServer(t, cfg)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	status := service.AccountStatus{QuotaAt: now.Add(-time.Hour)}
	status.Pacing = balancer.PacingStatus{Enabled: true, Rate: 1, Stop: 20, Resume: 15, PausedUntil: now.Add(30 * time.Minute), Groups: map[string]balancer.PacingGroup{
		"gemini": {Level: 19.5, Until: reset},
		"3p":     {Level: 0.5},
	}}
	item := s.pacing(status, now)
	if item.Mode != "inherit" || !item.Enabled || item.Rate != 1 || item.StopPercent != 20 || item.ResumePercent != 15 || !item.Stale {
		t.Fatalf("配速 = %+v", item)
	}
	if item.PausedUntil == nil || !item.PausedUntil.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("暂停截止 = %v", item.PausedUntil)
	}
	if group := item.Groups["gemini"]; !group.Paced || group.Until == nil || !group.Until.Equal(reset) || group.Level != 19.5 {
		t.Fatalf("gemini 组 = %+v", group)
	}
	if group := item.Groups["3p"]; group.Paced || group.Until != nil || group.Level != 0.5 {
		t.Fatalf("3p 组 = %+v", group)
	}
	status.PacingMode, status.QuotaAt, status.Pacing.PausedUntil = auth.PacingCustom, now.Add(-time.Minute), time.Time{}
	if item := s.pacing(status, now); item.Mode != "custom" || item.Stale || item.PausedUntil != nil {
		t.Fatalf("自定义且读数新鲜时的配速 = %+v", item)
	}
}
