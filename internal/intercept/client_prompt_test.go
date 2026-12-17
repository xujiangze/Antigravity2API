package intercept

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
)

// clientPromptPolicy 返回客户端准入取 mode 的默认策略
func clientPromptPolicy(mode string) Policy {
	policy := DefaultPolicy()
	policy.ClientPrompt = mode
	return policy
}

// admitInput 返回一次客户端准入使用的设备、模型与原始系统提示
func admitInput(system string) (ClientDevice, string, string) {
	return ClientDevice{ID: "dev:kilo-user", Source: "explicit", Label: "kilo-user (10.0.0.8)"}, "gemini-4-pro", system
}

// admit 执行一次客户端准入
func admit(engine *Engine, system string) (bool, error) {
	device, model, text := admitInput(system)
	return engine.Admit(time.Now().UTC(), device, model, text)
}

// unknownKilo 与 unknownRoo 是两份没有命中任何身份白名单的客户端系统提示
const (
	unknownKilo = "You are Kilo, a skilled engineer. Follow the plan."
	unknownRoo  = "You are Roo, a skilled engineer with a big toolbelt."
)

// officialAgy 是出厂默认白名单覆盖的官方身份声明
const officialAgy = "You are Antigravity, a powerful agentic AI assistant designed by the Google Deepmind team. You are working with a USER."

func openClientPromptEngine(t *testing.T, policy Policy) *Engine {
	t.Helper()
	engine, err := Open(":memory:", policy)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	return engine
}

// TestClientAdmissionEnforce 验证拦截模式：命中出厂默认身份即放行；未命中、空白的系统提示拦截、不出站、不计设备违规，并记入待审清单
func TestClientAdmissionEnforce(t *testing.T) {
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))

	if matched, err := admit(engine, officialAgy); !matched || err != nil {
		t.Fatalf("官方身份声明应放行: matched=%t err=%v", matched, err)
	}
	for _, blank := range []string{"", "   \n\t"} {
		if _, err := admit(engine, blank); err == nil {
			t.Fatalf("空白系统提示（%q）应被拦截", blank)
		}
	}
	if items, total := engine.ListPromptMisses("", "", 50, 0); total != 0 || len(items) != 0 {
		t.Fatalf("放行的请求不应进待审清单: %d %+v", total, items)
	}

	_, err := admit(engine, unknownKilo)
	var blocked *BlockedError
	if !errors.As(err, &blocked) || blocked.Kind != KindClientPrompt || blocked.Gate != GateClientPrompt || blocked.Keyword != "unrecognized" {
		t.Fatalf("未获准的身份应被准入拦截: %v", err)
	}
	if blocked.HTTPStatus() != http.StatusBadRequest || blocked.ErrorPhase() != "intercept" || blocked.ErrorCode() != KindClientPrompt {
		t.Fatalf("拦截的状态码、阶段或错误码不对: %d %s %s", blocked.HTTPStatus(), blocked.ErrorPhase(), blocked.ErrorCode())
	}
	if gate, keyword, _ := blocked.InterceptVerdict(); gate != GateClientPrompt || keyword != "unrecognized" {
		t.Fatalf("拦截判定 = %s %s", gate, keyword)
	}
	if blocked.Error() != DefaultClientPromptMessage || blocked.Error() != "客户端身份未获准，未发往上游" {
		t.Fatalf("拦截文案 = %q", blocked.Error())
	}
	if active := engine.ListActiveDevices(50); len(active) != 0 {
		t.Fatalf("客户端准入不应记设备违规: %+v", active)
	}

	// 开头相同、只是末尾多了空白的系统提示算同一份，累加次数
	if _, err := admit(engine, unknownKilo+"  \n"); err == nil {
		t.Fatal("第二次未获准的请求也应被拦截")
	}
	if _, err := admit(engine, unknownRoo); err == nil {
		t.Fatal("另一份未获准的系统提示也应被拦截")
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

// TestClientAdmissionObserve 验证仅记录模式：未获准的请求照常放行并进待审清单，命中白名单的请求直接放行
func TestClientAdmissionObserve(t *testing.T) {
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptObserve))
	if matched, err := admit(engine, unknownKilo); matched || err != nil {
		t.Fatalf("仅记录模式不应拦截: matched=%t err=%v", matched, err)
	}
	items, total := engine.ListPromptMisses("", "", 50, 0)
	if total != 1 || items[0].Observed != true {
		t.Fatalf("待审清单 = %d %+v", total, items)
	}
	if matched, err := admit(engine, officialAgy); !matched || err != nil {
		t.Fatalf("命中白名单应直接放行: %v", err)
	}
}

