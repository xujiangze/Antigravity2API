package app

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
)

// listClientPromptMisses 分页返回客户端识别的待审清单：q 匹配系统提示、模型、来源与指纹，status 取 pending 或 recognized 时只返回按当前规则仍未识别或已能识别的记录；refreshing 为真表示识别结果正在按新规则后台重算
func (s *server) listClientPromptMisses(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, offset := parsePageParams(query.Get("limit"), query.Get("offset"), 50, 200)
	items, total := s.deps.Intercept.ListPromptMisses(query.Get("q"), query.Get("status"), limit, offset)
	writeJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"total":      total,
		"refreshing": s.deps.Intercept.PromptMissesRefreshing(),
	})
}

// getClientPromptMiss 返回一条待审记录的系统提示全文、是否已能识别与开头的几句
func (s *server) getClientPromptMiss(w http.ResponseWriter, r *http.Request) {
	miss, ok := s.deps.Intercept.GetPromptMiss(strings.TrimSpace(r.PathValue("fingerprint")))
	if !ok {
		writeError(w, http.StatusNotFound, "prompt_miss_not_found", "待审记录不存在")
		return
	}
	writeJSON(w, http.StatusOK, miss)
}

// deleteClientPromptMiss 删除一条待审记录
func (s *server) deleteClientPromptMiss(w http.ResponseWriter, r *http.Request) {
	fingerprint := strings.TrimSpace(r.PathValue("fingerprint"))
	if !s.deps.Intercept.DeletePromptMiss(fingerprint) {
		writeError(w, http.StatusNotFound, "prompt_miss_not_found", "待审记录不存在")
		return
	}
	slog.InfoContext(r.Context(), "已删除待审记录 | 指纹="+fingerprint, "source", "service")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// clearClientPromptMisses 清空待审清单
func (s *server) clearClientPromptMisses(w http.ResponseWriter, r *http.Request) {
	cleared := s.deps.Intercept.ClearPromptMisses()
	slog.InfoContext(r.Context(), fmt.Sprintf("已清空待审清单 | 条数=%d", cleared), "source", "service")
	writeJSON(w, http.StatusOK, map[string]any{"cleared": cleared})
}

// clientPromptSentences 是试算与放行请求的参数：待审记录的指纹、选中的身份句与可选的客户端名
type clientPromptSentences struct {
	Fingerprint string   `json:"fingerprint"`
	Sentences   []string `json:"sentences"`
	Label       string   `json:"label,omitempty"`
}

// testClientPrompt 只读试算：把选中的句子作为候选身份加入现有白名单后，这条待审记录的系统提示能否获准；不保存任何配置
func (s *server) testClientPrompt(w http.ResponseWriter, r *http.Request) {
	var input clientPromptSentences
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	miss, ok := s.deps.Intercept.GetPromptMiss(strings.TrimSpace(input.Fingerprint))
	if !ok {
		writeError(w, http.StatusNotFound, "prompt_miss_not_found", "待审记录不存在")
		return
	}
	list := s.deps.Intercept.GetClientIdentities().Identities
	for _, sentence := range input.Sentences {
		list = append(list, intercept.ClientIdentity{Name: "Candidate", Sentence: sentence})
	}
	match, recognized, err := s.deps.Intercept.TestClientIdentities(miss.Text, list)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_sentences", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"recognized": recognized,
		"matched":    match,
	})
}

// allowClientPrompt 把选中的句子作为身份加入客户端身份白名单并保存，保存后下一次请求即获准；不再修改删句规则
func (s *server) allowClientPrompt(w http.ResponseWriter, r *http.Request) {
	var input clientPromptSentences
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if _, ok := s.deps.Intercept.GetPromptMiss(strings.TrimSpace(input.Fingerprint)); !ok {
		writeError(w, http.StatusNotFound, "prompt_miss_not_found", "待审记录不存在")
		return
	}
	list := s.deps.Intercept.GetClientIdentities().Identities
	name := strings.TrimSpace(input.Label)
	if name == "" {
		name = "Custom"
	}
	added := 0
	for _, sentence := range input.Sentences {
		if strings.TrimSpace(sentence) == "" {
			continue
		}
		list = append(list, intercept.ClientIdentity{Name: name, Sentence: sentence})
		added++
	}
	if added == 0 {
		writeError(w, http.StatusBadRequest, "invalid_sentences", "没有可加入白名单的身份句")
		return
	}
	if _, err := s.deps.Intercept.SaveClientIdentities(list); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_sentences", err.Error())
		return
	}
	recognized := s.deps.Intercept.RecheckPromptMiss(strings.TrimSpace(input.Fingerprint))
	slog.InfoContext(r.Context(), fmt.Sprintf("已把客户端身份加入白名单 | 指纹=%s | 句数=%d | 名称=%s | 现已获准=%t", input.Fingerprint, len(input.Sentences), name, recognized), "source", "service")
	writeJSON(w, http.StatusOK, map[string]any{"allowed": true, "recognized": recognized})
}
