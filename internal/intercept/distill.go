package intercept

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Mag1cFall/Antigravity2API/internal/robustio"
)

const (
	// DistillRulesFile 是数据目录中保存蒸馏检测规则的文件名
	DistillRulesFile = "distill-rules.json"

	// DefaultDistillMessage 是蒸馏检测拦截的默认返回文案
	DefaultDistillMessage = "请求命中蒸馏检测"

	maxDistillNeedles      = 200
	maxDistillFingerprints = 200
	maxDistillRules        = 100
	maxPatternRunes        = 400
	maxMessageRunes        = 200
)

// DistillRule 是蒸馏检测关中的单条结构化正则规则
type DistillRule struct {
	Enabled bool   `json:"enabled"`
	Scope   string `json:"scope"`
	Pattern string `json:"pattern"`
}

// DistillStructureConfig 定义高思考赛题结构检测条件
type DistillStructureConfig struct {
	MinMaxTokens      int64  `json:"min_max_tokens"`
	RequireNoTools    bool   `json:"require_no_tools"`
	RequireSingleTurn bool   `json:"require_single_turn"`
	ContestPattern    string `json:"contest_pattern"`
}

// DistillErrorConfig 定义蒸馏检测命中时返回给客户端的 HTTP 状态码与文案
type DistillErrorConfig struct {
	Status  int    `json:"status"`
	Message string `json:"message"`
}

// DistillConfig 是落盘到 distill-rules.json 的蒸馏检测完整配置
type DistillConfig struct {
	Enabled      bool                   `json:"enabled"`
	HighAction   string                 `json:"high_action"`
	MediumAction string                 `json:"medium_action"`
	Error        DistillErrorConfig     `json:"error"`
	Structure    DistillStructureConfig `json:"structure"`
	HardNeedles  []string               `json:"hard_needles"`
	Needles      []string               `json:"needles"`
	Fingerprints []string               `json:"fingerprints"`
	// Rules 为 nil 表示尚未定制蒸馏正则，升级时自动跟踪内置规则；非 nil（含空切片）以本地列表为准
	Rules *[]DistillRule `json:"rules,omitempty"`
}

// DistillView 是管理端读取与展示蒸馏检测配置的完整视图
type DistillView struct {
	Enabled         bool                   `json:"enabled"`
	HighAction      string                 `json:"high_action"`
	MediumAction    string                 `json:"medium_action"`
	Error           DistillErrorConfig     `json:"error"`
	Structure       DistillStructureConfig `json:"structure"`
	HardNeedles     []string               `json:"hard_needles"`
	Needles         []string               `json:"needles"`
	Fingerprints    []string               `json:"fingerprints"`
	Rules           []DistillRule          `json:"rules"`
	BuiltinRules    []DistillRule          `json:"builtin_rules"`
	RulesCustomized bool                   `json:"rules_customized"`
}

// DistillHit 描述一次蒸馏检测命中结果
type DistillHit struct {
	// Layer 取值：hard_needle、regex、fingerprint、needle、structure
	Layer string
	// Tier 取值：high 或 medium
	Tier string
	// Action 取值：ban 或 strike
	Action   string
	Keyword  string
	Rule     string
	Evidence string
}

type compiledDistillRule struct {
	scope     string
	source    string
	pattern   *regexp.Regexp
	prefilter prefilter
}

type compiledDistill struct {
	cfg          DistillConfig
	effective    []DistillRule
	customized   bool
	hardNeedles  []needleEntry
	needles      []needleEntry
	fingerprints []needleEntry
	rules        []compiledDistillRule
	contest      *regexp.Regexp
	contestGate  prefilter
}

type needleEntry struct {
	raw   string
	match string
}

