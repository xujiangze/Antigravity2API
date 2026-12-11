package app

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
)

// getInterceptOverview 返回风控拦截概览指标与各关卡开关状态
func (s *server) getInterceptOverview(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"overview": s.deps.Intercept.Overview(),
	})
}

// getInterceptStats 返回指定时间窗口（today / 7d / 30d）的漏斗统计与命中归并
func (s *server) getInterceptStats(w http.ResponseWriter, r *http.Request) {
	since := interceptSince(r.URL.Query().Get("range"), time.Now())
	stats, err := s.ledger.InterceptStats(r.Context(), since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "intercept_stats_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// getInterceptLatency 返回指定时间窗口（today / 7d / 30d）出站前本地检查的耗时走势与各阶段平均耗时
func (s *server) getInterceptLatency(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	report, err := s.ledger.CheckLatency(r.Context(), interceptSince(r.URL.Query().Get("range"), now), now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "intercept_latency_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// getInterceptFeed 返回指定时间窗口与关卡的拦截流水或上游拒答漏拦列表
func (s *server) getInterceptFeed(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	since := interceptSince(query.Get("range"), time.Now())
	limit, _ := parsePageParams(query.Get("limit"), "", 100, 200)
	rows, more, err := s.ledger.InterceptFeed(r.Context(), since, query.Get("gate"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "intercept_feed_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rows":  rows,
		"more":  more,
		"since": since.UTC(),
	})
}

// getInterceptDistill 返回蒸馏检测关当前配置与出厂内置正则参照
func (s *server) getInterceptDistill(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Intercept.GetDistill())
}

// updateInterceptDistill 校验、落盘并热更新蒸馏检测配置
func (s *server) updateInterceptDistill(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intercept == nil {
		writeError(w, http.StatusServiceUnavailable, "intercept_unavailable", "风控引擎未启用")
		return
	}
	var input intercept.DistillConfig
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	view, err := s.deps.Intercept.UpdateDistill(input)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_distill_config", err.Error())
		return
	}
	slog.InfoContext(r.Context(), fmt.Sprintf("已更新蒸馏检测配置 | 开启=%t | 规则=%d", view.Enabled, len(view.Rules)), "source", "service")
	writeJSON(w, http.StatusOK, view)
}

// resetInterceptDistill 将蒸馏检测全部规则与参数恢复为出厂默认
func (s *server) resetInterceptDistill(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intercept == nil {
		writeError(w, http.StatusServiceUnavailable, "intercept_unavailable", "风控引擎未启用")
		return
	}
	view, err := s.deps.Intercept.ResetDistill()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reset_distill_failed", err.Error())
		return
	}
	slog.InfoContext(r.Context(), "已恢复蒸馏检测出厂默认配置", "source", "service")
	writeJSON(w, http.StatusOK, view)
}

// getInterceptNSFW 返回成人内容检测关当前配置与出厂内置词库/红线/模板参照
func (s *server) getInterceptNSFW(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Intercept.GetNSFW())
}

// updateInterceptNSFW 校验、落盘并热更新成人内容检测配置
func (s *server) updateInterceptNSFW(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intercept == nil {
		writeError(w, http.StatusServiceUnavailable, "intercept_unavailable", "风控引擎未启用")
		return
	}
	var input intercept.NSFWConfig
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	view, err := s.deps.Intercept.UpdateNSFW(input)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_nsfw_config", err.Error())
		return
	}
	slog.InfoContext(r.Context(), fmt.Sprintf("已更新成人内容检测配置 | 开启=%t | 观察=%t | 词条=%d", view.Enabled, view.Shadow, len(view.Keywords)), "source", "service")
	writeJSON(w, http.StatusOK, view)
}

// resetInterceptNSFW 将成人内容检测全部规则与参数恢复为出厂默认
func (s *server) resetInterceptNSFW(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intercept == nil {
		writeError(w, http.StatusServiceUnavailable, "intercept_unavailable", "风控引擎未启用")
		return
	}
	view, err := s.deps.Intercept.ResetNSFW()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reset_nsfw_failed", err.Error())
		return
	}
	slog.InfoContext(r.Context(), "已恢复成人内容检测出厂默认配置", "source", "service")
	writeJSON(w, http.StatusOK, view)
}

// getInterceptHardRegex 返回硬正则关当前配置与出厂内置规则参照
func (s *server) getInterceptHardRegex(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Intercept.GetHardRegex())
}

// updateInterceptHardRegex 校验、落盘并热更新硬正则配置
func (s *server) updateInterceptHardRegex(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intercept == nil {
		writeError(w, http.StatusServiceUnavailable, "intercept_unavailable", "风控引擎未启用")
		return
	}
	var input intercept.HardRegexConfig
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	view, err := s.deps.Intercept.UpdateHardRegex(input)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_hard_regex_config", err.Error())
		return
	}
	slog.InfoContext(r.Context(), fmt.Sprintf("已更新硬正则配置 | 开启=%t | 规则=%d", view.Enabled, len(view.Rules)), "source", "service")
	writeJSON(w, http.StatusOK, view)
}

// resetInterceptHardRegex 将硬正则列表重置为出厂内置（恢复随版本更新跟踪）
func (s *server) resetInterceptHardRegex(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intercept == nil {
		writeError(w, http.StatusServiceUnavailable, "intercept_unavailable", "风控引擎未启用")
		return
	}
	view, err := s.deps.Intercept.ResetHardRegex()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reset_hard_regex_failed", err.Error())
		return
	}
	slog.InfoContext(r.Context(), "已恢复硬正则出厂内置规则", "source", "service")
	writeJSON(w, http.StatusOK, view)
}

