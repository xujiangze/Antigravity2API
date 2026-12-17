package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

type passthroughKey struct{}

// WithGeminiPassthrough 在公开请求入口固定模式，避免热切换时路由与账本使用不同策略。
func WithGeminiPassthrough(ctx context.Context) context.Context {
	return context.WithValue(ctx, passthroughKey{}, true)
}

func GeminiPassthrough(ctx context.Context) bool {
	return ctx.Value(passthroughKey{}) == true
}

// GeminiPayload 只由透传入口构造，Body 是未经协议转换的完整生成请求。
type GeminiPayload struct {
	Body              json.RawMessage
	Title, HasTools   bool
	ContinuationToken string
}

func (p *GeminiPayload) RequestType() string {
	if p.Title {
		return requestTypeCheckpoint
	}
	return requestTypeAgent
}

// OpenGemini 只加账户信封，不进入标准模式的重试、自动续接或提示词加工链路。
func (c *Client) OpenGemini(ctx context.Context, req GenerateRequest, credits bool) (io.ReadCloser, error) {
	kind := req.Gemini.RequestType()
	envelope := struct {
		Envelope
		Request json.RawMessage `json:"request"`
	}{Envelope: Envelope{Project: c.Project(), Model: req.Model, RequestType: kind, UserAgent: envelopeUserAgent}, Request: req.Gemini.Body}
	if req.Gemini.Title {
		envelope.RequestID = kind + "/" + uuid.NewString()
	} else {
		conversation := NewConversation(uuid.NewString(), uuid.NewString(), req.Contents)
		envelope.RequestID = conversation.agentRequestID(time.Now())
	}
	if credits && !req.Gemini.Title {
		envelope.EnabledCreditTypes = []string{CreditGoogleOneAI}
	}
	payload, err := marshal(envelope)
	if err != nil {
		return nil, err
	}
	method := "streamGenerateContent?alt=sse"
	if req.Unary {
		method = "generateContent"
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1internal:"+method, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", c.device.UserAgent())
	c.userProject(r)
	// 307/308 也不能导致第二次生成，或把账户授权和正文转交其他地址。
	client := *c.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		return nil, &UpstreamError{Status: resp.StatusCode, Body: body, RetryAfter: resp.Header.Get("Retry-After")}
	}
	return resp.Body, nil
}

// GeminiResult 仅供账本、账户状态和风控使用，不参与响应编码。
type GeminiResult struct {
	Usage    *Usage
	Refusal  error
	finished bool
	pending  map[int]bool
}

var errGeminiEnvelope = errors.New("invalid upstream Gemini response envelope")

