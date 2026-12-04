package app

import (
	"fmt"
	"net/http"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/auth"
	"github.com/Mag1cFall/Antigravity2API/internal/config"
	"github.com/Mag1cFall/Antigravity2API/internal/service"
)

// staleQuota 是额度自动刷新关闭时判定额度读数过期的时长，取默认刷新间隔的两倍
const staleQuota = 30 * time.Minute

// pacing 是账户的额度配速：Enabled 为配速对该账户生效，Mode 为 inherit、custom 或 off，WindowHours、Percent 与 HeadroomPercent 为生效的配速窗口小时数、配速比例与全局配速提前量，PausedUntil 为尚未到期的暂停，Stale 表示额度读数已过期、窗口内花费可能偏低，Groups 按额度组列出窗口内花费
type pacing struct {
	Enabled         bool                   `json:"enabled"`
	Mode            string                 `json:"mode"`
	WindowHours     int                    `json:"window_hours"`
	Percent         int                    `json:"percent"`
	HeadroomPercent int                    `json:"headroom_percent"`
	PausedUntil     *time.Time             `json:"paused_until,omitempty"`
	Stale           bool                   `json:"stale"`
	Groups          map[string]pacingGroup `json:"groups"`
}

// pacingGroup 是一个额度组的配速状态：Spend 为窗口内花费，Limit 为配速界线，Paced 为正在配速中，Until 为配速中的预计恢复时刻
type pacingGroup struct {
	Spend float64    `json:"spend"`
	Limit float64    `json:"limit"`
	Paced bool       `json:"paced"`
	Until *time.Time `json:"until,omitempty"`
}

// pacing 投影账户的额度配速状态；额度读数超过两个刷新间隔（自动刷新关闭时为 30 分钟）没有更新时标记过期
func (s *server) pacing(status service.AccountStatus, now time.Time) pacing {
	state := status.Pacing
	item := pacing{Enabled: state.Enabled, Mode: "inherit", WindowHours: int(state.Window / time.Hour), Percent: state.Percent, HeadroomPercent: state.Headroom, Groups: make(map[string]pacingGroup, len(state.Groups))}
	if status.PacingMode != "" {
		item.Mode = status.PacingMode
	}
	if until := state.PausedUntil; now.Before(until) {
		until = until.UTC()
		item.PausedUntil = &until
	}
	if !status.QuotaAt.IsZero() {
		maxAge := staleQuota
		if interval := s.live.Load().QuotaRefreshInterval; interval > 0 {
			maxAge = 2 * interval
		}
		item.Stale = now.Sub(status.QuotaAt) > maxAge
	}
	for group, state := range state.Groups {
		value := pacingGroup{Spend: state.Spend, Limit: state.Line, Paced: now.Before(state.Until)}
		if value.Paced {
			until := state.Until.UTC()
			value.Until = &until
		}
		item.Groups[group] = value
	}
	return item
}

// pacingInput 是 PATCH /api/accounts/{id} 的额度配速设置：Mode 为 inherit、custom 或 off，custom 时用 WindowHours 与 Percent
type pacingInput struct {
	Mode        string `json:"mode"`
	WindowHours int    `json:"window_hours"`
	Percent     int    `json:"percent"`
}

// validatePacing 校验账户的额度配速设置：模式为 inherit、custom 或 off；自定义时窗口为 1 到 168 的整小时，比例为 1 到 100 且大于全局配速提前量
func validatePacing(input pacingInput, headroom int) error {
	switch input.Mode {
	case "inherit", auth.PacingOff:
		return nil
	case auth.PacingCustom:
		hours := int(config.MaxPacingWindow / time.Hour)
		if input.WindowHours < 1 || input.WindowHours > hours {
			return fmt.Errorf("自定义配速窗口必须是 1 到 %d 的整数小时", hours)
		}
		if input.Percent < 1 || input.Percent > 100 {
			return fmt.Errorf("自定义配速比例必须是 1 到 100 的整数")
		}
		if input.Percent <= headroom {
			return fmt.Errorf("自定义配速比例必须大于配速提前量 %d", headroom)
		}
		return nil
	}
	return fmt.Errorf("配速模式必须是 inherit、custom 或 off")
}

// pausePacing 把账户的额度配速暂停 minutes 分钟并返回该账户，账户没有开启配速时返回 409
func (s *server) pausePacing(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Minutes int `json:"minutes"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	id := r.PathValue("id")
	current, ok := s.findAccount(id)
	if !ok {
		writeError(w, http.StatusNotFound, "account_not_found", "账户不存在: "+id)
		return
	}
	if input.Minutes < 1 || time.Duration(input.Minutes)*time.Minute > service.MaxPacingPause {
		writeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("暂停时长必须是 1 到 %d 分钟", int(service.MaxPacingPause/time.Minute)))
		return
	}
	if !current.Pacing.Enabled {
		writeError(w, http.StatusConflict, "pacing_disabled", "账户未开启额度配速: "+id)
		return
	}
	s.deps.Service.PausePacing(r.Context(), id, time.Now().Add(time.Duration(input.Minutes)*time.Minute))
	item, _ := s.findAccount(id)
	writeJSON(w, http.StatusOK, item)
}

// resumePacing 结束账户的额度配速暂停并返回该账户
func (s *server) resumePacing(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.findAccount(id); !ok {
		writeError(w, http.StatusNotFound, "account_not_found", "账户不存在: "+id)
		return
	}
	s.deps.Service.ResumePacing(r.Context(), id)
	item, _ := s.findAccount(id)
	writeJSON(w, http.StatusOK, item)
}