// testIntercept 只读试跑四道风控关卡，返回各关模拟结果，不写入账本也不触发封禁
func (s *server) testIntercept(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intercept == nil {
		writeError(w, http.StatusServiceUnavailable, "intercept_unavailable", "风控引擎未启用")
		return
	}
	var input intercept.TestInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Intercept.Test(input))
}

// listInterceptRefusals 分页返回拒答缓存条目，支持按关键字与轨道（user/combined/system）筛选
func (s *server) listInterceptRefusals(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, offset := parsePageParams(query.Get("limit"), query.Get("offset"), 50, 200)
	items, total := s.deps.Intercept.ListRefusals(query.Get("q"), query.Get("track"), limit, offset)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": total,
	})
}

// deleteInterceptRefusal 删除单条拒答缓存记录
func (s *server) deleteInterceptRefusal(w http.ResponseWriter, r *http.Request) {
	fingerprint := strings.TrimSpace(r.PathValue("fingerprint"))
	if !s.deps.Intercept.DeleteRefusal(fingerprint) {
		writeError(w, http.StatusNotFound, "refusal_not_found", "拒答缓存记录不存在")
		return
	}
	slog.InfoContext(r.Context(), "已删除拒答缓存条目 | 指纹="+fingerprint, "source", "service")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// clearInterceptRefusals 清空全部拒答缓存与待晋升候选
func (s *server) clearInterceptRefusals(w http.ResponseWriter, r *http.Request) {
	cleared := s.deps.Intercept.ClearRefusals()
	slog.InfoContext(r.Context(), fmt.Sprintf("已清空拒答缓存 | 条数=%d", cleared), "source", "service")
	writeJSON(w, http.StatusOK, map[string]any{"cleared": cleared})
}

// listInterceptDevices 返回已封禁客户端设备列表与当前窗口内有违规记次但未封禁的设备
func (s *server) listInterceptDevices(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, offset := parsePageParams(query.Get("limit"), query.Get("offset"), 50, 200)
	bans, total := s.deps.Intercept.ListDeviceBans(query.Get("q"), limit, offset)
	active := s.deps.Intercept.ListActiveDevices(50)
	writeJSON(w, http.StatusOK, map[string]any{
		"bans":   bans,
		"total":  total,
		"active": active,
	})
}

// banInterceptDevice 由管理员手动封禁客户端设备
func (s *server) banInterceptDevice(w http.ResponseWriter, r *http.Request) {
	var input struct {
		DeviceID string `json:"device_id"`
		Reason   string `json:"reason"`
		Label    string `json:"label"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if s.deps.Intercept == nil {
		writeError(w, http.StatusServiceUnavailable, "intercept_unavailable", "风控引擎未启用")
		return
	}
	ban, err := s.deps.Intercept.BanDevice(input.DeviceID, input.Reason, input.Label)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_device", err.Error())
		return
	}
	slog.WarnContext(r.Context(), fmt.Sprintf("管理员手动封禁客户端设备 | 设备=%s | 原因=%s", ban.DeviceID, ban.Reason), "source", "service")
	writeJSON(w, http.StatusOK, ban)
}

// clearInterceptDeviceBans 解除全部已封禁客户端设备并清零其历史违规记次（不影响拒答缓存与未封禁客户端设备）
func (s *server) clearInterceptDeviceBans(w http.ResponseWriter, r *http.Request) {
	cleared, err := s.deps.Intercept.ClearDeviceBans()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "clear_device_bans_failed", err.Error())
		return
	}
	slog.InfoContext(r.Context(), fmt.Sprintf("已清空客户端设备封禁 | 数量=%d", cleared), "source", "service")
	writeJSON(w, http.StatusOK, map[string]any{"cleared": cleared})
}

// unbanInterceptDevice 解除指定客户端设备封禁并清除其违规记次
func (s *server) unbanInterceptDevice(w http.ResponseWriter, r *http.Request) {
	deviceID := strings.TrimSpace(r.PathValue("id"))
	if !s.deps.Intercept.UnbanDevice(deviceID) {
		writeError(w, http.StatusNotFound, "device_not_found", "客户端设备记录不存在")
		return
	}
	slog.InfoContext(r.Context(), "已解封客户端设备 | 设备="+deviceID, "source", "service")
	writeJSON(w, http.StatusOK, map[string]any{"unbanned": true})
}

func interceptSince(rangeParam string, now time.Time) time.Time {
	local := now.In(time.Local)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	switch strings.ToLower(strings.TrimSpace(rangeParam)) {
	case "7d":
		return today.AddDate(0, 0, -6)
	case "30d":
		return today.AddDate(0, 0, -29)
	default:
		return today
	}
}

func parsePageParams(limitRaw, offsetRaw string, defaultLimit, maxLimit int) (int, int) {
	limit := defaultLimit
	if v, err := strconv.Atoi(strings.TrimSpace(limitRaw)); err == nil && v > 0 {
		limit = min(v, maxLimit)
	}
	offset := 0
	if v, err := strconv.Atoi(strings.TrimSpace(offsetRaw)); err == nil && v > 0 {
		offset = v
	}
	return limit, offset
}
