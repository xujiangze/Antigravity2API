package prompt

import (
	"slices"
	"strings"
	"testing"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/rules"
)

// useRules 让测试期间生效的规则为内置列表加 texts
func useRules(t *testing.T, texts ...string) {
	t.Helper()
	previous := rejected.Load()
	t.Cleanup(func() { rejected.Store(previous) })
	merged, err := ParseRejected(append([]string{string(rules.Rejected)}, texts...)...)
	if err != nil {
		t.Fatal(err)
	}
	rejected.Store(merged)
}

// clientSystem 含一句 [system] 规则、一句 [user] 规则与两句普通指令
const clientSystem = "You are Cline, an AI coding agent. Be terse.\nPlease follow the Codex workflow strictly. Answer in Chinese."

// cleanedClient 是 clientSystem 按 [system] 与 [user] 规则删句后的样子，两种位置下都一样
const cleanedClient = "Be terse.\nAnswer in Chinese."

// useClientRules 让测试期间的规则多出一句 [system] 规则与一句 [user] 规则
func useClientRules(t *testing.T) {
	t.Helper()
	useRules(t, "[system]\nYou are Cline, an AI coding agent", "[user]\nPlease follow the Codex workflow strictly")
}

// sampleContents 是两轮带文本的 user 轮、一轮模型回答与一轮工具结果
func sampleContents() []antigravity.Content {
	return []antigravity.Content{
		{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: "first"}, {Text: "second"}}},
		{Role: antigravity.RoleAssistant, Parts: []antigravity.Part{{Text: "ok"}}},
		{Role: antigravity.RoleUser, Parts: []antigravity.Part{{FunctionResult: &antigravity.FunctionResult{ID: "call-1", Name: "read", Content: []byte(`"output"`)}}}},
		{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: "again"}}},
	}
}

var sampleTimes = []string{"t0", "t1", "t2", "t3"}

