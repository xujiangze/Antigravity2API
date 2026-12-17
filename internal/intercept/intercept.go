package intercept

import (
	"cmp"
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/internal/sqlitedb"
)

const (
	// MaxActiveRefusals 是内存中参与 MinHash 近似比对的最大活跃拒答缓存条数
	MaxActiveRefusals = 10000
	// maxSystemCandidates 是内存中保留的无原因 429 待晋升客户端系统提示候选上限
	maxSystemCandidates = 2000
	// RetryDedupWindow 是同一设备对完全相同提示词自动重试时不重复累加违规记次的去重窗口
	RetryDedupWindow = time.Minute

	// 六道风控关卡标识（严格按执行顺序）
	GateDevice       = "device"
	GateDistill      = "distill"
	GateNSFW         = "nsfw"
	GateHardRegex    = "hard-regex"
	GateRefusal      = "refusal"
	GateClientPrompt = "client-prompt"

	// KindDeviceBanned 表示客户端设备处于封禁状态
	KindDeviceBanned = "device_banned"
	// KindDistill 表示请求命中蒸馏检测
	KindDistill = "distill_blocked"
	// KindNSFW 表示请求命中成人内容检测
	KindNSFW = "nsfw_blocked"
	// KindHardRegex 表示请求命中硬正则
	KindHardRegex = "hard_regex"
	// KindRefusalExact 表示请求命中拒答缓存的精确指纹
	KindRefusalExact = "refusal_exact"
	// KindRefusalSimilar 表示请求命中拒答缓存的近似签名
	KindRefusalSimilar = "refusal_similar"

	// TrackUser 表示针对用户轮正文的拒答缓存轨道
	TrackUser = "user"
	// TrackCombined 表示针对客户端系统提示与用户轮联合指纹的拒答缓存轨道
	TrackCombined = "combined"
	// TrackSystem 表示经两阶段异构确认后晋升的客户端系统提示拒答缓存轨道
	TrackSystem = "system"
)

// SimilarityChoices 是允许配置的近似拦截百分比阈值
var SimilarityChoices = []int{80, 85, 90, 95}

// Policy 定义存放在 .env 的前置风控标量策略；旧 HardRules* 字段仅在首次缺少 JSON 文件时用于自动迁移
type Policy struct {
	Enabled           bool
	RefusalEnabled    bool
	SimilarityEnabled bool
	Similarity        int
	DeviceBanEnabled  bool
	StrikeLimit       int
	StrikeWindow      time.Duration
	ExemptLoopback    bool
	HardRulesEnabled  bool
	HardRules         string
	// ClientPrompt 是第 6 关客户端识别的模式，见 ClientPromptOff；本关不受 Enabled 影响，空值同关闭
	ClientPrompt string
}

// DefaultPolicy 返回默认开启的前置风控策略
func DefaultPolicy() Policy {
	return Policy{
		Enabled:           true,
		RefusalEnabled:    true,
		SimilarityEnabled: true,
		Similarity:        90,
		DeviceBanEnabled:  true,
		StrikeLimit:       3,
		StrikeWindow:      24 * time.Hour,
		ExemptLoopback:    true,
		HardRulesEnabled:  true,
	}
}

// CheckInput 是一次前置风控检查所需的完整请求特征
type CheckInput struct {
	// MetadataOnly 禁止在拒答缓存、设备记次、封禁与命中记录中保存正文片段。
	MetadataOnly bool
	Device       ClientDevice
	Model        string
	// ClientPrompt 是第 6 关客户端识别的输入，见 ClientPrompt；为 nil 时视为请求没有系统提示
	ClientPrompt      *ClientPrompt
	SanitizedSystem   string
	SanitizedContents []antigravity.Content
	Suffix            string
	MaxOutputTokens   *int64
	ThinkingBudget    *int64
	ReasoningEffort   string
	HasTools          bool
	UserTurnCount     int
}

// TestInput 是管理端试跑检测接口的模拟请求参数
type TestInput struct {
	Model            string   `json:"model"`
	System           string   `json:"system"`
	User             string   `json:"user"`
	AssistantPrefill string   `json:"assistant_prefill,omitempty"`
	HistoryUsers     []string `json:"history_users,omitempty"`
	MaxOutputTokens  *int64   `json:"max_output_tokens,omitempty"`
	ThinkingBudget   *int64   `json:"thinking_budget,omitempty"`
	ReasoningEffort  string   `json:"reasoning_effort,omitempty"`
	HasTools         bool     `json:"has_tools"`
	DeviceID         string   `json:"device_id,omitempty"`
	UserAgent        string   `json:"user_agent,omitempty"`
}

// TestGateStep 描述试跑检测在单道关卡的判定结果
type TestGateStep struct {
	Gate            string             `json:"gate"`
	Status          string             `json:"status"`
	Detail          string             `json:"detail,omitempty"`
	Category        string             `json:"category,omitempty"`
	Layer           string             `json:"layer,omitempty"`
	Keyword         string             `json:"keyword,omitempty"`
	Rule            string             `json:"rule,omitempty"`
	Action          string             `json:"action,omitempty"`
	Shadow          bool               `json:"shadow,omitempty"`
	Score           int                `json:"score,omitempty"`
	MediumThreshold int                `json:"medium_threshold,omitempty"`
	HighThreshold   int                `json:"high_threshold,omitempty"`
	MatchedTerms    []NSFWMatchedTerm  `json:"matched_terms,omitempty"`
	ExemptedTerms   []NSFWExemptedTerm `json:"exempted_terms,omitempty"`
}

// Timing 是一次检查各阶段的耗时（微秒）：文本预处理、等待引擎锁与第 2 至 6 关
// 第 1 关设备封禁只查内存表，不单独计时；请求在某一关被拦下时其后各关为 0
type Timing struct {
	Prepare int64 `json:"prepare"`
	Wait    int64 `json:"wait"`
	Distill int64 `json:"distill"`
	NSFW    int64 `json:"nsfw"`
	Hard    int64 `json:"hard"`
	Refusal int64 `json:"refusal"`
	Client  int64 `json:"client"`
}

// TestResult 是管理端试跑检测的只读模拟输出
type TestResult struct {
	Blocked    bool           `json:"blocked"`
	Shadow     bool           `json:"shadow,omitempty"`
	Gate       string         `json:"gate,omitempty"`
	HTTPStatus int            `json:"http_status,omitempty"`
	Message    string         `json:"message,omitempty"`
	Action     string         `json:"action,omitempty"`
	Keyword    string         `json:"keyword,omitempty"`
	Rule       string         `json:"rule,omitempty"`
	Steps      []TestGateStep `json:"steps"`
	// Timing 是文本预处理与各关卡的耗时（微秒）
	Timing Timing `json:"timing"`
}

// BlockedError 表示请求在选号出站前被风控关卡拦截，公开协议默认映射为不可自动重试的 HTTP 400
type BlockedError struct {
	Kind       string
	Gate       string
	Track      string
	Reason     string
	Keyword    string
	Rule       string
	Similarity int
	Status     int
	CustomMsg  string
}

// Error 返回服务与请求账本记录的拦截原因（公开协议经 i18n 自动译为英文，用户自定义蒸馏文案原样透出）
func (e *BlockedError) Error() string {
	switch e.Kind {
	case KindDeviceBanned:
		if e.Reason != "" {
			return fmt.Sprintf("客户端设备已被封禁: %s", e.Reason)
		}
		return "客户端设备已被封禁"
	case KindDistill:
		return cmp.Or(strings.TrimSpace(e.CustomMsg), DefaultDistillMessage)
	case KindNSFW:
		return DefaultNSFWMessage
	case KindClientPrompt:
		return DefaultClientPromptMessage
	case KindHardRegex:
		if e.Reason != "" {
			return fmt.Sprintf("请求命中硬正则拦截: %s", e.Reason)
		}
		return "请求命中硬正则拦截"
	case KindRefusalSimilar:
		if e.Track == TrackSystem {
			return fmt.Sprintf("请求命中拒答缓存: 客户端系统提示与历史拒答内容相似（%d%%）", e.Similarity)
		}
		return fmt.Sprintf("请求命中拒答缓存: 与历史拒答提示词相似（%d%%）", e.Similarity)
	default:
		if e.Track == TrackSystem {
			return "请求命中拒答缓存: 客户端系统提示与历史拒答内容一致"
		}
		return "请求命中拒答缓存: 与历史拒答提示词完全一致"
	}
}

// HTTPStatus 返回拦截状态码，默认不可自动重试的 400；蒸馏关可配置 400–599
func (e *BlockedError) HTTPStatus() int {
	if e.Status >= 400 && e.Status <= 599 {
		return e.Status
	}
	return http.StatusBadRequest
}

// ErrorPhase 返回请求账本记录的错误阶段
func (e *BlockedError) ErrorPhase() string {
	return "intercept"
}

// ErrorCode 返回请求账本记录的细分拦截错误码
func (e *BlockedError) ErrorCode() string {
	return e.Kind
}

// InterceptVerdict 返回写入请求账本的结构化关卡判定三元组
func (e *BlockedError) InterceptVerdict() (gate, keyword, rule string) {
	return e.Gate, e.Keyword, e.Rule
}

