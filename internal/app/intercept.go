package app

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

// getInterceptOverview 返回风控拦截概览指标
func (s *server) getInterceptOverview(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"overview": s.deps.Intercept.Overview(),
	})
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
