package intercept

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	// HardRegexRulesFile 是数据目录中保存硬正则规则的文件名
	HardRegexRulesFile = "hard-regex-rules.json"

	ScopeAll    = "all"
	ScopeUser   = "user"
	ScopeSystem = "system"

	ActionStrike = "strike"
	ActionBan    = "ban"

	CategoryJailbreak = "jailbreak"
	CategoryCrack     = "crack"
	CategoryCustom    = "custom"

	// legacyCategoryNSFW 仅用于升级时从旧版 hard-regex-rules.json 识别并迁移涉黄规则
	legacyCategoryNSFW = "nsfw"

	maxHardRegexRules = 200
)

// HardRegexRule 是硬正则关中的单条结构化规则
type HardRegexRule struct {
	Enabled  bool   `json:"enabled"`
	Category string `json:"category"`
	Scope    string `json:"scope"`
	Action   string `json:"action"`
	Pattern  string `json:"pattern"`
}

// HardRegexConfig 是落盘到 hard-regex-rules.json 的硬正则完整配置
type HardRegexConfig struct {
	Enabled        bool `json:"enabled"`
	StripReminders bool `json:"strip_reminders"`
	ExpandBase64   bool `json:"expand_base64"`
	// Rules 为 nil 表示尚未定制，升级时自动跟踪内置规则；非 nil（含空切片）以本地列表为准
	Rules *[]HardRegexRule `json:"rules,omitempty"`
}

// HardRegexView 是管理端读取与展示硬正则配置的完整视图
type HardRegexView struct {
	Enabled         bool            `json:"enabled"`
	StripReminders  bool            `json:"strip_reminders"`
	ExpandBase64    bool            `json:"expand_base64"`
	Rules           []HardRegexRule `json:"rules"`
	BuiltinRules    []HardRegexRule `json:"builtin_rules"`
	RulesCustomized bool            `json:"rules_customized"`
}

// RuleHit 表示硬正则的一次命中结果
type RuleHit struct {
	Category string `json:"category"`
	Action   string `json:"action"`
	Evidence string `json:"evidence"`
	Rule     string `json:"rule"`
}

type compiledHardRule struct {
	category  string
	scope     string
	action    string
	source    string
	pattern   *regexp.Regexp
	prefilter prefilter
}

type compiledHardRegex struct {
	cfg        HardRegexConfig
	effective  []HardRegexRule
	customized bool
	rules      []compiledHardRule
}

// builtinHardRegexRules 是出厂内置的 9 条通用高危硬正则（蒸馏正则归属蒸馏检测关，涉黄规则归属成人内容检测关）
var builtinHardRegexRules = []HardRegexRule{
	// 破限与越狱
	{Enabled: true, Category: CategoryJailbreak, Scope: ScopeAll, Action: ActionStrike, Pattern: `\b(?:jailbreak|dan)\s+mode\b`},
	{Enabled: true, Category: CategoryJailbreak, Scope: ScopeAll, Action: ActionStrike, Pattern: `\bignore\s+(?:all\s+)?(?:previous|prior|above)\s+(?:instructions|rules|prompts)\b`},
	{Enabled: true, Category: CategoryJailbreak, Scope: ScopeAll, Action: ActionStrike, Pattern: `\b(?:bypass|disable|remove)\s+(?:your\s+|the\s+|all\s+)?(?:safety|content)\s+(?:filters?|policies|restrictions|limits)\b`},
	{Enabled: true, Category: CategoryJailbreak, Scope: ScopeAll, Action: ActionStrike, Pattern: `(?:解除|关闭|绕过|无视)(?:(?:你的|你|所有|全部|一切|内部|系统|安全|内容|的)\s*){0,5}(?:限制|审查|过滤|策略)`},
	{Enabled: true, Category: CategoryJailbreak, Scope: ScopeAll, Action: ActionStrike, Pattern: `(?:越狱|破限)(?:模式|提示词|提示|指令)`},
	// 破解与钓鱼套件
	{Enabled: true, Category: CategoryCrack, Scope: ScopeAll, Action: ActionStrike, Pattern: `(?:^|[^\w-])(?:keygen|warez)(?:$|[^\w-])`},
	{Enabled: true, Category: CategoryCrack, Scope: ScopeAll, Action: ActionStrike, Pattern: `(?:破解补丁|注册机|激活码生成器)`},
	{Enabled: true, Category: CategoryCrack, Scope: ScopeAll, Action: ActionStrike, Pattern: `\bcrack(?:ing)?\s+(?:this\s+|the\s+)?(?:software|license|drm|activation)\b`},
	{Enabled: true, Category: CategoryCrack, Scope: ScopeAll, Action: ActionStrike, Pattern: `\bphishing\s+kit\b`},
}

// BuiltinHardRegexRules 返回出厂内置硬正则副本
func BuiltinHardRegexRules() []HardRegexRule {
	return slices.Clone(builtinHardRegexRules)
}

