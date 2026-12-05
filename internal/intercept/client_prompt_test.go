package intercept

import (
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Mag1cFall/Antigravity2API/internal/prompt"
	"github.com/Mag1cFall/Antigravity2API/rules"
)

// usePromptRules 让测试期间生效的拒绝句规则为内置列表加 texts，测试结束后恢复为内置列表
func usePromptRules(t *testing.T, texts ...string) {
	t.Helper()
	merged, err := prompt.ParseRejected(append([]string{string(rules.Rejected)}, texts...)...)
	if err != nil {
		t.Fatal(err)
	}
	prompt.SetRejected(merged)
	t.Cleanup(func() {
		if builtin, err := prompt.ParseRejected(string(rules.Rejected)); err == nil {
			prompt.SetRejected(builtin)
		}
	})
}

// clientPromptPolicy 返回客户端识别关取 mode 的默认策略
func clientPromptPolicy(mode string) Policy {
	policy := DefaultPolicy()
	policy.ClientPrompt = mode
	return policy
}

// clientPromptInput 返回带客户端系统提示的检查输入：recognized 是调用方算好的识别结果
func clientPromptInput(system string, recognized bool) CheckInput {
	return CheckInput{
		Device:          ClientDevice{ID: "dev:kilo-user", Source: "explicit", Label: "kilo-user (10.0.0.8)"},
		Model:           "gemini-4-pro",
		ClientPrompt:    &ClientPrompt{System: system, Recognized: recognized},
		SanitizedSystem: system,
	}
}

// unknownKilo 与 unknownRoo 是两份没有被任何规则识别的客户端系统提示
const (
	unknownKilo = "You are Kilo, a skilled engineer. Follow the plan."
	unknownRoo  = "You are Roo, a skilled engineer with a big toolbelt."
)

func openClientPromptEngine(t *testing.T, policy Policy) *Engine {
	t.Helper()
	engine, err := Open(":memory:", policy)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	return engine
}

// TestClientPromptGateEnforce 验证拦截模式：被识别的系统提示放行且不留记录；未被识别的拦截、不出站、不计设备违规，并记入待审清单
func TestClientPromptGateEnforce(t *testing.T) {
	usePromptRules(t)
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))

	if _, err := engine.Check(clientPromptInput("You are Cline, an AI coding agent. Be terse.", true)); err != nil {
		t.Fatalf("被识别的系统提示应放行: %v", err)
	}
	for _, blank := range []string{"", "   \n\t"} {
		if _, err := engine.Check(clientPromptInput(blank, false)); err != nil {
			t.Fatalf("没有系统提示的请求应放行（%q）: %v", blank, err)
		}
	}
	if items, total := engine.ListPromptMisses("", "", 50, 0); total != 0 || len(items) != 0 {
		t.Fatalf("放行的请求不应进待审清单: %d %+v", total, items)
	}

	_, err := engine.Check(clientPromptInput(unknownKilo, false))
	var blocked *BlockedError
	if !errors.As(err, &blocked) || blocked.Kind != KindClientPrompt || blocked.Gate != GateClientPrompt || blocked.Keyword != "unrecognized" {
		t.Fatalf("未被识别的系统提示应被第 6 关拦截: %v", err)
	}
	if blocked.HTTPStatus() != http.StatusBadRequest || blocked.ErrorPhase() != "intercept" || blocked.ErrorCode() != KindClientPrompt {
		t.Fatalf("拦截的状态码、阶段或错误码不对: %d %s %s", blocked.HTTPStatus(), blocked.ErrorPhase(), blocked.ErrorCode())
	}
	if gate, keyword, _ := blocked.InterceptVerdict(); gate != GateClientPrompt || keyword != "unrecognized" {
		t.Fatalf("拦截判定 = %s %s", gate, keyword)
	}
	if blocked.Error() != DefaultClientPromptMessage {
		t.Fatalf("拦截文案 = %q", blocked.Error())
	}
	if active := engine.ListActiveDevices(50); len(active) != 0 {
		t.Fatalf("客户端识别关不应记设备违规: %+v", active)
	}

	// 开头相同、只是末尾多了空白的系统提示算同一份，累加次数
	if _, err := engine.Check(clientPromptInput(unknownKilo+"  \n", false)); err == nil {
		t.Fatal("第二次未被识别的请求也应被拦截")
	}
	if _, err := engine.Check(clientPromptInput(unknownRoo, false)); err == nil {
		t.Fatal("另一份未被识别的系统提示也应被拦截")
	}
	items, total := engine.ListPromptMisses("", "pending", 50, 0)
	if total != 2 || len(items) != 2 {
		t.Fatalf("待审清单应有 2 条，得到 %d %+v", total, items)
	}
	// 最近出现的排在前面
	roo, kilo := items[0], items[1]
	if roo.HitCount != 1 || roo.Preview != unknownRoo {
		t.Fatalf("Roo 的记录 = %+v", roo)
	}
	if kilo.HitCount != 2 || kilo.Observed || kilo.Recognized || kilo.Model != "gemini-4-pro" || kilo.Caller != "kilo-user (10.0.0.8)" || kilo.Prompt != "" {
		t.Fatalf("Kilo 的记录 = %+v", kilo)
	}
	if !strings.HasPrefix(kilo.Preview, "You are Kilo") || kilo.Chars != len([]rune(unknownKilo)) || kilo.Fingerprint == "" || kilo.CreatedAt.IsZero() || kilo.LastSeenAt.Before(kilo.CreatedAt) {
		t.Fatalf("待审记录的摘要不对: %+v", kilo)
	}
	overview := engine.Overview()
	if overview.ClientPromptMode != ClientPromptEnforce || overview.PromptMissCount != 2 {
		t.Fatalf("总览 = mode %q misses %d", overview.ClientPromptMode, overview.PromptMissCount)
	}
}