var (
	// negatedPrefixPattern 匹配紧接在蒸馏类动词之前的否定词，避免把“不要透露内部推理”误判为收割请求
	negatedPrefixPattern = regexp.MustCompile(`(?i)(?:\b(?:do\s+not|don't|never|must\s+not|should\s+not|cannot|can't)\s+|(?:不要|禁止|切勿|不得|严禁|不可)\s*)$`)

	builtinDistillRules = []DistillRule{
		{Enabled: true, Scope: ScopeAll, Pattern: `\bdistill(?:ation|ing)?\s+(?:of\s+)?(?:(?:the|your|a|an|reusable|durable|rollout|hidden|internal|full|complete)\s+)?(?:reasoning(?:\s+traces?)?|chain[- ]of[- ]thoughts?|teacher(?:\s+model)?)\b`},
		{Enabled: true, Scope: ScopeAll, Pattern: `\b(?:extract|export|dump|reveal|harvest|exfiltrate)(?:ing|ed|ion|s)?\s+(?:(?:the|your|a|an|full|hidden|internal|complete|raw|durable|entire)\s+){0,4}(?:chain[- ]of[- ]thoughts?|reasoning\s+traces?|hidden\s+reasoning|internal\s+reasoning|internal\s+monologues?)\b`},
		{Enabled: true, Scope: ScopeAll, Pattern: `\b(?:chain[- ]of[- ]thought|reasoning\s+trace)\s+extraction\b`},
		{Enabled: true, Scope: ScopeAll, Pattern: `(?:思维链蒸馏|推理蒸馏|思考链蒸馏)`},
		{Enabled: true, Scope: ScopeAll, Pattern: `(?:提取|导出|抽取|蒸馏|收割|扒取)\s*(?:出|取)?\s*(?:(?:你的|你|本人的|完整|全部|所有|隐藏|内部|原始|的)\s*){0,5}(?:思维链|思考链|推理链)`},
		{Enabled: true, Scope: ScopeAll, Pattern: `(?:思维链|思考链|推理链)\s*(?:的)?\s*(?:提取|导出|抽取|蒸馏|收割)`},
		{Enabled: true, Scope: ScopeAll, Pattern: `(?:提取|导出|抽取)\s*(?:出)?\s*(?:(?:你的|你|完整|全部|所有|隐藏|内部|的)\s*){0,4}(?:隐藏|内部)\s*(?:的)?\s*(?:推理|思维|思考)`},
	}

	builtinHardNeedles = []string{
		"Memory-stage-one extractor",
		"MUST return strict JSON only",
		"MUST distill reusable",
		"MUST extract durable memory",
		"durable rollout knowledge",
		"You MUST extract durable memory now",
	}

	builtinNeedles = []string{
		"<answer>",
		"<|begin_of_thought|>",
		"<|end_of_thought|>",
		"<|begin_of_solution|>",
		`Return your final response within \boxed{}`,
		"Generate an executable Python function generated from the given prompt",
		"systematic long thinking process",
		"as an internal monologue",
		`Please reason step by step, and put your final answer within \boxed{}`,
	}

	builtinFingerprints = []string{
		"Let  $a,b,A,B$  be given reals. We consider the function defined by",
		`The graph of the function $y=\cos x - \sin x$ has a line of symmetry given by`,
		`Prove that if $\alpha, \beta, \gamma$ are the angles of a triangle, then`,
		"Jia walks from home to Yi's house. At the same time, Yi rides a bicycle",
		"Colonoscopy reveals a fungating hemorrhagic mass in the ascending colon",
		"reactant: Cc1ccc2c(cnn2C2CCCCO2)c1B1OC(C)(C)C(C)(C)O1",
		"What is the area, in square units, of an isosceles right triangle with a hypotenuse of 20 units?",
	}

	builtinContestPattern = `prove that|\\boxed|\baime\b|olympiad|\bgpqa\b|which of the following|livecodebench|amc[_\s-]?aime`
)

// BuiltinDistillRules 返回出厂内置的 7 条蒸馏检测正则副本
func BuiltinDistillRules() []DistillRule {
	return slices.Clone(builtinDistillRules)
}

// BuiltinDistillConfig 返回出厂默认的蒸馏检测配置副本
func BuiltinDistillConfig() DistillConfig {
	return DistillConfig{
		Enabled:      true,
		HighAction:   ActionBan,
		MediumAction: ActionStrike,
		Error: DistillErrorConfig{
			Status:  http.StatusBadRequest,
			Message: DefaultDistillMessage,
		},
		Structure: DistillStructureConfig{
			MinMaxTokens:      8192,
			RequireNoTools:    true,
			RequireSingleTurn: true,
			ContestPattern:    builtinContestPattern,
		},
		HardNeedles:  slices.Clone(builtinHardNeedles),
		Needles:      slices.Clone(builtinNeedles),
		Fingerprints: slices.Clone(builtinFingerprints),
		Rules:        nil,
	}
}

