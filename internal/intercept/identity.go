package intercept

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// ClientIdentitiesFile 是数据目录中保存客户端身份白名单与准入 UA 豁免配置的文件名
	ClientIdentitiesFile = "client-identities.json"

	// maxClientIdentities 是身份白名单的条数上限
	maxClientIdentities = 200
	// maxIdentitySentenceRunes 是单条身份句的字符数上限
	maxIdentitySentenceRunes = 4000
	// minIdentitySentenceRunes 是单条身份句的字符数下限，过短的句子会把门放得太宽
	minIdentitySentenceRunes = 10

	// maxUABypassKeywords 是豁免触发词的条数上限
	maxUABypassKeywords = 100
	// maxUABypassKeywordRunes 是单条豁免触发词的字符数上限
	maxUABypassKeywordRunes = 200
)

// standardAntigravityUAPattern 匹配现行标准 Antigravity 官方语言服务 UA（Hub 与 IDE），不锁死具体版本号与构建号
var standardAntigravityUAPattern = regexp.MustCompile(
	`^antigravity/(?:hub/\d+(?:\.\d+)+ \(aidev_client; os_type=(?:windows|darwin|linux); arch=(?:amd64|arm64); cl=\d+\)|ide/\d+(?:\.\d+)+ \(aidev_client; os_type=(?:windows|darwin|linux); arch=(?:amd64|arm64)\))$`,
)

// IsStandardAntigravityUA 报告请求的 User-Agent 是否符合现行标准 Antigravity 官方语言服务格式
func IsStandardAntigravityUA(userAgent string) bool {
	return standardAntigravityUAPattern.MatchString(strings.TrimSpace(userAgent))
}

// ClientIdentity 是客户端身份白名单中的一条：客户端名称与它在原始系统提示中声明身份的完整句子
type ClientIdentity struct {
	Name     string `json:"name"`
	Sentence string `json:"sentence"`
}

// ClientUABypass 是准入 UA 豁免配置：开启后，标准 Antigravity UA 且原始系统提示不含任一豁免触发词的请求跳过客户端准入
type ClientUABypass struct {
	Enabled  bool     `json:"enabled"`
	Keywords []string `json:"keywords"`
}

// ClientAdmissionResult 描述一次客户端准入判定或试匹配的完整结果
type ClientAdmissionResult struct {
	// Admitted 表示请求是否通过客户端准入（命中准入 UA 豁免或命中身份白名单）
	Admitted bool `json:"admitted"`
	// Matched 表示原始系统提示是否命中客户端身份白名单
	Matched bool `json:"matched"`
	// Identity 是命中的白名单身份条目
	Identity ClientIdentity `json:"identity"`
	// UAMatched 表示请求的 User-Agent 是否符合标准 Antigravity 格式
	UAMatched bool `json:"ua_matched"`
	// UABypassed 表示本次是否因命中准入 UA 豁免而跳过身份白名单判定
	UABypassed bool `json:"ua_bypassed"`
	// TriggerKeyword 在开启 UA 豁免且标准 UA 命中触发词取消豁免时，记录命中的词
	TriggerKeyword string `json:"trigger_keyword,omitempty"`
}

// builtinClientIdentities 是出厂默认允许的 Antigravity 身份句：两种 Hub 对话身份文案与 Tab 身份
var builtinClientIdentities = []ClientIdentity{
	{Name: "Antigravity", Sentence: "You are Antigravity, a powerful agentic AI assistant designed by the Google Deepmind team."},
	{Name: "Antigravity", Sentence: "You are Antigravity, a powerful agentic AI coding assistant designed by the Google Deepmind team working on Advanced Agentic Coding."},
	{Name: "Antigravity (Tab)", Sentence: "You are Antigravity Agent, a powerful agentic AI coding assistant designed by the Google engineering team."},
}

// builtinUABypassKeywords 是准入 UA 豁免出厂默认预置的豁免触发词
var builtinUABypassKeywords = []string{"You are"}

// BuiltinClientIdentities 返回出厂默认身份白名单副本
func BuiltinClientIdentities() []ClientIdentity {
	return slices.Clone(builtinClientIdentities)
}

// BuiltinUABypassKeywords 返回出厂默认豁免触发词副本
func BuiltinUABypassKeywords() []string {
	return slices.Clone(builtinUABypassKeywords)
}

// DefaultClientUABypass 返回默认关闭、预置默认触发词的准入 UA 豁免配置
func DefaultClientUABypass() ClientUABypass {
	return ClientUABypass{
		Enabled:  false,
		Keywords: BuiltinUABypassKeywords(),
	}
}

