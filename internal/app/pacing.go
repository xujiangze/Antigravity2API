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

// pacing 是账户的额度配速：Enabled 为配速对该账户生效，Mode 为 inherit、custom 或 off，Rate、StopPercent 与 ResumePercent 为生效的回落速率、停派水位与恢复水位，PausedUntil 为尚未到期的暂停，Stale 表示额度读数已过期、配速水位可能偏低，Groups 按额度组列出配速水位
type pacing struct {
	Enabled       bool                   `json:"enabled"`
	Mode          string                 `json:"mode"`
	Rate          float64                `json:"rate"`
	StopPercent   int                    `json:"stop_percent"`
	ResumePercent int                    `json:"resume_percent"`
	PausedUntil   *time.Time             `json:"paused_until,omitempty"`
	Stale         bool                   `json:"stale"`
	Groups        map[string]pacingGroup `json:"groups"`
}

// pacingGroup 是一个额度组的配速状态：Level 为配速水位，Paced 为正在配速中，Until 为配速中的预计恢复时刻
type pacingGroup struct {
	Level float64    `json:"level"`
	Paced bool       `json:"paced"`
	Until *time.Time `json:"until,omitempty"`
}

// pacing 投影账户的额度配速状态；额度读数超过两个刷新间隔（自动刷新关闭时为 30 分钟）没有更新时标记过期
func (s *server) pacing(status service.AccountStatus, now time.Time) pacing {
	state := status.Pacing
	item := pacing{Enabled: state.Enabled, Mode: "inherit", Rate: state.Rate, StopPercent: state.Stop, ResumePercent: state.Resume, Groups: make(map[string]pacingGroup, len(state.Groups))}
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
		value := pacingGroup{Level: state.Level, Paced: now.Before(state.Until)}
		if value.Paced {
			until := state.Until.UTC()
			value.Until = &until
		}
		item.Groups[group] = value
	}
	return item
}

// pacingInput 是 PATCH /api/accounts/{id} 的额度配速设置：Mode 为 inherit、custom 或 off，custom 时用 Rate、StopPercent 与 ResumePercent
type pacingInput struct {
	Mode          string  `json:"mode"`
	Rate          float64 `json:"rate"`
	StopPercent   int     `json:"stop_percent"`
	ResumePercent int     `json:"resume_percent"`
}

// validatePacing 校验账户的额度配速设置：模式为 inherit、custom 或 off；自定义时回落速率为 0.5 到 24 的每小时百分点，停派水位为 1 到 100，恢复水位为小于停派水位的非负整数
func validatePacing(input pacingInput) error {
	switch input.Mode {
	case "inherit", auth.PacingOff:
		return nil
	case auth.PacingCustom:
		if input.Rate < config.MinPacingRate || input.Rate > config.MaxPacingRate {
			return fmt.Errorf("自定义回落速率必须是 %.1f 到 %.0f 之间的数字，单位为每小时下降的百分点", config.MinPacingRate, config.MaxPacingRate)
		}
		if input.StopPercent < 1 || input.StopPercent > 100 {
			return fmt.Errorf("自定义停派水位必须是 1 到 100 的整数")
		}
		if input.ResumePercent < 0 || input.ResumePercent >= input.StopPercent {
			return fmt.Errorf("自定义恢复水位必须是小于停派水位的非负整数")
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

// lowerPacing 把账户各额度组的配速水位一次性下调 points 个百分点并返回该账户，账户没有开启配速时返回 409
func (s *server) lowerPacing(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Points float64 `json:"points"`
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
	if input.Points < 1 || input.Points > 100 {
		writeError(w, http.StatusBadRequest, "invalid_request", "下调幅度必须是 1 到 100 个百分点")
		return
	}
	if !current.Pacing.Enabled {
		writeError(w, http.StatusConflict, "pacing_disabled", "账户未开启额度配速: "+id)
		return
	}
	s.deps.Service.LowerPacing(r.Context(), id, input.Points)
	item, _ := s.findAccount(id)
	writeJSON(w, http.StatusOK, item)
}