// TestClientAdmissionOffAndGlobalSwitch 验证模式关闭时不拦也不记；风控总开关关闭时准入照常执行
func TestClientAdmissionOffAndGlobalSwitch(t *testing.T) {
	for _, mode := range []string{ClientPromptOff, ""} {
		engine := openClientPromptEngine(t, clientPromptPolicy(mode))
		if matched, err := admit(engine, unknownKilo); !matched || err != nil {
			t.Fatalf("模式 %q 不应拦截: %v", mode, err)
		}
		if overview := engine.Overview(); overview.ClientPromptMode != ClientPromptOff {
			t.Fatalf("模式 %q 的总览应显示 off: %q", mode, overview.ClientPromptMode)
		}
		if _, total := engine.ListPromptMisses("", "", 50, 0); total != 0 {
			t.Fatalf("模式 %q 不应进待审清单", mode)
		}
	}

	global := clientPromptPolicy(ClientPromptEnforce)
	global.Enabled = false
	engine := openClientPromptEngine(t, global)
	engine.Configure(global)
	if matched, err := admit(engine, officialAgy); !matched || err != nil {
		t.Fatalf("总开关关闭时命中白名单应放行: %v", err)
	}
	if _, err := admit(engine, unknownKilo); err == nil {
		t.Fatal("总开关关闭时准入仍应拦截")
	}
	if _, total := engine.ListPromptMisses("", "", 50, 0); total != 1 {
		t.Fatalf("待审清单应有 1 条: %d", total)
	}
}

// TestClientAdmissionSeparatedFromCleaningRules 验证删句规则与身份准入互不影响：命中删句规则不授予准入，删句规则变化也不改变准入结论
func TestClientAdmissionSeparatedFromCleaningRules(t *testing.T) {
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))
	// 默认自定义删句规则本来就含 "You are Cline, an AI coding agent" 一类身份句，但它不是获准身份
	if _, err := admit(engine, "You are Cline, an AI coding agent. Be terse."); err == nil {
		t.Fatal("命中删句规则不等于获准身份")
	}
	if _, err := engine.SaveClientIdentities([]ClientIdentity{{Name: "Kilo", Sentence: "You are Kilo, a skilled engineer."}}); err != nil {
		t.Fatal(err)
	}
	if matched, err := admit(engine, unknownKilo); !matched || err != nil {
		t.Fatalf("保存身份后应获准: %v", err)
	}
	// 清空白名单后全部拒绝，不恢复默认
	if _, err := engine.SaveClientIdentities(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := admit(engine, officialAgy); err == nil {
		t.Fatal("清空白名单后官方身份也不应获准")
	}
	view := engine.GetClientIdentities()
	if !view.Customized || len(view.Identities) != 0 {
		t.Fatalf("清空后的视图 = %+v", view)
	}
}

