package antigravity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGeminiEnvelopeDoesNotRewritePayloadOrFollowRedirects(t *testing.T) {
	const raw = `{"future":{"score":9007199254740993},"contents":[{"role":"model","parts":[{"functionCall":{"id":"f1","args":{"raw_key":true}},"thoughtSignature":"sig"}]}],"generationConfig":{"thinkingConfig":{"thinkingLevel":"XHIGH"}},"tools":[{"functionDeclarations":[{"parametersJsonSchema":{"type":"object"}}]}]}`
	for _, code := range []int{200, 307, 401, 429, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			calls := 0
			client := &Client{base: "https://local.invalid", project: "p", http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("a redirect or upstream failure must never replay a generation")
				}
				var envelope struct {
					Request                     json.RawMessage
					Project, Model, RequestType string
				}
				if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
					t.Fatal(err)
				}
				if envelope.Project != "p" || envelope.Model != "original" || envelope.RequestType != "agent" || string(envelope.Request) != raw {
					t.Fatalf("unexpected envelope: %+v", envelope)
				}
				if code == 200 && r.URL.Path != "/v1internal:generateContent" || code != 200 && r.URL.RequestURI() != "/v1internal:streamGenerateContent?alt=sse" {
					t.Fatal(r.URL)
				}
				return &http.Response{StatusCode: code, Header: http.Header{"Location": {"/other"}, "Retry-After": {"8"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"original"}}`))}, nil
			})}}
			body, err := client.OpenGemini(t.Context(), GenerateRequest{Model: "original", Unary: code == 200, Gemini: &GeminiPayload{Body: []byte(raw)}}, false)
			if body != nil {
				body.Close()
			}
			if calls != 1 || code == 200 && err != nil {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			if code != 200 {
				if up, ok := errors.AsType[*UpstreamError](err); !ok || up.Status != code || up.RetryAfter != "8" {
					t.Fatalf("lost error: %v", err)
				}
			}
		})
	}
}

func TestGeminiStreamRetainsFramesAndDelegatesContinuation(t *testing.T) {
	const call = `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"id":"a","args":{"x_y":42}},"thoughtSignature":"signature"}]}}],"extension":{"value":9007199254740993},"usageMetadata":{"promptTokenCount":12}}`
	const last = `{"candidates":[{"index":0,"finishReason":"CONTINUATION","continuationToken":"opaque"}],"responseId":"original"}`
	const usage = `{"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":3,"totalTokenCount":15}}`
	var input strings.Builder
	for _, frame := range []string{call, last, usage} {
		fmt.Fprintf(&input, ": heartbeat\r\n\r\ndata: {\"response\":%s,\"traceId\":\"private\"}\r\n\r\n", frame)
	}
	var result GeminiResult
	var got []string
	var token string
	err := result.ReadGemini(strings.NewReader(input.String()), false, func(e Event) error {
		if e.ContinuationToken != "" {
			token = e.ContinuationToken
		}
		if len(e.Gemini) > 0 {
			got = append(got, string(e.Gemini))
		}
		return nil
	})
	if err != nil || token != "opaque" || strings.Join(got, "|") != call+"|"+last+"|"+usage || result.Usage == nil || result.Usage.InputTokens != 12 || result.Usage.OutputTokens != 3 {
		t.Fatalf("frames=%v result=%+v err=%v", got, result, err)
	}
}

func TestGeminiEOFIsNotSuccessEvenAfterToolCall(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		incomplete bool
	}{
		{"partial tool", `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"read_file"}}]}}]}`, true},
		{"partial text with usage", `{"candidates":[{"content":{"parts":[{"text":"part"}]}}],"usageMetadata":{"totalTokenCount":1}}`, true},
		{"one unfinished candidate", `{"candidates":[{"index":0,"finishReason":"STOP"},{"index":1,"content":{"role":"model"}}]}`, true},
		{"missing usage", `{"candidates":[{"finishReason":"STOP"}]}`, false},
		{"new finish", `{"candidates":[{"finishReason":"NEW_REASON"}]}`, false},
		{"refusal", `{"promptFeedback":{"blockReason":"SAFETY"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var result GeminiResult
			var raw string
			err := result.ReadGemini(strings.NewReader(`data: {"response":`+tc.body+`}`), false, func(e Event) error { raw += string(e.Gemini); return nil })
			if raw != tc.body || tc.incomplete != errors.Is(err, ErrIncompleteStream) || !tc.incomplete && err != nil {
				t.Fatalf("body=%s err=%v", raw, err)
			}
			if tc.name == "missing usage" && result.Usage != nil {
				t.Fatal("unknown usage became zero")
			}
			if tc.name == "refusal" && result.Refusal == nil {
				t.Fatal("lost refusal signal")
			}
		})
	}
}