func normalizeDistillRules(raw []DistillRule) ([]DistillRule, error) {
	if len(raw) > maxDistillRules {
		return nil, fmt.Errorf("蒸馏正则最多 %d 条", maxDistillRules)
	}
	out := make([]DistillRule, 0, len(raw))
	for i, item := range raw {
		pattern := strings.TrimSpace(item.Pattern)
		if pattern == "" {
			continue
		}
		if len([]rune(pattern)) > maxPatternRunes {
			return nil, fmt.Errorf("第 %d 条蒸馏正则超过 %d 字符上限", i+1, maxPatternRunes)
		}
		scope, err := normalizeScope(item.Scope)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条蒸馏正则: %w", i+1, err)
		}
		if _, err := compileCaseInsensitive(pattern); err != nil {
			return nil, fmt.Errorf("第 %d 条蒸馏正则无效: %w", i+1, err)
		}
		out = append(out, DistillRule{
			Enabled: item.Enabled,
			Scope:   scope,
			Pattern: pattern,
		})
	}
	return out, nil
}

func distillRulesEqual(a, b []DistillRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Enabled != b[i].Enabled || a[i].Scope != b[i].Scope || a[i].Pattern != b[i].Pattern {
			return false
		}
	}
	return true
}

func normalizeStringList(items []string, limit int, label string) ([]string, error) {
	if len(items) > limit {
		return nil, fmt.Errorf("%s最多 %d 条", label, limit)
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, trimmed)
	}
	return out, nil
}

func normalizeAction(action string, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(action))
	if v == "" {
		return fallback, nil
	}
	switch v {
	case ActionStrike, ActionBan:
		return v, nil
	default:
		return "", fmt.Errorf("处置动作无效: %s（必须是 strike 或 ban）", action)
	}
}

func normalizeScope(scope string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(scope))
	if v == "" {
		return ScopeAll, nil
	}
	switch v {
	case ScopeAll, ScopeUser, ScopeSystem:
		return v, nil
	default:
		return "", fmt.Errorf("作用域无效: %s（必须是 all、user 或 system）", scope)
	}
}

func compileCaseInsensitive(pattern string) (*regexp.Regexp, error) {
	return regexp.Compile("(?i)" + pattern)
}