// TestClientAdmissionDryRun 验证试跑检测的客户端准入步骤：不写待审清单，结论随模式与白名单变化
func TestClientAdmissionDryRun(t *testing.T) {
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))

	result := engine.Test(TestInput{Model: "gemini-4-pro", System: officialAgy, User: "hi"})
	if result.Blocked || result.Shadow || len(result.Steps) != 6 {
		t.Fatalf("命中白名单的系统提示应通过: %+v", result)
	}
	if step := result.Steps[5]; step.Gate != GateClientPrompt || step.Status != "passed" {
		t.Fatalf("第 6 步 = %+v", step)
	}

	result = engine.Test(TestInput{Model: "gemini-4-pro", System: unknownKilo, User: "hi"})
	if !result.Blocked || result.Gate != GateClientPrompt || result.HTTPStatus != http.StatusBadRequest || result.Message != DefaultClientPromptMessage {
		t.Fatalf("未获准的系统提示应被拦截: %+v", result)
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

	// 总开关关闭时前五步标为跳过并注明原因，准入照常给结论
	global := clientPromptPolicy(ClientPromptEnforce)
	global.Enabled = false
	_ = engine.Configure(global)
	result = engine.Test(TestInput{Model: "gemini-4-pro", System: unknownKilo, User: "hi"})
	if !result.Blocked || result.Gate != GateClientPrompt || len(result.Steps) != 6 || result.Steps[0].Status != "skipped" || result.Steps[0].Detail != "全局风控开关已关闭" {
		t.Fatalf("总开关关闭时的试跑 = %+v", result)
	}

	// 没有系统提示时同样不能获准
	if result := engine.Test(TestInput{Model: "gemini-4-pro", User: "hi"}); !result.Blocked || result.Gate != GateClientPrompt {
		t.Fatalf("没有系统提示时准入应拦截: %+v", result)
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

// TestPromptMissesListRecheckAndCleanup 验证待审清单的检索、白名单变化后的后台重算、单条读取、删除与清空
func TestPromptMissesListRecheckAndCleanup(t *testing.T) {
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))
	for _, system := range []string{unknownKilo, unknownRoo} {
		if _, err := admit(engine, system); err == nil {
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

	// 白名单变化后：重算在后台进行，结束后 Kilo 已可识别，Roo 仍未识别
	if _, err := engine.SaveClientIdentities([]ClientIdentity{{Name: "Kilo", Sentence: "You are Kilo, a skilled engineer"}}); err != nil {
		t.Fatal(err)
	}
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

// TestPromptMissesRecheckKeepsWhitelistChangeDuringRun 验证后台重算进行期间白名单又变了：这次变化不会被丢掉，重算结束后按最后的白名单
// 把 GOMAXPROCS 固定为 1：测试协程让出之前后台重算跑不起来，白名单变化一定落在重算进行期间
func TestPromptMissesRecheckKeepsWhitelistChangeDuringRun(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))
	if _, err := admit(engine, unknownKilo); err == nil {
		t.Fatal("未获准的系统提示应被拦截")
	}
	engine.ListPromptMisses("", "", 50, 0)
	if !engine.PromptMissesRefreshing() {
		t.Fatal("读取清单后应在后台重算")
	}
	// 第一次重算还没跑，白名单变了：Kilo 已获准
	if _, err := engine.SaveClientIdentities([]ClientIdentity{{Name: "Kilo", Sentence: "You are Kilo, a skilled engineer"}}); err != nil {
		t.Fatal(err)
	}
	engine.ListPromptMisses("", "", 50, 0)
	waitPromptMisses(t, engine)
	if _, total := engine.ListPromptMisses("", "recognized", 50, 0); total != 1 {
		t.Fatalf("重算期间到达的白名单变化不应丢失，重算结束后 Kilo 应已能识别: %d", total)
	}
}

// TestPromptMissesPersist 验证待审清单与身份白名单落盘，重新打开后仍在
func TestPromptMissesPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "intercept.db")
	engine, err := Open(path, clientPromptPolicy(ClientPromptEnforce))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if _, err := admit(engine, unknownKilo); !errors.As(err, new(*BlockedError)) {
		t.Fatalf("应被拦截: %v", err)
	}
	if _, err := engine.SaveClientIdentities([]ClientIdentity{{Name: "Kilo", Sentence: "You are Kilo, a skilled engineer"}}); err != nil {
		t.Fatal(err)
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
		t.Fatalf("白名单已能识别 Kilo，重算后应计入已能识别: %d", total)
	}
	if matched, err := admit(reopened, unknownKilo); !matched || err != nil {
		t.Fatalf("重新打开后白名单应继续生效: %v", err)
	}
	if view := reopened.GetClientIdentities(); !view.Customized || len(view.Identities) != 1 || view.Identities[0].Name != "Kilo" {
		t.Fatalf("重新打开后的白名单 = %+v", view)
	}
}