// clientUABypassFile 是落盘到 client-identities.json 的准入 UA 豁免配置
// Keywords 为 nil 表示尚未定制，使用出厂默认；非 nil（含空切片）以本地列表为准
type clientUABypassFile struct {
	Enabled  bool      `json:"enabled"`
	Keywords *[]string `json:"keywords,omitempty"`
}

// clientIdentityFile 是落盘到 client-identities.json 的白名单与准入 UA 豁免配置
// Identities 为 nil 表示尚未定制，使用出厂默认；非 nil（含空切片）以本地列表为准
type clientIdentityFile struct {
	Identities *[]ClientIdentity   `json:"identities,omitempty"`
	UABypass   *clientUABypassFile `json:"ua_bypass,omitempty"`
}

// ClientIdentityView 是管理端读取与展示客户端准入配置的完整视图
type ClientIdentityView struct {
	Identities []ClientIdentity `json:"identities"`
	Defaults   []ClientIdentity `json:"defaults"`
	// Customized 表示本地身份白名单已取代出厂默认
	Customized bool `json:"customized"`
	// Mode 是准入模式：off、observe 或 enforce
	Mode string `json:"mode"`
	// UABypass 是准入 UA 豁免的当前生效配置
	UABypass ClientUABypass `json:"ua_bypass"`
	// UABypassDefaults 是出厂默认豁免触发词
	UABypassDefaults []string `json:"ua_bypass_defaults"`
	// UABypassCustomized 表示本地豁免触发词已取代出厂默认
	UABypassCustomized bool `json:"ua_bypass_customized"`
}

// normalizedIdentityText 返回身份匹配与触发词匹配使用的文本：合并空白为单个空格、去掉首尾空白并转为小写
func normalizedIdentityText(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

// normalizeClientIdentities 校验并归一化白名单条目，丢弃空行
func normalizeClientIdentities(raw []ClientIdentity) ([]ClientIdentity, error) {
	if len(raw) > maxClientIdentities {
		return nil, fmt.Errorf("客户端身份白名单最多 %d 条", maxClientIdentities)
	}
	out := make([]ClientIdentity, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for index, item := range raw {
		// 保存时合并空白但保留原有大小写，匹配时再统一转小写
		sentence := strings.Join(strings.Fields(item.Sentence), " ")
		if sentence == "" {
			if strings.TrimSpace(item.Name) == "" {
				continue
			}
			return nil, fmt.Errorf("第 %d 条身份缺少身份句", index+1)
		}
		if utf8.RuneCountInString(sentence) < minIdentitySentenceRunes {
			return nil, fmt.Errorf("第 %d 条身份句少于 %d 个字符", index+1, minIdentitySentenceRunes)
		}
		if utf8.RuneCountInString(sentence) > maxIdentitySentenceRunes {
			return nil, fmt.Errorf("第 %d 条身份句超过 %d 个字符", index+1, maxIdentitySentenceRunes)
		}
		key := strings.ToLower(sentence)
		if seen[key] {
			continue
		}
		seen[key] = true
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = "Custom"
		}
		out = append(out, ClientIdentity{Name: name, Sentence: sentence})
	}
	return out, nil
}

// normalizeUABypassKeywords 校验并归一化豁免触发词列表，丢弃空行并忽略大小写去重
func normalizeUABypassKeywords(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for index, item := range raw {
		keyword := strings.Join(strings.Fields(item), " ")
		if keyword == "" {
			continue
		}
		if utf8.RuneCountInString(keyword) > maxUABypassKeywordRunes {
			return nil, fmt.Errorf("第 %d 条豁免触发词超过 %d 个字符", index+1, maxUABypassKeywordRunes)
		}
		key := strings.ToLower(keyword)
		if seen[key] {
			continue
		}
		if len(out) >= maxUABypassKeywords {
			return nil, fmt.Errorf("豁免触发词最多 %d 条", maxUABypassKeywords)
		}
		seen[key] = true
		out = append(out, keyword)
	}
	return out, nil
}

// clientIdentityDigest 返回白名单内容的摘要，用于待审记录在名单变化后重算
func clientIdentityDigest(list []ClientIdentity) string {
	hash := sha256.New()
	for _, item := range list {
		hash.Write([]byte(normalizedIdentityText(item.Sentence)))
		hash.Write([]byte{0})
	}
	return "identity:" + hex.EncodeToString(hash.Sum(nil)[:16])
}

type loadedClientAdmission struct {
	identities         []ClientIdentity
	identityCustomized bool
	uaBypass           ClientUABypass
	uaBypassSaved      bool
	uaBypassCustomized bool
}

// loadClientIdentities 读取白名单与 UA 豁免配置文件；文件不存在或对应段尚未定制时使用出厂默认，path 为空时只用内存默认
func loadClientIdentities(path string) (loadedClientAdmission, error) {
	defaults := loadedClientAdmission{
		identities: BuiltinClientIdentities(),
		uaBypass:   DefaultClientUABypass(),
	}
	if path == "" {
		return defaults, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return loadedClientAdmission{}, fmt.Errorf("读取客户端身份白名单: %w", err)
	}
	var stored clientIdentityFile
	if err := json.Unmarshal(raw, &stored); err != nil {
		return loadedClientAdmission{}, fmt.Errorf("解析客户端身份白名单: %w", err)
	}
	loaded := defaults
	if stored.Identities != nil {
		list, err := normalizeClientIdentities(*stored.Identities)
		if err != nil {
			return loadedClientAdmission{}, fmt.Errorf("客户端身份白名单: %w", err)
		}
		loaded.identities = list
		loaded.identityCustomized = true
	}
	if stored.UABypass != nil {
		loaded.uaBypassSaved = true
		loaded.uaBypass.Enabled = stored.UABypass.Enabled
		if stored.UABypass.Keywords != nil {
			keywords, err := normalizeUABypassKeywords(*stored.UABypass.Keywords)
			if err != nil {
				return loadedClientAdmission{}, fmt.Errorf("准入 UA 豁免触发词: %w", err)
			}
			loaded.uaBypass.Keywords = keywords
			loaded.uaBypassCustomized = true
		}
	}
	return loaded, nil
}

// saveClientAdmissionFile 原子写入客户端准入配置文件，保留未定制段的 nil 语义
func saveClientAdmissionFile(path string, state loadedClientAdmission) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var payload clientIdentityFile
	if state.identityCustomized {
		list := slices.Clone(state.identities)
		if list == nil {
			list = []ClientIdentity{}
		}
		payload.Identities = &list
	}
	if state.uaBypassSaved {
		bypass := &clientUABypassFile{Enabled: state.uaBypass.Enabled}
		if state.uaBypassCustomized {
			keywords := slices.Clone(state.uaBypass.Keywords)
			if keywords == nil {
				keywords = []string{}
			}
			bypass.Keywords = &keywords
		}
		payload.UABypass = bypass
	}
	return writeJSONAtomic(path, payload)
}

