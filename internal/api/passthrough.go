package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
)

// passthroughContent 只读系统与对话文本；工具结果、引用和自定义字段不能充当身份。
type passthroughContent struct {
	Role  string `json:"role"`
	Parts []struct {
		Text string `json:"text"`
	} `json:"parts"`
}

type passthroughConfig struct {
	Max      *int64 `json:"maxOutputTokens"`
	Thinking struct {
		Level   json.RawMessage `json:"thinkingLevel"`
		Budget  *int64          `json:"thinkingBudget"`
		Include bool            `json:"includeThoughts"`
	} `json:"thinkingConfig"`
}

type passthroughView struct {
	System      *passthroughContent  `json:"systemInstruction"`
	SystemSnake *passthroughContent  `json:"system_instruction"`
	Contents    []passthroughContent `json:"contents"`
	Config      json.RawMessage      `json:"generationConfig"`
	ConfigSnake json.RawMessage      `json:"generation_config"`
	Tools       []json.RawMessage    `json:"tools"`
	Token       *string              `json:"continuationToken"`
	TokenSnake  *string              `json:"continuation_token"`
}

// agy 1.5.31 的标题请求没有身份句。仅接受实测的独立指令与结构，不放宽同模型的其他请求。
func (v *passthroughView) title(model string, body []byte, config passthroughConfig) bool {
	const digest = "4baad3a0936f648b3e4dd93a6b237c1bcd0e28975adaddc5e0866a52d2273f10"
	if model != "gemini-3.1-flash-lite" || v.System.Role != "user" || len(v.System.Parts) != 1 ||
		len(v.Contents) != 1 || v.Contents[0].Role != "user" || len(v.Contents[0].Parts) != 1 || v.Contents[0].Parts[0].Text == "" {
		return false
	}
	t := config.Thinking
	if !t.Include || t.Budget == nil || *t.Budget != -1 || len(t.Level) != 0 || config.Max != nil ||
		v.Tools != nil || v.Token != nil || v.SystemSnake != nil || v.ConfigSnake != nil {
		return false
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(v.System.Parts[0].Text))) == digest &&
		jsonv2.Unmarshal(body, &passthroughView{}, jsonv2.RejectUnknownMembers(true)) == nil &&
		jsonv2.Unmarshal(v.Config, &passthroughConfig{}, jsonv2.RejectUnknownMembers(true)) == nil
}

func passthroughRequest(model, method string, body []byte) (antigravity.GenerateRequest, error) {
	var req antigravity.GenerateRequest
	invalid := errors.New("invalid Gemini request")
	// 只检查协议定义的字段，未知字段和工具参数不参与准入。json/v2 拒绝同名重复键。
	view := body
	if method == "countTokens" {
		var count struct {
			Request json.RawMessage `json:"generateContentRequest"`
			Snake   json.RawMessage `json:"generate_content_request"`
		}
		if jsonv2.Unmarshal(view, &count) != nil || count.Request != nil && count.Snake != nil {
			return req, invalid
		}
		if count.Snake != nil {
			count.Request = count.Snake
		}
		if count.Request != nil {
			view = count.Request
		}
	}
	// 不对原始内容或工具声明做键名转换。两种拼写并存时拒绝，避免准入与上游读取不同值。
	var v passthroughView
	if jsonv2.Unmarshal(view, &v) != nil || v.System != nil && v.SystemSnake != nil ||
		v.Token != nil && v.TokenSnake != nil || v.Config != nil && v.ConfigSnake != nil {
		return req, invalid
	}
	if v.System == nil {
		v.System = v.SystemSnake
	}
	if v.System == nil {
		return req, intercept.AdmitGemini("", false)
	}
	if v.Token == nil {
		v.Token = v.TokenSnake
	}
	if v.Config == nil {
		v.Config = v.ConfigSnake
	}
	var config passthroughConfig
	if v.Config != nil {
		fields, err := geminiCamelKeys(v.Config)
		if err != nil || jsonv2.Unmarshal(fields, &config) != nil {
			return req, invalid
		}
	}
	if method == "countTokens" {
		var err error
		if body, err = geminiCamelKeys(view); err != nil {
			return req, invalid
		}
	}
	var system strings.Builder
	for _, p := range v.System.Parts {
		system.WriteString(p.Text)
	}
	title := method == "streamGenerateContent" && v.title(model, body, config)
	if err := intercept.AdmitGemini(system.String(), title); err != nil {
		return req, err
	}
	req.ID, req.Model, req.Unary = newID("resp"), model, method != "streamGenerateContent"
	req.Gemini = &antigravity.GeminiPayload{Body: body, Title: title, HasTools: len(v.Tools) > 0}
	if v.Token != nil {
		req.Gemini.ContinuationToken = *v.Token
	}
	req.System = system.String()
	// 仅从明确的枚举值提取调度信息，其他编码留给上游，不重写原值。
	var level string
	if raw := config.Thinking.Level; string(raw) == "100" {
		level = "xhigh"
	} else if len(raw) != 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &level); err != nil {
			return req, invalid
		}
	}
	req.Config = antigravity.GenerationConfig{MaxOutputTokens: config.Max, ThinkingBudget: config.Thinking.Budget, ReasoningEffort: strings.ToLower(level)}
	for _, c := range v.Contents {
		role, err := geminiRole(c.Role)
		if err != nil {
			role = antigravity.RoleUser
		}
		item := antigravity.Content{Role: role}
		for _, p := range c.Parts {
			if p.Text != "" {
				item.Parts = append(item.Parts, antigravity.Part{Text: p.Text})
			}
		}
		req.Contents = append(req.Contents, item)
	}
	return req, nil
}