// RefusalEntry 是拒答缓存中的一条记录
type RefusalEntry struct {
	Fingerprint  string    `json:"fingerprint"`
	Track        string    `json:"track"`
	Model        string    `json:"model"`
	Origin       string    `json:"origin"`
	Reason       string    `json:"reason"`
	Preview      string    `json:"preview"`
	HasSignature bool      `json:"has_signature"`
	HitCount     int64     `json:"hit_count"`
	CreatedAt    time.Time `json:"created_at"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	sig          *Signature
}

// DeviceBan 是已封禁的客户端设备记录
type DeviceBan struct {
	DeviceID    string    `json:"device_id"`
	Source      string    `json:"source"`
	Label       string    `json:"label"`
	Reason      string    `json:"reason"`
	Preview     string    `json:"preview"`
	StrikeCount int       `json:"strike_count"`
	HitCount    int64     `json:"hit_count"`
	Manual      bool      `json:"manual"`
	BannedAt    time.Time `json:"banned_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
}

// DeviceActivity 表示当前统计窗口内已有违规记次但尚未封禁的客户端设备
type DeviceActivity struct {
	DeviceID   string    `json:"device_id"`
	Source     string    `json:"source"`
	Label      string    `json:"label"`
	Strikes    int       `json:"strikes"`
	LastReason string    `json:"last_reason"`
	Preview    string    `json:"preview"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

// Overview 是管理端风控页的汇总状态与各关卡开关
type Overview struct {
	Enabled          bool `json:"enabled"`
	DeviceBanEnabled bool `json:"device_ban_enabled"`
	DistillEnabled   bool `json:"distill_enabled"`
	NSFWEnabled      bool `json:"nsfw_enabled"`
	NSFWShadow       bool `json:"nsfw_shadow"`
	HardRegexEnabled bool `json:"hard_regex_enabled"`
	RefusalEnabled   bool `json:"refusal_enabled"`
	// ClientPromptMode 是第 6 关客户端识别的模式：off、observe 或 enforce
	ClientPromptMode string `json:"client_prompt_mode"`
	// PromptMissCount 是待审清单中未被识别的客户端系统提示条数
	PromptMissCount       int   `json:"prompt_miss_count"`
	DistillRulesTotal     int   `json:"distill_rules_total"`
	DistillRulesEnabled   int   `json:"distill_rules_enabled"`
	DistillHardNeedles    int   `json:"distill_hard_needles"`
	DistillNeedles        int   `json:"distill_needles"`
	DistillFingerprints   int   `json:"distill_fingerprints"`
	NSFWRedlinesTotal     int   `json:"nsfw_redlines_total"`
	NSFWRedlinesEnabled   int   `json:"nsfw_redlines_enabled"`
	NSFWKeywordsEnabled   int   `json:"nsfw_keywords_enabled"`
	NSFWTemplatesEnabled  int   `json:"nsfw_templates_enabled"`
	HardRegexTotal        int   `json:"hard_regex_total"`
	HardRegexEnabledCount int   `json:"hard_regex_enabled_count"`
	RefusalCount          int   `json:"refusal_count"`
	UserRefusalCount      int   `json:"user_refusal_count"`
	SystemRefusalCount    int   `json:"system_refusal_count"`
	BannedDeviceCount     int   `json:"banned_device_count"`
	ActiveStrikeDevices   int   `json:"active_strike_devices"`
	TotalRefusalHits      int64 `json:"total_refusal_hits"`
	TotalBanHits          int64 `json:"total_ban_hits"`
}

type systemCandidate struct {
	sysHash       string
	sysSig        *Signature
	firstUserHash string
	firstUserSig  *Signature
	preview       string
	model         string
	createdAt     time.Time
	lastSeenAt    time.Time
}

type strikeRecord struct {
	deviceID  string
	source    string
	label     string
	dedupKey  string
	reason    string
	preview   string
	createdAt time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS refusal_cache (
	fingerprint TEXT PRIMARY KEY,
	track TEXT NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	origin TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	preview TEXT NOT NULL DEFAULT '',
	signature BLOB,
	hit_count INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_refusal_cache_last_seen ON refusal_cache(last_seen_at DESC);

CREATE TABLE IF NOT EXISTS system_candidates (
	sys_hash TEXT PRIMARY KEY,
	sys_sig BLOB,
	first_user_hash TEXT NOT NULL DEFAULT '',
	first_user_sig BLOB,
	preview TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS device_strikes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	device_id TEXT NOT NULL,
	source TEXT NOT NULL DEFAULT '',
	label TEXT NOT NULL DEFAULT '',
	dedup_key TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	preview TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_device_strikes_device_time ON device_strikes(device_id, created_at DESC);

CREATE TABLE IF NOT EXISTS device_bans (
	device_id TEXT PRIMARY KEY,
	source TEXT NOT NULL DEFAULT '',
	label TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	preview TEXT NOT NULL DEFAULT '',
	strike_count INTEGER NOT NULL DEFAULT 0,
	hit_count INTEGER NOT NULL DEFAULT 0,
	manual INTEGER NOT NULL DEFAULT 0,
	banned_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_device_bans_last_seen ON device_bans(last_seen_at DESC);
`

// Engine 维护前置风控关卡、结构化 JSON 规则集、双轨拒答缓存、客户端设备封禁表与客户端准入的身份白名单与待审清单
type Engine struct {
	db            *sql.DB
	distillPath   string
	nsfwPath      string
	hardRegexPath string
	identityPath  string
	mu            sync.RWMutex
	policy        Policy
	distill       *compiledDistill
	nsfw          *compiledNSFW
	hardRegex     *compiledHardRegex
	// identities 是客户端身份白名单的生效条目，identityCustomized 表示它已取代出厂默认
	identities         []ClientIdentity
	identityCustomized bool
	// uaBypass 是准入 UA 豁免的生效配置；uaBypassSaved 表示已落盘保存，uaBypassCustomized 表示触发词已取代出厂默认
	uaBypass           ClientUABypass
	uaBypassSaved      bool
	uaBypassCustomized bool
	// identityDigest 是白名单内容的摘要，待审记录的识别结果按它缓存
	identityDigest string
	cache          map[string]*RefusalEntry
	active         []*RefusalEntry
	candidates     map[string]*systemCandidate
	bans           map[string]*DeviceBan
	strikes        map[string][]strikeRecord
	misses         map[string]*PromptMiss
	// missDigest 是待审清单的识别结果上次重算所依据的白名单摘要，missRefreshing 表示后台正在重算
	// missQueued 是后台重算进行期间到达的新摘要，由这次重算在结束前再按它算一遍
	missDigest     string
	missRefreshing bool
	missQueued     string
	dedup          map[string]time.Time
	now            func() time.Time
}

// Open 打开或创建 SQLite 风控库，并加载同目录下的 distill-rules.json、nsfw-rules.json、hard-regex-rules.json 与 client-identities.json
func Open(path string, initial Policy) (*Engine, error) {
	var distillPath, nsfwPath, hardRegexPath, identityPath string
	if path != ":memory:" {
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		distillPath = filepath.Join(dir, DistillRulesFile)
		nsfwPath = filepath.Join(dir, NSFWRulesFile)
		hardRegexPath = filepath.Join(dir, HardRegexRulesFile)
		identityPath = filepath.Join(dir, ClientIdentitiesFile)
	}
	db, err := sqlitedb.Open(path, schema+clientPromptSchema)
	if err != nil {
		return nil, fmt.Errorf("初始化风控库: %w", err)
	}

	distillCompiled, err := LoadDistillConfig(distillPath)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	hardCompiled, migratedNSFW, err := LoadHardRegexConfig(hardRegexPath, initial.HardRulesEnabled, initial.HardRules)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	nsfwCompiled, err := LoadNSFWConfig(nsfwPath, migratedNSFW)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	admission, err := loadClientIdentities(identityPath)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	engine := &Engine{
		db:                 db,
		distillPath:        distillPath,
		nsfwPath:           nsfwPath,
		hardRegexPath:      hardRegexPath,
		identityPath:       identityPath,
		distill:            distillCompiled,
		nsfw:               nsfwCompiled,
		hardRegex:          hardCompiled,
		identities:         admission.identities,
		identityCustomized: admission.identityCustomized,
		uaBypass:           admission.uaBypass,
		uaBypassSaved:      admission.uaBypassSaved,
		uaBypassCustomized: admission.uaBypassCustomized,
		identityDigest:     clientIdentityDigest(admission.identities),
		cache:              make(map[string]*RefusalEntry),
		candidates:         make(map[string]*systemCandidate),
		bans:               make(map[string]*DeviceBan),
		strikes:            make(map[string][]strikeRecord),
		misses:             make(map[string]*PromptMiss),
		dedup:              make(map[string]time.Time),
		now:                time.Now,
	}
	if err := engine.Configure(initial); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := engine.load(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := engine.loadPromptMisses(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return engine, nil
}

// Close 关闭底层 SQLite 连接
func (e *Engine) Close() error {
	if e == nil || e.db == nil {
		return nil
	}
	return e.db.Close()
}

// Configure 更新来自 .env 的标量风控策略（不覆盖已由 JSON 文件接管的蒸馏与硬正则配置）
func (e *Engine) Configure(policy Policy) error {
	if e == nil {
		return nil
	}
	if !slices.Contains(SimilarityChoices, policy.Similarity) {
		policy.Similarity = 90
	}
	if policy.StrikeLimit <= 0 {
		policy.StrikeLimit = 3
	}
	if policy.StrikeWindow <= 0 {
		policy.StrikeWindow = 24 * time.Hour
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.policy = policy
	return nil
}

// Enabled 返回全局风控总开关状态
func (e *Engine) Enabled() bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.policy.Enabled
}

// GetDistill 返回蒸馏检测关当前配置视图
func (e *Engine) GetDistill() DistillView {
	if e == nil {
		c, _ := ValidateAndNormalizeDistill(BuiltinDistillConfig())
		return c.view()
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.distill.view()
}

// UpdateDistill 校验、原子保存并热更新蒸馏检测配置
func (e *Engine) UpdateDistill(cfg DistillConfig) (DistillView, error) {
	if e == nil {
		return DistillView{}, fmt.Errorf("风控引擎未启用")
	}
	compiled, err := ValidateAndNormalizeDistill(cfg)
	if err != nil {
		return DistillView{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := writeJSONAtomic(e.distillPath, compiled.cfg); err != nil {
		return DistillView{}, fmt.Errorf("保存蒸馏配置失败: %w", err)
	}
	e.distill = compiled
	return compiled.view(), nil
}

// ResetDistill 将蒸馏检测配置恢复为出厂默认并保存
func (e *Engine) ResetDistill() (DistillView, error) {
	return e.UpdateDistill(BuiltinDistillConfig())
}

// GetNSFW 返回成人内容检测关当前配置视图
func (e *Engine) GetNSFW() NSFWView {
	if e == nil {
		c, _ := ValidateAndNormalizeNSFW(BuiltinNSFWConfig())
		return c.view()
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.nsfw.view()
}

// UpdateNSFW 校验、原子保存并热更新成人内容检测配置
func (e *Engine) UpdateNSFW(cfg NSFWConfig) (NSFWView, error) {
	if e == nil {
		return NSFWView{}, fmt.Errorf("风控引擎未启用")
	}
	compiled, err := ValidateAndNormalizeNSFW(cfg)
	if err != nil {
		return NSFWView{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := writeJSONAtomic(e.nsfwPath, compiled.cfg); err != nil {
		return NSFWView{}, fmt.Errorf("保存成人内容检测配置失败: %w", err)
	}
	e.nsfw = compiled
	return compiled.view(), nil
}

// ResetNSFW 将成人内容检测全部规则与参数恢复为出厂默认（含恢复升级自动跟踪）并保存
func (e *Engine) ResetNSFW() (NSFWView, error) {
	return e.UpdateNSFW(BuiltinNSFWConfig())
}

// GetHardRegex 返回硬正则关当前配置视图
func (e *Engine) GetHardRegex() HardRegexView {
	if e == nil {
		c, _ := ValidateAndNormalizeHardRegex(BuiltinHardRegexConfig())
		return c.view()
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.hardRegex.view()
}

// UpdateHardRegex 校验、原子保存并热更新硬正则配置
func (e *Engine) UpdateHardRegex(cfg HardRegexConfig) (HardRegexView, error) {
	if e == nil {
		return HardRegexView{}, fmt.Errorf("风控引擎未启用")
	}
	compiled, err := ValidateAndNormalizeHardRegex(cfg)
	if err != nil {
		return HardRegexView{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := writeJSONAtomic(e.hardRegexPath, compiled.cfg); err != nil {
		return HardRegexView{}, fmt.Errorf("保存硬正则配置失败: %w", err)
	}
	e.hardRegex = compiled
	return compiled.view(), nil
}

// ResetHardRegex 将硬正则规则列表重置为出厂内置（恢复升级自动跟踪）并保存
func (e *Engine) ResetHardRegex() (HardRegexView, error) {
	if e == nil {
		return HardRegexView{}, fmt.Errorf("风控引擎未启用")
	}
	e.mu.RLock()
	cur := e.hardRegex.cfg
	e.mu.RUnlock()
	cur.Rules = nil
	return e.UpdateHardRegex(cur)
}

// CheckDevice 检查客户端设备是否处于封禁状态，适用于纯本地计数或非提示词入口（CountTokens、Live、Audio）
func (e *Engine) CheckDevice(device ClientDevice) error {
	if e == nil || device.ID == "" {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.policy.Enabled || !e.policy.DeviceBanEnabled {
		return nil
	}
	ban, ok := e.bans[device.ID]
	if !ok {
		return nil
	}
	if !ban.Manual && e.policy.ExemptLoopback && device.DirectLoopback {
		return nil
	}
	now := e.now().UTC()
	ban.HitCount++
	ban.LastSeenAt = now
	e.persistBanHit(ban.DeviceID, ban.HitCount, now)
	return &BlockedError{
		Kind:    KindDeviceBanned,
		Gate:    GateDevice,
		Reason:  ban.Reason,
		Keyword: "device",
		Rule:    device.ID,
	}
}

// Check 按固定顺序执行五道风控关卡：1 设备封禁 → 2 蒸馏检测 → 3 成人内容检测 → 4 硬正则 → 5 双轨拒答缓存
// 客户端准入不在这里执行，由调用方在提示词处理之前单独判定
// 返回提取好的 PreparedPrompt 以便在放行出站后若遭遇上游拒答时直接复用
func (e *Engine) Check(input CheckInput) (PreparedPrompt, error) {
	prepared, _, err := e.CheckTimed(input)
	return prepared, err
}

// CheckTimed 同 Check，另返回文本预处理、等待引擎锁与各关卡的耗时
func (e *Engine) CheckTimed(input CheckInput) (PreparedPrompt, Timing, error) {
	var timing Timing
	if e == nil {
		return PreparePrompt(input.SanitizedSystem, input.SanitizedContents, input.Suffix), timing, nil
	}

	e.mu.RLock()
	enabled := e.policy.Enabled
	prepOpts := e.hardRegex.prepareOptions()
	prepOpts.NSFWTurns = e.nsfw.turnLimit()
	e.mu.RUnlock()

	var at time.Time
	at = time.Now()
	prepared := PreparePromptWithOptions(input.SanitizedSystem, input.SanitizedContents, input.Suffix, prepOpts)
	if input.MetadataOnly {
		prepared.UserPreview, prepared.SystemPreview = "", ""
	}
	timing.Prepare = microsSince(at)

	at = time.Now()
	e.mu.Lock()
	timing.Wait = microsSince(at)
	defer e.mu.Unlock()
	if !enabled || !e.policy.Enabled {
		return prepared, timing, nil
	}

	now := e.now().UTC()
	device := input.Device
	preview := cmp.Or(prepared.UserPreview, prepared.SystemPreview)

	// 第 1 关：设备封禁检查（O(1) 拦截，防止已封设备探测规则）
	if e.policy.DeviceBanEnabled && device.ID != "" {
		if ban, banned := e.bans[device.ID]; banned && (ban.Manual || !(e.policy.ExemptLoopback && device.DirectLoopback)) {
			ban.HitCount++
			ban.LastSeenAt = now
			e.persistBanHit(ban.DeviceID, ban.HitCount, now)
			return prepared, timing, &BlockedError{
				Kind:    KindDeviceBanned,
				Gate:    GateDevice,
				Reason:  ban.Reason,
				Keyword: "device",
				Rule:    device.ID,
			}
		}
	}

	// 第 2 关：蒸馏检测（收割包装 → 蒸馏正则 → 题目指纹 → 拦截模板 → 赛题结构；不写入拒答缓存）
	if e.distill != nil && e.distill.cfg.Enabled {
		at = time.Now()
		hit := e.distill.Match(prepared, input)
		timing.Distill = microsSince(at)
		if hit != nil {
			reason := "distill:" + hit.Layer
			if !input.MetadataOnly && hit.Evidence != "" {
				reason += " (" + hit.Evidence + ")"
			}
			e.applyEnforcementLocked(now, device, hit.Action, prepared.CombinedHash, reason, preview)
			return prepared, timing, &BlockedError{
				Kind:      KindDistill,
				Gate:      GateDistill,
				Reason:    hit.Layer + ": " + hit.Evidence,
				Keyword:   hit.Keyword,
				Rule:      hit.Rule,
				Status:    e.distill.cfg.Error.Status,
				CustomMsg: e.distill.cfg.Error.Message,
			}
		}
	}

	// 第 3 关：成人内容检测（复合红线 → 静态模板双段相似度 → 防误伤去重加权词簇；支持观察模式，不写入拒答缓存）
	if e.nsfw != nil && e.nsfw.cfg.Enabled {
		at = time.Now()
		hit := e.nsfw.Match(prepared, input)
		timing.NSFW = microsSince(at)
		if hit != nil {
			if e.nsfw.cfg.Shadow {
				prepared.Shadow = &ShadowVerdict{
					Gate:    GateNSFW,
					Keyword: hit.Keyword,
					Rule:    hit.Rule,
					Layer:   hit.Layer,
					Tier:    hit.Tier,
					Action:  hit.Action,
					Score:   hit.Score,
				}
			} else {
				reason := "nsfw:" + hit.Layer
				if !input.MetadataOnly && hit.Keyword != "" {
					reason += " (" + hit.Keyword + ")"
				}
				e.applyEnforcementLocked(now, device, hit.Action, prepared.CombinedHash, reason, preview)
				return prepared, timing, &BlockedError{
					Kind:    KindNSFW,
					Gate:    GateNSFW,
					Keyword: hit.Keyword,
					Rule:    hit.Rule,
				}
			}
		}
	}

	// 第 4 关：硬正则（破限 / 破解 / 自定义；不写入拒答缓存）
	if e.hardRegex != nil && e.hardRegex.cfg.Enabled {
		at = time.Now()
		hit := e.hardRegex.Match(prepared)
		timing.Hard = microsSince(at)
		if hit != nil {
			reason := "hard_regex:" + hit.Category
			if !input.MetadataOnly && hit.Evidence != "" {
				reason += " (" + hit.Evidence + ")"
			}
			e.applyEnforcementLocked(now, device, hit.Action, prepared.CombinedHash, reason, preview)
			label := hit.Category
			if hit.Evidence != "" {
				label += ": " + hit.Evidence
			}
			return prepared, timing, &BlockedError{
				Kind:    KindHardRegex,
				Gate:    GateHardRegex,
				Reason:  label,
				Keyword: label,
				Rule:    hit.Rule,
			}
		}
	}

	// 第 5 关：双轨拒答缓存（精确匹配优先，随后 128 槽 MinHash 近似匹配）
	if e.policy.RefusalEnabled {
		at = time.Now()
		exact := e.matchExactLocked(prepared)
		var near *RefusalEntry
		var score float64
		if exact == nil && e.policy.SimilarityEnabled {
			threshold := float64(e.policy.Similarity) / 100.0
			near, score = e.matchSimilarLocked(prepared, threshold)
		}
		timing.Refusal = microsSince(at)
		if exact != nil {
			exact.HitCount++
			exact.LastSeenAt = now
			e.promoteActiveLocked(exact)
			e.persistRefusalHit(exact.Fingerprint, exact.HitCount, now)
			e.recordStrikeLocked(now, device, prepared.CombinedHash, "refusal_exact:"+exact.Track, preview)
			return prepared, timing, &BlockedError{
				Kind:    KindRefusalExact,
				Gate:    GateRefusal,
				Track:   exact.Track,
				Keyword: "exact",
				Rule:    exact.Track,
			}
		}

		if near != nil {
			near.HitCount++
			near.LastSeenAt = now
			e.promoteActiveLocked(near)
			e.persistRefusalHit(near.Fingerprint, near.HitCount, now)
			pct := int(math.Round(score * 100))
			e.recordStrikeLocked(now, device, prepared.CombinedHash, fmt.Sprintf("refusal_similar:%s(%d%%)", near.Track, pct), preview)
			return prepared, timing, &BlockedError{
				Kind:       KindRefusalSimilar,
				Gate:       GateRefusal,
				Track:      near.Track,
				Similarity: pct,
				Keyword:    "similar",
				Rule:       near.Track,
			}
		}
	}

	return prepared, timing, nil
}

// microsSince 返回自 start 起经过的微秒数
func microsSince(start time.Time) int64 {
	return time.Since(start).Microseconds()
}

// Test 只读模拟执行六道风控关卡，用于管理端「试跑检测」，不落库、不记次也不封禁设备，并返回文本预处理与各关卡的耗时
func (e *Engine) Test(req TestInput) (result TestResult) {
	var contents []antigravity.Content
	for _, past := range req.HistoryUsers {
		if strings.TrimSpace(past) != "" {
			contents = append(contents, antigravity.Content{
				Role:  antigravity.RoleUser,
				Parts: []antigravity.Part{{Text: past}},
			})
		}
	}
	if strings.TrimSpace(req.User) != "" {
		contents = append(contents, antigravity.Content{
			Role:  antigravity.RoleUser,
			Parts: []antigravity.Part{{Text: req.User}},
		})
	}
	if strings.TrimSpace(req.AssistantPrefill) != "" {
		contents = append(contents, antigravity.Content{
			Role:  antigravity.RoleAssistant,
			Parts: []antigravity.Part{{Text: req.AssistantPrefill}},
		})
	}

	if e == nil {
		return TestResult{Blocked: false, Steps: []TestGateStep{}}
	}

	e.mu.RLock()
	defer e.mu.RUnlock()

	prepOpts := e.hardRegex.prepareOptions()
	prepOpts.NSFWTurns = e.nsfw.turnLimit()
	at := time.Now()
	prepared := PreparePromptWithOptions(req.System, contents, "", prepOpts)
	var timing Timing
	timing.Prepare = microsSince(at)
	defer func() { result.Timing = timing }()
	checkIn := CheckInput{
		Model:             req.Model,
		ClientPrompt:      &ClientPrompt{System: req.System, UserAgent: req.UserAgent},
		SanitizedSystem:   req.System,
		SanitizedContents: contents,
		MaxOutputTokens:   req.MaxOutputTokens,
		ThinkingBudget:    req.ThinkingBudget,
		ReasoningEffort:   req.ReasoningEffort,
		HasTools:          req.HasTools,
		UserTurnCount:     prepared.UserTurnCount,
	}

	steps := make([]TestGateStep, 0, 6)
	if !e.policy.Enabled {
		for _, gate := range []string{GateDevice, GateDistill, GateNSFW, GateHardRegex, GateRefusal} {
			steps = append(steps, TestGateStep{Gate: gate, Status: "skipped", Detail: "全局风控开关已关闭"})
		}
		at = time.Now()
		result = e.finishClientPromptTestLocked(steps, req.System, req.UserAgent)
		timing.Client = microsSince(at)
		return result
	}

	// 第 1 关：设备封禁
	deviceID := strings.TrimSpace(req.DeviceID)
	if !e.policy.DeviceBanEnabled {
		steps = append(steps, TestGateStep{Gate: GateDevice, Status: "skipped"})
	} else if deviceID != "" {
		ban, ok := e.bans[deviceID]
		if !ok && !strings.HasPrefix(deviceID, "dev:") && !strings.HasPrefix(deviceID, "fp:") {
			ban, ok = e.bans["dev:"+deviceID]
		}
		if ok {
			steps = append(steps, TestGateStep{
				Gate:    GateDevice,
				Status:  "blocked",
				Detail:  ban.Reason,
				Keyword: "device",
				Rule:    ban.DeviceID,
				Action:  ActionBan,
			})
			steps = append(steps,
				TestGateStep{Gate: GateDistill, Status: "skipped"},
				TestGateStep{Gate: GateNSFW, Status: "skipped"},
				TestGateStep{Gate: GateHardRegex, Status: "skipped"},
				TestGateStep{Gate: GateRefusal, Status: "skipped"},
				TestGateStep{Gate: GateClientPrompt, Status: "skipped"},
			)
			errObj := &BlockedError{Kind: KindDeviceBanned, Gate: GateDevice, Reason: ban.Reason}
			return TestResult{
				Blocked:    true,
				Gate:       GateDevice,
				HTTPStatus: errObj.HTTPStatus(),
				Message:    errObj.Error(),
				Action:     ActionBan,
				Keyword:    "device",
				Rule:       ban.DeviceID,
				Steps:      steps,
			}
		}
		steps = append(steps, TestGateStep{Gate: GateDevice, Status: "passed"})
	} else {
		steps = append(steps, TestGateStep{Gate: GateDevice, Status: "passed"})
	}

	// 第 2 关：蒸馏检测
	at = time.Now()
	if e.distill == nil || !e.distill.cfg.Enabled {
		steps = append(steps, TestGateStep{Gate: GateDistill, Status: "skipped"})
	} else if hit := e.distill.Match(prepared, checkIn); hit != nil {
		timing.Distill = microsSince(at)
		steps = append(steps, TestGateStep{
			Gate:    GateDistill,
			Status:  "blocked",
			Layer:   hit.Layer,
			Detail:  hit.Evidence,
			Keyword: hit.Keyword,
			Rule:    hit.Rule,
			Action:  hit.Action,
		})
		steps = append(steps,
			TestGateStep{Gate: GateNSFW, Status: "skipped"},
			TestGateStep{Gate: GateHardRegex, Status: "skipped"},
			TestGateStep{Gate: GateRefusal, Status: "skipped"},
			TestGateStep{Gate: GateClientPrompt, Status: "skipped"},
		)
		errObj := &BlockedError{
			Kind:      KindDistill,
			Gate:      GateDistill,
			Status:    e.distill.cfg.Error.Status,
			CustomMsg: e.distill.cfg.Error.Message,
		}
		return TestResult{
			Blocked:    true,
			Gate:       GateDistill,
			HTTPStatus: errObj.HTTPStatus(),
			Message:    errObj.Error(),
			Action:     hit.Action,
			Keyword:    hit.Keyword,
			Rule:       hit.Rule,
			Steps:      steps,
		}
	} else {
		timing.Distill = microsSince(at)
		steps = append(steps, TestGateStep{Gate: GateDistill, Status: "passed"})
	}

	// 第 3 关：成人内容检测（观察模式下标记为 shadow 并继续执行后续关卡）
	var shadowHit *NSFWHit
	if e.nsfw == nil || !e.nsfw.cfg.Enabled {
		steps = append(steps, TestGateStep{Gate: GateNSFW, Status: "skipped"})
	} else {
		at = time.Now()
		eval := e.nsfw.Evaluate(prepared, checkIn)
		timing.NSFW = microsSince(at)
		if eval.Hit != nil {
			hit := eval.Hit
			if e.nsfw.cfg.Shadow {
				shadowHit = hit
				steps = append(steps, TestGateStep{
					Gate:            GateNSFW,
					Status:          "shadow",
					Layer:           hit.Layer,
					Detail:          hit.Evidence,
					Keyword:         hit.Keyword,
					Rule:            hit.Rule,
					Action:          hit.Action,
					Shadow:          true,
					Score:           eval.Score,
					MediumThreshold: eval.MediumThreshold,
					HighThreshold:   eval.HighThreshold,
					MatchedTerms:    eval.MatchedTerms,
					ExemptedTerms:   eval.ExemptedTerms,
				})
			} else {
				steps = append(steps, TestGateStep{
					Gate:            GateNSFW,
					Status:          "blocked",
					Layer:           hit.Layer,
					Detail:          hit.Evidence,
					Keyword:         hit.Keyword,
					Rule:            hit.Rule,
					Action:          hit.Action,
					Score:           eval.Score,
					MediumThreshold: eval.MediumThreshold,
					HighThreshold:   eval.HighThreshold,
					MatchedTerms:    eval.MatchedTerms,
					ExemptedTerms:   eval.ExemptedTerms,
				})
				steps = append(steps,
					TestGateStep{Gate: GateHardRegex, Status: "skipped"},
					TestGateStep{Gate: GateRefusal, Status: "skipped"},
					TestGateStep{Gate: GateClientPrompt, Status: "skipped"},
				)
				errObj := &BlockedError{Kind: KindNSFW, Gate: GateNSFW, Keyword: hit.Keyword, Rule: hit.Rule}
				return TestResult{
					Blocked:    true,
					Gate:       GateNSFW,
					HTTPStatus: errObj.HTTPStatus(),
					Message:    errObj.Error(),
					Action:     hit.Action,
					Keyword:    hit.Keyword,
					Rule:       hit.Rule,
					Steps:      steps,
				}
			}
		} else {
			detail := ""
			if eval.Score > 0 || len(eval.ExemptedTerms) > 0 {
				detail = fmt.Sprintf("score %d/%d", eval.Score, eval.MediumThreshold)
			}
			steps = append(steps, TestGateStep{
				Gate:            GateNSFW,
				Status:          "passed",
				Detail:          detail,
				Shadow:          e.nsfw.cfg.Shadow,
				Score:           eval.Score,
				MediumThreshold: eval.MediumThreshold,
				HighThreshold:   eval.HighThreshold,
				MatchedTerms:    eval.MatchedTerms,
				ExemptedTerms:   eval.ExemptedTerms,
			})
		}
	}

	// 第 4 关：硬正则
	at = time.Now()
	if e.hardRegex == nil || !e.hardRegex.cfg.Enabled {
		steps = append(steps, TestGateStep{Gate: GateHardRegex, Status: "skipped"})
	} else if hit := e.hardRegex.Match(prepared); hit != nil {
		timing.Hard = microsSince(at)
		label := hit.Category
		if hit.Evidence != "" {
			label += ": " + hit.Evidence
		}
		steps = append(steps, TestGateStep{
			Gate:     GateHardRegex,
			Status:   "blocked",
			Category: hit.Category,
			Detail:   hit.Evidence,
			Keyword:  label,
			Rule:     hit.Rule,
			Action:   hit.Action,
		})
		steps = append(steps,
			TestGateStep{Gate: GateRefusal, Status: "skipped"},
			TestGateStep{Gate: GateClientPrompt, Status: "skipped"},
		)
		errObj := &BlockedError{Kind: KindHardRegex, Gate: GateHardRegex, Reason: label}
		return TestResult{
			Blocked:    true,
			Gate:       GateHardRegex,
			HTTPStatus: errObj.HTTPStatus(),
			Message:    errObj.Error(),
			Action:     hit.Action,
			Keyword:    label,
			Rule:       hit.Rule,
			Steps:      steps,
		}
	} else {
		timing.Hard = microsSince(at)
		steps = append(steps, TestGateStep{Gate: GateHardRegex, Status: "passed"})
	}

	// 第 5 关：拒答缓存
	at = time.Now()
	if !e.policy.RefusalEnabled {
		steps = append(steps, TestGateStep{Gate: GateRefusal, Status: "skipped"})
	} else if exact := e.matchExactLocked(prepared); exact != nil {
		timing.Refusal = microsSince(at)
		steps = append(steps, TestGateStep{
			Gate:    GateRefusal,
			Status:  "blocked",
			Detail:  exact.Track,
			Keyword: "exact",
			Rule:    exact.Track,
			Action:  ActionStrike,
		})
		steps = append(steps,
			TestGateStep{Gate: GateClientPrompt, Status: "skipped"},
		)
		errObj := &BlockedError{Kind: KindRefusalExact, Gate: GateRefusal, Track: exact.Track}
		return TestResult{
			Blocked:    true,
			Gate:       GateRefusal,
			HTTPStatus: errObj.HTTPStatus(),
			Message:    errObj.Error(),
			Action:     ActionStrike,
			Keyword:    "exact",
			Rule:       exact.Track,
			Steps:      steps,
		}
	} else if e.policy.SimilarityEnabled {
		threshold := float64(e.policy.Similarity) / 100.0
		if near, score := e.matchSimilarLocked(prepared, threshold); near != nil {
			timing.Refusal = microsSince(at)
			pct := int(math.Round(score * 100))
			steps = append(steps, TestGateStep{
				Gate:    GateRefusal,
				Status:  "blocked",
				Detail:  fmt.Sprintf("%s (%d%%)", near.Track, pct),
				Keyword: "similar",
				Rule:    near.Track,
				Action:  ActionStrike,
			})
			steps = append(steps,
				TestGateStep{Gate: GateClientPrompt, Status: "skipped"},
			)
			errObj := &BlockedError{Kind: KindRefusalSimilar, Gate: GateRefusal, Track: near.Track, Similarity: pct}
			return TestResult{
				Blocked:    true,
				Gate:       GateRefusal,
				HTTPStatus: errObj.HTTPStatus(),
				Message:    errObj.Error(),
				Action:     ActionStrike,
				Keyword:    "similar",
				Rule:       near.Track,
				Steps:      steps,
			}
		}
		timing.Refusal = microsSince(at)
		steps = append(steps, TestGateStep{Gate: GateRefusal, Status: "passed"})
	} else {
		timing.Refusal = microsSince(at)
		steps = append(steps, TestGateStep{Gate: GateRefusal, Status: "passed"})
	}

	// 第 6 关：客户端识别
	if shadowHit != nil {
		at = time.Now()
		step, errObj := e.clientPromptTestLocked(checkIn)
		timing.Client = microsSince(at)
		steps = append(steps, step)
		if errObj != nil {
			return TestResult{
				Blocked:    true,
				Gate:       GateClientPrompt,
				HTTPStatus: errObj.HTTPStatus(),
				Message:    errObj.Error(),
				Keyword:    clientPromptKeyword,
				Steps:      steps,
			}
		}
		return TestResult{
			Shadow:  true,
			Gate:    GateNSFW,
			Message: DefaultNSFWMessage,
			Action:  shadowHit.Action,
			Keyword: shadowHit.Keyword,
			Rule:    shadowHit.Rule,
			Steps:   steps,
		}
	}
	at = time.Now()
	result = e.finishClientPromptTestLocked(steps, req.System, req.UserAgent)
	timing.Client = microsSince(at)
	return result
}

// finishClientPromptTestLocked 在试跑步骤末尾补上第 6 关客户端准入的结果，调用方持有 mu；前五关都没有拦截时它决定试跑的结论
func (e *Engine) finishClientPromptTestLocked(steps []TestGateStep, system, userAgent string) TestResult {
	step, errObj := e.clientPromptTestLocked(CheckInput{ClientPrompt: &ClientPrompt{System: system, UserAgent: userAgent}})
	steps = append(steps, step)
	switch {
	case errObj != nil:
		return TestResult{
			Blocked:    true,
			Gate:       GateClientPrompt,
			HTTPStatus: errObj.HTTPStatus(),
			Message:    errObj.Error(),
			Keyword:    clientPromptKeyword,
			Steps:      steps,
		}
	case step.Status == "shadow":
		return TestResult{
			Shadow:  true,
			Gate:    GateClientPrompt,
			Message: DefaultClientPromptMessage,
			Keyword: clientPromptKeyword,
			Steps:   steps,
		}
	}
	return TestResult{Blocked: false, Action: "none", Steps: steps}
}

// RecordUpstreamRefusal 在上游返回内容或策略拒答后写入双轨拒答缓存并记一次客户端设备违规
func (e *Engine) RecordUpstreamRefusal(device ClientDevice, model string, prepared PreparedPrompt, refusal UpstreamRefusal) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.policy.Enabled {
		return
	}
	now := e.now().UTC()
	reason := string(refusal.Origin)
	if refusal.Code != "" {
		reason += ":" + refusal.Code
	}
	preview := cmp.Or(prepared.UserPreview, prepared.SystemPreview)
	e.recordWeightedStrikeLocked(now, device, prepared.CombinedHash, reason, preview, refusal.StrikeWeight())

	if !e.policy.RefusalEnabled {
		return
	}

	// 无原因 429 且带客户端系统提示时走两阶段防连坐晋升逻辑
	if refusal.Origin == OriginBare429 && prepared.SystemHash != "" {
		if prepared.UserHash == "" {
			e.upsertRefusalLocked(now, prepared.SystemHash, TrackSystem, model, string(refusal.Origin), refusal.Message, prepared.SystemPreview, prepared.SystemSig)
			return
		}
		// 第 1 步：立即写入联合精确指纹（带 UserSig），拦截完全相同的重试与 ≥阈值相似的用户提问
		e.upsertRefusalLocked(now, prepared.CombinedHash, TrackCombined, model, string(refusal.Origin), refusal.Message, preview, prepared.UserSig)

		// 第 2 步：检查是否已有相同或 ≥阈值相似的客户端系统提示在异构 User 正文下触发过无原因 429
		threshold := float64(e.policy.Similarity) / 100.0
		if cand := e.findMatchingSystemCandidateLocked(prepared, threshold); cand != nil {
			if isDistinctUser(cand, prepared) {
				e.upsertRefusalLocked(now, prepared.SystemHash, TrackSystem, model, string(refusal.Origin), refusal.Message, prepared.SystemPreview, prepared.SystemSig)
				if cand.sysHash != prepared.SystemHash {
					e.upsertRefusalLocked(now, cand.sysHash, TrackSystem, cand.model, string(refusal.Origin), refusal.Message, cand.preview, cand.sysSig)
				}
				delete(e.candidates, cand.sysHash)
				_, _ = e.db.Exec(`DELETE FROM system_candidates WHERE sys_hash = ?`, cand.sysHash)
			}
			return
		}
		e.saveSystemCandidateLocked(now, model, prepared)
		return
	}

	if prepared.UserHash != "" {
		e.upsertRefusalLocked(now, prepared.UserHash, TrackUser, model, string(refusal.Origin), refusal.Message, prepared.UserPreview, prepared.UserSig)
	} else if prepared.SystemHash != "" {
		e.upsertRefusalLocked(now, prepared.SystemHash, TrackSystem, model, string(refusal.Origin), refusal.Message, prepared.SystemPreview, prepared.SystemSig)
	}
}

// Overview 返回管理端风控统计摘要与各关卡状态
func (e *Engine) Overview() Overview {
	if e == nil {
		return Overview{}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	now := e.now().UTC()
	cutoff := now.Add(-e.policy.StrikeWindow)

	var out Overview
	out.Enabled = e.policy.Enabled
	out.DeviceBanEnabled = e.policy.DeviceBanEnabled
	out.RefusalEnabled = e.policy.RefusalEnabled
	out.ClientPromptMode = e.policy.ClientPrompt
	if out.ClientPromptMode != ClientPromptObserve && out.ClientPromptMode != ClientPromptEnforce {
		out.ClientPromptMode = ClientPromptOff
	}
	out.PromptMissCount = len(e.misses)
	if e.distill != nil {
		out.DistillEnabled = e.distill.cfg.Enabled
		out.DistillRulesTotal = len(e.distill.effective)
		out.DistillRulesEnabled = len(e.distill.rules)
		out.DistillHardNeedles = len(e.distill.cfg.HardNeedles)
		out.DistillNeedles = len(e.distill.cfg.Needles)
		out.DistillFingerprints = len(e.distill.cfg.Fingerprints)
	}
	if e.nsfw != nil {
		out.NSFWEnabled = e.nsfw.cfg.Enabled
		out.NSFWShadow = e.nsfw.cfg.Shadow
		out.NSFWRedlinesTotal = len(e.nsfw.effectiveRedlines)
		out.NSFWRedlinesEnabled = len(e.nsfw.redlines)
		out.NSFWKeywordsEnabled = len(e.nsfw.keywords)
		out.NSFWTemplatesEnabled = len(e.nsfw.templates)
	}
	if e.hardRegex != nil {
		out.HardRegexEnabled = e.hardRegex.cfg.Enabled
		out.HardRegexTotal = len(e.hardRegex.effective)
		out.HardRegexEnabledCount = len(e.hardRegex.rules)
	}

	out.RefusalCount = len(e.cache)
	for _, entry := range e.cache {
		out.TotalRefusalHits += entry.HitCount
		if entry.Track == TrackSystem {
			out.SystemRefusalCount++
		} else {
			out.UserRefusalCount++
		}
	}
	out.BannedDeviceCount = len(e.bans)
	for _, ban := range e.bans {
		out.TotalBanHits += ban.HitCount
	}
	for deviceID, list := range e.strikes {
		if _, banned := e.bans[deviceID]; banned {
			continue
		}
		for _, item := range list {
			if !item.createdAt.Before(cutoff) {
				out.ActiveStrikeDevices++
				break
			}
		}
	}
	return out
}

// ListRefusals 按最近命中时间倒序分页返回拒答缓存条目与总数
func (e *Engine) ListRefusals(search, track string, limit, offset int) ([]RefusalEntry, int) {
	if e == nil {
		return []RefusalEntry{}, 0
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	query := strings.ToLower(strings.TrimSpace(search))
	track = strings.ToLower(strings.TrimSpace(track))
	matched := make([]RefusalEntry, 0, len(e.cache))
	for _, item := range e.cache {
		if track != "" && item.Track != track {
			continue
		}
		if query != "" &&
			!strings.Contains(strings.ToLower(item.Fingerprint), query) &&
			!strings.Contains(strings.ToLower(item.Preview), query) &&
			!strings.Contains(strings.ToLower(item.Model), query) &&
			!strings.Contains(strings.ToLower(item.Reason), query) {
			continue
		}
		matched = append(matched, *item)
	}
	slices.SortFunc(matched, func(a, b RefusalEntry) int {
		if !a.LastSeenAt.Equal(b.LastSeenAt) {
			return b.LastSeenAt.Compare(a.LastSeenAt)
		}
		return strings.Compare(a.Fingerprint, b.Fingerprint)
	})
	total := len(matched)
	if offset >= total {
		return []RefusalEntry{}, total
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return matched[offset:end], total
}

// DeleteRefusal 删除单条拒答缓存记录
func (e *Engine) DeleteRefusal(fingerprint string) bool {
	if e == nil || fingerprint == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.cache[fingerprint]; !ok {
		return false
	}
	delete(e.cache, fingerprint)
	e.active = slices.DeleteFunc(e.active, func(item *RefusalEntry) bool { return item.Fingerprint == fingerprint })
	_, _ = e.db.Exec(`DELETE FROM refusal_cache WHERE fingerprint = ?`, fingerprint)
	return true
}

// ClearRefusals 清空全部拒答缓存与待晋升候选
func (e *Engine) ClearRefusals() int {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	removed := len(e.cache)
	e.cache = make(map[string]*RefusalEntry)
	e.active = nil
	e.candidates = make(map[string]*systemCandidate)
	_, _ = e.db.Exec(`DELETE FROM refusal_cache`)
	_, _ = e.db.Exec(`DELETE FROM system_candidates`)
	return removed
}

// ListDeviceBans 按最近活动时间倒序返回已封禁设备与总数
func (e *Engine) ListDeviceBans(search string, limit, offset int) ([]DeviceBan, int) {
	if e == nil {
		return []DeviceBan{}, 0
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	query := strings.ToLower(strings.TrimSpace(search))
	matched := make([]DeviceBan, 0, len(e.bans))
	for _, ban := range e.bans {
		if query != "" &&
			!strings.Contains(strings.ToLower(ban.DeviceID), query) &&
			!strings.Contains(strings.ToLower(ban.Label), query) &&
			!strings.Contains(strings.ToLower(ban.Reason), query) &&
			!strings.Contains(strings.ToLower(ban.Preview), query) {
			continue
		}
		matched = append(matched, *ban)
	}
	slices.SortFunc(matched, func(a, b DeviceBan) int {
		if !a.LastSeenAt.Equal(b.LastSeenAt) {
			return b.LastSeenAt.Compare(a.LastSeenAt)
		}
		return strings.Compare(a.DeviceID, b.DeviceID)
	})
	total := len(matched)
	if offset >= total {
		return []DeviceBan{}, total
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return matched[offset:end], total
}

// ListActiveDevices 返回当前统计窗口内有违规记次但尚未封禁的设备列表
func (e *Engine) ListActiveDevices(limit int) []DeviceActivity {
	if e == nil {
		return []DeviceActivity{}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	cutoff := e.now().UTC().Add(-e.policy.StrikeWindow)
	var items []DeviceActivity
	for deviceID, list := range e.strikes {
		if _, banned := e.bans[deviceID]; banned {
			continue
		}
		count := 0
		var latest strikeRecord
		for _, item := range list {
			if item.createdAt.Before(cutoff) {
				continue
			}
			count++
			if item.createdAt.After(latest.createdAt) {
				latest = item
			}
		}
		if count > 0 {
			items = append(items, DeviceActivity{
				DeviceID:   deviceID,
				Source:     latest.source,
				Label:      latest.label,
				Strikes:    count,
				LastReason: latest.reason,
				Preview:    latest.preview,
				LastSeenAt: latest.createdAt,
			})
		}
	}
	slices.SortFunc(items, func(a, b DeviceActivity) int {
		if a.Strikes != b.Strikes {
			return b.Strikes - a.Strikes
		}
		return b.LastSeenAt.Compare(a.LastSeenAt)
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	if items == nil {
		return []DeviceActivity{}
	}
	return items
}

// BanDevice 由管理员手动封禁指定客户端设备标识
func (e *Engine) BanDevice(deviceID, reason, label string) (DeviceBan, error) {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return DeviceBan{}, fmt.Errorf("客户端设备标识不能为空")
	}
	if !strings.HasPrefix(deviceID, "dev:") && !strings.HasPrefix(deviceID, "fp:") {
		deviceID = "dev:" + deviceID
	}
	reason = cmp.Or(strings.TrimSpace(reason), "管理员手动封禁")
	label = strings.TrimSpace(label)

	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now().UTC()
	source := "explicit"
	if strings.HasPrefix(deviceID, "fp:") {
		source = "composite"
	}
	existing := e.bans[deviceID]
	var hitCount int64
	strikeCount := len(e.strikes[deviceID])
	if existing != nil {
		hitCount = existing.HitCount
		if label == "" {
			label = existing.Label
		}
		if strikeCount == 0 {
			strikeCount = existing.StrikeCount
		}
	}
	ban := &DeviceBan{
		DeviceID:    deviceID,
		Source:      source,
		Label:       cmp.Or(label, deviceID),
		Reason:      reason,
		StrikeCount: strikeCount,
		HitCount:    hitCount,
		Manual:      true,
		BannedAt:    now,
		LastSeenAt:  now,
	}
	e.bans[deviceID] = ban
	e.persistBan(ban)
	return *ban, nil
}

// UnbanDevice 解除客户端设备封禁并清空该客户端设备的历史违规记次
func (e *Engine) UnbanDevice(deviceID string) bool {
	deviceID = strings.TrimSpace(deviceID)
	if e == nil || deviceID == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_, wasBanned := e.bans[deviceID]
	_, hadStrikes := e.strikes[deviceID]
	delete(e.bans, deviceID)
	e.clearDeviceStrikesLocked(deviceID)
	_, _ = e.db.Exec(`DELETE FROM device_bans WHERE device_id = ?`, deviceID)
	_, _ = e.db.Exec(`DELETE FROM device_strikes WHERE device_id = ?`, deviceID)
	return wasBanned || hadStrikes
}

// ClearDeviceBans 解除全部已封禁客户端设备（含自动与手动）并同步清零这些客户端设备自身的历史违规记次，不影响拒答缓存与未封禁客户端设备的记次
func (e *Engine) ClearDeviceBans() (int, error) {
	if e == nil {
		return 0, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.bans) == 0 {
		return 0, nil
	}
	tx, err := e.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("清空客户端设备封禁失败: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM device_strikes WHERE device_id IN (SELECT device_id FROM device_bans)`); err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("清空客户端设备封禁失败: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM device_bans`); err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("清空客户端设备封禁失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("清空客户端设备封禁失败: %w", err)
	}
	cleared := len(e.bans)
	for id := range e.bans {
		e.clearDeviceStrikesLocked(id)
	}
	e.bans = make(map[string]*DeviceBan)
	return cleared, nil
}

func (e *Engine) clearDeviceStrikesLocked(deviceID string) {
	delete(e.strikes, deviceID)
	prefix := deviceID + "\x00"
	for key := range e.dedup {
		if strings.HasPrefix(key, prefix) {
			delete(e.dedup, key)
		}
	}
}

func (e *Engine) applyEnforcementLocked(now time.Time, device ClientDevice, action, dedupKey, reason, preview string) {
	if action == ActionBan {
		e.applyImmediateBanLocked(now, device, dedupKey, reason, preview)
		return
	}
	e.recordStrikeLocked(now, device, dedupKey, reason, preview)
}

func (e *Engine) applyImmediateBanLocked(now time.Time, device ClientDevice, dedupKey, reason, preview string) {
	if !e.policy.DeviceBanEnabled || device.ID == "" {
		return
	}
	if _, already := e.bans[device.ID]; already {
		return
	}
	kept := e.appendStrikeLocked(now, device, dedupKey, reason, preview)
	// 所有立即封禁均遵守本机回环豁免，避免本机调试锁死自己
	if e.policy.ExemptLoopback && device.DirectLoopback {
		return
	}
	ban := &DeviceBan{
		DeviceID:    device.ID,
		Source:      device.Source,
		Label:       cmp.Or(device.Label, device.ID),
		Reason:      reason,
		Preview:     preview,
		StrikeCount: max(len(kept), 1),
		BannedAt:    now,
		LastSeenAt:  now,
	}
	e.bans[device.ID] = ban
	e.persistBan(ban)
	slog.Warn(fmt.Sprintf("客户端设备触发即时封禁 | 设备=%s | 原因=%s", device.ID, reason), "source", "service")
}

func (e *Engine) appendStrikeLocked(now time.Time, device ClientDevice, dedupKey, reason, preview string) []strikeRecord {
	return e.appendWeightedStrikesLocked(now, device, dedupKey, reason, preview, 1)
}

func (e *Engine) appendWeightedStrikesLocked(now time.Time, device ClientDevice, dedupKey, reason, preview string, weight int) []strikeRecord {
	if weight < 1 {
		weight = 1
	}
	if dedupKey != "" {
		key := device.ID + "\x00" + dedupKey
		if last, seen := e.dedup[key]; seen && now.Sub(last) < RetryDedupWindow {
			return e.strikes[device.ID]
		}
		e.dedup[key] = now
	}

	cutoff := now.Add(-e.policy.StrikeWindow)
	kept := e.strikes[device.ID][:0]
	for _, item := range e.strikes[device.ID] {
		if !item.createdAt.Before(cutoff) {
			kept = append(kept, item)
		}
	}
	for range weight {
		rec := strikeRecord{
			deviceID:  device.ID,
			source:    device.Source,
			label:     device.Label,
			dedupKey:  dedupKey,
			reason:    reason,
			preview:   preview,
			createdAt: now,
		}
		kept = append(kept, rec)
		_, _ = e.db.Exec(`INSERT INTO device_strikes (device_id, source, label, dedup_key, reason, preview, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			rec.deviceID, rec.source, rec.label, rec.dedupKey, rec.reason, rec.preview, now.UnixMilli())
	}
	e.strikes[device.ID] = kept
	return kept
}

func (e *Engine) matchExactLocked(prepared PreparedPrompt) *RefusalEntry {
	if prepared.SystemHash != "" {
		if hit := e.cache[prepared.SystemHash]; hit != nil && hit.Track == TrackSystem {
			return hit
		}
	}
	if prepared.CombinedHash != "" {
		if hit := e.cache[prepared.CombinedHash]; hit != nil {
			return hit
		}
	}
	if prepared.UserHash != "" {
		if hit := e.cache[prepared.UserHash]; hit != nil && hit.Track != TrackSystem {
			return hit
		}
	}
	return nil
}

func (e *Engine) matchSimilarLocked(prepared PreparedPrompt, threshold float64) (*RefusalEntry, float64) {
	if prepared.UserSig == nil && prepared.SystemSig == nil {
		return nil, 0
	}
	var best *RefusalEntry
	var bestScore float64
	for _, entry := range e.active {
		if entry.sig == nil {
			continue
		}
		var score float64
		if entry.Track == TrackSystem {
			if prepared.SystemSig != nil {
				score = Similarity(prepared.SystemSig, entry.sig)
			}
		} else {
			if prepared.UserSig != nil {
				score = Similarity(prepared.UserSig, entry.sig)
			}
		}
		if score >= threshold && score > bestScore {
			best, bestScore = entry, score
		}
	}
	return best, bestScore
}

func (e *Engine) findMatchingSystemCandidateLocked(prepared PreparedPrompt, threshold float64) *systemCandidate {
	if cand, ok := e.candidates[prepared.SystemHash]; ok {
		return cand
	}
	if prepared.SystemSig == nil {
		return nil
	}
	var best *systemCandidate
	var bestScore float64
	for _, cand := range e.candidates {
		if cand.sysSig == nil {
			continue
		}
		if score := Similarity(prepared.SystemSig, cand.sysSig); score >= threshold && score > bestScore {
			best, bestScore = cand, score
		}
	}
	return best
}

func isDistinctUser(cand *systemCandidate, prepared PreparedPrompt) bool {
	if cand.firstUserHash == prepared.UserHash {
		return false
	}
	if cand.firstUserSig != nil && prepared.UserSig != nil && Similarity(cand.firstUserSig, prepared.UserSig) >= 0.5 {
		return false
	}
	return true
}

func (e *Engine) saveSystemCandidateLocked(now time.Time, model string, prepared PreparedPrompt) {
	if len(e.candidates) >= maxSystemCandidates {
		var oldestKey string
		var oldestTime time.Time
		for key, item := range e.candidates {
			if oldestKey == "" || item.lastSeenAt.Before(oldestTime) {
				oldestKey, oldestTime = key, item.lastSeenAt
			}
		}
		if oldestKey != "" {
			delete(e.candidates, oldestKey)
			_, _ = e.db.Exec(`DELETE FROM system_candidates WHERE sys_hash = ?`, oldestKey)
		}
	}
	cand := &systemCandidate{
		sysHash:       prepared.SystemHash,
		sysSig:        prepared.SystemSig,
		firstUserHash: prepared.UserHash,
		firstUserSig:  prepared.UserSig,
		preview:       prepared.SystemPreview,
		model:         model,
		createdAt:     now,
		lastSeenAt:    now,
	}
	e.candidates[prepared.SystemHash] = cand
	_, _ = e.db.Exec(`INSERT INTO system_candidates (sys_hash, sys_sig, first_user_hash, first_user_sig, preview, model, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (sys_hash) DO UPDATE SET last_seen_at = excluded.last_seen_at`,
		cand.sysHash, EncodeSignature(cand.sysSig), cand.firstUserHash, EncodeSignature(cand.firstUserSig),
		cand.preview, cand.model, now.UnixMilli(), now.UnixMilli())
}

func (e *Engine) upsertRefusalLocked(now time.Time, fingerprint, track, model, origin, reason, preview string, sig *Signature) {
	if fingerprint == "" {
		return
	}
	reason = truncatePreview(reason)
	entry, exists := e.cache[fingerprint]
	if exists {
		entry.LastSeenAt = now
		if entry.Preview == "" && preview != "" {
			entry.Preview = preview
		}
		if entry.Reason == "" && reason != "" {
			entry.Reason = reason
		}
		if entry.sig == nil && sig != nil {
			entry.sig = sig
			entry.HasSignature = true
		}
		if track == TrackSystem {
			entry.Track = TrackSystem
		}
	} else {
		entry = &RefusalEntry{
			Fingerprint:  fingerprint,
			Track:        track,
			Model:        model,
			Origin:       origin,
			Reason:       reason,
			Preview:      preview,
			HasSignature: sig != nil,
			CreatedAt:    now,
			LastSeenAt:   now,
			sig:          sig,
		}
		e.cache[fingerprint] = entry
	}
	e.promoteActiveLocked(entry)
	_, err := e.db.Exec(`INSERT INTO refusal_cache (fingerprint, track, model, origin, reason, preview, signature, hit_count, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (fingerprint) DO UPDATE SET
			track = excluded.track,
			reason = CASE WHEN refusal_cache.reason = '' THEN excluded.reason ELSE refusal_cache.reason END,
			preview = CASE WHEN refusal_cache.preview = '' THEN excluded.preview ELSE refusal_cache.preview END,
			signature = COALESCE(excluded.signature, refusal_cache.signature),
			last_seen_at = excluded.last_seen_at`,
		entry.Fingerprint, entry.Track, entry.Model, entry.Origin, entry.Reason, entry.Preview,
		EncodeSignature(entry.sig), entry.HitCount, entry.CreatedAt.UnixMilli(), entry.LastSeenAt.UnixMilli())
	if err != nil {
		slog.Warn("保存拒答缓存失败 | 错误="+err.Error(), "source", "service")
	}
}

func (e *Engine) promoteActiveLocked(entry *RefusalEntry) {
	if entry.sig == nil {
		return
	}
	idx := slices.Index(e.active, entry)
	if idx == 0 {
		return
	}
	if idx > 0 {
		copy(e.active[1:idx+1], e.active[0:idx])
		e.active[0] = entry
		return
	}
	if len(e.active) < MaxActiveRefusals {
		e.active = append([]*RefusalEntry{entry}, e.active...)
		return
	}
	copy(e.active[1:], e.active[:MaxActiveRefusals-1])
	e.active[0] = entry
}

func (e *Engine) recordStrikeLocked(now time.Time, device ClientDevice, dedupKey, reason, preview string) {
	e.recordWeightedStrikeLocked(now, device, dedupKey, reason, preview, 1)
}

func (e *Engine) recordWeightedStrikeLocked(now time.Time, device ClientDevice, dedupKey, reason, preview string, weight int) {
	if !e.policy.DeviceBanEnabled || device.ID == "" {
		return
	}
	if _, already := e.bans[device.ID]; already {
		return
	}
	kept := e.appendWeightedStrikesLocked(now, device, dedupKey, reason, preview, weight)

	// 本机回环直连在开启豁免时只记录违规流水，不自动封禁客户端设备
	if e.policy.ExemptLoopback && device.DirectLoopback {
		return
	}

	if len(kept) >= e.policy.StrikeLimit {
		ban := &DeviceBan{
			DeviceID:    device.ID,
			Source:      device.Source,
			Label:       cmp.Or(device.Label, device.ID),
			Reason:      reason,
			Preview:     preview,
			StrikeCount: len(kept),
			BannedAt:    now,
			LastSeenAt:  now,
		}
		e.bans[device.ID] = ban
		e.persistBan(ban)
		slog.Warn(fmt.Sprintf("客户端设备触发风控上限已封禁 | 设备=%s | 次数=%d | 原因=%s", device.ID, len(kept), reason), "source", "service")
	}
}

func (e *Engine) persistBan(ban *DeviceBan) {
	manual := 0
	if ban.Manual {
		manual = 1
	}
	_, err := e.db.Exec(`INSERT INTO device_bans (device_id, source, label, reason, preview, strike_count, hit_count, manual, banned_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (device_id) DO UPDATE SET
			source = excluded.source,
			label = excluded.label,
			reason = excluded.reason,
			preview = excluded.preview,
			strike_count = excluded.strike_count,
			manual = excluded.manual,
			banned_at = excluded.banned_at,
			last_seen_at = excluded.last_seen_at`,
		ban.DeviceID, ban.Source, ban.Label, ban.Reason, ban.Preview,
		ban.StrikeCount, ban.HitCount, manual, ban.BannedAt.UnixMilli(), ban.LastSeenAt.UnixMilli())
	if err != nil {
		slog.Warn("保存客户端设备封禁失败 | 错误="+err.Error(), "source", "service")
	}
}

func (e *Engine) persistBanHit(deviceID string, hitCount int64, at time.Time) {
	_, _ = e.db.Exec(`UPDATE device_bans SET hit_count = ?, last_seen_at = ? WHERE device_id = ?`, hitCount, at.UnixMilli(), deviceID)
}

func (e *Engine) persistRefusalHit(fingerprint string, hitCount int64, at time.Time) {
	_, _ = e.db.Exec(`UPDATE refusal_cache SET hit_count = ?, last_seen_at = ? WHERE fingerprint = ?`, hitCount, at.UnixMilli(), fingerprint)
}

func (e *Engine) load() error {
	now := e.now().UTC()
	cutoff := now.Add(-max(e.policy.StrikeWindow, 7*24*time.Hour))
	_, _ = e.db.Exec(`DELETE FROM device_strikes WHERE created_at < ?`, cutoff.UnixMilli())

	rows, err := e.db.Query(`SELECT fingerprint, track, model, origin, reason, preview, signature, hit_count, created_at, last_seen_at
		FROM refusal_cache ORDER BY last_seen_at DESC`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var entry RefusalEntry
		var sigBytes []byte
		var createdMS, seenMS int64
		if err := rows.Scan(&entry.Fingerprint, &entry.Track, &entry.Model, &entry.Origin, &entry.Reason, &entry.Preview, &sigBytes, &entry.HitCount, &createdMS, &seenMS); err != nil {
			_ = rows.Close()
			return err
		}
		entry.sig = DecodeSignature(sigBytes)
		entry.HasSignature = entry.sig != nil
		entry.CreatedAt = time.UnixMilli(createdMS).UTC()
		entry.LastSeenAt = time.UnixMilli(seenMS).UTC()
		copied := entry
		e.cache[copied.Fingerprint] = &copied
		if copied.sig != nil && len(e.active) < MaxActiveRefusals {
			e.active = append(e.active, &copied)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	candRows, err := e.db.Query(`SELECT sys_hash, sys_sig, first_user_hash, first_user_sig, preview, model, created_at, last_seen_at
		FROM system_candidates ORDER BY last_seen_at DESC LIMIT ?`, maxSystemCandidates)
	if err != nil {
		return err
	}
	for candRows.Next() {
		var cand systemCandidate
		var sysSigBytes, userSigBytes []byte
		var createdMS, seenMS int64
		if err := candRows.Scan(&cand.sysHash, &sysSigBytes, &cand.firstUserHash, &userSigBytes, &cand.preview, &cand.model, &createdMS, &seenMS); err != nil {
			_ = candRows.Close()
			return err
		}
		cand.sysSig = DecodeSignature(sysSigBytes)
		cand.firstUserSig = DecodeSignature(userSigBytes)
		cand.createdAt = time.UnixMilli(createdMS).UTC()
		cand.lastSeenAt = time.UnixMilli(seenMS).UTC()
		copied := cand
		e.candidates[copied.sysHash] = &copied
	}
	_ = candRows.Close()

	banRows, err := e.db.Query(`SELECT device_id, source, label, reason, preview, strike_count, hit_count, manual, banned_at, last_seen_at FROM device_bans`)
	if err != nil {
		return err
	}
	for banRows.Next() {
		var ban DeviceBan
		var manual int
		var bannedMS, seenMS int64
		if err := banRows.Scan(&ban.DeviceID, &ban.Source, &ban.Label, &ban.Reason, &ban.Preview, &ban.StrikeCount, &ban.HitCount, &manual, &bannedMS, &seenMS); err != nil {
			_ = banRows.Close()
			return err
		}
		ban.Manual = manual != 0
		ban.BannedAt = time.UnixMilli(bannedMS).UTC()
		ban.LastSeenAt = time.UnixMilli(seenMS).UTC()
		copied := ban
		e.bans[copied.DeviceID] = &copied
	}
	_ = banRows.Close()

	strikeRows, err := e.db.Query(`SELECT device_id, source, label, dedup_key, reason, preview, created_at FROM device_strikes ORDER BY created_at ASC`)
	if err != nil {
		return err
	}
	for strikeRows.Next() {
		var rec strikeRecord
		var createdMS int64
		if err := strikeRows.Scan(&rec.deviceID, &rec.source, &rec.label, &rec.dedupKey, &rec.reason, &rec.preview, &createdMS); err != nil {
			_ = strikeRows.Close()
			return err
		}
		rec.createdAt = time.UnixMilli(createdMS).UTC()
		e.strikes[rec.deviceID] = append(e.strikes[rec.deviceID], rec)
		if rec.dedupKey != "" {
			e.dedup[rec.deviceID+"\x00"+rec.dedupKey] = rec.createdAt
		}
	}
	_ = strikeRows.Close()
	return nil
}
