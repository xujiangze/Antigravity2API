package api

import (
	"strings"
	"testing"

	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
)

func TestGeminiInspectionNeverRewritesBusinessKeys(t *testing.T) {
	identity := intercept.BuiltinClientIdentities()[0].Sentence
	system := `{"parts":[{"text":"` + identity + `"}]}`
	body := `{"system_instruction":` + system + `,"generation_config":{"thinking_config":{"thinking_level":100}},"continuation_token":"opaque","contents":[{"role":"user","parts":[{"text":"original"}]}],"future":{"some_key":true}}`
	req, err := passthroughRequest("gemini-4-hydrogen", "streamGenerateContent", []byte(body))
	if err != nil || string(req.Gemini.Body) != body || req.System != identity || req.Config.ReasoningEffort != "xhigh" || req.Gemini.ContinuationToken != "opaque" || req.Contents[0].Parts[0].Text != "original" {
		t.Fatalf("inspection lost input or changed payload: %v", err)
	}
	for _, bad := range []string{
		`{"systemInstruction":` + system + `,"system_instruction":{}}`,
		`{"systemInstruction":` + system + `,"systemInstruction":{}}`,
		`{"systemInstruction":` + system + `,"continuationToken":"a","continuation_token":"b"}`,
		`{"contents":[{"role":"model","parts":[{"functionResponse":{"response":{"text":"` + identity + `"}}}]}]}`,
		strings.Replace(body, identity, "Generate a title", 1),
	} {
		if _, err := passthroughRequest("gemini-3.1-flash-lite", "streamGenerateContent", []byte(bad)); err == nil {
			t.Fatal("ambiguous identity, continuation or unknown title template admitted")
		}
	}
}