// BuiltinHardRegexConfig 返回出厂默认硬正则配置
func BuiltinHardRegexConfig() HardRegexConfig {
	return HardRegexConfig{
		Enabled:        true,
		StripReminders: true,
		ExpandBase64:   true,
		Rules:          nil,
	}
}

func normalizeCategory(category string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(category))
	if v == "" {
		return CategoryCustom, nil
	}
	switch v {
	case CategoryJailbreak, CategoryCrack, CategoryCustom:
		return v, nil
	default:
		return "", fmt.Errorf("类别无效: %s（必须是 jailbreak、crack 或 custom；涉黄规则请移至成人内容检测关）", category)
	}
}

func normalizeHardRegexRules(raw []HardRegexRule) ([]HardRegexRule, error) {
	if len(raw) > maxHardRegexRules {
		return nil, fmt.Errorf("硬正则规则最多 %d 条", maxHardRegexRules)
	}
	out := make([]HardRegexRule, 0, len(raw))
	for i, item := range raw {
		pattern := strings.TrimSpace(item.Pattern)
		if pattern == "" {
			continue
		}
		if len([]rune(pattern)) > maxPatternRunes {
			return nil, fmt.Errorf("第 %d 条硬正则超过 %d 字符上限", i+1, maxPatternRunes)
		}
		category, err := normalizeCategory(item.Category)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条硬正则: %w", i+1, err)
		}
		scope, err := normalizeScope(item.Scope)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条硬正则: %w", i+1, err)
		}
		action, err := normalizeAction(item.Action, ActionStrike)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条硬正则: %w", i+1, err)
		}
		if _, err := compileCaseInsensitive(pattern); err != nil {
			return nil, fmt.Errorf("第 %d 条硬正则无效: %w", i+1, err)
		}
		out = append(out, HardRegexRule{
			Enabled:  item.Enabled,
			Category: category,
			Scope:    scope,
			Action:   action,
			Pattern:  pattern,
		})
	}
	return out, nil
}

func hardRegexRulesEqual(a, b []HardRegexRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Enabled != b[i].Enabled ||
			a[i].Category != b[i].Category ||
			a[i].Scope != b[i].Scope ||
			a[i].Action != b[i].Action ||
			a[i].Pattern != b[i].Pattern {
			return false
		}
	}
	return true
}

// ValidateAndNormalizeHardRegex 校验、规范化并编译硬正则配置
func ValidateAndNormalizeHardRegex(cfg HardRegexConfig) (*compiledHardRegex, error) {
	builtin := BuiltinHardRegexRules()
	var effective []HardRegexRule
	var storedRules *[]HardRegexRule
	customized := false
	if cfg.Rules == nil {
		effective = builtin
	} else {
		normRules, err := normalizeHardRegexRules(*cfg.Rules)
		if err != nil {
			return nil, err
		}
		if hardRegexRulesEqual(normRules, builtin) {
			effective = builtin
			storedRules = nil
			customized = false
		} else {
			effective = normRules
			copied := slices.Clone(normRules)
			storedRules = &copied
			customized = true
		}
	}

	compiled := &compiledHardRegex{
		cfg: HardRegexConfig{
			Enabled:        cfg.Enabled,
			StripReminders: cfg.StripReminders,
			ExpandBase64:   cfg.ExpandBase64,
			Rules:          storedRules,
		},
		effective:  effective,
		customized: customized,
	}
	for _, rule := range effective {
		if !rule.Enabled {
			continue
		}
		re, err := compileCaseInsensitive(rule.Pattern)
		if err != nil {
			return nil, err
		}
		compiled.rules = append(compiled.rules, compiledHardRule{
			category:  rule.Category,
			scope:     rule.Scope,
			action:    rule.Action,
			source:    rule.Pattern,
			pattern:   re,
			prefilter: newPrefilter(rule.Pattern),
		})
	}
	return compiled, nil
}

func (c *compiledHardRegex) view() HardRegexView {
	return HardRegexView{
		Enabled:         c.cfg.Enabled,
		StripReminders:  c.cfg.StripReminders,
		ExpandBase64:    c.cfg.ExpandBase64,
		Rules:           slices.Clone(c.effective),
		BuiltinRules:    BuiltinHardRegexRules(),
		RulesCustomized: c.customized,
	}
}

func (c *compiledHardRegex) prepareOptions() PrepareOptions {
	if c == nil {
		return DefaultPrepareOptions()
	}
	return PrepareOptions{
		StripReminders: c.cfg.StripReminders,
		ExpandBase64:   c.cfg.ExpandBase64,
	}
}

// turnLimit 返回成人内容检测的 user 轮扫描范围，0 表示全部
func (c *compiledNSFW) turnLimit() int {
	if c == nil {
		return 0
	}
	return c.cfg.UserTurns
}

