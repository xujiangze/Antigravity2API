package app

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
)

// clientIdentitiesRequest 是保存或试匹配客户端准入配置的参数：identities 与 ua_bypass 缺省时保持现有配置
type clientIdentitiesRequest struct {
	Identities *[]intercept.ClientIdentity `json:"identities,omitempty"`
	UABypass   *intercept.ClientUABypass   `json:"ua_bypass,omitempty"`
	System     string                      `json:"system,omitempty"`
	UserAgent  string                      `json:"user_agent,omitempty"`
}

// getClientIdentities 返回客户端身份白名单、出厂默认、准入 UA 豁免与当前准入模式
func (s *server) getClientIdentities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Intercept.GetClientIdentities())
}

// updateClientIdentities 校验、保存并热更新客户端身份白名单与/或准入 UA 豁免；缺省字段保持现有配置
func (s *server) updateClientIdentities(w http.ResponseWriter, r *http.Request) {
	var input clientIdentitiesRequest
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if input.Identities == nil && input.UABypass == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请提供需要保存的身份白名单或准入 UA 豁免配置")
		return
	}
	view, err := s.deps.Intercept.SaveClientAdmission(input.Identities, input.UABypass)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_identities", err.Error())
		return
	}
	if input.Identities != nil {
		slog.InfoContext(r.Context(), fmt.Sprintf("已保存客户端身份白名单 | 条数=%d", len(view.Identities)), "source", "service")
	}
	if input.UABypass != nil {
		slog.InfoContext(r.Context(), fmt.Sprintf("已保存准入 UA 豁免配置 | 开启=%t | 触发词数=%d", view.UABypass.Enabled, len(view.UABypass.Keywords)), "source", "service")
	}
	writeJSON(w, http.StatusOK, view)
}

// testClientIdentities 用给定或当前的身份白名单与准入 UA 豁免试匹配一次请求，不保存配置
func (s *server) testClientIdentities(w http.ResponseWriter, r *http.Request) {
	var input clientIdentitiesRequest
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	result, err := s.deps.Intercept.TestClientAdmission(input.UserAgent, input.System, input.Identities, input.UABypass)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_identities", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}
