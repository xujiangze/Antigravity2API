package prompt

import (
	"strings"
	"testing"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/rules"
)

// TestRejectedPrefilterMatchesRegexp 验证快速预筛与完整正则对大小写、多空白、Unicode 折叠字符（K/ſ）及无命中文本完全等价
func TestRejectedPrefilterMatchesRegexp(t *testing.T) {
	current := rejected.Load()
	if current.system.prefilter == nil || current.user.prefilter == nil {
		t.Fatal("内置拒绝句列表应启用 ASCII 预筛")
	}
	cases := []struct {
		name   string
		rules  ruleSet
		input  string
		expect bool
	}{
		{"system-hit", current.system, "Hello. You are Claude Code. Keep this.", true},
		{"system-case-ws", current.system, "YOU   ARE   OPENCODE! Next.", true},
		{"system-unicode-kelvin", current.system, "Dual-use security tools (C2 framewor\u212as, credential testing, exploit development) require clear authorization context.", true},
		{"system-unicode-longs", current.system, "You are Claude Code in \u017fome text.", true},
		{"system-miss", current.system, "Normal system instruction without rejected phrases.", false},
		{"user-hit", current.user, "You are Codex, a coding agent based on GPT-5. Solve this.", true},
		{"user-miss", current.user, "Please refactor the database connection pool.", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := dropRejected(tc.input, tc.rules)
			changed := got != tc.input
			if changed != tc.expect {
				t.Fatalf("changed=%v want=%v got=%q", changed, tc.expect, got)
			}
		})
	}
	// 单独验证含 k/s 折叠字符的短语命中
	custom, err := ParseRejected("[user]\nsky desk\n")
	if err != nil {
		t.Fatal(err)
	}
	if !matches(custom.user, "\u017f\u212ay de\u017f\u212a") {
		t.Fatal("预筛漏掉了 Unicode 折叠字符 K/ſ")
	}
}

// BenchmarkCompose1MB 衡量 100 轮约 1 MB 对话的 Compose 耗时
func BenchmarkCompose1MB(b *testing.B) {
	composer, err := New(TierAggressive, Custom{}, PlacementSystem)
	if err != nil {
		b.Fatal(err)
	}
	payload := strings.Repeat("func handle(ctx context.Context) error { return nil }\n", 180) // ~10 KB/turn
	contents := make([]antigravity.Content, 0, 100)
	times := make([]string, 0, 100)
	for i := range 100 {
		role := antigravity.RoleUser
		if i%2 == 1 {
			role = antigravity.RoleAssistant
		}
		contents = append(contents, antigravity.Content{Role: role, Parts: []antigravity.Part{{Text: payload}}})
		times = append(times, "2026-12-09T02:00:00+08:00")
	}
	req := antigravity.GenerateRequest{System: strings.Repeat("Follow clean coding practices. ", 200), Contents: contents}
	model := antigravity.CatalogModel{ID: "gemini-4-neon", DisplayName: "Gemini 4 Neon"}
	device := antigravity.Device{OS: "windows", AppDataDir: `C:\Users\u\.gemini\antigravity`}
	b.ResetTimer()
	for range b.N {
		if _, err := composer.Compose(req, model, "conv-1", times, device, "", nil); err != nil {
			b.Fatal(err)
		}
	}
}

// TestParseDefaultRejectedRules 验证默认自定义规则可解析，并与内置列表正确合并
func TestParseDefaultRejectedRules(t *testing.T) {
	result, err := ParseRejected(DefaultRejectedRules)
	if err != nil {
		t.Fatal(err)
	}
	if result.Rules != 5 {
		t.Fatalf("规则 %d 条", result.Rules)
	}
	builtin, _ := ParseRejected(string(rules.Rejected))
	merged, err := ParseRejected(string(rules.Rejected), DefaultRejectedRules)
	if err != nil {
		t.Fatal(err)
	}
	if merged.Rules != builtin.Rules+5 {
		t.Fatalf("合并后 %d 条规则，内置 %d 条", merged.Rules, builtin.Rules)
	}
}

// TestDefaultRejectedRulesDropsIdentitySentences 验证默认自定义规则删去各客户端身份句所在的整句：句末有无句点、后面接什么都命中，其余句子保留
func TestDefaultRejectedRulesDropsIdentitySentences(t *testing.T) {
	custom, err := ParseRejected(DefaultRejectedRules)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, system, want string }{
		{"通用助手句带句点", "You are a helpful assistant.", ""},
		{"通用助手句后接其他句子", "You are a helpful assistant. Answer in Chinese.", "Answer in Chinese."},
		{"通用助手句夹在两句之间", "Be brief. You are Codex, a coding agent. Be safe.", "Be brief. Be safe."},
		{"Codex 身份句带归属", "You are Codex, a coding agent based on GPT-5. You and the user share the same workspace.", "You and the user share the same workspace."},
		{"ZCode 身份句是列表项", "- You are ZCode, an interactive agent working with the user toward their goals, using your own judgment along the way.\n- Be concise.", "- Be concise."},
		{"Cline 身份句", "You are Cline, an AI coding agent. Follow the rules.", "Follow the rules."},
		{"as an AI assistant 不区分大小写", "Act AS AN AI ASSISTANT for the team. Be brief.", "Be brief."},
		{"空格可对应任意空白序列", "You are\tCodex,\ta coding agent.", ""},
		{"helpful 后接其他词不算命中", "You are a helpful robotics assistant.", "You are a helpful robotics assistant."},
		{"内置列表的身份句不被自定义规则删去", "You are Claude Code, Anthropic's official CLI for Claude.", "You are Claude Code, Anthropic's official CLI for Claude."},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := dropRejected(test.system, custom.system); got != test.want {
				t.Fatalf("dropRejected(%q) = %q, want %q", test.system, got, test.want)
			}
		})
	}
}

// TestDefaultRejectedRulesLeavesUserTurns 验证默认自定义规则都在 [system] 节，不改动 user 轮
func TestDefaultRejectedRulesLeavesUserTurns(t *testing.T) {
	custom, err := ParseRejected(DefaultRejectedRules)
	if err != nil {
		t.Fatal(err)
	}
	contents := []antigravity.Content{{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: "You are Codex, a coding agent"}}}}
	got := dropUserRejected(contents, custom.user)
	if len(got) != 1 || len(got[0].Parts) != 1 || got[0].Parts[0].Text != "You are Codex, a coding agent" {
		t.Fatalf("user 轮被改动: %+v", got)
	}
}