// ReadGemini 解开每个上游信封。流式调用只在合法终止或明确拒答后接受 EOF。
func (g *GeminiResult) ReadGemini(body io.Reader, unary bool, emit func(Event) error) error {
	if unary {
		data, err := io.ReadAll(body)
		if err != nil {
			return err
		}
		return g.frame(data, emit)
	}
	scanner := bufio.NewScanner(body)
	scanner.Buffer(nil, 64<<20)
	var frame []byte
	flush := func() error {
		if len(frame) == 0 {
			return nil
		}
		err := g.frame(frame, emit)
		frame = frame[:0]
		return err
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		switch {
		case len(line) == 0:
			if err := flush(); err != nil {
				return err
			}
		case bytes.HasPrefix(line, []byte("data:")):
			// 部分上游响应的完整 JSON 帧之间没有空行。
			if len(frame) > 0 && json.Valid(frame) {
				if err := flush(); err != nil {
					return err
				}
			}
			frame = append(frame, bytes.TrimSpace(line[5:])...)
			if len(frame) > 64<<20 {
				return errGeminiEnvelope
			}
			frame = append(frame, '\n')
		case line[0] == '{': // 上游也可能单独返回一行 JSON 错误。
			if err := flush(); err != nil {
				return err
			}
			if err := g.frame(line, emit); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	if !g.finished || len(g.pending) > 0 {
		return ErrIncompleteStream
	}
	return nil
}

func (g *GeminiResult) frame(data []byte, emit func(Event) error) error {
	var outer struct {
		Response json.RawMessage `json:"response"`
		Error    *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &outer) != nil {
		return errGeminiEnvelope
	}
	if outer.Error != nil {
		return &UpstreamError{Status: outer.Error.Code, Body: bytes.Clone(data)}
	}
	// 不解码媒体、工具参数等业务数据。只读终止标志和统计字段，允许新的响应字段。
	var meta struct {
		Candidates []struct {
			Index   int    `json:"index"`
			Finish  string `json:"finishReason"`
			Token   string `json:"continuationToken"`
			Content struct {
				Role  string `json:"role"`
				Parts []struct {
					Text         string          `json:"text"`
					FunctionCall json.RawMessage `json:"functionCall"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		Feedback struct {
			Reason string `json:"blockReason"`
		} `json:"promptFeedback"`
		Usage json.RawMessage `json:"usageMetadata"`
	}
	if len(outer.Response) == 0 || outer.Response[0] != '{' || json.Unmarshal(outer.Response, &meta) != nil {
		return errGeminiEnvelope
	}
	if len(meta.Usage) > 0 {
		var m struct {
			PromptTokenCount, TotalTokenCount                                 *int64
			CachedContentTokenCount, CandidatesTokenCount, ThoughtsTokenCount int64
		}
		if json.Unmarshal(meta.Usage, &m) == nil && (m.PromptTokenCount != nil || m.TotalTokenCount != nil || m.CandidatesTokenCount > 0 || m.ThoughtsTokenCount > 0) {
			g.Usage = &Usage{CachedTokens: m.CachedContentTokenCount, OutputTokens: m.CandidatesTokenCount, ReasoningTokens: m.ThoughtsTokenCount}
			if m.TotalTokenCount != nil {
				g.Usage.TotalTokens = *m.TotalTokenCount
				g.Usage.InputTokens = max(0, *m.TotalTokenCount-m.CandidatesTokenCount-m.ThoughtsTokenCount)
			}
			if m.PromptTokenCount != nil {
				g.Usage.InputTokens = *m.PromptTokenCount
			}
		}
	}
	if reason := meta.Feedback.Reason; reason != "" && reason != "BLOCK_REASON_UNSPECIFIED" {
		g.finished = true
		g.Refusal = &PromptFeedbackError{Reason: reason}
		clear(g.pending)
	}
	for _, c := range meta.Candidates {
		if c.Content.Role == "" && len(c.Content.Parts) == 1 {
			text := c.Content.Parts[0].Text
			switch {
			case strings.HasPrefix(text, restrictedText):
				g.Refusal = &AccountRestrictedError{}
				c.Finish = "OTHER"
			case strings.HasPrefix(text, filterBlockedText), strings.HasPrefix(text, promptBlockedText):
				g.Refusal = &PromptFeedbackError{Reason: "PROHIBITED_CONTENT"}
				c.Finish = "OTHER"
			}
		}
		if c.Finish != "" && c.Finish != "FINISH_REASON_UNSPECIFIED" {
			g.finished = true
			delete(g.pending, c.Index)
			if contentPolicyFinish(c.Finish) {
				g.Refusal = &ContentPolicyError{Reason: c.Finish}
			}
		} else if g.Refusal == nil {
			if g.pending == nil {
				g.pending = make(map[int]bool)
			}
			g.pending[c.Index] = true
		}
		// 续接中间帧也可能带检查点；只绑定真正向客户端移交下一跳的令牌。
		if c.Finish == "CONTINUATION" && c.Token != "" {
			if err := emit(Event{ContinuationToken: c.Token}); err != nil {
				return err
			}
		}
		for _, p := range c.Content.Parts {
			if len(p.FunctionCall) > 0 {
				if err := emit(Event{Kind: EventToolCall}); err != nil {
					return err
				}
			}
		}
	}
	event := Event{Kind: EventText, Gemini: outer.Response}
	if len(meta.Candidates) > 0 && meta.Candidates[0].Finish != "" && meta.Candidates[0].Finish != "FINISH_REASON_UNSPECIFIED" {
		event.Kind, event.FinishReason = EventFinish, meta.Candidates[0].Finish
	} else if g.Refusal != nil {
		event.Kind, event.FinishReason = EventFinish, "OTHER"
	}
	return emit(event)
}