func (s *server) handlePassthrough(w http.ResponseWriter, r *http.Request) {
	model, method, _ := strings.Cut(r.PathValue("action"), ":")
	if model == "" || (method != "streamGenerateContent" && method != "generateContent" && method != "countTokens") {
		writeRouteNotFound(w, r)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeGeminiError(w, 400, "INVALID_ARGUMENT", "failed to read Gemini request")
		return
	}
	req, err := passthroughRequest(model, method, body)
	if err != nil {
		recordFailure(r, err)
		var blocked *intercept.BlockedError
		if errors.As(err, &blocked) {
			writeGeminiRequestError(w, err)
		} else {
			writeGeminiError(w, 400, "INVALID_ARGUMENT", err.Error())
		}
		return
	}
	req.Session = clientSession(r, headerSessions(r)...)
	if method == "countTokens" {
		tokens, err := s.service.CountTokens(r.Context(), req)
		if err != nil {
			recordFailure(r, err)
			writeGeminiRequestError(w, err)
			return
		}
		w.Header().Set("X-Token-Count-Source", "local-estimate")
		writeJSON(w, http.StatusOK, map[string]int64{"totalTokens": tokens})
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	events, err := s.service.Generate(ctx, req)
	if err != nil {
		writePassthroughFailure(w, r, err)
		return
	}
	sse := !req.Unary && r.URL.Query().Get("alt") == "sse"
	written := false
	for event := range events {
		data := event.Gemini
		if event.Err != nil {
			if !written {
				writePassthroughFailure(w, r, event.Err)
				return
			}
			data = passthroughError(event.Err)
		}
		if len(data) == 0 {
			continue
		}
		if !written {
			if sse {
				if streamHeaders(w) != nil {
					return
				}
			} else {
				w.Header().Set("Content-Type", "application/json")
			}
		}
		switch {
		case req.Unary:
			_, err = w.Write(data)
		case sse:
			err = writeSSE(w, "", json.RawMessage(data))
		default:
			prefix := "["
			if written {
				prefix = ","
			}
			if _, err = fmt.Fprintf(w, "%s%s", prefix, data); err == nil {
				err = http.NewResponseController(w).Flush()
			}
		}
		if err != nil {
			return
		}
		written = true
	}
	if !written {
		writePassthroughFailure(w, r, antigravity.ErrIncompleteStream)
	} else if !sse && !req.Unary {
		_, _ = io.WriteString(w, "]")
	}
}

func passthroughError(err error) json.RawMessage {
	var upstream *antigravity.UpstreamError
	if errors.As(err, &upstream) && json.Valid(upstream.Body) {
		return upstream.Body
	}
	data, _ := json.Marshal(map[string]any{"error": geminiErrorPayload(err, 0)})
	return data
}

func writePassthroughFailure(w http.ResponseWriter, r *http.Request, err error) {
	if !shouldWriteRequestError(r, err) {
		return
	}
	recordFailure(r, err)
	var upstream *antigravity.UpstreamError
	if !errors.As(err, &upstream) {
		writeGeminiRequestError(w, err)
		return
	}
	if upstream.RetryAfter != "" {
		w.Header().Set("Retry-After", upstream.RetryAfter)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(validHTTPStatus(upstream.Status))
	_, _ = w.Write(passthroughError(err))
}