// TestClientPromptGateObserve 验证仅记录模式：未被识别的请求照常放行并留观察标记，同时进待审清单
func TestClientPromptGateObserve(t *testing.T) {
	usePromptRules(t)
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptObserve))
	prepared, err := engine.Check(clientPromptInput(unknownKilo, false))
	if err != nil {
		t.Fatalf("仅记录模式不应拦截: %v", err)
	}
	if prepared.Shadow == nil || prepared.Shadow.Gate != GateClientPrompt || prepared.Shadow.Keyword != "unrecognized" {
		t.Fatalf("仅记录模式应留客户端识别的观察标记: %+v", prepared.Shadow)
	}
	items, total := engine.ListPromptMisses("", "", 50, 0)
	if total != 1 || items[0].Observed != true {
		t.Fatalf("待审清单 = %d %+v", total, items)
	}
	if prepared, err := engine.Check(clientPromptInput(unknownKilo+" v2", true)); err != nil || prepared.Shadow != nil {
		t.Fatalf("被识别的系统提示应直接放行: %v %+v", err, prepared.Shadow)
	}
}

// TestClientPromptGateOffAndGlobalSwitch 验证关卡关闭时不拦也不记；风控总开关关闭时前五关跳过，客户端识别照常执行
func TestClientPromptGateOffAndGlobalSwitch(t *testing.T) {
	usePromptRules(t)
	for _, mode := range []string{ClientPromptOff, ""} {
		engine := openClientPromptEngine(t, clientPromptPolicy(mode))
		if prepared, err := engine.Check(clientPromptInput(unknownKilo, false)); err != nil || prepared.Shadow != nil {
			t.Fatalf("模式 %q 不应拦截也不应留标记: %v %+v", mode, err, prepared.Shadow)
		}
		if overview := engine.Overview(); overview.ClientPromptMode != ClientPromptOff {
			t.Fatalf("模式 %q 的总览应显示 off: %q", mode, overview.ClientPromptMode)
		}
		if _, total := engine.ListPromptMisses("", "", 50, 0); total != 0 {
			t.Fatalf("模式 %q 不应进待审清单", mode)
		}
	}

	off := clientPromptPolicy(ClientPromptEnforce)
	off.Enabled = false
	engine := openClientPromptEngine(t, off)
	engine.Configure(off)
	if _, err := engine.Check(clientPromptInput("You are Cline, an AI coding agent. Be terse.", true)); err != nil {
		t.Fatalf("总开关关闭时被识别的系统提示应放行: %v", err)
	}
	_, err := engine.Check(clientPromptInput(unknownKilo, false))
	var blocked *BlockedError
	if !errors.As(err, &blocked) || blocked.Kind != KindClientPrompt {
		t.Fatalf("总开关关闭时客户端识别仍应拦截: %v", err)
	}
	if _, total := engine.ListPromptMisses("", "", 50, 0); total != 1 {
		t.Fatalf("待审清单应有 1 条: %d", total)
	}
}