// TestClientIdentitiesFileSemantics 验证白名单文件：首次使用出厂默认、保存后以文件为准、显式空列表保持为空
func TestClientIdentitiesFileSemantics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "intercept.db")
	engine, err := Open(path, clientPromptPolicy(ClientPromptEnforce))
	if err != nil {
		t.Fatal(err)
	}
	view := engine.GetClientIdentities()
	if view.Customized || len(view.Identities) != len(BuiltinClientIdentities()) {
		t.Fatalf("首次打开应使用出厂默认: %+v", view)
	}
	if _, err := engine.SaveClientIdentities([]ClientIdentity{}); err != nil {
		t.Fatal(err)
	}
	_ = engine.Close()
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), ClientIdentitiesFile)); err != nil {
		t.Fatalf("保存后应写出白名单文件: %v", err)
	}
	reopened, err := Open(path, clientPromptPolicy(ClientPromptEnforce))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if view := reopened.GetClientIdentities(); !view.Customized || len(view.Identities) != 0 {
		t.Fatalf("显式空名单不应回填默认: %+v", view)
	}
	if _, err := admit(reopened, officialAgy); err == nil {
		t.Fatal("空名单下官方身份也不应获准")
	}
}

// TestPromptMissFingerprintAndTruncation 验证指纹只取开头 2048 字节、超过上限的系统提示只保存开头
func TestPromptMissFingerprintAndTruncation(t *testing.T) {
	if promptMissFingerprint(strings.Repeat("a", 3000)) != promptMissFingerprint(strings.Repeat("a", 2048)) {
		t.Fatal("开头 2048 字节相同的系统提示应有相同指纹")
	}
	if promptMissFingerprint(strings.Repeat("a", 2047)+"b") == promptMissFingerprint(strings.Repeat("a", 2048)) {
		t.Fatal("开头 2048 字节内不同的系统提示应有不同指纹")
	}
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptEnforce))
	long := strings.Repeat("字", maxMissPromptBytes/3+2) + "尾巴"
	engine.mu.Lock()
	engine.recordAdmissionMissLocked(time.Now().UTC(), long, "gemini-4-pro", "kilo-user (10.0.0.8)")
	engine.mu.Unlock()
	miss, ok := engine.GetPromptMiss(promptMissFingerprint(long))
	if !ok || len(miss.Text) > maxMissPromptBytes || len(miss.Text) < maxMissPromptBytes-utf8.UTFMax || !utf8.ValidString(miss.Text) || miss.Chars != len([]rune(long)) {
		t.Fatalf("超长系统提示应只保存开头 %d 字节且不切断字符: ok=%t len=%d chars=%d", maxMissPromptBytes, ok, len(miss.Text), miss.Chars)
	}
}

const (
	standardHubUA = "antigravity/hub/2.39.0 (aidev_client; os_type=windows; arch=amd64; cl=1038497264)"
	standardIDEUA = "antigravity/ide/2.5.5 (aidev_client; os_type=darwin; arch=arm64)"
)

