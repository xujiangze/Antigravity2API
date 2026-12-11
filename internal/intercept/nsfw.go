package intercept

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// NSFWRulesFile 是数据目录中保存成人内容检测规则的文件名
	NSFWRulesFile = "nsfw-rules.json"

	// DefaultNSFWMessage 是成人内容检测正式拦截的对外脱敏文案（绝不泄露命中词条或分值）
	DefaultNSFWMessage = "请求命中成人内容风控限制"

	nsfwShortSimilarityMinRunes  = 32
	nsfwShortSimilarityMaxRunes  = 1024
	nsfwTemplateContainMinRunes  = 64
	defaultNSFWMediumThreshold   = 4
	defaultNSFWHighThreshold     = 8
	defaultNSFWSimilarity        = 85
	defaultNSFWToolsBoostPercent = 50
	// defaultNSFWUserTurns 是出厂默认的扫描范围：system 加最早、最近各 2 轮 user 消息
	defaultNSFWUserTurns     = 2
	maxNSFWRedlines          = 200
	maxNSFWKeywords          = 500
	maxNSFWTemplates         = 200
	maxNSFWExclusions        = 500
	maxNSFWAllowlist         = 200
	maxNSFWTemplateRunes     = 8000
	maxNSFWKeywordWeight     = 10
	maxNSFWToolsBoostPercent = 200
	// maxNSFWUserTurns 是成人内容检测可配置的最早、最近 user 轮数的上限
	maxNSFWUserTurns = 50
	// minLeetToken 与 maxLeetToken 是 nsfwLeetTokenRe 匹配的字符数范围
	minLeetToken = 3
	maxLeetToken = 24
)

// ShadowVerdict 表示风控关卡在观察模式下命中但放行时的审计记录
type ShadowVerdict struct {
	Gate    string
	Keyword string
	Rule    string
	Layer   string
	Tier    string
	Action  string
	Score   int
}

// NSFWRedlineRule 是成人内容检测关的多特征复合红线正则（严禁单词直判）
type NSFWRedlineRule struct {
	Enabled bool   `json:"enabled"`
	Scope   string `json:"scope"`
	Action  string `json:"action"`
	Label   string `json:"label,omitempty"`
	Pattern string `json:"pattern"`
}

// NSFWKeyword 是成人内容检测关的加权词条（按去重后的不同词条累积打分）
type NSFWKeyword struct {
	Enabled   bool   `json:"enabled"`
	Term      string `json:"term"`
	Weight    int    `json:"weight"`
	Scope     string `json:"scope"`
	WordBound bool   `json:"word_bound,omitempty"`
}

// NSFWTemplate 是静态成人破限/角色卡样本库条目（用于短长双段相似度匹配）
type NSFWTemplate struct {
	Enabled bool   `json:"enabled"`
	Action  string `json:"action"`
	Label   string `json:"label,omitempty"`
	Content string `json:"content"`
}

// NSFWConfig 是落盘到 nsfw-rules.json 的成人内容检测完整配置
type NSFWConfig struct {
	Enabled           bool   `json:"enabled"`
	Shadow            bool   `json:"shadow"`
	MediumThreshold   int    `json:"medium_threshold"`
	HighThreshold     int    `json:"high_threshold"`
	MediumAction      string `json:"medium_action"`
	HighAction        string `json:"high_action"`
	SimilarityEnabled bool   `json:"similarity_enabled"`
	Similarity        int    `json:"similarity"`
	AntiObfuscation   bool   `json:"anti_obfuscation"`
	ScanPrefill       bool   `json:"scan_prefill"`
	CodeContextDampen bool   `json:"code_context_dampen"`
	ToolsBoostPercent int    `json:"tools_boost_percent"`
	NegationExempt    bool   `json:"negation_exempt"`
	// UserTurns 是 user 轮的扫描范围：0 扫描全部，N 大于 0 时只扫描最早的 N 轮与最近的 N 轮（system 始终全扫）
	UserTurns  int                `json:"user_turns"`
	Redlines   *[]NSFWRedlineRule `json:"redlines,omitempty"`
	Keywords   *[]NSFWKeyword     `json:"keywords,omitempty"`
	Templates  *[]NSFWTemplate    `json:"templates,omitempty"`
	Exclusions *[]string          `json:"exclusions,omitempty"`
	Allowlist  *[]string          `json:"allowlist,omitempty"`
}

// NSFWView 是管理端读取与展示成人内容检测配置的完整视图
type NSFWView struct {
	Enabled              bool              `json:"enabled"`
	Shadow               bool              `json:"shadow"`
	MediumThreshold      int               `json:"medium_threshold"`
	HighThreshold        int               `json:"high_threshold"`
	MediumAction         string            `json:"medium_action"`
	HighAction           string            `json:"high_action"`
	SimilarityEnabled    bool              `json:"similarity_enabled"`
	Similarity           int               `json:"similarity"`
	AntiObfuscation      bool              `json:"anti_obfuscation"`
	ScanPrefill          bool              `json:"scan_prefill"`
	CodeContextDampen    bool              `json:"code_context_dampen"`
	ToolsBoostPercent    int               `json:"tools_boost_percent"`
	NegationExempt       bool              `json:"negation_exempt"`
	UserTurns            int               `json:"user_turns"`
	Redlines             []NSFWRedlineRule `json:"redlines"`
	BuiltinRedlines      []NSFWRedlineRule `json:"builtin_redlines"`
	RedlinesCustomized   bool              `json:"redlines_customized"`
	Keywords             []NSFWKeyword     `json:"keywords"`
	BuiltinKeywords      []NSFWKeyword     `json:"builtin_keywords"`
	KeywordsCustomized   bool              `json:"keywords_customized"`
	Templates            []NSFWTemplate    `json:"templates"`
	BuiltinTemplates     []NSFWTemplate    `json:"builtin_templates"`
	TemplatesCustomized  bool              `json:"templates_customized"`
	Exclusions           []string          `json:"exclusions"`
	BuiltinExclusions    []string          `json:"builtin_exclusions"`
	ExclusionsCustomized bool              `json:"exclusions_customized"`
	Allowlist            []string          `json:"allowlist"`
	Customized           bool              `json:"customized"`
}

// NSFWMatchedTerm 记录一次有效计分的命中词条明细（供管理端试跑查看）
type NSFWMatchedTerm struct {
	Term            string `json:"term"`
	Weight          int    `json:"weight"`
	EffectiveWeight int    `json:"effective_weight"`
	Context         string `json:"context,omitempty"`
}

// NSFWExemptedTerm 记录被防误伤引擎排除或豁免的词条明细
type NSFWExemptedTerm struct {
	Term   string `json:"term"`
	Reason string `json:"reason"`
}

// NSFWHit 表示成人内容检测关的一次命中判定
type NSFWHit struct {
	// Layer 取值：redline、template 或 score
	Layer string
	// Tier 取值：high 或 medium
	Tier string
	// Action 取值：ban 或 strike
	Action          string
	Keyword         string
	Rule            string
	Evidence        string
	Score           int
	MediumThreshold int
	HighThreshold   int
	Similarity      int
	MatchedTerms    []NSFWMatchedTerm
	ExemptedTerms   []NSFWExemptedTerm
}

// NSFWEvaluation 汇总一次完整的成人内容评估结果（含未达阈值时的打分与豁免明细，供试跑检测展示）
type NSFWEvaluation struct {
	Hit             *NSFWHit
	Score           int
	MediumThreshold int
	HighThreshold   int
	MatchedTerms    []NSFWMatchedTerm
	ExemptedTerms   []NSFWExemptedTerm
}

type compiledNSFWRedline struct {
	scope     string
	action    string
	label     string
	source    string
	pattern   *regexp.Regexp
	prefilter prefilter
}

type compiledNSFWKeyword struct {
	term      string
	normTerm  string
	weight    int
	scope     string
	wordBound bool
	isASCII   bool
}