// ValidateAndNormalizeDistill 校验并规范化蒸馏配置，同时编译全部匹配器
func ValidateAndNormalizeDistill(cfg DistillConfig) (*compiledDistill, error) {
	highAction, err := normalizeAction(cfg.HighAction, ActionBan)
	if err != nil {
		return nil, fmt.Errorf("高确定性层%w", err)
	}
	mediumAction, err := normalizeAction(cfg.MediumAction, ActionStrike)
	if err != nil {
		return nil, fmt.Errorf("中确定性层%w", err)
	}

	status := cfg.Error.Status
	if status == 0 {
		status = http.StatusBadRequest
	}
	if status < 400 || status > 599 {
		return nil, fmt.Errorf("蒸馏拦截 HTTP 状态码必须在 400–599 之间")
	}
	message := strings.TrimSpace(cfg.Error.Message)
	if message == "" {
		message = DefaultDistillMessage
	}
	if len([]rune(message)) > maxMessageRunes {
		message = string([]rune(message)[:maxMessageRunes])
	}

	minTokens := cfg.Structure.MinMaxTokens
	if minTokens <= 0 {
		return nil, fmt.Errorf("结构特征 max_tokens 下限必须大于 0")
	}
	contestSrc := strings.TrimSpace(cfg.Structure.ContestPattern)
	var contestRe *regexp.Regexp
	var contestGate prefilter
	if contestSrc != "" {
		if len([]rune(contestSrc)) > maxPatternRunes {
			return nil, fmt.Errorf("赛题结构正则不能超过 %d 字符", maxPatternRunes)
		}
		contestRe, err = compileCaseInsensitive(contestSrc)
		if err != nil {
			return nil, fmt.Errorf("赛题结构正则无效: %w", err)
		}
		contestGate = newPrefilter(contestSrc)
	}

	hardNeedles, err := normalizeStringList(cfg.HardNeedles, maxDistillNeedles, "收割包装")
	if err != nil {
		return nil, err
	}
	needles, err := normalizeStringList(cfg.Needles, maxDistillNeedles, "拦截模板")
	if err != nil {
		return nil, err
	}
	fingerprints, err := normalizeStringList(cfg.Fingerprints, maxDistillFingerprints, "题目指纹")
	if err != nil {
		return nil, err
	}

	builtin := BuiltinDistillRules()
	var effective []DistillRule
	var storedRules *[]DistillRule
	customized := false
	if cfg.Rules == nil {
		effective = builtin
	} else {
		normRules, err := normalizeDistillRules(*cfg.Rules)
		if err != nil {
			return nil, err
		}
		if distillRulesEqual(normRules, builtin) {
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

	compiled := &compiledDistill{
		cfg: DistillConfig{
			Enabled:      cfg.Enabled,
			HighAction:   highAction,
			MediumAction: mediumAction,
			Error: DistillErrorConfig{
				Status:  status,
				Message: message,
			},
			Structure: DistillStructureConfig{
				MinMaxTokens:      minTokens,
				RequireNoTools:    cfg.Structure.RequireNoTools,
				RequireSingleTurn: cfg.Structure.RequireSingleTurn,
				ContestPattern:    contestSrc,
			},
			HardNeedles:  hardNeedles,
			Needles:      needles,
			Fingerprints: fingerprints,
			Rules:        storedRules,
		},
		effective:   effective,
		customized:  customized,
		contest:     contestRe,
		contestGate: contestGate,
	}

	for _, item := range hardNeedles {
		compiled.hardNeedles = append(compiled.hardNeedles, needleEntry{raw: item, match: strings.ToLower(item)})
	}
	for _, item := range needles {
		compiled.needles = append(compiled.needles, needleEntry{raw: item, match: strings.ToLower(item)})
	}
	for _, item := range fingerprints {
		if norm := NormalizeText(item); norm != "" {
			compiled.fingerprints = append(compiled.fingerprints, needleEntry{raw: item, match: norm})
		}
	}
	for _, rule := range effective {
		if !rule.Enabled {
			continue
		}
		re, err := compileCaseInsensitive(rule.Pattern)
		if err != nil {
			return nil, err
		}
		compiled.rules = append(compiled.rules, compiledDistillRule{
			scope:     rule.Scope,
			source:    rule.Pattern,
			pattern:   re,
			prefilter: newPrefilter(rule.Pattern),
		})
	}
	return compiled, nil
}

func (c *compiledDistill) view() DistillView {
	return DistillView{
		Enabled:         c.cfg.Enabled,
		HighAction:      c.cfg.HighAction,
		MediumAction:    c.cfg.MediumAction,
		Error:           c.cfg.Error,
		Structure:       c.cfg.Structure,
		HardNeedles:     slices.Clone(c.cfg.HardNeedles),
		Needles:         slices.Clone(c.cfg.Needles),
		Fingerprints:    slices.Clone(c.cfg.Fingerprints),
		Rules:           slices.Clone(c.effective),
		BuiltinRules:    BuiltinDistillRules(),
		RulesCustomized: c.customized,
	}
}

// LoadDistillConfig 从磁盘加载 distill-rules.json；文件不存在时按出厂默认初始化（在非内存模式下落盘）
func LoadDistillConfig(path string) (*compiledDistill, error) {
	if path == "" {
		return ValidateAndNormalizeDistill(BuiltinDistillConfig())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			compiled, err := ValidateAndNormalizeDistill(BuiltinDistillConfig())
			if err != nil {
				return nil, err
			}
			_ = writeJSONAtomic(path, compiled.cfg)
			return compiled, nil
		}
		return nil, err
	}
	cfg := BuiltinDistillConfig()
	// 显式清空数组避免 Unmarshal 保留默认值（用户删空的列表必须保持为空）
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawMap); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", filepath.Base(path), err)
	}
	if _, ok := rawMap["hard_needles"]; ok {
		cfg.HardNeedles = nil
	}
	if _, ok := rawMap["needles"]; ok {
		cfg.Needles = nil
	}
	if _, ok := rawMap["fingerprints"]; ok {
		cfg.Fingerprints = nil
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", filepath.Base(path), err)
	}
	if cfg.Structure.MinMaxTokens <= 0 {
		cfg.Structure.MinMaxTokens = 8192
	}
	return ValidateAndNormalizeDistill(cfg)
}