// TestIsStandardAntigravityUA 验证现行官方 Hub 与 IDE UA 的严格匹配，以及对旧版/伪造/格式异常 UA 的拒绝
func TestIsStandardAntigravityUA(t *testing.T) {
	valid := []string{
		standardHubUA,
		standardIDEUA,
		"  " + standardHubUA + "  ",
		"antigravity/hub/3.1.2 (aidev_client; os_type=linux; arch=arm64; cl=9999999)",
		"antigravity/ide/2.6.0.1 (aidev_client; os_type=windows; arch=amd64)",
		(antigravity.Device{OS: "windows", Arch: "amd64"}).UserAgent(),
		(antigravity.Device{OS: "darwin", Arch: "arm64"}).IDEUserAgent(),
	}
	for _, ua := range valid {
		if !IsStandardAntigravityUA(ua) {
			t.Fatalf("标准官方 UA 应匹配: %q", ua)
		}
	}

	invalid := []string{
		"",
		"   ",
		"antigravity/1.19.6 darwin/arm64",
		"antigravity/hub/2.39.0 (aidev_client; os_type=windows; arch=amd64)",
		"antigravity/ide/2.5.5 (aidev_client; os_type=windows; arch=amd64; cl=1038497264)",
		"Antigravity/hub/2.39.0 (aidev_client; os_type=windows; arch=amd64; cl=1038497264)",
		"antigravity/hub/2.39.0 (aidev_client; os_type=freebsd; arch=amd64; cl=1038497264)",
		"antigravity/hub/2.39.0 (aidev_client; os_type=windows; arch=386; cl=1038497264)",
		standardHubUA + " grpc-go/1.86.0-dev",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Antigravity/2.39.0 Chrome/152.0.7977.167 Electron/44.9.1 Safari/537.36",
		"antigravity/hub",
		"curl/8.7.1",
	}
	for _, ua := range invalid {
		if IsStandardAntigravityUA(ua) {
			t.Fatalf("非标准 UA 不应匹配: %q", ua)
		}
	}
}

// TestResolveDevicePreservesRawUserAgent 验证复合指纹与显式设备路径以及 WithExplicit 都会保留原始 User-Agent
func TestResolveDevicePreservesRawUserAgent(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.RemoteAddr = "198.51.100.10:12345"
	req.Header.Set("User-Agent", standardHubUA)

	composite := ResolveDevice(req, "sk-test")
	if composite.UserAgent != standardHubUA {
		t.Fatalf("复合指纹应保留原始 UA: %q", composite.UserAgent)
	}
	if upgraded := composite.WithExplicit("client-1234"); upgraded.UserAgent != standardHubUA {
		t.Fatalf("WithExplicit 应保留原始 UA: %q", upgraded.UserAgent)
	}

	req.Header.Set("X-Device-Id", "explicit-device-9")
	explicit := ResolveDevice(req, "sk-test")
	if explicit.Source != "explicit" || explicit.UserAgent != standardHubUA {
		t.Fatalf("显式设备路径应保留原始 UA: %+v", explicit)
	}
}