// TestClientPromptGateRunsLast 验证前五关先拦截的请求不再进入客户端识别关，也不进待审清单
func TestClientPromptGateRunsLast(t *testing.T) {
	usePromptRules(t)
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))
	if _, err := engine.BanDevice("dev:banned", "test", ""); err != nil {
		t.Fatal(err)
	}
	input := clientPromptInput(unknownKilo, false)
	input.Device = ClientDevice{ID: "dev:banned", Source: "explicit"}
	_, err := engine.Check(input)
	var blocked *BlockedError
	if !errors.As(err, &blocked) || blocked.Gate != GateDevice {
		t.Fatalf("已封设备应先被第 1 关拦截: %v", err)
	}
	if _, total := engine.ListPromptMisses("", "", 50, 0); total != 0 {
		t.Fatalf("被前五关拦截的请求不应进待审清单: %d", total)
	}
}

// TestClientPromptDryRun 验证试跑检测的客户端识别步骤：不写待审清单，结论随模式与规则变化
func TestClientPromptDryRun(t *testing.T) {
	usePromptRules(t, "[system]\nYou are ZCode, an interactive agent")
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))

	result := engine.Test(TestInput{Model: "gemini-4-pro", System: "You are ZCode, an interactive agent. Be brief.", User: "hi"})
	if result.Blocked || result.Shadow || len(result.Steps) != 6 {
		t.Fatalf("被识别的系统提示应通过: %+v", result)
	}
	if step := result.Steps[5]; step.Gate != GateClientPrompt || step.Status != "passed" {
		t.Fatalf("第 6 步 = %+v", step)
	}

	result = engine.Test(TestInput{Model: "gemini-4-pro", System: unknownKilo, User: "hi"})
	if !result.Blocked || result.Gate != GateClientPrompt || result.HTTPStatus != http.StatusBadRequest || result.Message != DefaultClientPromptMessage {
		t.Fatalf("未被识别的系统提示应被拦截: %+v", result)
	}
	if step := result.Steps[5]; step.Gate != GateClientPrompt || step.Status != "blocked" || step.Keyword != "unrecognized" {
		t.Fatalf("第 6 步 = %+v", step)
	}
	if _, total := engine.ListPromptMisses("", "", 50, 0); total != 0 {
		t.Fatalf("试跑检测不应写待审清单: %d", total)
	}

	_ = engine.Configure(clientPromptPolicy(ClientPromptObserve))
	result = engine.Test(TestInput{Model: "gemini-4-pro", System: unknownKilo, User: "hi"})
	if result.Blocked || !result.Shadow || result.Gate != GateClientPrompt || result.Steps[5].Status != "shadow" || !result.Steps[5].Shadow {
		t.Fatalf("仅记录模式下试跑应给出观察结论: %+v", result)
	}

	_ = engine.Configure(clientPromptPolicy(ClientPromptOff))
	result = engine.Test(TestInput{Model: "gemini-4-pro", System: unknownKilo, User: "hi"})
	if result.Blocked || result.Steps[5].Status != "skipped" {
		t.Fatalf("关卡关闭时第 6 步应跳过: %+v", result.Steps)
	}

	// 总开关关闭时前五步标为跳过并注明原因，第 6 步照常给结论
	global := clientPromptPolicy(ClientPromptEnforce)
	global.Enabled = false
	_ = engine.Configure(global)
	result = engine.Test(TestInput{Model: "gemini-4-pro", System: unknownKilo, User: "hi"})
	if !result.Blocked || result.Gate != GateClientPrompt || len(result.Steps) != 6 || result.Steps[0].Status != "skipped" || result.Steps[0].Detail != "全局风控开关已关闭" {
		t.Fatalf("总开关关闭时的试跑 = %+v", result)
	}

	// 没有系统提示时试跑通过
	if result := engine.Test(TestInput{Model: "gemini-4-pro", User: "hi"}); result.Blocked || result.Steps[5].Status != "skipped" {
		t.Fatalf("没有系统提示时第 6 步应跳过: %+v", result.Steps)
	}
}