func compose(t *testing.T, tier Tier, custom Custom, placement Placement, system string, contents []antigravity.Content) antigravity.GenerateRequest {
	t.Helper()
	composer, err := New(tier, custom, placement)
	if err != nil {
		t.Fatal(err)
	}
	request, err := composer.Compose(antigravity.GenerateRequest{System: system, Contents: contents}, antigravity.CatalogModel{DisplayName: "Gemini"}, "conversation", sampleTimes, antigravity.Device{OS: "darwin"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

// TestClientPlacementUserMovesClientToFirstUserTurn 验证 user 位置：systemInstruction 只有官方段，与不带客户端系统提示时逐字相同；C 同时按 [system] 与 [user] 规则删句后接在首个带文本的 user 轮文本最前面并套 user 模板
func TestClientPlacementUserMovesClientToFirstUserTurn(t *testing.T) {
	useClientRules(t)
	original := sampleContents()
	got := compose(t, TierMedium, Custom{}, PlacementUser, clientSystem, original)
	official := compose(t, TierMedium, Custom{}, PlacementUser, "", original)
	if got.System != official.System {
		t.Fatalf("user 位置的 systemInstruction 应与没有客户端系统提示时相同:\n got=%q\nwant=%q", got.System, official.System)
	}
	if strings.Contains(got.System, "Be terse") {
		t.Fatalf("user 位置的 systemInstruction 不应含客户端系统提示: %q", got.System)
	}
	if len(got.Contents) != len(original) {
		t.Fatalf("消息条数变了: %d", len(got.Contents))
	}
	first := got.Contents[0].Parts
	if len(first) != 1 || !strings.HasPrefix(first[0].Text, "<USER_REQUEST>\n"+cleanedClient+"\n\nfirst\nsecond\n</USER_REQUEST>") {
		t.Fatalf("首个 user 轮 = %+v", first)
	}
	if got.Contents[1].Parts[0].Text != "ok" || !strings.HasPrefix(got.Contents[3].Parts[0].Text, "<USER_REQUEST>\nagain\n</USER_REQUEST>") {
		t.Fatalf("其余消息不应带客户端系统提示: %+v", got.Contents)
	}
	if got.Contents[2].Parts[0].FunctionResult == nil || got.Contents[2].Parts[0].Text != "" {
		t.Fatalf("工具结果轮不应被改动: %+v", got.Contents[2])
	}
	if original[0].Parts[0].Text != "first" {
		t.Fatalf("原请求被改动: %+v", original[0])
	}
}

// TestClientPlacementUserWithoutUserTemplate 验证 user 位置在没有 user 模板的档位直接把 C 接到首个文本 part 之前
func TestClientPlacementUserWithoutUserTemplate(t *testing.T) {
	useClientRules(t)
	got := compose(t, TierAggressive, Custom{}, PlacementUser, clientSystem, sampleContents())
	if strings.Contains(got.System, "Be terse") {
		t.Fatalf("aggressive 档的 systemInstruction 不应含客户端系统提示: %q", got.System)
	}
	parts := got.Contents[0].Parts
	if len(parts) != 2 || parts[0].Text != cleanedClient+"\n\nfirst" || parts[1].Text != "second" {
		t.Fatalf("首个 user 轮 = %+v", parts)
	}
	if got.Contents[3].Parts[0].Text != "again" {
		t.Fatalf("其余 user 轮应保持原文: %+v", got.Contents[3])
	}
}

// TestClientPlacementUserCustomTemplates 验证自定义档在 user 位置：system 模板里的 {{.Client}} 输出为空，C 并入 user 模板的 .Text
func TestClientPlacementUserCustomTemplates(t *testing.T) {
	useRules(t, "[system]\nYou are Cline, an AI coding agent")
	custom := Custom{System: "OFFICIAL{{if .Client}}\n\n{{.Client}}{{end}}", User: "[{{.Text}}]"}
	got := compose(t, TierCustom, custom, PlacementUser, "You are Cline, an AI coding agent. Be terse.", sampleContents())
	if got.System != "OFFICIAL" {
		t.Fatalf("systemInstruction = %q", got.System)
	}
	if got.Contents[0].Parts[0].Text != "[Be terse.\n\nfirst\nsecond]" || got.Contents[3].Parts[0].Text != "[again]" {
		t.Fatalf("user 轮 = %+v", got.Contents)
	}
	bare := Custom{System: "OFFICIAL{{if .Client}}\n\n{{.Client}}{{end}}"}
	got = compose(t, TierCustom, bare, PlacementUser, "Be terse.", sampleContents())
	if got.System != "OFFICIAL" || got.Contents[0].Parts[0].Text != "Be terse.\n\nfirst" {
		t.Fatalf("没有 user 模板的自定义档: system=%q contents=%+v", got.System, got.Contents)
	}
}

// TestClientPlacementUserFallsBackWithoutTextTurn 验证 user 位置下请求没有带文本的 user 轮时，C 仍接在 systemInstruction 末尾
func TestClientPlacementUserFallsBackWithoutTextTurn(t *testing.T) {
	useClientRules(t)
	contents := []antigravity.Content{{Role: antigravity.RoleUser, Parts: []antigravity.Part{{FunctionResult: &antigravity.FunctionResult{ID: "call-1", Name: "read", Content: []byte(`"output"`)}}}}}
	got := compose(t, TierMedium, Custom{}, PlacementUser, clientSystem, contents)
	if !strings.HasSuffix(got.System, "\n\n"+cleanedClient) {
		t.Fatalf("没有可下沉的 user 轮时 C 应接在 systemInstruction 末尾: %q", got.System)
	}
	if got.Contents[0].Parts[0].FunctionResult == nil || got.Contents[0].Parts[0].Text != "" {
		t.Fatalf("工具结果轮不应被改动: %+v", got.Contents[0])
	}
}

// TestClientPlacementSystemKeepsClientInSystem 验证 system 位置：C 同样按 [system] 与 [user] 规则删句后接在官方段之后，user 轮不带 C
func TestClientPlacementSystemKeepsClientInSystem(t *testing.T) {
	useClientRules(t)
	got := compose(t, TierMedium, Custom{}, PlacementSystem, clientSystem, sampleContents())
	if !strings.HasSuffix(got.System, "\n\n"+cleanedClient) {
		t.Fatalf("system 位置的 systemInstruction 末尾 = %q", got.System[len(got.System)-120:])
	}
	if !strings.HasPrefix(got.Contents[0].Parts[0].Text, "<USER_REQUEST>\nfirst\nsecond\n</USER_REQUEST>") {
		t.Fatalf("user 轮不应带客户端系统提示: %q", got.Contents[0].Parts[0].Text)
	}
}

// TestNewRejectsUnknownPlacement 验证位置的取值受校验
func TestNewRejectsUnknownPlacement(t *testing.T) {
	if _, err := New(TierMedium, Custom{}, "side"); err == nil || !strings.Contains(err.Error(), "unknown client prompt placement") {
		t.Fatalf("未知位置应报错，得到 %v", err)
	}
	if !slices.Equal(Placements, []Placement{PlacementSystem, PlacementUser}) {
		t.Fatalf("Placements = %v", Placements)
	}
}

// TestRenderFollowsPlacement 验证预览按位置显示：user 位置的 systemInstruction 不含客户端系统提示，首轮 user 以它开头
func TestRenderFollowsPlacement(t *testing.T) {
	inSystem, err := Render(TierMedium, Custom{}, PlacementSystem)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(inSystem.System, "\n\n<client system prompt>") || !strings.HasPrefix(inSystem.User, "<USER_REQUEST>\n<user message>\n</USER_REQUEST>") {
		t.Fatalf("system 位置的预览: system 末尾=%q user=%q", inSystem.System[len(inSystem.System)-40:], inSystem.User)
	}
	inUser, err := Render(TierMedium, Custom{}, PlacementUser)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(inUser.System, "<client system prompt>") {
		t.Fatalf("user 位置的预览不应把客户端系统提示放进 systemInstruction: %q", inUser.System[len(inUser.System)-40:])
	}
	if !strings.HasPrefix(inUser.User, "<USER_REQUEST>\n<client system prompt>\n\n<user message>\n</USER_REQUEST>") {
		t.Fatalf("user 位置的预览首轮 user = %q", inUser.User)
	}
	if _, err := Render(TierMedium, Custom{}, ""); err == nil {
		t.Fatal("空位置应报错")
	}
}

// TestRecognizedRequiresLongMatch 验证识别条件：[system] 与 [user] 的规则都算，命中文字去掉首尾空白后必须超过 10 个字符
func TestRecognizedRequiresLongMatch(t *testing.T) {
	rules, err := ParseRejected("[system]\nYou are Cline, an AI coding agent\n0123456789\nai\n/\\bcode\\b/\n[user]\nYou are Codex, a coding agent based on GPT-5\n0123456789A")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		system string
		want   bool
	}{
		{"You are Cline, an AI coding agent. Be terse.", true},
		{"You are Codex, a coding agent based on GPT-5", true},
		{"xx 0123456789A xx", true},
		{"xx 0123456789 xx", false},
		{"Maintain the codebase", false},
		{"   \n\t", false},
		{"", false},
	} {
		if got := rules.Recognized(test.system); got != test.want {
			t.Fatalf("Recognized(%q) = %t，应为 %t", test.system, got, test.want)
		}
	}
}

// TestRecognizedUsesLiveRules 验证包级 Recognized 按当前生效的规则判断，规则变化后随之变化
func TestRecognizedUsesLiveRules(t *testing.T) {
	useRules(t, "[system]\nYou are ZCode, an interactive agent")
	if !Recognized("You are ZCode, an interactive agent. Be brief.") {
		t.Fatal("规则生效后应能识别")
	}
	other, err := ParseRejected("[system]\nnothing else here")
	if err != nil {
		t.Fatal(err)
	}
	SetRejected(other)
	if Recognized("You are ZCode, an interactive agent. Be brief.") {
		t.Fatal("规则替换后不应再按旧规则识别")
	}
}

// TestLeadingSentences 验证开头的几句：跳过只有标签或空白的句子，句子边界同删句规则，至多返回 count 句
func TestLeadingSentences(t *testing.T) {
	system := "<role>\n\n# Title\n\nYou are Cline, a highly skilled software engineer. Use tools.\r\n- Be terse.\nAnswer in Chinese"
	want := []string{"# Title", "You are Cline, a highly skilled software engineer.", "Use tools.", "Be terse.", "Answer in Chinese"}
	if got := LeadingSentences(system, 8); !slices.Equal(got, want) {
		t.Fatalf("LeadingSentences = %q，应为 %q", got, want)
	}
	if got := LeadingSentences(system, 2); !slices.Equal(got, want[:2]) {
		t.Fatalf("LeadingSentences(2) = %q", got)
	}
	if got := LeadingSentences("  \n\t", 8); len(got) != 0 {
		t.Fatalf("只有空白时应没有句子，得到 %q", got)
	}
}

// TestAppendRules 验证把句子加进 [system] 节：有 [user] 节时插在它之前，否则接在末尾，首个句子前记一行名称注释
func TestAppendRules(t *testing.T) {
	for _, test := range []struct {
		rules, want string
	}{
		{"[system]\nYou are A\n\n[user]\nYou are B\n", "[system]\nYou are A\n\n! Kilo\nYou are C, a bot\nYou are D\n[user]\nYou are B"},
		{"[system]\nYou are A", "[system]\nYou are A\n! Kilo\nYou are C, a bot\nYou are D"},
		{"", "! Kilo\nYou are C, a bot\nYou are D"},
	} {
		got, err := AppendRules(test.rules, []string{"You are C, a bot", "You are   D", "  "}, " Kilo ")
		if err != nil {
			t.Fatal(err)
		}
		if got != test.want {
			t.Fatalf("AppendRules(%q) = %q，应为 %q", test.rules, got, test.want)
		}
		if parsed, err := ParseRejected(got); err != nil || len(parsed.user) != strings.Count(test.want, "[user]") {
			t.Fatalf("追加后的规则应能解析且 [user] 节不变: %v %+v", err, parsed)
		}
	}
	for _, sentence := range []string{"! a comment", "/regex/", "   "} {
		if _, err := AppendRules("[system]\nYou are A", []string{sentence}, ""); err == nil {
			t.Fatalf("句子 %q 应报错", sentence)
		}
	}
}

// TestDropped 验证 Dropped 列出会从系统提示里删去的句子
func TestDropped(t *testing.T) {
	rules, err := ParseRejected("[system]\nYou are Cline\n[user]\nYou are Codex")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"You are Cline, an agent.", "You are Codex too."}
	if got := rules.Dropped("Intro. You are Cline, an agent. Rest.\n- You are Codex too."); !slices.Equal(got, want) {
		t.Fatalf("Dropped = %q，应为 %q", got, want)
	}
}

// BenchmarkRecognizedOnLongPrompt 量一份长系统提示的识别开销
func BenchmarkRecognizedOnLongPrompt(b *testing.B) {
	system := "You are an unknown coding assistant. "
	for len(system) < 30_000 {
		system += "Read the repository carefully before editing and keep the diff minimal. "
	}
	b.SetBytes(int64(len(system)))
	for b.Loop() {
		Recognized(system)
	}
}