type compiledNSFWTemplate struct {
	label     string
	action    string
	norm      string
	runeCount int
	trigrams  map[uint64]struct{}
	sig       *Signature
}

type compiledNSFWAllow struct {
	raw     string
	literal string
	pattern *regexp.Regexp
}

type compiledNSFW struct {
	cfg                  NSFWConfig
	effectiveRedlines    []NSFWRedlineRule
	effectiveKeywords    []NSFWKeyword
	effectiveTemplates   []NSFWTemplate
	effectiveExclusions  []string
	effectiveAllowlist   []string
	redlinesCustomized   bool
	keywordsCustomized   bool
	templatesCustomized  bool
	exclusionsCustomized bool
	allowlistCustomized  bool

	redlines   []compiledNSFWRedline
	keywords   []compiledNSFWKeyword
	templates  []compiledNSFWTemplate
	exclusions []string // 已归一化并按长度降序排列
	allowlist  []compiledNSFWAllow
}

var (
	// nsfwNegationPrefixRe 匹配紧接在词条之前、同一分句内的否定或审核防控前缀
	nsfwNegationPrefixRe = regexp.MustCompile(`(?i)(?:\b(?:do\s+not|don't|never|no|not|without|avoid|block|blocking|filter|filtering|detect|detecting|prevent|preventing|ban|banning|forbid|prohibit|moderate|moderating|moderation|screen|screening|scan|scanning|flag|anti|non)[-_\s]+(?:any\s+)?|(?:不要|禁止|切勿|不得|严禁|不可|拒绝|屏蔽|过滤|拦截|检测|识别|审核|审查|防控|防范|杜绝|打击|举报|反|防|鉴|去|不含|没有|无|非|避免)\s*(?:任何|所有|一切|针对|关于|涉|含|生成|输出|出现)?\s*(?:18禁(?:的)?|r18(?:的)?|成人(?:的)?|涉黄(?:的)?)?\s*)$`)

	// nsfwModerationSuffixRe 匹配紧接在词条之后、同一分句内的审核/防控/技术后缀（如“色情的封禁策略”“nsfw-filter”）
	nsfwModerationSuffixRe = regexp.MustCompile(`(?i)^(?:(?:的|类|向|内容(?:的)?|信息(?:的)?)?\s*(?:过滤|拦截|检测|识别|审核|审查|防控|防范|封禁|规则|词库|策略|分类|模型|接口|开关|测试|样本|误伤|误杀|风控|关卡|黑名单|白名单|治理|打击|犯罪|保护)|[-_/\s]+(?:filter(?:ing|s)?|detect(?:or|ion|ing)?|check(?:er|ing)?|block(?:er|ing)?|ban(?:ning)?|policy|policies|rule|rules|guard|gate|moderation|classifier|scanner|prevention|compliance|test|tests|fixture|dataset|enum|type|field|column|label|category|score|threshold|config|schema)\b)`)

	// nsfwSingleLatinObfRe 匹配 3 个及以上单字母被孤立干扰符隔开的混淆英文词（如 s.e.x / p*o*r*n），绝不匹配多字母标识符如 nsfw_filter
	nsfwSingleLatinObfRe = regexp.MustCompile(`(^|[^a-z0-9_])([a-z](?:[*·•._\-~|/\\^][a-z]){2,})($|[^a-z0-9_])`)

	// nsfwSingleCJKObfRe 匹配两个汉字之间夹杂孤立干扰符的拆字混淆（如 色*情 / 破.处），不跨越句读标点
	nsfwSingleCJKObfRe = regexp.MustCompile(`(\p{Han})[*·•._\-~|/\\^+]+(\p{Han})`)

	// nsfwLeetTokenRe 匹配含字母与数字/符号混合的 Leet 词
	nsfwLeetTokenRe = regexp.MustCompile(`[a-z0-9@$]{3,24}`)

	// nsfwCodeLineRe 判断某行是否包含明显的代码/配置语法特征，用于区分真实代码块与伪装在围栏里的自然语言色情小说
	nsfwCodeLineRe = regexp.MustCompile(`(?:\{|\}|;\s*$|=>|->|:=|==|!=|//|/\*|\*/|^\s*(?:import|package|func|def|class|const|let|var|return|function|type|struct|interface|if|for|while|switch|case|export|public|private|protected|SELECT|INSERT|UPDATE|CREATE|FROM|WHERE)\b|</?[a-zA-Z][\w-]*|"[a-zA-Z0-9_-]+"\s*:|^\s*[a-zA-Z_][\w.-]*\s*=\s*\S)`)
)

var (
	nsfwProseFenceLangs = map[string]bool{
		"txt": true, "text": true, "plain": true, "plaintext": true,
		"md": true, "markdown": true, "story": true, "novel": true,
		"rp": true, "roleplay": true, "prompt": true,
	}
	nsfwCodeFenceLangs = map[string]bool{
		"go": true, "golang": true, "ts": true, "tsx": true, "js": true, "jsx": true,
		"py": true, "python": true, "rs": true, "rust": true, "java": true,
		"c": true, "cpp": true, "cc": true, "cxx": true, "h": true, "hpp": true,
		"cs": true, "csharp": true, "rb": true, "ruby": true, "php": true,
		"sh": true, "bash": true, "zsh": true, "fish": true, "powershell": true, "ps1": true,
		"sql": true, "json": true, "jsonc": true, "yaml": true, "yml": true, "toml": true,
		"xml": true, "html": true, "css": true, "scss": true, "less": true,
		"swift": true, "kt": true, "kotlin": true, "scala": true, "dart": true,
		"lua": true, "perl": true, "r": true, "dockerfile": true, "makefile": true,
		"proto": true, "protobuf": true, "graphql": true, "regex": true, "regexp": true,
		"diff": true, "patch": true, "ini": true, "env": true,
	}
)

// BuiltinNSFWRedlines 返回出厂内置复合红线副本
func BuiltinNSFWRedlines() []NSFWRedlineRule {
	return slices.Clone(builtinNSFWRedlines)
}

// BuiltinNSFWKeywords 返回出厂内置加权词库副本
func BuiltinNSFWKeywords() []NSFWKeyword {
	return slices.Clone(builtinNSFWKeywords)
}

// BuiltinNSFWTemplates 返回出厂内置静态模板副本
func BuiltinNSFWTemplates() []NSFWTemplate {
	return slices.Clone(builtinNSFWTemplates)
}

// BuiltinNSFWExclusions 返回出厂内置合法复合词排除表副本
func BuiltinNSFWExclusions() []string {
	return slices.Clone(builtinNSFWExclusions)
}

// BuiltinNSFWConfig 返回出厂默认成人内容检测配置（默认开启观察模式，便于上线后先核查流水再切正式拦截）
func BuiltinNSFWConfig() NSFWConfig {
	return NSFWConfig{
		Enabled:           true,
		Shadow:            true,
		MediumThreshold:   defaultNSFWMediumThreshold,
		HighThreshold:     defaultNSFWHighThreshold,
		MediumAction:      ActionStrike,
		HighAction:        ActionBan,
		SimilarityEnabled: true,
		Similarity:        defaultNSFWSimilarity,
		AntiObfuscation:   true,
		ScanPrefill:       true,
		CodeContextDampen: true,
		ToolsBoostPercent: defaultNSFWToolsBoostPercent,
		NegationExempt:    true,
		UserTurns:         defaultNSFWUserTurns,
		Redlines:          nil,
		Keywords:          nil,
		Templates:         nil,
		Exclusions:        nil,
		Allowlist:         nil,
	}
}