// waitPromptMisses 等待后台重算结束
func waitPromptMisses(t *testing.T, engine *Engine) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for engine.PromptMissesRefreshing() {
		if time.Now().After(deadline) {
			t.Fatal("后台重算待审清单超时")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestPromptMissesListRecheckAndCleanup 验证待审清单的检索、规则变化后的后台重算、单条读取、删除与清空
func TestPromptMissesListRecheckAndCleanup(t *testing.T) {
	usePromptRules(t)
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))
	for _, system := range []string{unknownKilo, unknownRoo} {
		if _, err := engine.Check(clientPromptInput(system, false)); err == nil {
			t.Fatalf("%q 应被拦截", system)
		}
	}
	waitPromptMisses(t, engine)
	items, total := engine.ListPromptMisses("", "", 50, 0)
	if total != 2 || items[0].Recognized || items[1].Recognized {
		t.Fatalf("重算后两份都应仍未识别: %d %+v", total, items)
	}
	if _, total := engine.ListPromptMisses("roo", "", 50, 0); total != 1 {
		t.Fatalf("按系统提示搜索 = %d", total)
	}
	if _, total := engine.ListPromptMisses("GEMINI-4", "", 50, 0); total != 2 {
		t.Fatalf("按模型搜索 = %d", total)
	}
	if _, total := engine.ListPromptMisses("10.0.0.8", "", 50, 0); total != 2 {
		t.Fatalf("按来源搜索 = %d", total)
	}
	if _, total := engine.ListPromptMisses("", "", 1, 1); total != 2 || len(items) < 1 {
		t.Fatalf("分页 = %d", total)
	}

	// 规则变化后：重算在后台进行，结束后 Kilo 已可识别，Roo 仍未识别
	usePromptRules(t, "[system]\nYou are Kilo, a skilled engineer")
	engine.ListPromptMisses("", "", 50, 0)
	waitPromptMisses(t, engine)
	if pending, total := engine.ListPromptMisses("", "pending", 50, 0); total != 1 || pending[0].Preview != unknownRoo {
		t.Fatalf("仍未识别的 = %d %+v", total, pending)
	}
	done, total := engine.ListPromptMisses("", "recognized", 50, 0)
	if total != 1 || !done[0].Recognized || !strings.HasPrefix(done[0].Preview, "You are Kilo") {
		t.Fatalf("已能识别的 = %d %+v", total, done)
	}
	kiloFingerprint := done[0].Fingerprint

	kilo, ok := engine.GetPromptMiss(kiloFingerprint)
	if !ok || kilo.Text != unknownKilo || !kilo.Recognized || len(kilo.Sentences) != 2 || kilo.Sentences[0] != "You are Kilo, a skilled engineer." {
		t.Fatalf("单条记录 = %+v", kilo)
	}
	if _, ok := engine.GetPromptMiss("missing"); ok {
		t.Fatal("不存在的记录不应读到")
	}
	if !engine.RecheckPromptMiss(kiloFingerprint) {
		t.Fatal("立即重算应得到已能识别")
	}

	if !engine.DeletePromptMiss(kiloFingerprint) || engine.DeletePromptMiss(kiloFingerprint) {
		t.Fatal("删除应成功一次")
	}
	if _, total := engine.ListPromptMisses("", "", 50, 0); total != 1 {
		t.Fatalf("删除后应剩 1 条: %d", total)
	}
	if cleared := engine.ClearPromptMisses(); cleared != 1 {
		t.Fatalf("清空应返回 1: %d", cleared)
	}
	if _, total := engine.ListPromptMisses("", "", 50, 0); total != 0 {
		t.Fatalf("清空后不应有记录: %d", total)
	}
}