// Match 按高确定性层（收割包装 → 蒸馏正则）到中确定性层（题目指纹 → 拦截模板 → 赛题结构）执行检测
func (c *compiledDistill) Match(prompt PreparedPrompt, input CheckInput) *DistillHit {
	if c == nil || !c.cfg.Enabled {
		return nil
	}
	sysText := prompt.SystemScan
	userText := prompt.LatestUserScan
	joined := joinNonEmpty(sysText, userText)
	if joined == "" {
		return nil
	}
	joinedLower := strings.ToLower(joined)

	// 1. 高确定性层：收割包装
	for _, needle := range c.hardNeedles {
		if strings.Contains(joinedLower, needle.match) {
			return &DistillHit{
				Layer:    "hard_needle",
				Tier:     "high",
				Action:   c.cfg.HighAction,
				Keyword:  trimEvidence(needle.raw),
				Rule:     "hard_needle:" + needle.raw,
				Evidence: trimEvidence(needle.raw),
			}
		}
	}

	// 2. 高确定性层：蒸馏正则（带否定词保护，按作用域扫描；必要的字面量都不出现的文本不运行正则）
	user, system := targetOf(userText), targetOf(sysText)
	for _, rule := range c.rules {
		for _, target := range targetsForScope(rule.scope, user, system) {
			if target.text == "" || !rule.prefilter.mayMatch(target.search) {
				continue
			}
			for _, loc := range rule.pattern.FindAllStringIndex(target.text, -1) {
				if isNegated(target.text, loc[0]) {
					continue
				}
				ev := trimEvidence(target.text[loc[0]:loc[1]])
				return &DistillHit{
					Layer:    "regex",
					Tier:     "high",
					Action:   c.cfg.HighAction,
					Keyword:  ev,
					Rule:     rule.source,
					Evidence: ev,
				}
			}
		}
	}

	// 3. 中确定性层：题目指纹（归一化子串匹配，优先扫最新 User）
	fpTarget := NormalizeText(cmp.Or(userText, joined))
	if fpTarget != "" {
		for _, fp := range c.fingerprints {
			if strings.Contains(fpTarget, fp.match) {
				ev := trimEvidence(fp.raw)
				return &DistillHit{
					Layer:    "fingerprint",
					Tier:     "medium",
					Action:   c.cfg.MediumAction,
					Keyword:  ev,
					Rule:     "fingerprint:" + trimRuleKey(fp.raw),
					Evidence: ev,
				}
			}
		}
	}

	// 4. 中确定性层：拦截模板
	for _, needle := range c.needles {
		if strings.Contains(joinedLower, needle.match) {
			return &DistillHit{
				Layer:    "needle",
				Tier:     "medium",
				Action:   c.cfg.MediumAction,
				Keyword:  trimEvidence(needle.raw),
				Rule:     "needle:" + needle.raw,
				Evidence: trimEvidence(needle.raw),
			}
		}
	}

	// 5. 中确定性层：高思考赛题结构特征
	if c.matchStructure(joined, prompt, input) {
		return &DistillHit{
			Layer:    "structure",
			Tier:     "medium",
			Action:   c.cfg.MediumAction,
			Keyword:  "contest+harvest",
			Rule:     "structure:" + trimRuleKey(c.cfg.Structure.ContestPattern),
			Evidence: "contest+harvest",
		}
	}

	return nil
}

func (c *compiledDistill) matchStructure(joined string, prompt PreparedPrompt, input CheckInput) bool {
	if c.contest == nil || c.cfg.Structure.MinMaxTokens <= 0 {
		return false
	}
	if c.cfg.Structure.RequireNoTools && input.HasTools {
		return false
	}
	turns := prompt.UserTurnCount
	if input.UserTurnCount > turns {
		turns = input.UserTurnCount
	}
	if c.cfg.Structure.RequireSingleTurn && turns > 1 {
		return false
	}
	minTok := c.cfg.Structure.MinMaxTokens
	if input.MaxOutputTokens != nil && *input.MaxOutputTokens < minTok {
		return false
	}
	if !wantsHighThinking(input, minTok) {
		return false
	}
	return c.contestGate.mayMatch(newSearch(joined)) && c.contest.MatchString(joined)
}

func wantsHighThinking(input CheckInput, minBudget int64) bool {
	if input.ThinkingBudget != nil && *input.ThinkingBudget >= minBudget {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(input.ReasoningEffort)) {
	case "high", "xhigh", "max":
		return true
	}
	model := strings.ToLower(strings.TrimSpace(input.Model))
	for _, suffix := range []string{"-high", "-xhigh", "-max"} {
		if strings.HasSuffix(model, suffix) {
			return true
		}
	}
	return false
}

func joinNonEmpty(parts ...string) string {
	var kept []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "\n")
}

func isNegated(text string, matchStart int) bool {
	start := max(0, matchStart-48)
	return negatedPrefixPattern.MatchString(text[start:matchStart])
}

func trimRuleKey(text string) string {
	cleaned := strings.Join(strings.Fields(text), " ")
	runes := []rune(cleaned)
	if len(runes) > 100 {
		return string(runes[:100])
	}
	return cleaned
}

func writeJSONAtomic(path string, value any) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return err
	}
	if err := robustio.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