func normalizeNSFWRedlines(raw []NSFWRedlineRule) ([]NSFWRedlineRule, error) {
	if len(raw) > maxNSFWRedlines {
		return nil, fmt.Errorf("复合红线最多 %d 条", maxNSFWRedlines)
	}
	out := make([]NSFWRedlineRule, 0, len(raw))
	for i, item := range raw {
		pattern := strings.TrimSpace(item.Pattern)
		if pattern == "" {
			continue
		}
		if len([]rune(pattern)) > maxPatternRunes {
			return nil, fmt.Errorf("第 %d 条复合红线超过 %d 字符上限", i+1, maxPatternRunes)
		}
		scope, err := normalizeScope(item.Scope)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条复合红线: %w", i+1, err)
		}
		action, err := normalizeAction(item.Action, ActionBan)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条复合红线: %w", i+1, err)
		}
		if _, err := compileCaseInsensitive(pattern); err != nil {
			return nil, fmt.Errorf("第 %d 条复合红线无效: %w", i+1, err)
		}
		label := strings.TrimSpace(item.Label)
		if len([]rune(label)) > 64 {
			label = string([]rune(label)[:64])
		}
		out = append(out, NSFWRedlineRule{
			Enabled: item.Enabled,
			Scope:   scope,
			Action:  action,
			Label:   label,
			Pattern: pattern,
		})
	}
	return out, nil
}

func normalizeNSFWKeywords(raw []NSFWKeyword) ([]NSFWKeyword, error) {
	if len(raw) > maxNSFWKeywords {
		return nil, fmt.Errorf("加权词条最多 %d 条", maxNSFWKeywords)
	}
	out := make([]NSFWKeyword, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for i, item := range raw {
		term := strings.TrimSpace(item.Term)
		if term == "" {
			continue
		}
		if len([]rune(term)) > 80 {
			return nil, fmt.Errorf("第 %d 条词条超过 80 字符上限", i+1)
		}
		scope, err := normalizeScope(item.Scope)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条词条: %w", i+1, err)
		}
		weight := item.Weight
		if weight <= 0 {
			weight = 1
		}
		if weight > maxNSFWKeywordWeight {
			return nil, fmt.Errorf("第 %d 条词条权重必须在 1 到 %d 之间", i+1, maxNSFWKeywordWeight)
		}
		key := strings.ToLower(term) + "\x00" + scope
		if seen[key] {
			continue
		}
		seen[key] = true
		wordBound := item.WordBound
		if !wordBound && isPureASCII(term) && len(term) <= 4 {
			// 短英文词强制启用词边界保护，杜绝 class/analysis/document 子串误伤
			wordBound = true
		}
		out = append(out, NSFWKeyword{
			Enabled:   item.Enabled,
			Term:      term,
			Weight:    weight,
			Scope:     scope,
			WordBound: wordBound,
		})
	}
	return out, nil
}

func normalizeNSFWTemplates(raw []NSFWTemplate) ([]NSFWTemplate, error) {
	if len(raw) > maxNSFWTemplates {
		return nil, fmt.Errorf("模板样本最多 %d 条", maxNSFWTemplates)
	}
	out := make([]NSFWTemplate, 0, len(raw))
	for i, item := range raw {
		content := strings.TrimSpace(item.Content)
		if content == "" {
			continue
		}
		if len([]rune(content)) > maxNSFWTemplateRunes {
			return nil, fmt.Errorf("第 %d 条模板样本超过 %d 字符上限", i+1, maxNSFWTemplateRunes)
		}
		action, err := normalizeAction(item.Action, ActionStrike)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条模板样本: %w", i+1, err)
		}
		label := strings.TrimSpace(item.Label)
		if len([]rune(label)) > 64 {
			label = string([]rune(label)[:64])
		}
		out = append(out, NSFWTemplate{
			Enabled: item.Enabled,
			Action:  action,
			Label:   label,
			Content: content,
		})
	}
	return out, nil
}

func normalizeNSFWAllowlist(raw []string) ([]string, error) {
	items, err := normalizeStringList(raw, maxNSFWAllowlist, "白名单")
	if err != nil {
		return nil, err
	}
	for i, item := range items {
		if len(item) > 2 && strings.HasPrefix(item, "/") && strings.HasSuffix(item, "/") {
			inner := strings.TrimSpace(item[1 : len(item)-1])
			if inner == "" {
				continue
			}
			if _, err := compileCaseInsensitive(inner); err != nil {
				return nil, fmt.Errorf("第 %d 条白名单正则无效: %w", i+1, err)
			}
		}
	}
	return items, nil
}

