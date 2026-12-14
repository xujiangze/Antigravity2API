package app

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
)

// clientIdentitiesRequest 是保存或试匹配身份白名单的参数：identities 为空时使用当前白名单
type clientIdentitiesRequest struct {
	Identities []intercept.ClientIdentity `json:"identities"`
	System     string                     `json:"system,omitempty"`
}

// getClientIdentities 返回客户端身份白名单、出厂默认与当前准入模式
func (s *server) getClientIdentities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Intercept.GetClientIdentities())
}

// updateClientIdentities 校验、保存并热更新客户端身份白名单；空列表表示没有任何身份获准
func (s *server) updateClientIdentities(w http.ResponseWriter, r *http.Request) {
	var input clientIdentitiesRequest
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	view, err := s.deps.Intercept.SaveClientIdentities(input.Identities)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_identities", err.Error())
		return
	}
	slog.InfoContext(r.Context(), fmt.Sprintf("已保存客户端身份白名单 | 条数=%d", len(view.Identities)), "source", "service")
	writeJSON(w, http.StatusOK, view)
}

// testClientIdentities 用给定或当前的身份白名单试匹配一段原始系统提示，不保存配置
func (s *server) testClientIdentities(w http.ResponseWriter, r *http.Request) {
	var input clientIdentitiesRequest
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	list := input.Identities
	if list == nil {
		list = s.deps.Intercept.GetClientIdentities().Identities
	}
	match, ok, err := s.deps.Intercept.TestClientIdentities(input.System, list)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_identities", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"matched": ok, "identity": match})
}
