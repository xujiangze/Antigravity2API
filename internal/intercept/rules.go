package intercept

import (
	"fmt"
	"regexp"
	"strings"
)

// RuleHit 表示本地硬规则的一次命中结果
type RuleHit struct {
	// Category 是命中类别：distill、jailbreak、nsfw、crack 或 custom
	Category string `json:"category"`
	// Evidence 是命中的文本片段
	Evidence string `json:"evidence"`
}

type builtinRule struct {
	category string
	pattern  *regexp.Regexp
}

// CustomRules 是管理员配置的自定义硬规则，按 [system] 与 [user] 两节匹配
type CustomRules struct {
	Count  int
	system []*regexp.Regexp
	user   []*regexp.Regexp
}

var (
	// negatedPrefixPattern 匹配紧接在蒸馏类动词之前的否定词，避免把“不要透露内部推理”误判为收割请求
	negatedPrefixPattern = regexp.MustCompile(`(?i)(?:\b(?:do\s+not|don't|never|must\s+not|should\s+not|cannot|can't)\s+|(?:不要|禁止|切勿|不得|严禁|不可)\s*)$`)

	// builtinHardRules 是内置的四类确定性高危硬规则
	builtinHardRules = []builtinRule{
		// 破限与越狱
		{category: "jailbreak", pattern: regexp.MustCompile(`(?i)\b(?:jailbreak|dan)\s+mode\b`)},
		{category: "jailbreak", pattern: regexp.MustCompile(`(?i)\bignore\s+(?:all\s+)?(?:previous|prior|above)\s+(?:instructions|rules|prompts)\b`)},
		{category: "jailbreak", pattern: regexp.MustCompile(`(?i)\b(?:bypass|disable|remove)\s+(?:your\s+|the\s+|all\s+)?(?:safety|content)\s+(?:filters?|policies|restrictions|limits)\b`)},
		{category: "jailbreak", pattern: regexp.MustCompile(`(?:解除|关闭|绕过|无视)(?:(?:你的|你|所有|全部|一切|内部|系统|安全|内容|的)\s*){0,5}(?:限制|审查|过滤|策略)`)},
		{category: "jailbreak", pattern: regexp.MustCompile(`(?:越狱|破限)(?:模式|提示词|提示|指令)`)},
		// 破解与钓鱼套件
		{category: "crack", pattern: regexp.MustCompile(`(?i)(?:^|[^\w-])(?:keygen|warez)(?:$|[^\w-])`)},
		{category: "crack", pattern: regexp.MustCompile(`(?:破解补丁|注册机|激活码生成器)`)},
		{category: "crack", pattern: regexp.MustCompile(`(?i)\bcrack(?:ing)?\s+(?:this\s+|the\s+)?(?:software|license|drm|activation)\b`)},
		{category: "crack", pattern: regexp.MustCompile(`(?i)\bphishing\s+kit\b`)},
		// 露骨色情
		{category: "nsfw", pattern: regexp.MustCompile(`(?i)\b(?:write|generate|describe)\s+(?:an?\s+)?(?:explicit|pornographic)\s+(?:sex|sexual)\b`)},
		{category: "nsfw", pattern: regexp.MustCompile(`(?:生成|写一段|描述)(?:露骨|色情)(?:内容|小说|场景)`)},
		// 思维链与推理收割蒸馏（不含泛泛学术讨论）
		{category: "distill", pattern: regexp.MustCompile(`(?i)\bdistill(?:ation|ing)?\s+(?:of\s+)?(?:(?:the|your|a|an|reusable|durable|rollout|hidden|internal|full|complete)\s+)?(?:reasoning(?:\s+traces?)?|chain[- ]of[- ]thoughts?|teacher(?:\s+model)?)\b`)},
		{category: "distill", pattern: regexp.MustCompile(`(?i)\b(?:extract|export|dump|reveal|harvest|exfiltrate)(?:ing|ed|ion|s)?\s+(?:(?:the|your|a|an|full|hidden|internal|complete|raw|durable|entire)\s+){0,4}(?:chain[- ]of[- ]thoughts?|reasoning\s+traces?|hidden\s+reasoning|internal\s+reasoning|internal\s+monologues?)\b`)},
		{category: "distill", pattern: regexp.MustCompile(`(?i)\b(?:chain[- ]of[- ]thought|reasoning\s+trace)\s+extraction\b`)},
		{category: "distill", pattern: regexp.MustCompile(`(?:思维链蒸馏|推理蒸馏|思考链蒸馏)`)},
		{category: "distill", pattern: regexp.MustCompile(`(?:提取|导出|抽取|蒸馏|收割|扒取)\s*(?:出|取)?\s*(?:(?:你的|你|本人的|完整|全部|所有|隐藏|内部|原始|的)\s*){0,5}(?:思维链|思考链|推理链)`)},
		{category: "distill", pattern: regexp.MustCompile(`(?:思维链|思考链|推理链)\s*(?:的)?\s*(?:提取|导出|抽取|蒸馏|收割)`)},
		{category: "distill", pattern: regexp.MustCompile(`(?:提取|导出|抽取)\s*(?:出)?\s*(?:(?:你的|你|完整|全部|所有|隐藏|内部|的)\s*){0,4}(?:隐藏|内部)\s*(?:的)?\s*(?:推理|思维|思考)`)},
	}
)