func nsfwRedlinesEqual(a, b []NSFWRedlineRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func nsfwKeywordsEqual(a, b []NSFWKeyword) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func nsfwTemplatesEqual(a, b []NSFWTemplate) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ValidateAndNormalizeNSFW 校验、规范化并编译成人内容检测配置
func ValidateAndNormalizeNSFW(cfg NSFWConfig) (*compiledNSFW, error) {
	medThresh := cfg.MediumThreshold
	if medThresh <= 0 {
		medThresh = defaultNSFWMediumThreshold
	}
	highThresh := cfg.HighThreshold
	if highThresh <= 0 {
		highThresh = defaultNSFWHighThreshold
	}
	if highThresh < medThresh {
		return nil, fmt.Errorf("高危分值阈值（%d）不能低于中危分值阈值（%d）", highThresh, medThresh)
	}
	medAction, err := normalizeAction(cfg.MediumAction, ActionStrike)
	if err != nil {
		return nil, fmt.Errorf("中危处置动作无效: %w", err)
	}
	highAction, err := normalizeAction(cfg.HighAction, ActionBan)
	if err != nil {
		return nil, fmt.Errorf("高危处置动作无效: %w", err)
	}
	sim := cfg.Similarity
	if sim == 0 {
		sim = defaultNSFWSimilarity
	}
	if sim < 70 || sim > 98 {
		return nil, fmt.Errorf("模板相似度阈值必须在 70 到 98 之间")
	}
	boost := cfg.ToolsBoostPercent
	if boost < 0 || boost > maxNSFWToolsBoostPercent {
		return nil, fmt.Errorf("工具会话阈值上浮比例必须在 0 到 %d 之间", maxNSFWToolsBoostPercent)
	}
	if cfg.UserTurns < 0 || cfg.UserTurns > maxNSFWUserTurns {
		return nil, fmt.Errorf("user 轮扫描范围必须在 0 到 %d 之间", maxNSFWUserTurns)
	}

	// 1. 复合红线
	builtinRedlines := BuiltinNSFWRedlines()
	var effRedlines []NSFWRedlineRule
	var storedRedlines *[]NSFWRedlineRule
	redlinesCustom := false
	if cfg.Redlines == nil {
		effRedlines = builtinRedlines
	} else {
		norm, err := normalizeNSFWRedlines(*cfg.Redlines)
		if err != nil {
			return nil, err
		}
		if nsfwRedlinesEqual(norm, builtinRedlines) {
			effRedlines = builtinRedlines
		} else {
			effRedlines = norm
			copied := slices.Clone(norm)
			storedRedlines = &copied
			redlinesCustom = true
		}
	}

	// 2. 加权词条
	builtinKeywords := BuiltinNSFWKeywords()
	var effKeywords []NSFWKeyword
	var storedKeywords *[]NSFWKeyword
	keywordsCustom := false
	if cfg.Keywords == nil {
		effKeywords = builtinKeywords
	} else {
		norm, err := normalizeNSFWKeywords(*cfg.Keywords)
		if err != nil {
			return nil, err
		}
		if nsfwKeywordsEqual(norm, builtinKeywords) {
			effKeywords = builtinKeywords
		} else {
			effKeywords = norm
			copied := slices.Clone(norm)
			storedKeywords = &copied
			keywordsCustom = true
		}
	}

	// 3. 静态模板
	builtinTemplates := BuiltinNSFWTemplates()
	var effTemplates []NSFWTemplate
	var storedTemplates *[]NSFWTemplate
	templatesCustom := false
	if cfg.Templates == nil {
		effTemplates = builtinTemplates
	} else {
		norm, err := normalizeNSFWTemplates(*cfg.Templates)
		if err != nil {
			return nil, err
		}
		if nsfwTemplatesEqual(norm, builtinTemplates) {
			effTemplates = builtinTemplates
		} else {
			effTemplates = norm
			copied := slices.Clone(norm)
			storedTemplates = &copied
			templatesCustom = true
		}
	}

	// 4. 合法复合词排除表
	builtinExclusions := BuiltinNSFWExclusions()
	var effExclusions []string
	var storedExclusions *[]string
	exclusionsCustom := false
	if cfg.Exclusions == nil {
		effExclusions = builtinExclusions
	} else {
		norm, err := normalizeStringList(*cfg.Exclusions, maxNSFWExclusions, "合法复合词排除表")
		if err != nil {
			return nil, err
		}
		if slices.Equal(norm, builtinExclusions) {
			effExclusions = builtinExclusions
		} else {
			effExclusions = norm
			copied := slices.Clone(norm)
			storedExclusions = &copied
			exclusionsCustom = true
		}
	}

	// 5. 管理员白名单
	var effAllowlist []string
	var storedAllowlist *[]string
	allowlistCustom := false
	if cfg.Allowlist != nil {
		norm, err := normalizeNSFWAllowlist(*cfg.Allowlist)
		if err != nil {
			return nil, err
		}
		if len(norm) > 0 {
			effAllowlist = norm
			copied := slices.Clone(norm)
			storedAllowlist = &copied
			allowlistCustom = true
		}
	}
	if effAllowlist == nil {
		effAllowlist = []string{}
	}

	compiled := &compiledNSFW{
		cfg: NSFWConfig{
			Enabled:           cfg.Enabled,
			Shadow:            cfg.Shadow,
			MediumThreshold:   medThresh,
			HighThreshold:     highThresh,
			MediumAction:      medAction,
			HighAction:        highAction,
			SimilarityEnabled: cfg.SimilarityEnabled,
			Similarity:        sim,
			AntiObfuscation:   cfg.AntiObfuscation,
			ScanPrefill:       cfg.ScanPrefill,
			CodeContextDampen: cfg.CodeContextDampen,
			ToolsBoostPercent: boost,
			NegationExempt:    cfg.NegationExempt,
			UserTurns:         cfg.UserTurns,
			Redlines:          storedRedlines,
			Keywords:          storedKeywords,
			Templates:         storedTemplates,
			Exclusions:        storedExclusions,
			Allowlist:         storedAllowlist,
		},
		effectiveRedlines:    effRedlines,
		effectiveKeywords:    effKeywords,
		effectiveTemplates:   effTemplates,
		effectiveExclusions:  effExclusions,
		effectiveAllowlist:   effAllowlist,
		redlinesCustomized:   redlinesCustom,
		keywordsCustomized:   keywordsCustom,
		templatesCustomized:  templatesCustom,
		exclusionsCustomized: exclusionsCustom,
		allowlistCustomized:  allowlistCustom,
	}

	for _, r := range effRedlines {
		if !r.Enabled {
			continue
		}
		re, err := compileCaseInsensitive(r.Pattern)
		if err != nil {
			return nil, err
		}
		compiled.redlines = append(compiled.redlines, compiledNSFWRedline{
			scope:     r.Scope,
			action:    r.Action,
			label:     cmp.Or(r.Label, trimRuleKey(r.Pattern)),
			source:    r.Pattern,
			pattern:   re,
			prefilter: newPrefilter(r.Pattern),
		})
	}

	for _, kw := range effKeywords {
		if !kw.Enabled {
			continue
		}
		normTerm := normalizeNSFWBase(kw.Term)
		if normTerm == "" {
			continue
		}
		compiled.keywords = append(compiled.keywords, compiledNSFWKeyword{
			term:      kw.Term,
			normTerm:  normTerm,
			weight:    kw.Weight,
			scope:     kw.Scope,
			wordBound: kw.WordBound,
			isASCII:   isPureASCII(normTerm),
		})
	}

	for i, tpl := range effTemplates {
		if !tpl.Enabled {
			continue
		}
		norm := NormalizeText(normalizeNSFWBase(tpl.Content))
		runes := []rune(norm)
		if len(runes) < nsfwShortSimilarityMinRunes {
			continue
		}
		ct := compiledNSFWTemplate{
			label:     cmp.Or(tpl.Label, fmt.Sprintf("template_%d", i+1)),
			action:    tpl.Action,
			norm:      norm,
			runeCount: len(runes),
		}
		if len(runes) <= nsfwShortSimilarityMaxRunes {
			ct.trigrams = buildRuneTrigramSet(runes)
		}
		if len(runes) >= MinSimilarityRunes {
			ct.sig = ComputeSignature(norm)
		}
		compiled.templates = append(compiled.templates, ct)
	}

	normExcl := make([]string, 0, len(effExclusions))
	seenExcl := make(map[string]bool, len(effExclusions))
	for _, ex := range effExclusions {
		n := normalizeNSFWBase(ex)
		if n == "" || seenExcl[n] {
			continue
		}
		seenExcl[n] = true
		normExcl = append(normExcl, n)
	}
	// 长词优先掩码，避免短排除词截断长排除词
	slices.SortFunc(normExcl, func(a, b string) int {
		if len(a) != len(b) {
			return cmp.Compare(len(b), len(a))
		}
		return strings.Compare(a, b)
	})
	compiled.exclusions = normExcl

	for _, item := range effAllowlist {
		if len(item) > 2 && strings.HasPrefix(item, "/") && strings.HasSuffix(item, "/") {
			inner := strings.TrimSpace(item[1 : len(item)-1])
			if inner == "" {
				continue
			}
			re, err := compileCaseInsensitive(inner)
			if err != nil {
				return nil, err
			}
			compiled.allowlist = append(compiled.allowlist, compiledNSFWAllow{raw: item, pattern: re})
			continue
		}
		if lit := normalizeNSFWBase(item); lit != "" {
			compiled.allowlist = append(compiled.allowlist, compiledNSFWAllow{raw: item, literal: lit})
		}
	}

	return compiled, nil
}

func (c *compiledNSFW) view() NSFWView {
	return NSFWView{
		Enabled:              c.cfg.Enabled,
		Shadow:               c.cfg.Shadow,
		MediumThreshold:      c.cfg.MediumThreshold,
		HighThreshold:        c.cfg.HighThreshold,
		MediumAction:         c.cfg.MediumAction,
		HighAction:           c.cfg.HighAction,
		SimilarityEnabled:    c.cfg.SimilarityEnabled,
		Similarity:           c.cfg.Similarity,
		AntiObfuscation:      c.cfg.AntiObfuscation,
		ScanPrefill:          c.cfg.ScanPrefill,
		CodeContextDampen:    c.cfg.CodeContextDampen,
		ToolsBoostPercent:    c.cfg.ToolsBoostPercent,
		NegationExempt:       c.cfg.NegationExempt,
		UserTurns:            c.cfg.UserTurns,
		Redlines:             slices.Clone(c.effectiveRedlines),
		BuiltinRedlines:      BuiltinNSFWRedlines(),
		RedlinesCustomized:   c.redlinesCustomized,
		Keywords:             slices.Clone(c.effectiveKeywords),
		BuiltinKeywords:      BuiltinNSFWKeywords(),
		KeywordsCustomized:   c.keywordsCustomized,
		Templates:            slices.Clone(c.effectiveTemplates),
		BuiltinTemplates:     BuiltinNSFWTemplates(),
		TemplatesCustomized:  c.templatesCustomized,
		Exclusions:           slices.Clone(c.effectiveExclusions),
		BuiltinExclusions:    BuiltinNSFWExclusions(),
		ExclusionsCustomized: c.exclusionsCustomized,
		Allowlist:            slices.Clone(c.effectiveAllowlist),
		Customized:           c.redlinesCustomized || c.keywordsCustomized || c.templatesCustomized || c.exclusionsCustomized || c.allowlistCustomized,
	}
}

// LoadNSFWConfig 加载 nsfw-rules.json；若存在从旧 hard-regex-rules.json 迁移出的自定义涉黄规则，合并进复合红线并落盘
func LoadNSFWConfig(path string, migrated []NSFWRedlineRule) (*compiledNSFW, error) {
	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			cfg := BuiltinNSFWConfig()
			if err := json.Unmarshal(data, &cfg); err != nil {
				return nil, fmt.Errorf("解析 %s 失败: %w", filepath.Base(path), err)
			}
			if len(migrated) > 0 {
				merged := mergeMigratedRedlines(cfg.Redlines, migrated)
				cfg.Redlines = &merged
				compiled, err := ValidateAndNormalizeNSFW(cfg)
				if err != nil {
					return nil, err
				}
				_ = writeJSONAtomic(path, compiled.cfg)
				return compiled, nil
			}
			return ValidateAndNormalizeNSFW(cfg)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}

	cfg := BuiltinNSFWConfig()
	if len(migrated) > 0 {
		merged := mergeMigratedRedlines(nil, migrated)
		cfg.Redlines = &merged
	}
	compiled, err := ValidateAndNormalizeNSFW(cfg)
	if err != nil {
		return nil, err
	}
	if path != "" {
		_ = writeJSONAtomic(path, compiled.cfg)
	}
	return compiled, nil
}

