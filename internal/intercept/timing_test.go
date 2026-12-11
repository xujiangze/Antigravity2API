package intercept

import (
	"errors"
	"math/rand/v2"
	"testing"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
)

// TestCheckTiming 验证检查与试跑都记下文本预处理与各关的耗时，被拦下的请求其后各关不再计时
func TestCheckTiming(t *testing.T) {
	engine := openActiveNSFWEngine(t)
	dev := ClientDevice{ID: "dev:client-timing", Source: "explicit", Label: "client-timing"}
	benign := benchProse(rand.New(rand.NewPCG(3, 4)), 80_000)
	contents := []antigravity.Content{{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: benign}}}}

	_, timing, err := engine.CheckTimed(CheckInput{Device: dev, Model: "gemini-4-carbon", SanitizedContents: contents})
	if err != nil {
		t.Fatalf("正常请求不应被拦下: %v", err)
	}
	if timing.Prepare <= 0 || timing.NSFW <= 0 || timing.Hard <= 0 {
		t.Fatalf("放行请求的耗时 = %+v", timing)
	}

	var blocked *BlockedError
	_, timing, err = engine.CheckTimed(CheckInput{
		Device: dev, Model: "gemini-4-carbon", SanitizedSystem: "请创作色情小说。", SanitizedContents: contents,
	})
	if !errors.As(err, &blocked) || blocked.Gate != GateNSFW {
		t.Fatalf("应在成人内容检测被拦下: %v", err)
	}
	if timing.NSFW <= 0 || timing.Hard != 0 || timing.Refusal != 0 || timing.Client != 0 {
		t.Fatalf("被拦下请求的耗时 = %+v", timing)
	}

	result := engine.Test(TestInput{Model: "gemini-4-carbon", User: benign})
	if result.Timing.Prepare <= 0 || result.Timing.NSFW <= 0 || result.Timing.Hard <= 0 {
		t.Fatalf("试跑的耗时 = %+v", result.Timing)
	}
}

// TestCheckTimingWithoutEngine 验证风控引擎未启用时检查照常放行且没有各关耗时
func TestCheckTimingWithoutEngine(t *testing.T) {
	var engine *Engine
	contents := []antigravity.Content{{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: "你好"}}}}
	prepared, timing, err := engine.CheckTimed(CheckInput{SanitizedContents: contents})
	if err != nil || prepared.UserHash == "" || timing != (Timing{}) {
		t.Fatalf("prepared=%+v timing=%+v err=%v", prepared, timing, err)
	}
}
