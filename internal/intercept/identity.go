package intercept

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// ClientIdentitiesFile 是数据目录中保存客户端身份白名单的文件名
	ClientIdentitiesFile = "client-identities.json"

	// maxClientIdentities 是身份白名单的条数上限
	maxClientIdentities = 200
	// maxIdentitySentenceRunes 是单条身份句的字符数上限
	maxIdentitySentenceRunes = 4000
	// minIdentitySentenceRunes 是单条身份句的字符数下限，过短的句子会把门放得太宽
	minIdentitySentenceRunes = 10
)

// ClientIdentity 是客户端身份白名单中的一条：客户端名称与它在原始系统提示中声明身份的完整句子
type ClientIdentity struct {
	Name     string `json:"name"`
	Sentence string `json:"sentence"`
}

// builtinClientIdentities 是出厂默认允许的 Antigravity 身份句：两种 Hub 对话身份文案与 Tab 身份
var builtinClientIdentities = []ClientIdentity{
	{Name: "Antigravity", Sentence: "You are Antigravity, a powerful agentic AI assistant designed by the Google Deepmind team."},
	{Name: "Antigravity", Sentence: "You are Antigravity, a powerful agentic AI coding assistant designed by the Google Deepmind team working on Advanced Agentic Coding."},
	{Name: "Antigravity (Tab)", Sentence: "You are Antigravity Agent, a powerful agentic AI coding assistant designed by the Google engineering team."},
}

// BuiltinClientIdentities 返回出厂默认身份白名单副本
func BuiltinClientIdentities() []ClientIdentity {
	return slices.Clone(builtinClientIdentities)
}

// clientIdentityFile 是落盘到 client-identities.json 的白名单配置
// Identities 为 nil 表示尚未定制，使用出厂默认；非 nil（含空切片）以本地列表为准
type clientIdentityFile struct {
	Identities *[]ClientIdentity `json:"identities,omitempty"`
}

// ClientIdentityView 是管理端读取与展示身份白名单的完整视图
type ClientIdentityView struct {
	Identities []ClientIdentity `json:"identities"`
	Defaults   []ClientIdentity `json:"defaults"`
	// Customized 表示本地列表已取代出厂默认
	Customized bool `json:"customized"`
	// Mode 是准入模式：off、observe 或 enforce
	Mode string `json:"mode"`
}

// normalizedIdentityText 返回身份匹配使用的文本：合并空白为单个空格、去掉首尾空白并转为小写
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

// clientIdentityDigest 返回白名单内容的摘要，用于待审记录在名单变化后重算
func clientIdentityDigest(list []ClientIdentity) string {
	hash := sha256.New()
	for _, item := range list {
		hash.Write([]byte(normalizedIdentityText(item.Sentence)))
		hash.Write([]byte{0})
	}
	return "identity:" + hex.EncodeToString(hash.Sum(nil)[:16])
}

// loadClientIdentities 读取白名单文件；文件不存在或尚未定制时使用出厂默认，path 为空时只用内存默认
func loadClientIdentities(path string) ([]ClientIdentity, bool, error) {
	if path == "" {
		return BuiltinClientIdentities(), false, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return BuiltinClientIdentities(), false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("读取客户端身份白名单: %w", err)
	}
	var stored clientIdentityFile
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, false, fmt.Errorf("解析客户端身份白名单: %w", err)
	}
	if stored.Identities == nil {
		return BuiltinClientIdentities(), false, nil
	}
	list, err := normalizeClientIdentities(*stored.Identities)
	if err != nil {
		return nil, false, fmt.Errorf("客户端身份白名单: %w", err)
	}
	return list, true, nil
}

// saveClientIdentities 原子写入白名单文件
func saveClientIdentities(path string, list []ClientIdentity) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeJSONAtomic(path, clientIdentityFile{Identities: &list})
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

// GetClientIdentities 返回客户端身份白名单、出厂默认与当前准入模式
func (e *Engine) GetClientIdentities() ClientIdentityView {
	if e == nil {
		return ClientIdentityView{Identities: BuiltinClientIdentities(), Defaults: BuiltinClientIdentities(), Mode: ClientPromptOff}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.clientIdentityViewLocked()
}

// clientIdentityViewLocked 组装白名单视图，调用方持有 mu
func (e *Engine) clientIdentityViewLocked() ClientIdentityView {
	mode := e.policy.ClientPrompt
	if mode != ClientPromptObserve && mode != ClientPromptEnforce {
		mode = ClientPromptOff
	}
	return ClientIdentityView{
		Identities: slices.Clone(e.identities),
		Defaults:   BuiltinClientIdentities(),
		Customized: e.identityCustomized,
		Mode:       mode,
	}
}

// SaveClientIdentities 校验、原子保存并热更新身份白名单；空列表表示没有任何身份获准
func (e *Engine) SaveClientIdentities(raw []ClientIdentity) (ClientIdentityView, error) {
	if e == nil {
		return ClientIdentityView{}, fmt.Errorf("风控引擎未启用")
	}
	list, err := normalizeClientIdentities(raw)
	if err != nil {
		return ClientIdentityView{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := saveClientIdentities(e.identityPath, list); err != nil {
		return ClientIdentityView{}, fmt.Errorf("保存客户端身份白名单失败: %w", err)
	}
	e.identities, e.identityCustomized = list, true
	e.identityDigest = clientIdentityDigest(list)
	return e.clientIdentityViewLocked(), nil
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

// Admit 执行客户端准入：按原始系统提示的身份声明与身份白名单判定，未获准时写入待审清单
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
	if _, ok := matchClientIdentity(e.identities, system); ok {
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