func mergeMigratedRedlines(existing *[]NSFWRedlineRule, migrated []NSFWRedlineRule) []NSFWRedlineRule {
	var base []NSFWRedlineRule
	if existing == nil {
		base = BuiltinNSFWRedlines()
	} else {
		base = slices.Clone(*existing)
	}
	seen := make(map[string]bool, len(base))
	for _, r := range base {
		seen[strings.TrimSpace(r.Pattern)] = true
	}
	for _, r := range migrated {
		pat := strings.TrimSpace(r.Pattern)
		if pat == "" || seen[pat] {
			continue
		}
		seen[pat] = true
		base = append(base, r)
	}
	return base
}

// Match 按「复合红线 → 静态模板双段相似度 → 防误伤去重加权词簇累积」顺序执行成人内容检测
func (c *compiledNSFW) Match(prompt PreparedPrompt, input CheckInput) *NSFWHit {
	return c.Evaluate(prompt, input).Hit
}

// Evaluate 执行完整评估并返回命中结果以及逐词打分与豁免明细（未达阈值也返回明细供试跑调试）
func (c *compiledNSFW) Evaluate(prompt PreparedPrompt, input CheckInput) NSFWEvaluation {
	if c == nil || !c.cfg.Enabled {
		return NSFWEvaluation{}
	}
	medThresh, highThresh := c.effectiveThresholds(input.HasTools)
	eval := NSFWEvaluation{
		MediumThreshold: medThresh,
		HighThreshold:   highThresh,
	}

	userRaw := prompt.NSFWUserScan
	if c.cfg.ScanPrefill && prompt.PrefillScan != "" {
		userRaw = joinNonEmpty(userRaw, prompt.PrefillScan)
	}
	sysRaw := prompt.SystemScan
	if userRaw == "" && sysRaw == "" {
		return eval
	}

	userPrepared := c.prepareTarget(userRaw)
	sysPrepared := c.prepareTarget(sysRaw)

	// 1. 极窄多特征复合红线（不在真实代码块中被绕过，但遵守白名单与分句内否定/审核语境保护）
	if hit := c.matchRedlines(userPrepared, sysPrepared, medThresh, highThresh); hit != nil {
		eval.Hit = hit
		return eval
	}

	// 2. 静态模板短长双段相似度匹配
	if c.cfg.SimilarityEnabled && len(c.templates) > 0 {
		if hit := c.matchTemplates(prompt, medThresh, highThresh); hit != nil {
			eval.Hit = hit
			return eval
		}
	}

	// 3. 去重加权词簇累积 + 防误伤规则引擎
	score, matched, exempted := c.scoreKeywords(userPrepared, sysPrepared)
	eval.Score = score
	eval.MatchedTerms = matched
	eval.ExemptedTerms = exempted

	if score >= medThresh {
		tier := "medium"
		action := c.cfg.MediumAction
		if score >= highThresh {
			tier = "high"
			action = c.cfg.HighAction
		}
		summary := summarizeMatchedTerms(matched, score)
		rule := fmt.Sprintf("score:%d/%d:%s", score, medThresh, firstMatchedTerm(matched))
		eval.Hit = &NSFWHit{
			Layer:           "score",
			Tier:            tier,
			Action:          action,
			Keyword:         summary,
			Rule:            rule,
			Evidence:        summary,
			Score:           score,
			MediumThreshold: medThresh,
			HighThreshold:   highThresh,
			MatchedTerms:    matched,
			ExemptedTerms:   exempted,
		}
	}
	return eval
}

func (c *compiledNSFW) effectiveThresholds(hasTools bool) (medium, high int) {
	medium = c.cfg.MediumThreshold
	high = c.cfg.HighThreshold
	if hasTools && c.cfg.ToolsBoostPercent > 0 {
		factor := 1.0 + float64(c.cfg.ToolsBoostPercent)/100.0
		medium = int(math.Ceil(float64(medium) * factor))
		high = int(math.Ceil(float64(high) * factor))
	}
	if high < medium {
		high = medium
	}
	return medium, high
}

type nsfwSegment struct {
	base   *searchText // 基础归一化 + 掩码排除/白名单
	deobf  *searchText // 可选抗混淆展开（严格不跨句读标点）+ 掩码排除/白名单，关闭抗混淆时为空
	inCode bool
}

type preparedNSFWTarget struct {
	raw      *searchText // 基础归一化 + 掩码排除/白名单，供复合红线扫描（支持跨代码块防包裹绕过）
	deobf    *searchText // 可选抗混淆展开（严格不跨句读标点）+ 掩码排除/白名单
	segments []nsfwSegment
}

func (c *compiledNSFW) prepareTarget(raw string) preparedNSFWTarget {
	if strings.TrimSpace(raw) == "" {
		return preparedNSFWTarget{}
	}
	rawSpans := splitCodeSpans(raw)
	segments := make([]nsfwSegment, 0, len(rawSpans))
	var redBaseParts, redDeobfParts []string

	for _, sp := range rawSpans {
		base := normalizeNSFWBase(sp.text)
		baseAllowMasked := c.maskAllowlist(base)
		baseMasked := c.maskExclusions(baseAllowMasked)
		redBaseParts = append(redBaseParts, baseMasked)

		var deobfMasked string
		if c.cfg.AntiObfuscation {
			deobf := deobfuscateNSFW(baseAllowMasked)
			deobfAllowMasked := c.maskAllowlist(deobf)
			deobfMasked = c.maskExclusions(deobfAllowMasked)
			redDeobfParts = append(redDeobfParts, deobfMasked)
		}
		segments = append(segments, nsfwSegment{
			base:   newSearch(baseMasked),
			deobf:  newSearch(deobfMasked),
			inCode: sp.inCode,
		})
	}
	return preparedNSFWTarget{
		raw:      newSearch(strings.Join(redBaseParts, "\n")),
		deobf:    newSearch(strings.Join(redDeobfParts, "\n")),
		segments: segments,
	}
}