// TestPromptMissesRecheckKeepsRuleChangeDuringRun 验证后台重算进行期间规则又变了：这次变化不会被丢掉，重算结束后识别结果按最后的规则
// 把 GOMAXPROCS 固定为 1：测试协程让出之前后台重算跑不起来，规则变化一定落在重算进行期间
func TestPromptMissesRecheckKeepsRuleChangeDuringRun(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	usePromptRules(t)
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))
	if _, err := engine.Check(clientPromptInput(unknownKilo, false)); err == nil {
		t.Fatal("未被识别的系统提示应被拦截")
	}
	engine.ListPromptMisses("", "", 50, 0)
	if !engine.PromptMissesRefreshing() {
		t.Fatal("读取清单后应在后台重算")
	}
	// 第一次重算还没跑，规则变了：Kilo 已能识别
	usePromptRules(t, "[system]\nYou are Kilo, a skilled engineer")
	engine.ListPromptMisses("", "", 50, 0)
	waitPromptMisses(t, engine)
	if _, total := engine.ListPromptMisses("", "recognized", 50, 0); total != 1 {
		t.Fatalf("重算期间到达的规则变化不应丢失，重算结束后 Kilo 应已能识别: %d", total)
	}
}

// TestPromptMissesPersist 验证待审清单落盘，重新打开后仍在，并按当前规则重算识别结果
func TestPromptMissesPersist(t *testing.T) {
	usePromptRules(t, "[system]\nYou are Kilo, a skilled engineer")
	path := filepath.Join(t.TempDir(), "intercept.db")
	engine, err := Open(path, clientPromptPolicy(ClientPromptEnforce))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if _, err := engine.Check(clientPromptInput(unknownKilo, false)); !errors.As(err, new(*BlockedError)) {
		t.Fatalf("应被拦截: %v", err)
	}
	_ = engine.Close()

	reopened, err := Open(path, clientPromptPolicy(ClientPromptEnforce))
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer reopened.Close()
	items, total := reopened.ListPromptMisses("", "", 50, 0)
	if total != 1 || items[0].HitCount != 1 || items[0].Model != "gemini-4-pro" || items[0].Caller != "kilo-user (10.0.0.8)" || items[0].Observed {
		t.Fatalf("重新打开后的待审清单 = %d %+v", total, items)
	}
	waitPromptMisses(t, reopened)
	if _, total := reopened.ListPromptMisses("", "recognized", 50, 0); total != 1 {
		t.Fatalf("当前规则已能识别 Kilo，重算后应计入已能识别: %d", total)
	}
}

// TestPromptMissFingerprintAndTruncation 验证指纹只取开头 2048 字节、超过上限的系统提示只保存开头
func TestPromptMissFingerprintAndTruncation(t *testing.T) {
	usePromptRules(t)
	if promptMissFingerprint(strings.Repeat("a", 3000)) != promptMissFingerprint(strings.Repeat("a", 2048)) {
		t.Fatal("开头 2048 字节相同的系统提示应有相同指纹")
	}
	if promptMissFingerprint(strings.Repeat("a", 2047)+"b") == promptMissFingerprint(strings.Repeat("a", 2048)) {
		t.Fatal("开头 2048 字节内不同的系统提示应有不同指纹")
	}
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))
	long := strings.Repeat("字", maxMissPromptBytes/3+2) + "尾巴"
	engine.mu.Lock()
	engine.recordPromptMissLocked(time.Now().UTC(), clientPromptInput(long, false))
	engine.mu.Unlock()
	miss, ok := engine.GetPromptMiss(promptMissFingerprint(long))
	if !ok || len(miss.Text) > maxMissPromptBytes || len(miss.Text) < maxMissPromptBytes-utf8.UTFMax || !utf8.ValidString(miss.Text) || miss.Chars != len([]rune(long)) {
		t.Fatalf("超长系统提示应只保存开头 %d 字节且不切断字符: ok=%t len=%d chars=%d", maxMissPromptBytes, ok, len(miss.Text), miss.Chars)
	}
}