// matchClientIdentity 返回 list 中第一条被原始系统提示命中的身份，忽略大小写并归一化空白
func matchClientIdentity(list []ClientIdentity, system string) (ClientIdentity, bool) {
	text := normalizedIdentityText(system)
	if text == "" {
		return ClientIdentity{}, false
	}
	for _, item := range list {
		if sentence := normalizedIdentityText(item.Sentence); sentence != "" && strings.Contains(text, sentence) {
			return item, true
		}
	}
	return ClientIdentity{}, false
}

// containsBypassKeyword 在已归一化（小写、空白折叠）的系统提示中匹配已归一化触发词
// 首尾为 ASCII 字母/数字/下划线时要求词边界，非 ASCII 边缘退化为普通包含匹配以兼容中文词
func containsBypassKeyword(text, needle string) bool {
	if text == "" || needle == "" || len(needle) > len(text) {
		return false
	}
	needLeft := isASCIIWordByte(needle[0])
	needRight := isASCIIWordByte(needle[len(needle)-1])
	for offset := 0; offset <= len(text)-len(needle); {
		idx := strings.Index(text[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)
		leftOK := !needLeft || start == 0 || !isASCIIWordByte(text[start-1])
		rightOK := !needRight || end == len(text) || !isASCIIWordByte(text[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
	return false
}

// matchUABypassTrigger 返回原始系统提示命中的第一条豁免触发词
func matchUABypassTrigger(keywords []string, system string) (string, bool) {
	text := normalizedIdentityText(system)
	if text == "" {
		return "", false
	}
	for _, kw := range keywords {
		if needle := normalizedIdentityText(kw); needle != "" && containsBypassKeyword(text, needle) {
			return kw, true
		}
	}
	return "", false
}

// evaluateClientAdmission 执行一次完整的客户端准入判定：先检查准入 UA 豁免，未豁免时回落到身份白名单
func evaluateClientAdmission(identities []ClientIdentity, uaBypass ClientUABypass, userAgent, system string) ClientAdmissionResult {
	uaMatched := IsStandardAntigravityUA(userAgent)
	result := ClientAdmissionResult{UAMatched: uaMatched}
	if uaBypass.Enabled && uaMatched {
		if kw, hit := matchUABypassTrigger(uaBypass.Keywords, system); hit {
			result.TriggerKeyword = kw
		} else {
			result.Admitted = true
			result.UABypassed = true
			return result
		}
	}
	if match, ok := matchClientIdentity(identities, system); ok {
		result.Admitted = true
		result.Matched = true
		result.Identity = match
	}
	return result
}

// identityDigestValue 返回当前身份白名单的摘要
func (e *Engine) identityDigestValue() string {
	if e == nil {
		return ""
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.identityDigest
}

// identityRecognized 判断一份原始系统提示是否被当前身份白名单命中
func (e *Engine) identityRecognized(system string) bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	_, ok := matchClientIdentity(e.identities, system)
	return ok
}

// GetClientIdentities 返回客户端身份白名单、出厂默认、准入 UA 豁免与当前准入模式
func (e *Engine) GetClientIdentities() ClientIdentityView {
	if e == nil {
		return ClientIdentityView{
			Identities:       BuiltinClientIdentities(),
			Defaults:         BuiltinClientIdentities(),
			Mode:             ClientPromptOff,
			UABypass:         DefaultClientUABypass(),
			UABypassDefaults: BuiltinUABypassKeywords(),
		}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.clientIdentityViewLocked()
}

// clientIdentityViewLocked 组装客户端准入配置视图，调用方持有 mu
func (e *Engine) clientIdentityViewLocked() ClientIdentityView {
	mode := e.policy.ClientPrompt
	if mode != ClientPromptObserve && mode != ClientPromptEnforce {
		mode = ClientPromptOff
	}
	keywords := slices.Clone(e.uaBypass.Keywords)
	if keywords == nil {
		keywords = []string{}
	}
	return ClientIdentityView{
		Identities:         slices.Clone(e.identities),
		Defaults:           BuiltinClientIdentities(),
		Customized:         e.identityCustomized,
		Mode:               mode,
		UABypass:           ClientUABypass{Enabled: e.uaBypass.Enabled, Keywords: keywords},
		UABypassDefaults:   BuiltinUABypassKeywords(),
		UABypassCustomized: e.uaBypassCustomized,
	}
}

// SaveClientAdmission 校验、原子保存并热更新客户端身份白名单与/或准入 UA 豁免配置；任一参数为 nil 时保持现有值
func (e *Engine) SaveClientAdmission(rawIdentities *[]ClientIdentity, rawBypass *ClientUABypass) (ClientIdentityView, error) {
	if e == nil {
		return ClientIdentityView{}, fmt.Errorf("风控引擎未启用")
	}
	var (
		nextIdentities []ClientIdentity
		hasIdentities  bool
		nextBypass     ClientUABypass
		hasBypass      bool
		err            error
	)
	if rawIdentities != nil {
		nextIdentities, err = normalizeClientIdentities(*rawIdentities)
		if err != nil {
			return ClientIdentityView{}, err
		}
		hasIdentities = true
	}
	if rawBypass != nil {
		keywords, err := normalizeUABypassKeywords(rawBypass.Keywords)
		if err != nil {
			return ClientIdentityView{}, err
		}
		nextBypass = ClientUABypass{Enabled: rawBypass.Enabled, Keywords: keywords}
		hasBypass = true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	nextState := loadedClientAdmission{
		identities:         e.identities,
		identityCustomized: e.identityCustomized,
		uaBypass:           e.uaBypass,
		uaBypassSaved:      e.uaBypassSaved,
		uaBypassCustomized: e.uaBypassCustomized,
	}
	if hasIdentities {
		nextState.identities = nextIdentities
		nextState.identityCustomized = true
	}
	if hasBypass {
		nextState.uaBypass = nextBypass
		nextState.uaBypassSaved = true
		nextState.uaBypassCustomized = true
	}
	if err := saveClientAdmissionFile(e.identityPath, nextState); err != nil {
		return ClientIdentityView{}, fmt.Errorf("保存客户端准入配置失败: %w", err)
	}
	e.identities = nextState.identities
	e.identityCustomized = nextState.identityCustomized
	e.uaBypass = nextState.uaBypass
	e.uaBypassSaved = nextState.uaBypassSaved
	e.uaBypassCustomized = nextState.uaBypassCustomized
	if hasIdentities {
		e.identityDigest = clientIdentityDigest(nextState.identities)
	}
	return e.clientIdentityViewLocked(), nil
}

// SaveClientIdentities 校验、原子保存并热更新身份白名单；空列表表示没有任何身份获准
func (e *Engine) SaveClientIdentities(raw []ClientIdentity) (ClientIdentityView, error) {
	list := raw
	if list == nil {
		list = []ClientIdentity{}
	}
	return e.SaveClientAdmission(&list, nil)
}

// SaveClientUABypass 校验、原子保存并热更新准入 UA 豁免配置；空触发词列表表示所有标准反重力 UA 直接豁免
func (e *Engine) SaveClientUABypass(raw ClientUABypass) (ClientIdentityView, error) {
	if raw.Keywords == nil {
		raw.Keywords = []string{}
	}
	return e.SaveClientAdmission(nil, &raw)
}

// TestClientIdentities 用给定的候选名单试匹配一段原始系统提示，不保存任何配置
func (e *Engine) TestClientIdentities(system string, raw []ClientIdentity) (ClientIdentity, bool, error) {
	list, err := normalizeClientIdentities(raw)
	if err != nil {
		return ClientIdentity{}, false, err
	}
	match, ok := matchClientIdentity(list, system)
	return match, ok, nil
}

// TestClientAdmission 用给定或当前的身份白名单与准入 UA 豁免试匹配一次请求，不保存任何配置
func (e *Engine) TestClientAdmission(userAgent, system string, rawIdentities *[]ClientIdentity, rawBypass *ClientUABypass) (ClientAdmissionResult, error) {
	var (
		list   []ClientIdentity
		bypass ClientUABypass
		err    error
	)
	if rawIdentities != nil {
		list, err = normalizeClientIdentities(*rawIdentities)
		if err != nil {
			return ClientAdmissionResult{}, err
		}
	}
	if rawBypass != nil {
		keywords, err := normalizeUABypassKeywords(rawBypass.Keywords)
		if err != nil {
			return ClientAdmissionResult{}, err
		}
		bypass = ClientUABypass{Enabled: rawBypass.Enabled, Keywords: keywords}
	}
	if rawIdentities == nil || rawBypass == nil {
		if e != nil {
			e.mu.RLock()
			if rawIdentities == nil {
				list = slices.Clone(e.identities)
			}
			if rawBypass == nil {
				bypass = ClientUABypass{Enabled: e.uaBypass.Enabled, Keywords: slices.Clone(e.uaBypass.Keywords)}
			}
			e.mu.RUnlock()
		} else {
			if rawIdentities == nil {
				list = BuiltinClientIdentities()
			}
			if rawBypass == nil {
				bypass = DefaultClientUABypass()
			}
		}
	}
	return evaluateClientAdmission(list, bypass, userAgent, system), nil
}

// AdmitGemini 不继承标准模式的开关、可编辑白名单和 UA 豁免，也不保存未命中的系统提示。
func AdmitGemini(system string, title bool) error {
	if _, ok := matchClientIdentity(builtinClientIdentities, system); !ok && !title {
		return &BlockedError{Kind: KindClientPrompt, Gate: GateClientPrompt, Keyword: clientPromptKeyword}
	}
	return nil
}

// Admit 执行客户端准入：开启准入 UA 豁免时先按标准 Antigravity UA 与触发词判定，未豁免时按原始系统提示的身份声明与身份白名单判定，未获准时写入待审清单
// 返回是否为内部评审可放行的观察命中：仅记录模式返回 false 且不报错；拦截模式返回 BlockedError
// 本判定不计设备违规，也不写入拒答缓存，且不受风控总开关影响
func (e *Engine) Admit(now time.Time, device ClientDevice, model, system string) (bool, error) {
	if e == nil {
		return true, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	mode := e.policy.ClientPrompt
	if mode != ClientPromptObserve && mode != ClientPromptEnforce {
		return true, nil
	}
	res := evaluateClientAdmission(e.identities, e.uaBypass, device.UserAgent, system)
	if res.Admitted {
		if res.UABypassed {
			slog.Debug("客户端准入命中 UA 豁免 | 模型="+model+" | 来源="+device.Label, "source", "service", "gate", GateClientPrompt, "detail", "ua-bypass")
		}
		return true, nil
	}
	// 空白系统提示没有可供审阅的身份文本，只拒绝，不写入待审清单
	if strings.TrimSpace(system) != "" {
		e.recordAdmissionMissLocked(now, system, model, device.Label)
	}
	if mode == ClientPromptObserve {
		return false, nil
	}
	return false, &BlockedError{Kind: KindClientPrompt, Gate: GateClientPrompt, Keyword: clientPromptKeyword}
}