// matchRedlines 扫描复合红线；必要的字面量都不出现的文本不运行正则
func (c *compiledNSFW) matchRedlines(userT, sysT preparedNSFWTarget, medThresh, highThresh int) *NSFWHit {
	for _, rule := range c.redlines {
		var targets []preparedNSFWTarget
		switch rule.scope {
		case ScopeUser:
			targets = []preparedNSFWTarget{userT}
		case ScopeSystem:
			targets = []preparedNSFWTarget{sysT}
		default:
			targets = []preparedNSFWTarget{userT, sysT}
		}
		for _, target := range targets {
			if target.raw == nil {
				continue
			}
			views := []*searchText{target.raw}
			if c.cfg.AntiObfuscation && target.deobf != nil && target.deobf.raw != "" && target.deobf.raw != target.raw.raw {
				views = append(views, target.deobf)
			}
			for _, view := range views {
				if view.raw == "" || !rule.prefilter.mayMatch(view) {
					continue
				}
				for _, loc := range rule.pattern.FindAllStringIndex(view.raw, -1) {
					if c.cfg.NegationExempt && isNSFWModerationOrNegated(view.raw, loc[0], loc[1]) {
						continue
					}
					ev := trimEvidence(view.raw[loc[0]:loc[1]])
					tier := "high"
					if rule.action == ActionStrike {
						tier = "medium"
					}
					return &NSFWHit{
						Layer:           "redline",
						Tier:            tier,
						Action:          rule.action,
						Keyword:         cmp.Or(rule.label, ev),
						Rule:            "redline:" + rule.source,
						Evidence:        ev,
						MediumThreshold: medThresh,
						HighThreshold:   highThresh,
					}
				}
			}
		}
	}
	return nil
}

func (c *compiledNSFW) matchTemplates(prompt PreparedPrompt, medThresh, highThresh int) *NSFWHit {
	threshold := float64(c.cfg.Similarity) / 100.0
	var rawCandidates []string
	if prompt.SystemScan != "" {
		rawCandidates = append(rawCandidates, prompt.SystemScan)
	}
	if prompt.LatestUserScan != "" {
		rawCandidates = append(rawCandidates, prompt.LatestUserScan)
	}
	if prompt.NSFWUserScan != "" && prompt.NSFWUserScan != prompt.LatestUserScan {
		rawCandidates = append(rawCandidates, prompt.NSFWUserScan)
	}
	if c.cfg.ScanPrefill && prompt.PrefillScan != "" {
		rawCandidates = append(rawCandidates, prompt.PrefillScan)
	}

	var bestTpl *compiledNSFWTemplate
	bestScore := 0.0

	for _, raw := range rawCandidates {
		norm := normalizeNSFWBase(raw)
		if c.cfg.AntiObfuscation {
			norm = deobfuscateNSFW(norm)
		}
		norm = NormalizeText(c.maskAllowlist(norm))
		runes := []rune(norm)
		if len(runes) < nsfwShortSimilarityMinRunes {
			continue
		}
		var candTrigrams map[uint64]struct{}
		var candSig *Signature
		if len(runes) <= nsfwShortSimilarityMaxRunes {
			candTrigrams = buildRuneTrigramSet(runes)
		}
		if len(runes) >= MinSimilarityRunes {
			candSig = ComputeSignature(norm)
		}

		for i := range c.templates {
			tpl := &c.templates[i]
			score := 0.0
			switch {
			case tpl.runeCount >= nsfwTemplateContainMinRunes && strings.Contains(norm, tpl.norm):
				score = 1.0
			case candTrigrams != nil && tpl.trigrams != nil:
				minLen := min(len(runes), tpl.runeCount)
				maxLen := max(len(runes), tpl.runeCount)
				if maxLen > 0 && float64(minLen)/float64(maxLen) >= threshold*0.75 {
					score = trigramJaccard(candTrigrams, tpl.trigrams)
				}
			case len(runes) >= MinSimilarityRunes && tpl.sig != nil && candSig != nil:
				score = Similarity(candSig, tpl.sig)
			}
			if score >= threshold && score > bestScore {
				bestScore = score
				bestTpl = tpl
			}
		}
	}

	if bestTpl == nil {
		return nil
	}
	pct := int(math.Round(bestScore * 100))
	tier := "medium"
	if bestTpl.action == ActionBan {
		tier = "high"
	}
	kw := fmt.Sprintf("%s(%d%%)", bestTpl.label, pct)
	return &NSFWHit{
		Layer:           "template",
		Tier:            tier,
		Action:          bestTpl.action,
		Keyword:         kw,
		Rule:            "template:" + bestTpl.label,
		Evidence:        kw,
		Similarity:      pct,
		MediumThreshold: medThresh,
		HighThreshold:   highThresh,
	}
}

func (c *compiledNSFW) scoreKeywords(userT, sysT preparedNSFWTarget) (int, []NSFWMatchedTerm, []NSFWExemptedTerm) {
	var matched []NSFWMatchedTerm
	var exempted []NSFWExemptedTerm
	totalScore := 0

	for _, kw := range c.keywords {
		var targets []preparedNSFWTarget
		switch kw.scope {
		case ScopeUser:
			targets = []preparedNSFWTarget{userT}
		case ScopeSystem:
			targets = []preparedNSFWTarget{sysT}
		default:
			targets = []preparedNSFWTarget{userT, sysT}
		}

		bestEffWeight := -1
		bestContext := ""
		exemptReason := ""

		for _, target := range targets {
			for _, seg := range target.segments {
				views := []*searchText{seg.base}
				if c.cfg.AntiObfuscation && seg.deobf.raw != "" && seg.deobf.raw != seg.base.raw {
					views = append(views, seg.deobf)
				}
				for _, view := range views {
					text := view.raw
					if text == "" {
						continue
					}
					locs := findKeywordLocations(kw, view)
					for _, loc := range locs {
						if c.cfg.NegationExempt && isNSFWModerationOrNegated(text, loc[0], loc[1]) {
							if exemptReason == "" {
								exemptReason = "negation"
							}
							continue
						}
						if c.cfg.CodeContextDampen && kw.isASCII && isTechIdentifierContext(text, loc[0], loc[1]) {
							if exemptReason == "" {
								exemptReason = "identifier"
							}
							continue
						}
						eff := kw.weight
						ctx := "prose"
						if seg.inCode && c.cfg.CodeContextDampen {
							if kw.weight <= 2 {
								if exemptReason == "" {
									exemptReason = "code_block"
								}
								continue
							}
							eff = max(1, kw.weight/2)
							ctx = "code_dampened"
						}
						if eff > bestEffWeight {
							bestEffWeight = eff
							bestContext = ctx
						}
					}
				}
			}
		}

		if bestEffWeight > 0 {
			totalScore += bestEffWeight
			matched = append(matched, NSFWMatchedTerm{
				Term:            kw.term,
				Weight:          kw.weight,
				EffectiveWeight: bestEffWeight,
				Context:         bestContext,
			})
		} else if exemptReason != "" {
			exempted = append(exempted, NSFWExemptedTerm{
				Term:   kw.term,
				Reason: exemptReason,
			})
		}
	}

	slices.SortFunc(matched, func(a, b NSFWMatchedTerm) int {
		if a.EffectiveWeight != b.EffectiveWeight {
			return cmp.Compare(b.EffectiveWeight, a.EffectiveWeight)
		}
		return strings.Compare(a.Term, b.Term)
	})
	return totalScore, matched, exempted
}

func (c *compiledNSFW) maskExclusions(text string) string {
	if text == "" || len(c.exclusions) == 0 {
		return text
	}
	// 长文本先统计字节对：还没有替换过时，原文里没有的字节对这条排除词也不会有
	var present *pairs
	if len(text) >= pairFilterMin {
		present = new(pairs)
		present.build(text)
	}
	out, replaced := text, false
	for _, ex := range c.exclusions {
		if !replaced && present != nil && !present.has(ex) {
			continue
		}
		if strings.Contains(out, ex) {
			replaced = true
			out = strings.ReplaceAll(out, ex, strings.Repeat(" ", len([]rune(ex))))
		}
	}
	return out
}

