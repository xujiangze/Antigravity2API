package app

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/Mag1cFall/Antigravity2API/internal/config"
	"github.com/Mag1cFall/Antigravity2API/internal/prompt"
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

// clientPromptSentences 是试算与放行请求的参数：待审记录的指纹、选中的句子与可选的客户端名
type clientPromptSentences struct {
	Fingerprint string   `json:"fingerprint"`
	Sentences   []string `json:"sentences"`
	Label       string   `json:"label,omitempty"`
}

// testClientPrompt 只读试算：把选中的句子加进现有规则后，这条待审记录的系统提示能否被识别、会删去哪些句子；不保存任何配置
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
	extra, err := prompt.AppendRules("", input.Sentences, "")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_sentences", err.Error())
		return
	}
	rules, err := s.rejected.parseWith(extra)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_sentences", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"recognized": rules.Recognized(miss.Text),
		"dropped":    rules.Dropped(miss.Text),
	})
}

// allowClientPrompt 把选中的句子加进自定义规则并保存，保存后下一次请求即被识别；REJECTED_RULES 由进程环境变量决定时不能在这里修改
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
	_, err := s.saveConfig(r, func(cfg *config.Config) error {
		if slices.Contains(cfg.Environment, "REJECTED_RULES") {
			return errors.New("REJECTED_RULES 由进程环境变量决定，不能在待审清单里修改")
		}
		rules, err := prompt.AppendRules(cfg.RejectedRules, input.Sentences, strings.TrimSpace(input.Label))
		if err != nil {
			return err
		}
		cfg.RejectedRules = rules
		return nil
	})
	if err != nil {
		writeError(w, err.status, err.code, err.message)
		return
	}
	recognized := s.deps.Intercept.RecheckPromptMiss(strings.TrimSpace(input.Fingerprint))
	slog.InfoContext(r.Context(), fmt.Sprintf("已放行未识别的客户端系统提示 | 指纹=%s | 句数=%d | 名称=%s | 现已识别=%t", input.Fingerprint, len(input.Sentences), input.Label, recognized), "source", "service")
	writeJSON(w, http.StatusOK, map[string]any{"allowed": true, "recognized": recognized})
}