// TestClientAdmissionUABypass 验证准入 UA 豁免：默认关闭、标准 UA 跳过准入、触发词词边界与中文兼容、持久化与局部更新、试跑与后续风控不绕过
func TestClientAdmissionUABypass(t *testing.T) {
	path := filepath.Join(t.TempDir(), "intercept.db")
	engine, err := Open(path, clientPromptPolicy(ClientPromptEnforce))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })

	view := engine.GetClientIdentities()
	if view.UABypass.Enabled || view.UABypassCustomized || len(view.UABypass.Keywords) != 1 || view.UABypass.Keywords[0] != "You are" {
		t.Fatalf("默认 UA 豁免应关闭且预置 You are: %+v", view)
	}

	admitWithUA := func(eng *Engine, ua, system string) (bool, error) {
		device, model, text := admitInput(system)
		device.UserAgent = ua
		return eng.Admit(time.Now().UTC(), device, model, text)
	}

	// 默认关闭时，标准 UA + 空系统提示或任务提示仍被拦截
	if _, err := admitWithUA(engine, standardHubUA, ""); err == nil {
		t.Fatal("默认关闭时标准 UA + 空系统提示应被拦截")
	}
	if _, err := admitWithUA(engine, standardHubUA, "Summarize this thread in 5 words."); err == nil {
		t.Fatal("默认关闭时标准 UA + 非白名单提示应被拦截")
	}
	// 先留下一条历史待审记录，稍后验证开启 UA 豁免不会把历史记录改标为已识别
	if _, total := engine.ListPromptMisses("", "pending", 50, 0); total != 1 {
		t.Fatalf("应有 1 条历史待审记录: %d", total)
	}

	// 开启 UA 豁免（保持默认 You are，不触碰 identities）
	view, err = engine.SaveClientUABypass(ClientUABypass{Enabled: true, Keywords: []string{"  You   are ", "you are"}})
	if err != nil {
		t.Fatal(err)
	}
	if view.Customized || !view.UABypass.Enabled || !view.UABypassCustomized || len(view.UABypass.Keywords) != 1 || view.UABypass.Keywords[0] != "You are" {
		t.Fatalf("仅保存 UA 豁免不应标记白名单已定制且应忽略大小写去重: %+v", view)
	}

	// 历史待审记录不会被 UA 豁免改标为已识别
	engine.ListPromptMisses("", "", 50, 0)
	waitPromptMisses(t, engine)
	if pending, total := engine.ListPromptMisses("", "pending", 50, 0); total != 1 || pending[0].Recognized {
		t.Fatalf("开启 UA 豁免不应改变历史待审记录的已识别状态: %d %+v", total, pending)
	}

	// 标准 Hub / IDE UA + 空系统提示 / 纯任务提示 / 非整词近邻词 → 豁免放行且不新增待审记录
	for _, tc := range []struct {
		ua     string
		system string
	}{
		{standardHubUA, ""},
		{standardHubUA, "   \n\t"},
		{standardIDEUA, "Generate a concise title for this conversation."},
		{standardHubUA, "Review the byou are, you area, and you aren't clauses carefully."},
	} {
		if admitted, err := admitWithUA(engine, tc.ua, tc.system); !admitted || err != nil {
			t.Fatalf("标准 UA %q + %q 应命中豁免: admitted=%t err=%v", tc.ua, tc.system, admitted, err)
		}
	}
	if _, total := engine.ListPromptMisses("", "", 50, 0); total != 1 {
		t.Fatalf("命中 UA 豁免的请求不应写入待审清单: %d", total)
	}

	// 标准 UA 但原始系统提示含触发词 You are（忽略大小写与空白折行）→ 取消豁免并回落白名单
	for _, thirdParty := range []string{
		unknownKilo,
		"Hello,\n  YOU\t  ARE! Follow instructions.",
	} {
		if _, err := admitWithUA(engine, standardHubUA, thirdParty); err == nil {
			t.Fatalf("命中触发词的第三方系统提示 %q 应回落白名单并拦截", thirdParty)
		}
	}
	// 官方主对话虽含 You are，回落白名单后仍命中出厂 Antigravity 身份放行
	if admitted, err := admitWithUA(engine, standardHubUA, officialAgy); !admitted || err != nil {
		t.Fatalf("官方主对话回落白名单后应放行: admitted=%t err=%v", admitted, err)
	}
	// 非标准 UA 即使不含 You are 也不豁免
	if _, err := admitWithUA(engine, "antigravity/1.19.6 darwin/arm64", "Generate a title."); err == nil {
		t.Fatal("旧版非标准 UA 不应豁免")
	}

	// 观察模式下命中 UA 豁免直接返回 admitted=true，不产生影子判定也不记待审
	_ = engine.Configure(clientPromptPolicy(ClientPromptObserve))
	beforeMisses := engine.Overview().PromptMissCount
	if admitted, err := admitWithUA(engine, standardHubUA, "Summarize this."); !admitted || err != nil {
		t.Fatalf("observe 模式命中 UA 豁免应直接放行: admitted=%t err=%v", admitted, err)
	}
	if afterMisses := engine.Overview().PromptMissCount; afterMisses != beforeMisses {
		t.Fatalf("observe 模式命中 UA 豁免不应写入待审清单: before=%d after=%d", beforeMisses, afterMisses)
	}
	_ = engine.Configure(clientPromptPolicy(ClientPromptEnforce))

	// 试跑检测：命中豁免标记 detail=ua-bypass，触发词回落标记 ua-trigger，且不绕过前五关（如硬正则）
	dryPass := engine.Test(TestInput{Model: "gemini-4-pro", UserAgent: standardHubUA, System: "", User: "hi"})
	if dryPass.Blocked || dryPass.Shadow || len(dryPass.Steps) != 6 || dryPass.Steps[5].Status != "passed" || dryPass.Steps[5].Detail != "ua-bypass" {
		t.Fatalf("试跑命中 UA 豁免 = %+v", dryPass)
	}
	dryTrigger := engine.Test(TestInput{Model: "gemini-4-pro", UserAgent: standardHubUA, System: unknownKilo, User: "hi"})
	if !dryTrigger.Blocked || dryTrigger.Gate != GateClientPrompt || dryTrigger.Steps[5].Detail != "ua-trigger: You are" {
		t.Fatalf("试跑命中触发词回落 = %+v", dryTrigger)
	}
	// 验证 UA 豁免不绕过后续设备封禁
	if _, err := engine.BanDevice("dev:banned-1", "test ban", "banned-1"); err != nil {
		t.Fatal(err)
	}
	dryBanned := engine.Test(TestInput{Model: "gemini-4-pro", DeviceID: "dev:banned-1", UserAgent: standardHubUA, System: "", User: "hi"})
	if !dryBanned.Blocked || dryBanned.Gate != GateDevice {
		t.Fatalf("UA 豁免不应绕过设备封禁: %+v", dryBanned)
	}

	// 中文触发词按非 ASCII 边缘包含匹配生效
	if _, err := engine.SaveClientUABypass(ClientUABypass{Enabled: true, Keywords: []string{"You are", "你是"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := admitWithUA(engine, standardHubUA, "请遵守规则：你是代码助手。"); err == nil {
		t.Fatal("中文触发词应取消豁免并回落白名单拦截")
	}

	// 清空触发词后落盘并重开：保持显式空列表，且 identities 仍保持未定制；此时所有标准 UA 均豁免
	if _, err := engine.SaveClientUABypass(ClientUABypass{Enabled: true, Keywords: []string{}}); err != nil {
		t.Fatal(err)
	}
	_ = engine.Close()

	reopened, err := Open(path, clientPromptPolicy(ClientPromptEnforce))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reView := reopened.GetClientIdentities()
	if reView.Customized || !reView.UABypass.Enabled || !reView.UABypassCustomized || len(reView.UABypass.Keywords) != 0 {
		t.Fatalf("重开后应保留显式空触发词且不把白名单标为已定制: %+v", reView)
	}
	if admitted, err := admitWithUA(reopened, standardHubUA, unknownKilo); !admitted || err != nil {
		t.Fatalf("空触发词列表开启时标准 UA 应全部跳过准入: admitted=%t err=%v", admitted, err)
	}
}

func TestGeminiAdmissionAndRefusalsKeepMetadataOnly(t *testing.T) {
	engine := openClientPromptEngine(t, clientPromptPolicy(ClientPromptOff))
	device, model, system := admitInput("private-system")
	if AdmitGemini(system, false) == nil || AdmitGemini(officialAgy, false) != nil || engine.Overview().PromptMissCount != 0 {
		t.Fatal("passthrough must not inherit disabled admission or store misses")
	}
	input := CheckInput{Device: device, Model: model, MetadataOnly: true, SanitizedSystem: system, SanitizedContents: []antigravity.Content{{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: "private-user"}}}}}
	prepared, _, err := engine.CheckTimed(input)
	if err != nil {
		t.Fatal(err)
	}
	engine.RecordUpstreamRefusal(device, model, prepared, UpstreamRefusal{Origin: OriginPromptFeedback, Code: "SAFETY"})
	entries, total := engine.ListRefusals("", "", 10, 0)
	if total != 1 || entries[0].Preview != "" || entries[0].Fingerprint == "" {
		t.Fatalf("expected refusal fingerprint without preview: %+v", entries)
	}
	if _, _, err := engine.CheckTimed(input); err == nil {
		t.Fatal("dropping previews must not disable the refusal cache")
	}
	for _, item := range engine.ListActiveDevices(10) {
		if item.Preview != "" {
			t.Fatal("device activity retained a prompt preview")
		}
	}
}