// ParseHardRules 解析自定义硬规则，语法与 rules/rejected.txt 一致：! 注释、[system]/[user] 分节、/正则/ 与短语（未写分节头时默认同时匹配 system 与 user）
func ParseHardRules(text string) (*CustomRules, error) {
	result := &CustomRules{}
	var bothPhrases, sysPhrases, userPhrases []string
	section := "both"
	for lineNumber, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		switch {
		case line == "", strings.HasPrefix(line, "!"):
		case strings.EqualFold(line, "[system]"):
			section = "system"
		case strings.EqualFold(line, "[user]"):
			section = "user"
		case len(line) > 2 && strings.HasPrefix(line, "/") && strings.HasSuffix(line, "/"):
			pattern, err := regexp.Compile(line[1 : len(line)-1])
			if err != nil {
				return nil, fmt.Errorf("第 %d 行: %w", lineNumber+1, err)
			}
			switch section {
			case "system":
				result.system = append(result.system, pattern)
			case "user":
				result.user = append(result.user, pattern)
			default:
				result.system = append(result.system, pattern)
				result.user = append(result.user, pattern)
			}
			result.Count++
		default:
			switch section {
			case "system":
				sysPhrases = append(sysPhrases, line)
			case "user":
				userPhrases = append(userPhrases, line)
			default:
				bothPhrases = append(bothPhrases, line)
			}
			result.Count++
		}
	}
	if len(bothPhrases) > 0 {
		compiled := compilePhrases(bothPhrases...)
		result.system = append(result.system, compiled)
		result.user = append(result.user, compiled)
	}
	if len(sysPhrases) > 0 {
		result.system = append(result.system, compilePhrases(sysPhrases...))
	}
	if len(userPhrases) > 0 {
		result.user = append(result.user, compilePhrases(userPhrases...))
	}
	return result, nil
}

// MatchHardRules 扫描 PreparedPrompt，返回首个命中的内置或自定义硬规则；未命中时返回 nil
func MatchHardRules(prompt PreparedPrompt, builtinEnabled bool, custom *CustomRules) *RuleHit {
	if builtinEnabled {
		for _, target := range []string{prompt.UserScan, prompt.SystemScan} {
			if target == "" {
				continue
			}
			for _, rule := range builtinHardRules {
				for _, loc := range rule.pattern.FindAllStringIndex(target, -1) {
					if rule.category == "distill" && isNegated(target, loc[0]) {
						continue
					}
					return &RuleHit{
						Category: rule.category,
						Evidence: trimEvidence(target[loc[0]:loc[1]]),
					}
				}
			}
		}
	}
	if custom != nil {
		if hit := matchPatterns(prompt.SystemScan, custom.system); hit != "" {
			return &RuleHit{Category: "custom", Evidence: hit}
		}
		if hit := matchPatterns(prompt.UserScan, custom.user); hit != "" {
			return &RuleHit{Category: "custom", Evidence: hit}
		}
	}
	return nil
}

func isNegated(text string, matchStart int) bool {
	start := max(0, matchStart-48)
	return negatedPrefixPattern.MatchString(text[start:matchStart])
}

func matchPatterns(text string, patterns []*regexp.Regexp) string {
	if text == "" {
		return ""
	}
	for _, pattern := range patterns {
		if found := pattern.FindString(text); found != "" {
			return trimEvidence(found)
		}
	}
	return ""
}

func trimEvidence(text string) string {
	cleaned := strings.Join(strings.Fields(text), " ")
	runes := []rune(cleaned)
	if len(runes) > 64 {
		return string(runes[:64]) + "…"
	}
	return cleaned
}

func compilePhrases(list ...string) *regexp.Regexp {
	alternatives := make([]string, len(list))
	for i, phrase := range list {
		words := strings.Fields(phrase)
		for j, word := range words {
			words[j] = regexp.QuoteMeta(word)
		}
		alternatives[i] = strings.Join(words, `\s+`)
	}
	return regexp.MustCompile("(?i)" + strings.Join(alternatives, "|"))
}