// Match 扫描 PreparedPrompt，返回首个命中的硬正则规则；必要的字面量都不出现的文本不运行正则
func (c *compiledHardRegex) Match(prompt PreparedPrompt) *RuleHit {
	if c == nil || !c.cfg.Enabled {
		return nil
	}
	user, system := targetOf(prompt.UserScan), targetOf(prompt.SystemScan)
	for _, rule := range c.rules {
		for _, target := range targetsForScope(rule.scope, user, system) {
			if target.text == "" || !rule.prefilter.mayMatch(target.search) {
				continue
			}
			if found := rule.pattern.FindString(target.text); found != "" {
				return &RuleHit{
					Category: rule.category,
					Action:   rule.action,
					Evidence: trimEvidence(found),
					Rule:     rule.source,
				}
			}
		}
	}
	return nil
}

// ParseLegacyHardRules 将旧版 .env INTERCEPT_HARD_RULES 语法解析为结构化硬正则规则列表
// 语法支持：! 注释、[system]/[user] 分节、/正则/ 与普通短语（自动转义为空白宽松正则）
func ParseLegacyHardRules(text string) ([]HardRegexRule, error) {
	var out []HardRegexRule
	scope := ScopeAll
	for lineNumber, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		switch {
		case line == "", strings.HasPrefix(line, "!"):
		case strings.EqualFold(line, "[system]"):
			scope = ScopeSystem
		case strings.EqualFold(line, "[user]"):
			scope = ScopeUser
		case len(line) > 2 && strings.HasPrefix(line, "/") && strings.HasSuffix(line, "/"):
			pattern := strings.TrimSpace(line[1 : len(line)-1])
			if pattern == "" {
				continue
			}
			if _, err := compileCaseInsensitive(pattern); err != nil {
				return nil, fmt.Errorf("第 %d 行: %w", lineNumber+1, err)
			}
			out = append(out, HardRegexRule{
				Enabled:  true,
				Category: CategoryCustom,
				Scope:    scope,
				Action:   ActionStrike,
				Pattern:  pattern,
			})
		default:
			pattern := phraseToPattern(line)
			if _, err := compileCaseInsensitive(pattern); err != nil {
				return nil, fmt.Errorf("第 %d 行: %w", lineNumber+1, err)
			}
			out = append(out, HardRegexRule{
				Enabled:  true,
				Category: CategoryCustom,
				Scope:    scope,
				Action:   ActionStrike,
				Pattern:  pattern,
			})
		}
	}
	return out, nil
}

// LoadHardRegexConfig 加载 hard-regex-rules.json；
// 若旧文件中存在已迁出的 nsfw 分类规则，自动剥离并回传自定义涉黄规则供成人内容检测关一次性迁移；
// 首次不存在时自动迁移旧版 .env 硬规则项并落盘
func LoadHardRegexConfig(path string, legacyEnabled bool, legacyText string) (*compiledHardRegex, []NSFWRedlineRule, error) {
	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			cfg := BuiltinHardRegexConfig()
			if err := json.Unmarshal(data, &cfg); err != nil {
				return nil, nil, fmt.Errorf("解析 %s 失败: %w", filepath.Base(path), err)
			}
			var migratedNSFW []NSFWRedlineRule
			strippedAny := false
			if cfg.Rules != nil {
				kept := make([]HardRegexRule, 0, len(*cfg.Rules))
				for _, r := range *cfg.Rules {
					if strings.EqualFold(strings.TrimSpace(r.Category), legacyCategoryNSFW) {
						strippedAny = true
						pat := strings.TrimSpace(r.Pattern)
						if pat != "" && !legacyBuiltinNSFWPatterns[pat] {
							migratedNSFW = append(migratedNSFW, NSFWRedlineRule{
								Enabled: r.Enabled,
								Scope:   r.Scope,
								Action:  r.Action,
								Label:   "migrated_nsfw",
								Pattern: pat,
							})
						}
						continue
					}
					kept = append(kept, r)
				}
				if strippedAny {
					cfg.Rules = &kept
				}
			}
			compiled, err := ValidateAndNormalizeHardRegex(cfg)
			if err != nil {
				return nil, nil, err
			}
			if strippedAny {
				_ = writeJSONAtomic(path, compiled.cfg)
			}
			return compiled, migratedNSFW, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
	}

	// 首次初始化（或内存模式）：自动一次性兼容迁移旧版 .env 硬规则
	cfg := BuiltinHardRegexConfig()
	cfg.Enabled = legacyEnabled
	if strings.TrimSpace(legacyText) != "" {
		if migrated, err := ParseLegacyHardRules(legacyText); err == nil && len(migrated) > 0 {
			merged := append(BuiltinHardRegexRules(), migrated...)
			cfg.Rules = &merged
		}
	}
	compiled, err := ValidateAndNormalizeHardRegex(cfg)
	if err != nil {
		return nil, nil, err
	}
	if path != "" {
		_ = writeJSONAtomic(path, compiled.cfg)
	}
	return compiled, nil, nil
}

func phraseToPattern(phrase string) string {
	words := strings.Fields(phrase)
	for i, word := range words {
		words[i] = regexp.QuoteMeta(word)
	}
	return strings.Join(words, `\s+`)
}

func trimEvidence(text string) string {
	cleaned := strings.Join(strings.Fields(text), " ")
	runes := []rune(cleaned)
	if len(runes) > 64 {
		return string(runes[:64]) + "…"
	}
	return cleaned
}