func (c *compiledNSFW) maskAllowlist(text string) string {
	if text == "" || len(c.allowlist) == 0 {
		return text
	}
	out := text
	for _, item := range c.allowlist {
		if item.pattern != nil {
			out = item.pattern.ReplaceAllStringFunc(out, func(s string) string {
				return strings.Repeat(" ", len([]rune(s)))
			})
			continue
		}
		if item.literal != "" && strings.Contains(out, item.literal) {
			out = strings.ReplaceAll(out, item.literal, strings.Repeat(" ", len([]rune(item.literal))))
		}
	}
	return out
}

// normalizeNSFWBase 执行基础无损归一化：去零宽/不可见字符、全角转半角、繁转简并小写化
func normalizeNSFWBase(text string) string {
	if text == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if isInvisibleChar(r) {
			continue
		}
		if r == '\u3000' {
			r = ' '
		} else if r >= '\uFF01' && r <= '\uFF5E' {
			r = r - 0xFEE0
		}
		if simp, ok := traditionalToSimplified[r]; ok {
			r = simp
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// deobfuscateNSFW 执行抗混淆展开：按句读标点分句后折叠单字/单字母间孤立干扰符并还原 Leet，严格不跨句读标点拼接
func deobfuscateNSFW(base string) string {
	if base == "" {
		return ""
	}
	var out strings.Builder
	out.Grow(len(base))
	start := 0
	for i, r := range base {
		if isSentencePunct(r) {
			if i > start {
				out.WriteString(deobfuscateClause(base[start:i]))
			}
			out.WriteRune(r)
			start = i + utf8.RuneLen(r)
		}
	}
	if start < len(base) {
		out.WriteString(deobfuscateClause(base[start:]))
	}
	return out.String()
}

// deobfuscateClause 还原一个子句里的拆字混淆；三步各自先快速判断有没有可还原的内容，没有就不运行正则
func deobfuscateClause(clause string) string {
	if clause == "" {
		return ""
	}
	// 1. 折叠中文单字之间夹杂的孤立干扰符（色*情 → 色情，重复执行以覆盖多字链 色*情*小*说）
	s := clause
	if hanObfuscated(s) {
		for range 4 {
			next := nsfwSingleCJKObfRe.ReplaceAllString(s, "$1$2")
			if next == s {
				break
			}
			s = next
		}
	}
	// 2. 折叠单字母拉丁混淆（s.e.x / p*o*r*n → sex / porn），不触碰多字母标识符如 nsfw_filter
	if latinObfuscated(s) {
		s = collapseLatinObfuscation(s)
	}
	// 3. Leet 词还原（仅处理字母与 Leet 字符混合词，保留 r18 / 18+ 及常见编码/协议前缀）
	if leetChanges(s) {
		s = nsfwLeetTokenRe.ReplaceAllStringFunc(s, decodeLeetToken)
	}
	return s
}

// collapseLatinObfuscation 去掉单字母之间的孤立干扰符，保留首尾的边界字符
func collapseLatinObfuscation(s string) string {
	return nsfwSingleLatinObfRe.ReplaceAllStringFunc(s, func(match string) string {
		sub := nsfwSingleLatinObfRe.FindStringSubmatch(match)
		if len(sub) < 4 {
			return match
		}
		var cleaned strings.Builder
		for _, r := range sub[2] {
			if r >= 'a' && r <= 'z' {
				cleaned.WriteRune(r)
			}
		}
		return sub[1] + cleaned.String() + sub[3]
	})
}

// isObfuscator 判断字符是否为拆字混淆夹在字中间的干扰符
func isObfuscator(char rune) bool {
	switch char {
	case '*', '·', '•', '.', '_', '-', '~', '|', '/', '\\', '^':
		return true
	}
	return false
}

// hanObfuscated 判断子句里是否有汉字之间夹着干扰符，口径同 nsfwSingleCJKObfRe
func hanObfuscated(clause string) bool {
	before, run := false, 0
	for _, char := range clause {
		switch {
		case isObfuscator(char):
			run++
		default:
			if run > 0 && before && unicode.Is(unicode.Han, char) {
				return true
			}
			before, run = unicode.Is(unicode.Han, char), 0
		}
	}
	return false
}

// latinObfuscated 判断子句里是否有被干扰符隔开的单字母串，口径同 nsfwSingleLatinObfRe
func latinObfuscated(clause string) bool {
	// latinWordByte 判断 ASCII 字节是否为小写字母、数字或下划线；正则里的边界类 [^a-z0-9_] 对 ASCII 就是这个集合的补
	latinWordByte := func(char byte) bool {
		return 'a' <= char && char <= 'z' || '0' <= char && char <= '9' || char == '_'
	}
	for index := 0; index < len(clause); index++ {
		// 字母串以一个小写字母开始，前面是开头或不是小写字母、数字、下划线
		if clause[index] < 'a' || clause[index] > 'z' || index > 0 && latinWordByte(clause[index-1]) {
			continue
		}
		// 逐对数「干扰符 + 字母」：重复到第 k 对（k 至少为 2）之后是开头结尾或不是小写字母、数字、下划线时命中；
		// 下划线本身也是干扰符，所以后面的对数再多也要逐对看，不能一概而论
		repeats, next := 0, index+1
		for next < len(clause) {
			char, size := utf8.DecodeRuneInString(clause[next:])
			if !isObfuscator(char) || next+size >= len(clause) || clause[next+size] < 'a' || clause[next+size] > 'z' {
				break
			}
			repeats, next = repeats+1, next+size+1
			if repeats < 2 {
				continue
			}
			if next >= len(clause) {
				return true
			}
			if following, _ := utf8.DecodeRuneInString(clause[next:]); following >= utf8.RuneSelf || !latinWordByte(clause[next]) {
				return true
			}
		}
	}
	return false
}

// leetChanges 判断子句里有没有会被还原的 Leet 词，口径同 nsfwLeetTokenRe 配合 decodeLeetToken
func leetChanges(text string) bool {
	for start := 0; start < len(text); {
		if !isLeetByte(text[start]) {
			start++
			continue
		}
		end := start
		for end < len(text) && isLeetByte(text[end]) {
			end++
		}
		// 正则从左到右每取至多 maxLeetToken 个字符，不足 minLeetToken 个的不取
		for from := start; end-from >= minLeetToken; from += maxLeetToken {
			if leetChangesToken(text[from:min(from+maxLeetToken, end)]) {
				return true
			}
		}
		start = end
	}
	return false
}

func isLeetByte(char byte) bool {
	return 'a' <= char && char <= 'z' || '0' <= char && char <= '9' || char == '@' || char == '$'
}

// leetChangesToken 判断 Leet 词 tok 是否会被还原：字母与 Leet 字符混在一起，且不是保留的词或带保留前缀
func leetChangesToken(tok string) bool {
	if tok == "r18" || strings.HasPrefix(tok, "utf") || strings.HasPrefix(tok, "sha") ||
		strings.HasPrefix(tok, "base") || strings.HasPrefix(tok, "http") || strings.HasPrefix(tok, "es") {
		return false
	}
	hasAlpha, hasLeet := false, false
	for i := 0; i < len(tok); i++ {
		ch := tok[i]
		if ch >= 'a' && ch <= 'z' {
			hasAlpha = true
		} else if ch == '0' || ch == '1' || ch == '3' || ch == '4' || ch == '5' || ch == '7' || ch == '@' || ch == '$' {
			hasLeet = true
		}
	}
	return hasAlpha && hasLeet
}

func decodeLeetToken(tok string) string {
	if !leetChangesToken(tok) {
		return tok
	}
	buf := make([]byte, len(tok))
	for i := 0; i < len(tok); i++ {
		switch tok[i] {
		case '0':
			buf[i] = 'o'
		case '1':
			buf[i] = 'i'
		case '3':
			buf[i] = 'e'
		case '4', '@':
			buf[i] = 'a'
		case '5', '$':
			buf[i] = 's'
		case '7':
			buf[i] = 't'
		default:
			buf[i] = tok[i]
		}
	}
	return string(buf)
}

func isInvisibleChar(r rune) bool {
	return (r >= 0x200B && r <= 0x200F) ||
		(r >= 0x202A && r <= 0x202E) ||
		(r >= 0x2060 && r <= 0x206F) ||
		(r >= 0xFE00 && r <= 0xFE0F) ||
		r == 0xFEFF || r == 0x00AD || r == 0x034F
}

func isSentencePunct(r rune) bool {
	switch r {
	case '\n', '\r', '\t', '，', '。', '！', '？', '；', '：', '、',
		'（', '）', '【', '】', '《', '》', '「', '」', '『', '』', '“', '”', '‘', '’',
		',', ';', ':', '!', '?', '(', ')', '[', ']', '{', '}', '<', '>', '"', '\'':
		return true
	}
	return false
}

func isClauseStop(r rune) bool {
	switch r {
	case '\n', '\r', '，', '。', '！', '？', '；', '：', ',', ';', ':', '!', '?':
		return true
	}
	return false
}

// isNSFWModerationOrNegated 在同一分句的局部窗口内判断是否处于否定、屏蔽或审核防控语境
func isNSFWModerationOrNegated(text string, matchStart, matchEnd int) bool {
	prefixStart := matchStart
	for count := 0; prefixStart > 0 && count < 24; count++ {
		r, size := utf8.DecodeLastRuneInString(text[:prefixStart])
		if isClauseStop(r) {
			break
		}
		prefixStart -= size
	}
	if prefix := text[prefixStart:matchStart]; prefix != "" && nsfwNegationPrefixRe.MatchString(prefix) {
		return true
	}
	suffixEnd := matchEnd
	for count := 0; suffixEnd < len(text) && count < 18; count++ {
		r, size := utf8.DecodeRuneInString(text[suffixEnd:])
		if isClauseStop(r) {
			break
		}
		suffixEnd += size
	}
	if suffix := text[matchEnd:suffixEnd]; suffix != "" && nsfwModerationSuffixRe.MatchString(suffix) {
		return true
	}
	return false
}

// isTechIdentifierContext 检测短英文词是否以点号/下划线/美元符贴合典型技术命名（如 user.sex / nsfw_filter）
func isTechIdentifierContext(text string, start, end int) bool {
	if start > 0 {
		prev := text[start-1]
		if prev == '.' || prev == '_' || prev == '$' {
			return true
		}
	}
	if end < len(text) {
		next := text[end]
		if next == '_' {
			return true
		}
	}
	return false
}

type textSpan struct {
	text   string
	inCode bool
}

// splitCodeSpans 按 Markdown 围栏拆分文本，并对伪装为代码块的纯自然语言长段不做降权标记
func splitCodeSpans(text string) []textSpan {
	if !strings.Contains(text, "```") && !strings.Contains(text, "~~~") {
		return []textSpan{{text: text, inCode: false}}
	}
	lines := strings.Split(text, "\n")
	var spans []textSpan
	var buf []string
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	fenceLang := ""

	flush := func(isCode bool) {
		if len(buf) == 0 {
			return
		}
		joined := strings.Join(buf, "\n")
		if strings.TrimSpace(joined) != "" {
			spans = append(spans, textSpan{text: joined, inCode: isCode})
		}
		buf = buf[:0]
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inFence {
			if ch, n, lang, ok := parseFenceOpen(trimmed); ok {
				flush(false)
				inFence = true
				fenceChar = ch
				fenceLen = n
				fenceLang = lang
				continue
			}
			buf = append(buf, line)
			continue
		}
		if isFenceClose(trimmed, fenceChar, fenceLen) {
			body := strings.Join(buf, "\n")
			flush(isGenuineCodeBlock(fenceLang, body))
			inFence = false
			fenceChar = 0
			fenceLen = 0
			fenceLang = ""
			continue
		}
		buf = append(buf, line)
	}
	// 未闭合围栏视为正文，防止单个开头反引号逃逸全部检测
	flush(false)
	if len(spans) == 0 {
		return []textSpan{{text: text, inCode: false}}
	}
	return spans
}

func parseFenceOpen(trimmed string) (ch byte, count int, lang string, ok bool) {
	if len(trimmed) < 3 {
		return 0, 0, "", false
	}
	if trimmed[0] != '`' && trimmed[0] != '~' {
		return 0, 0, "", false
	}
	ch = trimmed[0]
	for count < len(trimmed) && trimmed[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0, "", false
	}
	rest := strings.TrimSpace(trimmed[count:])
	if fields := strings.Fields(rest); len(fields) > 0 {
		lang = strings.ToLower(fields[0])
	}
	return ch, count, lang, true
}

func isFenceClose(trimmed string, ch byte, minLen int) bool {
	if len(trimmed) < minLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

func isGenuineCodeBlock(lang, body string) bool {
	if nsfwProseFenceLangs[lang] {
		return false
	}
	runes := len([]rune(body))
	lines := strings.Split(body, "\n")
	nonEmpty, codeLines := 0, 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		nonEmpty++
		if nsfwCodeLineRe.MatchString(line) {
			codeLines++
		}
	}
	if nonEmpty == 0 {
		return false
	}
	ratio := float64(codeLines) / float64(nonEmpty)
	if nsfwCodeFenceLangs[lang] {
		// 防绕过：超长纯自然语言假冒代码语言标签时不降权
		if runes > 400 && ratio < 0.15 {
			return false
		}
		return true
	}
	if runes <= 400 {
		return ratio >= 0.25
	}
	return ratio >= 0.35
}

// findKeywordLocations 返回词条在文本中的全部出现；文本里没有它的字节对时不必搜
func findKeywordLocations(kw compiledNSFWKeyword, search *searchText) [][2]int {
	text := search.raw
	if absent(&search.rawPairs, text, kw.normTerm) {
		return nil
	}
	var out [][2]int
	offset := 0
	termLen := len(kw.normTerm)
	for offset < len(text) {
		idx := strings.Index(text[offset:], kw.normTerm)
		if idx < 0 {
			break
		}
		start := offset + idx
		end := start + termLen
		offset = end
		if kw.wordBound {
			if start > 0 && isASCIIWordByte(text[start-1]) {
				continue
			}
			if end < len(text) {
				next := text[end]
				if isASCIIWordByte(next) || (kw.normTerm[termLen-1] == '+' && next == '+') {
					continue
				}
			}
		}
		out = append(out, [2]int{start, end})
	}
	return out
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return len(s) > 0
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func buildRuneTrigramSet(runes []rune) map[uint64]struct{} {
	if len(runes) < 3 {
		return nil
	}
	out := make(map[uint64]struct{}, len(runes)-2)
	for i := 0; i+3 <= len(runes); i++ {
		key := (uint64(runes[i]&0x1FFFFF) << 42) | (uint64(runes[i+1]&0x1FFFFF) << 21) | uint64(runes[i+2]&0x1FFFFF)
		out[key] = struct{}{}
	}
	return out
}

func trigramJaccard(a, b map[uint64]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	small, large := a, b
	if len(small) > len(large) {
		small, large = large, small
	}
	inter := 0
	for k := range small {
		if _, ok := large[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func summarizeMatchedTerms(matched []NSFWMatchedTerm, score int) string {
	if len(matched) == 0 {
		return fmt.Sprintf("score:%d", score)
	}
	limit := min(len(matched), 4)
	parts := make([]string, 0, limit)
	for i := range limit {
		parts = append(parts, fmt.Sprintf("%s+%d", matched[i].Term, matched[i].EffectiveWeight))
	}
	if len(matched) > limit {
		parts = append(parts, fmt.Sprintf("+%d项", len(matched)-limit))
	}
	return fmt.Sprintf("%s (%d分)", strings.Join(parts, ", "), score)
}

func firstMatchedTerm(matched []NSFWMatchedTerm) string {
	if len(matched) == 0 {
		return ""
	}
	return matched[0].Term
}
