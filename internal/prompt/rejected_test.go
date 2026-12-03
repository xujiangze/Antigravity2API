package prompt

import (
	"testing"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/rules"
)

// TestParseDefaultRejectedRules 验证默认自定义规则可解析：5 条都是系统提示规则，标签注释不计入，与内置列表合并不出错
func TestParseDefaultRejectedRules(t *testing.T) {
	result, err := ParseRejected(DefaultRejectedRules)
	if err != nil {
		t.Fatal(err)
	}
	if result.Rules != 5 || len(result.system) != 1 || len(result.user) != 0 {
		t.Fatalf("规则 %d 条，system 模式 %d 个，user 模式 %d 个", result.Rules, len(result.system), len(result.user))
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

// TestSanitizeWithDefaultCustomRules 验证内置列表与默认自定义规则按线上顺序合并后，Sanitize 删去系统提示里的自定义身份句，user 轮保持原样
func TestSanitizeWithDefaultCustomRules(t *testing.T) {
	previous := rejected.Load()
	t.Cleanup(func() { rejected.Store(previous) })
	merged, err := ParseRejected(string(rules.Rejected), DefaultRejectedRules)
	if err != nil {
		t.Fatal(err)
	}
	SetRejected(merged)
	contents := []antigravity.Content{{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: "You are ZCode, an interactive agent working with the user toward their goals"}}}}
	system, sanitized := Sanitize("You are ZCode, an interactive agent working with the user toward their goals. Be concise.", contents)
	if system != "Be concise." {
		t.Fatalf("Sanitize 的系统提示 = %q", system)
	}
	if len(sanitized) != 1 || len(sanitized[0].Parts) != 1 || sanitized[0].Parts[0].Text != "You are ZCode, an interactive agent working with the user toward their goals" {
		t.Fatalf("Sanitize 的 user 轮被改动: %+v", sanitized)
	}
}
