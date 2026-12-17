package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/internal/requestdb"
	"github.com/Mag1cFall/Antigravity2API/internal/tokencount"
)

// 只公开实际可用账户的原始目录 ID，不添加别名，不合并或猜测思考档位。
func (s *Service) geminiCatalog(accountID string, accounts []string) []antigravity.CatalogModel {
	cfg := s.live.Load()
	return s.pool.ModelsFor(func(id string, model antigravity.CatalogModel) bool {
		if accountID != "" && accountID != id || len(accounts) > 0 && !slices.Contains(accounts, id) {
			return false
		}
		_, hide := hidden(cfg, model)
		return !hide && usable(cfg, model, []string{id})
	})
}

func (s *Service) geminiModel(req antigravity.GenerateRequest) (antigravity.CatalogModel, error) {
	if req.AccountID != "" && len(req.Accounts) > 0 && !slices.Contains(req.Accounts, req.AccountID) {
		return antigravity.CatalogModel{}, &Error{Status: http.StatusForbidden, Message: "account not allowed for this API key"}
	}
	catalog := s.geminiCatalog(req.AccountID, req.Accounts)
	for _, m := range catalog {
		if m.ID == req.Model {
			return m, nil
		}
	}
	// agy 将档位从模型名移到 thinkingLevel。只有显式档位能用于等价匹配，不能按预算或默认值推断。
	level := strings.TrimPrefix(req.Config.ReasoningEffort, "thinking_level_")
	if !req.Gemini.Title && level != "" && req.Config.ThinkingBudget == nil {
		for _, m := range catalog {
			if family, tier := familyOf(m); family == req.Model && tier == level {
				return m, nil
			}
		}
	}
	return antigravity.CatalogModel{}, &Error{Status: http.StatusNotFound, Message: "no matching Gemini model in the permitted account catalog"}
}

func (s *Service) countGemini(req antigravity.GenerateRequest) (int64, error) {
	model, err := s.geminiModel(req)
	if err != nil {
		return 0, err
	}
	var input antigravity.WireRequest
	if json.Unmarshal(req.Gemini.Body, &input) != nil {
		return 0, &Error{Status: http.StatusBadRequest, Message: "cannot estimate token count for this input"}
	}
	return tokencount.Prompt(model.ModelProvider, input), nil
}

// 复用账户池的短期粘连表；只保存令牌、调用范围和模型的联合摘要，不落盘。
func continuationKey(req antigravity.GenerateRequest, token string) string {
	return fmt.Sprintf("continuation:%x", sha256.Sum256([]byte(req.Session+"\x00"+req.Model+"\x00"+token)))
}

func (s *Service) passthrough(ctx context.Context, req antigravity.GenerateRequest, onRefusal func(string, antigravity.CatalogModel, error)) (<-chan antigravity.Event, error) {
	if token := req.Gemini.ContinuationToken; token != "" {
		id := s.pool.Bound(continuationKey(req, token))
		if id == "" || req.AccountID != "" && req.AccountID != id {
			return nil, &Error{Status: http.StatusBadRequest, Message: "original continuation account unavailable"}
		}
		req.AccountID = id
	}
	cfg := s.live.Load()
	s.configure(cfg)
	model, err := s.geminiModel(req)
	if err != nil {
		return nil, err
	}
	req, err = bound(cfg, req, model)
	if err != nil {
		return nil, err
	}
	deadline := watch(ctx, cfg.RequestTimeout)
	lease, err := s.pool.Acquire(deadline, model.ID, "", skip(req, nil, s.store.Enabled), s.lowerTier(model), false)
	if err != nil {
		deadline.stop()
		return nil, deadline.failure(err)
	}
	current := s.account(lease.ID)
	if current == nil {
		lease.Release()
		deadline.stop()
		return nil, &Error{Status: http.StatusServiceUnavailable, Message: "account is no longer available"}
	}
	trace := requestdb.TraceFrom(ctx)
	trace.SetAccount(lease.ID)
	trace.SetUpstream(req.Model, lease.Model.QuotaGroup(), req.Gemini.RequestType())
	s.touchUsed(lease.ID)
	start := time.Now()
	var result antigravity.GeminiResult
	finish := func(failure error) {
		defer lease.Release()
		defer deadline.stop()
		record := requestdb.Attempt{Account: lease.ID, Status: http.StatusOK, DurationMS: time.Since(start).Milliseconds(), Usage: result.Usage, UsageUnknown: result.Usage == nil}
		if failure != nil {
			record.Status = status(failure)
			record.Error = http.StatusText(record.Status)
			if record.Error == "" {
				record.Error = "upstream transport failure"
			}
		}
		trace.AddAttempt(record)
		if failure == nil {
			failure = result.Refusal
		}
		if failure != nil {
			onRefusal(lease.ID, lease.Model, failure)
			if status(failure) == http.StatusUnauthorized && current.source != nil {
				// 下一次请求刷新授权，不为当前请求重发。
				current.source.Expire()
			} else if ctx.Err() == nil {
				s.fail(ctx, current, lease.Model, failure, "")
			}
		}
	}
	body, err := current.client.OpenGemini(deadline, req, lease.Credits)
	if err != nil {
		err = deadline.failure(err)
		finish(err)
		return nil, err
	}
	events := make(chan antigravity.Event)
	go func() {
		defer body.Close()
		err := result.ReadGemini(body, req.Unary, func(event antigravity.Event) error {
			deadline.touch()
			if event.ContinuationToken != "" {
				s.pool.Bind(continuationKey(req, event.ContinuationToken), lease.ID, start)
				return nil
			}
			if len(event.Gemini) > 0 {
				trace.Output()
			}
			select {
			case events <- event:
				return nil
			case <-deadline.Done():
				return deadline.Err()
			}
		})
		err = deadline.failure(err)
		finish(err)
		if err != nil {
			deliver(ctx, events, antigravity.Event{Kind: antigravity.EventError, Err: err})
		}
		close(events)
		if err == nil && result.Refusal == nil {
			s.quote(ctx, current)
		}
	}()
	return events, nil
}
