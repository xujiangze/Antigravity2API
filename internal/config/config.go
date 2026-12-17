// Package config 读取、校验与保存 .env 配置，并应用本次启动的命令行覆盖
package config

import (
	"bytes"
	"flag"
	"fmt"
	"maps"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/internal/intercept"
	"github.com/Mag1cFall/Antigravity2API/internal/prompt"
	"github.com/Mag1cFall/Antigravity2API/internal/robustio"
)

// File 是服务读取与保存配置的 env 文件
const File = ".env"

// Keys 是 .env 的全部配置项，顺序即保存顺序
var Keys = []string{
	"LISTEN",
	"OPEN_UI",
	"API_KEYS",
	"API_KEY_ACCOUNTS",
	"API_KEY_NAMES",
	"GEMINI_PASSTHROUGH",
	"AUTH_DIR",
	"RUNTIME_DIR",
	"HIDE_DOCK_ICON",
	"CLIENT_VERSION",
	"PROXY",
	"SYSTEM_PROMPT",
	"SYSTEM_PROMPT_TEMPLATE",
	"SYSTEM_PROMPT_USER_TEMPLATE",
	"CLIENT_SYSTEM_PROMPT",
	"REJECTED_RULES",
	"INTERCEPT_ENABLED",
	"INTERCEPT_HARD_RULES_ENABLED",
	"INTERCEPT_HARD_RULES",
	"INTERCEPT_REFUSAL_ENABLED",
	"INTERCEPT_SIMILARITY_ENABLED",
	"INTERCEPT_SIMILARITY",
	"INTERCEPT_DEVICE_BAN_ENABLED",
	"INTERCEPT_STRIKE_LIMIT",
	"INTERCEPT_STRIKE_WINDOW",
	"INTERCEPT_EXEMPT_LOOPBACK",
	"INTERCEPT_CLIENT_PROMPT",
	"MODEL_MAPPING",
	"MODEL_ACCOUNTS",
	"HIDE_MODELS",
	"MEDIA_OUTPUT",
	"MEDIA_BASE_URL",
	"ACCOUNT_CONCURRENCY",
	"MAX_ACCOUNT_SWITCHES",
	"MAX_QUOTA_SWITCHES",
	"ACCOUNT_SWITCH_INTERVAL",
	"ROUTING_STRATEGY",
	"PREFER_LOWER_TIER_MODELS",
	"REQUEST_TIMEOUT",
	"FIRST_EVENT_HEDGE",
	"FIRST_EVENT_HEDGE_MODELS",
	"FIRST_EVENT_TIMEOUT",
	"NONSTREAM_KEEPALIVE",
	"FAKE_STREAM",
	"QUOTA_REFRESH_INTERVAL",
	"QUOTA_RESERVE_PERCENT",
	"QUOTA_PACING",
	"QUOTA_PACING_RATE",
	"QUOTA_PACING_STOP_PERCENT",
	"QUOTA_PACING_RESUME_PERCENT",
	"WEEKLY_QUOTA_WARMUP",
	"LOG_LEVEL",
	"LOG_FORMAT",
	"LOG_FILE",
	"LOG_MAX_TOTAL_MB",
	"REQUEST_LOG_BODIES",
	"ADMIN_AUTH_ENABLED",
	"ADMIN_USERNAME",
	"ADMIN_PASSWORD",
	"ADMIN_REMEMBER_TIMEOUT",
}

// RestartKeys 是重启服务后才生效的配置项，其余项保存后下一次请求生效
var RestartKeys = []string{"LISTEN", "AUTH_DIR", "RUNTIME_DIR"}

// systemPrompts 是系统提示档位：全保留、中等、激进与自定义
var systemPrompts = []string{string(prompt.TierFull), string(prompt.TierMedium), string(prompt.TierAggressive), string(prompt.TierCustom)}

// clientPlacements 是客户端系统提示的位置：接在官方段之后，或放到首轮 user 的文本最前面
var clientPlacements = []string{string(prompt.PlacementSystem), string(prompt.PlacementUser)}

// clientPromptModes 是客户端识别关的模式：关闭、仅记录与拦截
var clientPromptModes = []string{intercept.ClientPromptOff, intercept.ClientPromptObserve, intercept.ClientPromptEnforce}

// mediaOutputs 是 MEDIA_OUTPUT 的取值：inline 以 data URL 内联，url 保存后以本服务链接引用
var mediaOutputs = []string{"inline", "url"}

// routingStrategies 是账户调度策略：轮询与先用满一个账户
var routingStrategies = []string{"round-robin", "fill-first"}

// logLevels 是服务日志级别
var logLevels = []string{"debug", "info", "warn", "error"}

// logFormats 是服务日志格式
var logFormats = []string{"json", "text"}

// FirstEventHedgeOff 表示首字超时不发起备用请求
const FirstEventHedgeOff = "off"

// FirstEventHedgeAuto 表示按模型近期原请求首字等待的 p95 发起备用请求
const FirstEventHedgeAuto = "auto"

// FirstEventTimeoutOff 表示不限制单次尝试等待首个上游事件的时间
const FirstEventTimeoutOff = "off"

// AccountSwitchIntervalOff 表示换号前不等待最短间隔
const AccountSwitchIntervalOff = "off"

// MaxQuotaSwitchesOff 表示额度失败换号次数不限制
const MaxQuotaSwitchesOff = "off"

// LogFileMB 是单个日志文件的轮转大小
const LogFileMB = 10

// MinPacingRate 与 MaxPacingRate 是回落速率的取值上下限，单位为每小时下降的百分点：更慢时 9 天的额度快照留不住水位
const (
	MinPacingRate = 0.5
	MaxPacingRate = 24.0
)

// deprecatedKeys 是已废弃、加载时忽略并记入 Deprecated 的配置项
var deprecatedKeys = []string{"QUOTA_PACING_WINDOW", "QUOTA_PACING_PERCENT", "QUOTA_PACING_HEADROOM_PERCENT"}

// MaxAdminRememberTimeout 是记住登录时长的上限
const MaxAdminRememberTimeout = 90 * 24 * time.Hour

// Config 保存服务的全部配置
type Config struct {
	Listen string
	// OpenUI 控制命令行版启动后是否用系统浏览器打开管理端，nil 表示沿用默认（无启动参数时打开）
	OpenUI  *bool
	APIKeys []string
	// APIKeyAccounts 是 API key 到它可用账户的绑定，没有绑定的 key 可用全部账户
	APIKeyAccounts map[string][]string
	// APIKeyNames 是 API key 到备注名的映射，管理端以备注名显示该 key
	APIKeyNames map[string]string
	// GeminiPassthrough 仅接受 Gemini 接口，按请求固定运行模式（ADR 0011）。
	GeminiPassthrough bool
	AuthDir           string
	RuntimeDir        string
	// HideDockIcon 为真时 macOS 桌面版只显示菜单栏图标，不显示 Dock 图标
	HideDockIcon  bool
	ClientVersion string
	Proxy         string
	SystemPrompt  string
	// SystemPromptTemplate 是 custom 档的 system 模板
	SystemPromptTemplate string
	// SystemPromptUserTemplate 是 custom 档的 user 轮模板，为空时 user 轮不包装
	SystemPromptUserTemplate string
	// ClientSystemPrompt 是客户端系统提示的位置：system 接在官方段之后，user 放到首个带文本的 user 轮文本最前面
	ClientSystemPrompt string
	// RejectedRules 是与上游拒绝句列表合并使用的自定义规则，语法同 rules/rejected.txt，默认为 prompt.DefaultRejectedRules
	RejectedRules string
	// InterceptEnabled 控制选号出站前的前置风控总开关（不影响客户端识别关）
	InterceptEnabled bool
	// InterceptHardRulesEnabled 为旧版硬规则开关，仅在首次缺少 hard-regex-rules.json 时用于自动迁移
	InterceptHardRulesEnabled bool
	// InterceptHardRules 为旧版自定义硬规则文本，仅在首次缺少 hard-regex-rules.json 时用于自动迁移
	InterceptHardRules string
	// InterceptRefusalEnabled 控制第 4 关双轨拒答缓存拦截开关
	InterceptRefusalEnabled bool
	// InterceptSimilarityEnabled 控制拒答缓存 MinHash 近似拦截开关
	InterceptSimilarityEnabled bool
	// InterceptSimilarity 是近似拦截阈值百分比，取 80、85、90 或 95
	InterceptSimilarity int
	// InterceptDeviceBanEnabled 控制第 1 关客户端设备封禁总开关（关闭后跳过已封禁与手动封禁拦截，且不再记录违规记次或新增封禁）
	InterceptDeviceBanEnabled bool
	// InterceptStrikeLimit 是统计窗口内触发封禁客户端设备的违规记次上限
	InterceptStrikeLimit int
	// InterceptStrikeWindow 是统计客户端设备违规记次的滑动时间窗口
	InterceptStrikeWindow time.Duration
	// InterceptExemptLoopback 为真时本机无转发头的回环直连免封设备（蒸馏检测、硬正则与拒答缓存照常拦截）
	InterceptExemptLoopback bool
	// InterceptClientPrompt 是第 6 关客户端识别的模式：off 关闭、observe 仅记录、enforce 拦截；不受 InterceptEnabled 影响
	InterceptClientPrompt string
	// ModelMapping 是客户端模型名到目录模型 ID 的映射，按书写顺序匹配
	ModelMapping []ModelAlias
	// ModelAccounts 是目录模型 ID 到它可用账户的绑定，没有绑定的模型可用全部账户
	ModelAccounts map[string][]string
	// HideModels 是不在公开 API 中提供的模型 ID
	HideModels []string
	// MediaOutput 是 Chat、Messages 正文与 Images url 格式中生成媒体的输出方式
	MediaOutput string
	// MediaBaseURL 是媒体链接使用的服务地址，为空时取请求的地址
	MediaBaseURL       string
	AccountConcurrency int
	// MaxAccountSwitches 是一个请求因额度以外的失败换账户的次数上限，0 为不换号
	MaxAccountSwitches int
	// MaxQuotaSwitches 是一个请求因额度失败（429）换账户的次数上限：off、0 或正整数
	MaxQuotaSwitches string
	// AccountSwitchInterval 是同一请求内前一个账户失败后换到下一个账户的最短间隔：off 或正整数秒
	AccountSwitchInterval string
	RoutingStrategy       string
	// PreferLowerTierModels 是同优先级内先用套餐低的账户的模型 ID
	PreferLowerTierModels []string
	RequestTimeout        time.Duration
	// FirstEventHedge 是首字超时备用请求的等待：off、auto 或正整数秒
	FirstEventHedge string
	// FirstEventHedgeModels 是发起备用请求的模型 ID
	FirstEventHedgeModels []string
	// FirstEventTimeout 是单次尝试从取得账户起等待首个上游事件的上限：off 或正整数秒
	FirstEventTimeout string
	// NonstreamKeepalive 为真时非流式请求等待结果期间每 10 秒写出一个换行
	NonstreamKeepalive bool
	// FakeStream 为真时流式请求先按非流式取得完整结果再以流式输出
	FakeStream bool
	// QuotaRefreshInterval 是后台刷新全部账户额度的间隔，为 0 时不刷新
	QuotaRefreshInterval time.Duration
	LogLevel             string
	LogFormat            string
	LogFile              bool
	LogMaxTotalMB        int
	RequestLogBodies     bool
	AdminAuthEnabled     bool
	AdminUsername        string
	AdminPassword        string
	// AdminRememberTimeout 是记住登录时长，即勾选记住登录后管理会话自登录起的有效期，为 0 时不提供记住登录
	AdminRememberTimeout time.Duration
	// QuotaReservePercent 是额度保留比例，额度组剩余比例不高于它时调度视为该组耗尽
	QuotaReservePercent int
	// QuotaPacing 为真时启用额度配速：账户一个额度组的配速水位达到停派水位时，调度不再向它分配该组的新请求
	QuotaPacing bool
	// QuotaPacingRate 是回落速率，即配速水位每小时下降的百分点
	QuotaPacingRate float64
	// QuotaPacingStopPercent 是停派水位，配速水位达到它时停止派发该额度组，单位为每周额度的百分点
	QuotaPacingStopPercent int
	// QuotaPacingResumePercent 是恢复水位，停派中只有水位低于它才恢复派发
	QuotaPacingResumePercent int
	// WeeklyQuotaWarmup 为真时在定时额度刷新后为周额度窗口未开始计时的账户发一次最小请求
	WeeklyQuotaWarmup bool
	// Invalid 是加载时取值无效、改用默认值的配置项
	Invalid []InvalidValue
	// Deprecated 是仍在 env 文件中出现、但已废弃且未读取的配置项
	Deprecated []string
	// Environment 是取自进程环境变量、覆盖 .env 的配置项
	Environment []string
}

// InvalidValue 是加载时取值无效、改用默认值的配置项
type InvalidValue struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Reason string `json:"reason"`
}

// secretKeys 是取值可能含凭据的配置项，无效时不记录原值
var secretKeys = []string{"API_KEYS", "PROXY", "ADMIN_PASSWORD"}

// Default 返回可直接启动的默认配置
func Default() Config {
	return Config{
		Listen:                     "127.0.0.1:8017",
		AuthDir:                    "auth",
		RuntimeDir:                 "runtime",
		ClientVersion:              antigravity.DefaultClientVersion,
		SystemPrompt:               "full",
		SystemPromptTemplate:       prompt.Builtins[prompt.TierMedium].System,
		SystemPromptUserTemplate:   prompt.Builtins[prompt.TierMedium].User,
		ClientSystemPrompt:         string(prompt.PlacementUser),
		RejectedRules:              prompt.DefaultRejectedRules,
		InterceptEnabled:           true,
		InterceptHardRulesEnabled:  true,
		InterceptRefusalEnabled:    true,
		InterceptSimilarityEnabled: true,
		InterceptSimilarity:        90,
		InterceptDeviceBanEnabled:  true,
		InterceptStrikeLimit:       3,
		InterceptStrikeWindow:      24 * time.Hour,
		InterceptExemptLoopback:    true,
		InterceptClientPrompt:      intercept.ClientPromptEnforce,
		MediaOutput:                "inline",
		AccountConcurrency:         2,
		MaxAccountSwitches:         3,
		MaxQuotaSwitches:           MaxQuotaSwitchesOff,
		AccountSwitchInterval:      AccountSwitchIntervalOff,
		RoutingStrategy:            "round-robin",
		RequestTimeout:             5 * time.Minute,
		FirstEventHedge:            FirstEventHedgeAuto,
		FirstEventHedgeModels:      []string{"gemini-4-carbon", "gemini-4-argon"},
		FirstEventTimeout:          FirstEventTimeoutOff,
		NonstreamKeepalive:         true,
		QuotaRefreshInterval:       15 * time.Minute,
		// QuotaPacing 默认启用配速：每小时回落 1 个百分点，水位达到 20 个百分点停派、低于 15 个百分点恢复
		QuotaPacing:              true,
		QuotaPacingRate:          1,
		QuotaPacingStopPercent:   20,
		QuotaPacingResumePercent: 15,
		LogLevel:                 "info",
		LogFormat:                "json",
		LogFile:                  true,
		LogMaxTotalMB:            500,
		AdminUsername:            "admin",
		AdminRememberTimeout:     30 * 24 * time.Hour,
	}
}

// Load 读取 env 文件，进程环境变量中的同名项覆盖文件值并记入 Environment，取值无效的项改用默认值并记入 Invalid，文件不存在时使用默认值
func Load(path string) (Config, error) {
	values, err := readEnvFile(path)
	if err != nil {
		return Config{}, err
	}
	cfg := Default()
	for _, key := range Keys {
		if value, ok := os.LookupEnv(key); ok {
			values[key] = value
			cfg.Environment = append(cfg.Environment, key)
		}
	}
	for _, key := range deprecatedKeys {
		if _, ok := values[key]; ok {
			cfg.Deprecated = append(cfg.Deprecated, key)
			continue
		}
		if _, ok := os.LookupEnv(key); ok {
			cfg.Deprecated = append(cfg.Deprecated, key)
		}
	}
	defaults := Default().Values()
	reject := func(key string, err error) {
		cfg.Set(map[string]string{key: defaults[key]})
		value, ok := values[key]
		if !ok || slices.ContainsFunc(cfg.Invalid, func(item InvalidValue) bool { return item.Key == key }) {
			return
		}
		if slices.Contains(secretKeys, key) {
			value = ""
		}
		cfg.Invalid = append(cfg.Invalid, InvalidValue{Key: key, Value: value, Reason: err.Error()})
	}
	for _, key := range Keys {
		if value, ok := values[key]; ok {
			if err := cfg.Set(map[string]string{key: value}); err != nil {
				reject(key, err)
			}
		}
	}
	for _, check := range checks {
		if err := check.check(cfg); err != nil {
			for _, key := range check.keys {
				reject(key, err)
			}
		}
	}
	return cfg, nil
}

// Set 把 env 文本值解析到配置，未出现的项保持原值
func (c *Config) Set(values map[string]string) error {
	var err error
	text := func(key string, target *string) {
		if value, ok := values[key]; ok {
			*target = strings.TrimSpace(value)
		}
	}
	boolean := func(key string, target *bool) {
		if value, ok := values[key]; ok && err == nil {
			if *target, err = strconv.ParseBool(strings.TrimSpace(value)); err != nil {
				err = fmt.Errorf("%s 必须是 true 或 false", key)
			}
		}
	}
	integer := func(key string, target *int) {
		if value, ok := values[key]; ok && err == nil {
			if *target, err = strconv.Atoi(strings.TrimSpace(value)); err != nil {
				err = fmt.Errorf("%s 必须是整数", key)
			}
		}
	}
	duration := func(key string, target *time.Duration) {
		if value, ok := values[key]; ok && err == nil {
			if *target, err = time.ParseDuration(strings.TrimSpace(value)); err != nil {
				err = fmt.Errorf("%s 必须是时长，例如 30s 或 2m", key)
			}
		}
	}
	number := func(key string, target *float64) {
		if value, ok := values[key]; ok && err == nil {
			if *target, err = strconv.ParseFloat(strings.TrimSpace(value), 64); err != nil {
				err = fmt.Errorf("%s 必须是数字，例如 1 或 1.5", key)
			}
		}
	}
	text("LISTEN", &c.Listen)
	if value, ok := values["OPEN_UI"]; ok && err == nil {
		if trimmed := strings.TrimSpace(value); trimmed == "" {
			c.OpenUI = nil
		} else if parsed, parseErr := strconv.ParseBool(trimmed); parseErr != nil {
			err = fmt.Errorf("OPEN_UI 必须是 true 或 false")
		} else {
			c.OpenUI = &parsed
		}
	}
	if value, ok := values["API_KEYS"]; ok {
		c.APIKeys = SplitList(value)
	}
	if value, ok := values["API_KEY_ACCOUNTS"]; ok && err == nil {
		c.APIKeyAccounts, err = parseAPIKeyAccounts(value)
	}
	if value, ok := values["API_KEY_NAMES"]; ok && err == nil {
		c.APIKeyNames, err = parseAPIKeyNames(value)
	}
	text("AUTH_DIR", &c.AuthDir)
	text("RUNTIME_DIR", &c.RuntimeDir)
	boolean("HIDE_DOCK_ICON", &c.HideDockIcon)
	text("CLIENT_VERSION", &c.ClientVersion)
	text("PROXY", &c.Proxy)
	text("SYSTEM_PROMPT", &c.SystemPrompt)
	if value, ok := values["SYSTEM_PROMPT_TEMPLATE"]; ok {
		c.SystemPromptTemplate = value
	}
	if value, ok := values["SYSTEM_PROMPT_USER_TEMPLATE"]; ok {
		c.SystemPromptUserTemplate = value
	}
	text("CLIENT_SYSTEM_PROMPT", &c.ClientSystemPrompt)
	if value, ok := values["REJECTED_RULES"]; ok {
		c.RejectedRules = value
	}
	boolean("INTERCEPT_ENABLED", &c.InterceptEnabled)
	boolean("GEMINI_PASSTHROUGH", &c.GeminiPassthrough)
	boolean("INTERCEPT_HARD_RULES_ENABLED", &c.InterceptHardRulesEnabled)
	if value, ok := values["INTERCEPT_HARD_RULES"]; ok {
		c.InterceptHardRules = value
	}
	boolean("INTERCEPT_REFUSAL_ENABLED", &c.InterceptRefusalEnabled)
	boolean("INTERCEPT_SIMILARITY_ENABLED", &c.InterceptSimilarityEnabled)
	integer("INTERCEPT_SIMILARITY", &c.InterceptSimilarity)
	boolean("INTERCEPT_DEVICE_BAN_ENABLED", &c.InterceptDeviceBanEnabled)
	integer("INTERCEPT_STRIKE_LIMIT", &c.InterceptStrikeLimit)
	duration("INTERCEPT_STRIKE_WINDOW", &c.InterceptStrikeWindow)
	boolean("INTERCEPT_EXEMPT_LOOPBACK", &c.InterceptExemptLoopback)
	text("INTERCEPT_CLIENT_PROMPT", &c.InterceptClientPrompt)
	if value, ok := values["MODEL_MAPPING"]; ok && err == nil {
		c.ModelMapping, err = parseModelMapping(value)
	}
	if value, ok := values["MODEL_ACCOUNTS"]; ok && err == nil {
		c.ModelAccounts, err = parseModelAccounts(value)
	}
	if value, ok := values["HIDE_MODELS"]; ok {
		c.HideModels = SplitList(value)
	}
	text("MEDIA_OUTPUT", &c.MediaOutput)
	c.MediaOutput = strings.ToLower(c.MediaOutput)
	text("MEDIA_BASE_URL", &c.MediaBaseURL)
	integer("ACCOUNT_CONCURRENCY", &c.AccountConcurrency)
	integer("MAX_ACCOUNT_SWITCHES", &c.MaxAccountSwitches)
	text("MAX_QUOTA_SWITCHES", &c.MaxQuotaSwitches)
	c.MaxQuotaSwitches = strings.ToLower(c.MaxQuotaSwitches)
	text("ACCOUNT_SWITCH_INTERVAL", &c.AccountSwitchInterval)
	c.AccountSwitchInterval = strings.ToLower(c.AccountSwitchInterval)
	text("ROUTING_STRATEGY", &c.RoutingStrategy)
	if value, ok := values["PREFER_LOWER_TIER_MODELS"]; ok {
		c.PreferLowerTierModels = SplitList(value)
	}
	duration("REQUEST_TIMEOUT", &c.RequestTimeout)
	text("FIRST_EVENT_HEDGE", &c.FirstEventHedge)
	c.FirstEventHedge = strings.ToLower(c.FirstEventHedge)
	if value, ok := values["FIRST_EVENT_HEDGE_MODELS"]; ok {
		c.FirstEventHedgeModels = SplitList(value)
	}
	text("FIRST_EVENT_TIMEOUT", &c.FirstEventTimeout)
	c.FirstEventTimeout = strings.ToLower(c.FirstEventTimeout)
	boolean("NONSTREAM_KEEPALIVE", &c.NonstreamKeepalive)
	boolean("FAKE_STREAM", &c.FakeStream)
	duration("QUOTA_REFRESH_INTERVAL", &c.QuotaRefreshInterval)
	integer("QUOTA_RESERVE_PERCENT", &c.QuotaReservePercent)
	boolean("QUOTA_PACING", &c.QuotaPacing)
	number("QUOTA_PACING_RATE", &c.QuotaPacingRate)
	c.QuotaPacingRate = math.Round(c.QuotaPacingRate*10) / 10
	integer("QUOTA_PACING_STOP_PERCENT", &c.QuotaPacingStopPercent)
	integer("QUOTA_PACING_RESUME_PERCENT", &c.QuotaPacingResumePercent)
	boolean("WEEKLY_QUOTA_WARMUP", &c.WeeklyQuotaWarmup)
	text("LOG_LEVEL", &c.LogLevel)
	c.LogLevel = strings.ToLower(c.LogLevel)
	text("LOG_FORMAT", &c.LogFormat)
	c.LogFormat = strings.ToLower(c.LogFormat)
	boolean("LOG_FILE", &c.LogFile)
	integer("LOG_MAX_TOTAL_MB", &c.LogMaxTotalMB)
	boolean("REQUEST_LOG_BODIES", &c.RequestLogBodies)
	boolean("ADMIN_AUTH_ENABLED", &c.AdminAuthEnabled)
	text("ADMIN_USERNAME", &c.AdminUsername)
	if value, ok := values["ADMIN_PASSWORD"]; ok {
		c.AdminPassword = value
	}
	duration("ADMIN_REMEMBER_TIMEOUT", &c.AdminRememberTimeout)
	return err
}

// Values 返回各配置项的 env 文本值
func (c Config) Values() map[string]string {
	return map[string]string{
		"ACCOUNT_CONCURRENCY":          strconv.Itoa(c.AccountConcurrency),
		"ACCOUNT_SWITCH_INTERVAL":      c.AccountSwitchInterval,
		"ADMIN_AUTH_ENABLED":           strconv.FormatBool(c.AdminAuthEnabled),
		"ADMIN_PASSWORD":               c.AdminPassword,
		"ADMIN_REMEMBER_TIMEOUT":       formatDuration(c.AdminRememberTimeout),
		"ADMIN_USERNAME":               c.AdminUsername,
		"API_KEYS":                     strings.Join(c.APIKeys, ","),
		"API_KEY_ACCOUNTS":             formatAPIKeyAccounts(c.APIKeyAccounts),
		"API_KEY_NAMES":                formatAPIKeyNames(c.APIKeyNames),
		"AUTH_DIR":                     c.AuthDir,
		"CLIENT_SYSTEM_PROMPT":         c.ClientSystemPrompt,
		"CLIENT_VERSION":               c.ClientVersion,
		"FAKE_STREAM":                  strconv.FormatBool(c.FakeStream),
		"FIRST_EVENT_HEDGE":            c.FirstEventHedge,
		"FIRST_EVENT_HEDGE_MODELS":     strings.Join(c.FirstEventHedgeModels, ","),
		"FIRST_EVENT_TIMEOUT":          c.FirstEventTimeout,
		"GEMINI_PASSTHROUGH":           strconv.FormatBool(c.GeminiPassthrough),
		"HIDE_DOCK_ICON":               strconv.FormatBool(c.HideDockIcon),
		"HIDE_MODELS":                  strings.Join(c.HideModels, ","),
		"INTERCEPT_CLIENT_PROMPT":      c.InterceptClientPrompt,
		"INTERCEPT_DEVICE_BAN_ENABLED": strconv.FormatBool(c.InterceptDeviceBanEnabled),
		"INTERCEPT_ENABLED":            strconv.FormatBool(c.InterceptEnabled),
		"INTERCEPT_EXEMPT_LOOPBACK":    strconv.FormatBool(c.InterceptExemptLoopback),
		"INTERCEPT_HARD_RULES":         c.InterceptHardRules,
		"INTERCEPT_HARD_RULES_ENABLED": strconv.FormatBool(c.InterceptHardRulesEnabled),
		"INTERCEPT_REFUSAL_ENABLED":    strconv.FormatBool(c.InterceptRefusalEnabled),
		"INTERCEPT_SIMILARITY":         strconv.Itoa(c.InterceptSimilarity),
		"INTERCEPT_SIMILARITY_ENABLED": strconv.FormatBool(c.InterceptSimilarityEnabled),
		"INTERCEPT_STRIKE_LIMIT":       strconv.Itoa(c.InterceptStrikeLimit),
		"INTERCEPT_STRIKE_WINDOW":      formatDuration(c.InterceptStrikeWindow),
		"LISTEN":                       c.Listen,
		"LOG_FILE":                     strconv.FormatBool(c.LogFile),
		"LOG_FORMAT":                   c.LogFormat,
		"LOG_LEVEL":                    c.LogLevel,
		"LOG_MAX_TOTAL_MB":             strconv.Itoa(c.LogMaxTotalMB),
		"MAX_ACCOUNT_SWITCHES":         strconv.Itoa(c.MaxAccountSwitches),
		"MAX_QUOTA_SWITCHES":           c.MaxQuotaSwitches,
		"MEDIA_BASE_URL":               c.MediaBaseURL,
		"MEDIA_OUTPUT":                 c.MediaOutput,
		"MODEL_ACCOUNTS":               formatAPIKeyAccounts(c.ModelAccounts),
		"MODEL_MAPPING":                formatModelMapping(c.ModelMapping),
		"NONSTREAM_KEEPALIVE":          strconv.FormatBool(c.NonstreamKeepalive),
		"OPEN_UI":                      formatOptionalBool(c.OpenUI),
		"PREFER_LOWER_TIER_MODELS":     strings.Join(c.PreferLowerTierModels, ","),
		"PROXY":                        c.Proxy,
		"QUOTA_PACING":                 strconv.FormatBool(c.QuotaPacing),
		"QUOTA_PACING_RATE":            strconv.FormatFloat(c.QuotaPacingRate, 'f', -1, 64),
		"QUOTA_PACING_RESUME_PERCENT":  strconv.Itoa(c.QuotaPacingResumePercent),
		"QUOTA_PACING_STOP_PERCENT":    strconv.Itoa(c.QuotaPacingStopPercent),
		"QUOTA_REFRESH_INTERVAL":       formatDuration(c.QuotaRefreshInterval),
		"QUOTA_RESERVE_PERCENT":        strconv.Itoa(c.QuotaReservePercent),
		"REJECTED_RULES":               c.RejectedRules,
		"REQUEST_LOG_BODIES":           strconv.FormatBool(c.RequestLogBodies),
		"REQUEST_TIMEOUT":              formatDuration(c.RequestTimeout),
		"ROUTING_STRATEGY":             c.RoutingStrategy,
		"RUNTIME_DIR":                  c.RuntimeDir,
		"SYSTEM_PROMPT":                c.SystemPrompt,
		"SYSTEM_PROMPT_TEMPLATE":       c.SystemPromptTemplate,
		"SYSTEM_PROMPT_USER_TEMPLATE":  c.SystemPromptUserTemplate,
		"WEEKLY_QUOTA_WARMUP":          strconv.FormatBool(c.WeeklyQuotaWarmup),
	}
}

// Changed 返回与 other 取值不同的配置项，按 Keys 顺序
func (c Config) Changed(other Config) []string {
	left, right := c.Values(), other.Values()
	var keys []string
	for _, key := range Keys {
		if left[key] != right[key] {
			keys = append(keys, key)
		}
	}
	return keys
}

// Save 把与默认值不同的配置项原子写入 env 文件，进程环境变量决定的项保留文件中原有的值
func (c Config) Save(path string) error {
	saved, err := readEnvFile(path)
	if err != nil {
		return err
	}
	values, defaults := c.Values(), Default().Values()
	var output strings.Builder
	for _, key := range Keys {
		value, write := values[key], values[key] != defaults[key]
		if slices.Contains(c.Environment, key) {
			value, write = saved[key]
		}
		if write {
			output.WriteString(key + "=" + formatEnvValue(value) + "\n")
		}
	}
	return atomicWrite(path, []byte(output.String()))
}

// checks 是配置校验与各自涉及的配置项，校验失败的配置项在加载时改用默认值
var checks = []struct {
	keys  []string
	check func(Config) error
}{
	{[]string{"LISTEN"}, func(c Config) error { return validateListen(c.Listen) }},
	{[]string{"AUTH_DIR"}, func(c Config) error {
		if c.AuthDir == "" {
			return fmt.Errorf("AUTH_DIR 不能为空")
		}
		return nil
	}},
	{[]string{"RUNTIME_DIR"}, func(c Config) error {
		if c.RuntimeDir == "" {
			return fmt.Errorf("RUNTIME_DIR 不能为空")
		}
		return nil
	}},
	{[]string{"CLIENT_VERSION"}, func(c Config) error {
		if !antigravity.IsSupportedVersion(c.ClientVersion) {
			return fmt.Errorf("CLIENT_VERSION 必须是 %s", strings.Join(antigravity.SupportedVersions(), "、"))
		}
		return nil
	}},
	{[]string{"PROXY"}, func(c Config) error { return ValidateProxies(c.Proxy) }},
	{[]string{"SYSTEM_PROMPT"}, func(c Config) error {
		if !slices.Contains(systemPrompts, c.SystemPrompt) {
			return fmt.Errorf("SYSTEM_PROMPT 必须是 %s", strings.Join(systemPrompts, "、"))
		}
		return nil
	}},
	{[]string{"CLIENT_SYSTEM_PROMPT"}, func(c Config) error {
		if !slices.Contains(clientPlacements, c.ClientSystemPrompt) {
			return fmt.Errorf("CLIENT_SYSTEM_PROMPT 必须是 %s", strings.Join(clientPlacements, "、"))
		}
		return nil
	}},
	{[]string{"SYSTEM_PROMPT_TEMPLATE", "SYSTEM_PROMPT_USER_TEMPLATE", "CLIENT_SYSTEM_PROMPT"}, func(c Config) error {
		if _, err := prompt.New(prompt.TierCustom, prompt.Custom{System: c.SystemPromptTemplate, User: c.SystemPromptUserTemplate}, prompt.Placement(c.ClientSystemPrompt)); err != nil {
			return fmt.Errorf("SYSTEM_PROMPT_TEMPLATE 或 SYSTEM_PROMPT_USER_TEMPLATE 无效: %w", err)
		}
		return nil
	}},
	{[]string{"REJECTED_RULES"}, func(c Config) error {
		if _, err := prompt.ParseRejected(c.RejectedRules); err != nil {
			return fmt.Errorf("REJECTED_RULES 无效: %w", err)
		}
		return nil
	}},
	{[]string{"INTERCEPT_HARD_RULES"}, func(c Config) error {
		if _, err := intercept.ParseLegacyHardRules(c.InterceptHardRules); err != nil {
			return fmt.Errorf("INTERCEPT_HARD_RULES 无效: %w", err)
		}
		return nil
	}},
	{[]string{"INTERCEPT_SIMILARITY"}, func(c Config) error {
		if !slices.Contains(intercept.SimilarityChoices, c.InterceptSimilarity) {
			return fmt.Errorf("INTERCEPT_SIMILARITY 必须是 80、85、90 或 95")
		}
		return nil
	}},
	{[]string{"INTERCEPT_STRIKE_LIMIT"}, func(c Config) error {
		if c.InterceptStrikeLimit <= 0 {
			return fmt.Errorf("INTERCEPT_STRIKE_LIMIT 必须是正整数")
		}
		return nil
	}},
	{[]string{"INTERCEPT_STRIKE_WINDOW"}, func(c Config) error {
		if c.InterceptStrikeWindow < time.Minute {
			return fmt.Errorf("INTERCEPT_STRIKE_WINDOW 不能小于 1m")
		}
		return nil
	}},
	{[]string{"INTERCEPT_CLIENT_PROMPT"}, func(c Config) error {
		if !slices.Contains(clientPromptModes, c.InterceptClientPrompt) {
			return fmt.Errorf("INTERCEPT_CLIENT_PROMPT 必须是 %s", strings.Join(clientPromptModes, "、"))
		}
		return nil
	}},
	{[]string{"MEDIA_OUTPUT"}, func(c Config) error {
		if !slices.Contains(mediaOutputs, c.MediaOutput) {
			return fmt.Errorf("MEDIA_OUTPUT 必须是 %s", strings.Join(mediaOutputs, "、"))
		}
		return nil
	}},
	{[]string{"MEDIA_BASE_URL"}, func(c Config) error {
		if c.MediaBaseURL != "" {
			if base, err := url.Parse(c.MediaBaseURL); err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
				return fmt.Errorf("MEDIA_BASE_URL 必须是 http 或 https 地址")
			}
		}
		return nil
	}},
	{[]string{"ACCOUNT_CONCURRENCY"}, func(c Config) error {
		if c.AccountConcurrency <= 0 {
			return fmt.Errorf("ACCOUNT_CONCURRENCY 必须是正整数")
		}
		return nil
	}},
	{[]string{"MAX_ACCOUNT_SWITCHES"}, func(c Config) error {
		if c.MaxAccountSwitches < 0 {
			return fmt.Errorf("MAX_ACCOUNT_SWITCHES 必须是 0 或正整数")
		}
		return nil
	}},
	{[]string{"MAX_QUOTA_SWITCHES"}, func(c Config) error {
		_, _, err := ParseMaxQuotaSwitches(c.MaxQuotaSwitches)
		return err
	}},
	{[]string{"ACCOUNT_SWITCH_INTERVAL"}, func(c Config) error {
		_, err := ParseSeconds("ACCOUNT_SWITCH_INTERVAL", c.AccountSwitchInterval)
		return err
	}},
	{[]string{"ROUTING_STRATEGY"}, func(c Config) error {
		if !slices.Contains(routingStrategies, c.RoutingStrategy) {
			return fmt.Errorf("ROUTING_STRATEGY 必须是 %s", strings.Join(routingStrategies, "、"))
		}
		return nil
	}},
	{[]string{"REQUEST_TIMEOUT"}, func(c Config) error {
		if c.RequestTimeout <= 0 {
			return fmt.Errorf("REQUEST_TIMEOUT 必须是正数时长")
		}
		return nil
	}},
	{[]string{"FIRST_EVENT_HEDGE"}, func(c Config) error {
		_, _, err := ParseFirstEventHedge(c.FirstEventHedge)
		return err
	}},
	{[]string{"FIRST_EVENT_TIMEOUT"}, func(c Config) error {
		_, err := ParseSeconds("FIRST_EVENT_TIMEOUT", c.FirstEventTimeout)
		return err
	}},
	{[]string{"QUOTA_REFRESH_INTERVAL"}, func(c Config) error {
		if c.QuotaRefreshInterval != 0 && c.QuotaRefreshInterval < time.Minute {
			return fmt.Errorf("QUOTA_REFRESH_INTERVAL 必须是 0 或不小于 1m 的时长")
		}
		return nil
	}},
	{[]string{"QUOTA_RESERVE_PERCENT"}, func(c Config) error {
		if c.QuotaReservePercent < 0 || c.QuotaReservePercent > 99 {
			return fmt.Errorf("QUOTA_RESERVE_PERCENT 必须是 0 到 99 的整数")
		}
		return nil
	}},
	{[]string{"QUOTA_PACING_RATE"}, func(c Config) error {
		if c.QuotaPacingRate < MinPacingRate || c.QuotaPacingRate > MaxPacingRate {
			return fmt.Errorf("QUOTA_PACING_RATE 必须是 %.1f 到 %.0f 之间的数字，单位为每小时下降的百分点", MinPacingRate, MaxPacingRate)
		}
		return nil
	}},
	{[]string{"QUOTA_PACING_STOP_PERCENT"}, func(c Config) error {
		if c.QuotaPacingStopPercent < 1 || c.QuotaPacingStopPercent > 100 {
			return fmt.Errorf("QUOTA_PACING_STOP_PERCENT 必须是 1 到 100 的整数")
		}
		return nil
	}},
	{[]string{"QUOTA_PACING_STOP_PERCENT", "QUOTA_PACING_RESUME_PERCENT"}, func(c Config) error {
		if c.QuotaPacingResumePercent < 0 || c.QuotaPacingResumePercent >= c.QuotaPacingStopPercent {
			return fmt.Errorf("QUOTA_PACING_RESUME_PERCENT 必须是小于 QUOTA_PACING_STOP_PERCENT 的非负整数")
		}
		return nil
	}},
	{[]string{"LOG_LEVEL"}, func(c Config) error {
		if !slices.Contains(logLevels, c.LogLevel) {
			return fmt.Errorf("LOG_LEVEL 必须是 %s", strings.Join(logLevels, "、"))
		}
		return nil
	}},
	{[]string{"LOG_FORMAT"}, func(c Config) error {
		if !slices.Contains(logFormats, c.LogFormat) {
			return fmt.Errorf("LOG_FORMAT 必须是 %s", strings.Join(logFormats, "、"))
		}
		return nil
	}},
	{[]string{"LOG_MAX_TOTAL_MB"}, func(c Config) error {
		if c.LogMaxTotalMB < 2*LogFileMB {
			return fmt.Errorf("LOG_MAX_TOTAL_MB 不能小于 %d", 2*LogFileMB)
		}
		return nil
	}},
	{[]string{"ADMIN_AUTH_ENABLED"}, func(c Config) error {
		if c.AdminAuthEnabled && (c.AdminUsername == "" || c.AdminPassword == "") {
			return fmt.Errorf("开启 ADMIN_AUTH_ENABLED 需要 ADMIN_USERNAME 与 ADMIN_PASSWORD")
		}
		return nil
	}},
	{[]string{"ADMIN_REMEMBER_TIMEOUT"}, func(c Config) error {
		if c.AdminRememberTimeout < 0 || c.AdminRememberTimeout > MaxAdminRememberTimeout {
			return fmt.Errorf("ADMIN_REMEMBER_TIMEOUT 必须是 0 或不超过 2160h 的时长")
		}
		return nil
	}},
}

// InterceptPolicy 返回当前配置对应的风控拦截策略
func (c Config) InterceptPolicy() intercept.Policy {
	return intercept.Policy{
		Enabled:           c.InterceptEnabled,
		HardRulesEnabled:  c.InterceptHardRulesEnabled,
		HardRules:         c.InterceptHardRules,
		RefusalEnabled:    c.InterceptRefusalEnabled,
		SimilarityEnabled: c.InterceptSimilarityEnabled,
		Similarity:        c.InterceptSimilarity,
		DeviceBanEnabled:  c.InterceptDeviceBanEnabled,
		StrikeLimit:       c.InterceptStrikeLimit,
		StrikeWindow:      c.InterceptStrikeWindow,
		ExemptLoopback:    c.InterceptExemptLoopback,
		ClientPrompt:      c.InterceptClientPrompt,
	}
}

// Validate 校验配置能否用于启动服务
func (c Config) Validate() error {
	for _, check := range checks {
		if err := check.check(c); err != nil {
			return err
		}
	}
	return nil
}

// ProxyURL 返回不属于某个账户的请求使用的上游代理：PROXY 的第一个代理，为空时跟随系统代理
func (c *Config) ProxyURL(r *http.Request) (*url.URL, error) {
	if proxies := c.Proxies(); len(proxies) > 0 {
		return url.Parse(proxies[0])
	}
	return systemProxy(r)
}

// ParseFirstEventHedge 解析 FIRST_EVENT_HEDGE，返回是否按近期 p95 自适应与自定义的等待时长，off 时都为零值
func ParseFirstEventHedge(value string) (bool, time.Duration, error) {
	switch value {
	case FirstEventHedgeOff:
		return false, 0, nil
	case FirstEventHedgeAuto:
		return true, 0, nil
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return false, time.Duration(seconds) * time.Second, nil
	}
	return false, 0, fmt.Errorf("FIRST_EVENT_HEDGE 必须是 off、auto 或正整数秒")
}

// ParseSeconds 解析取值为 off 或正整数秒的配置项，off 时为零值
func ParseSeconds(key, value string) (time.Duration, error) {
	if value == "off" {
		return 0, nil
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second, nil
	}
	return 0, fmt.Errorf("%s 必须是 off 或正整数秒", key)
}

// ParseMaxQuotaSwitches 解析 MAX_QUOTA_SWITCHES，返回额度失败的换号次数上限与是否启用上限，off 时不限制
func ParseMaxQuotaSwitches(value string) (int, bool, error) {
	if value == MaxQuotaSwitchesOff {
		return 0, false, nil
	}
	if limit, err := strconv.Atoi(value); err == nil && limit >= 0 {
		return limit, true, nil
	}
	return 0, false, fmt.Errorf("MAX_QUOTA_SWITCHES 必须是 off、0 或正整数")
}

// Proxies 返回 PROXY 中逗号分隔的代理
func (c *Config) Proxies() []string {
	return SplitList(c.Proxy)
}

// Overrides 是本次启动由命令行覆盖的配置项，空值表示未覆盖
type Overrides struct {
	Listen     string
	AuthDir    string
	RuntimeDir string
	Proxy      string
}

// BindFlags 在 flags 上注册 --listen、--auth、--runtime 与 --proxy
func (o *Overrides) BindFlags(flags *flag.FlagSet) {
	flags.StringVar(&o.Listen, "listen", "", "监听地址，覆盖 LISTEN")
	flags.StringVar(&o.AuthDir, "auth", "", "账户目录，覆盖 AUTH_DIR")
	flags.StringVar(&o.RuntimeDir, "runtime", "", "运行数据目录，覆盖 RUNTIME_DIR")
	flags.StringVar(&o.Proxy, "proxy", "", "上游代理，多个以逗号分隔，覆盖 PROXY")
}

// Apply 把命令行覆盖写入配置
func (o Overrides) Apply(c *Config) {
	if value := strings.TrimSpace(o.Listen); value != "" {
		c.Listen = value
	}
	if value := strings.TrimSpace(o.AuthDir); value != "" {
		c.AuthDir = value
	}
	if value := strings.TrimSpace(o.RuntimeDir); value != "" {
		c.RuntimeDir = value
	}
	if value := strings.TrimSpace(o.Proxy); value != "" {
		c.Proxy = value
	}
}

// ModelAlias 是一条客户端模型名到目录模型 ID 的映射
type ModelAlias struct {
	Alias string
	Model string
}

// parseAPIKeyAccounts 解析逗号分隔的 API key:账户|账户，以最后一个冒号分隔
func parseAPIKeyAccounts(value string) (map[string][]string, error) {
	bindings := map[string][]string{}
	for _, item := range SplitList(value) {
		index := strings.LastIndexByte(item, ':')
		if index <= 0 {
			return nil, fmt.Errorf("API_KEY_ACCOUNTS 的每一项必须是 API key:账户|账户")
		}
		key := strings.TrimSpace(item[:index])
		for account := range strings.SplitSeq(item[index+1:], "|") {
			if account = strings.TrimSpace(account); account != "" && !slices.Contains(bindings[key], account) {
				bindings[key] = append(bindings[key], account)
			}
		}
		if len(bindings[key]) == 0 {
			return nil, fmt.Errorf("API_KEY_ACCOUNTS 中 API key 的账户不能为空")
		}
	}
	return bindings, nil
}

// parseModelAccounts 解析逗号分隔的 模型 ID:账户|账户，以最后一个冒号分隔
func parseModelAccounts(value string) (map[string][]string, error) {
	bindings := map[string][]string{}
	for _, item := range SplitList(value) {
		index := strings.LastIndexByte(item, ':')
		model := strings.TrimSpace(item[:max(index, 0)])
		if index < 0 || model == "" {
			return nil, fmt.Errorf("MODEL_ACCOUNTS 的每一项写成 模型 ID:账户|账户")
		}
		for account := range strings.SplitSeq(item[index+1:], "|") {
			if account = strings.TrimSpace(account); account != "" && !slices.Contains(bindings[model], account) {
				bindings[model] = append(bindings[model], account)
			}
		}
		if len(bindings[model]) == 0 {
			return nil, fmt.Errorf("MODEL_ACCOUNTS 中模型 %s 的账户不能为空", model)
		}
	}
	return bindings, nil
}

// formatAPIKeyAccounts 按 API key 排序写出 API_KEY_ACCOUNTS
func formatAPIKeyAccounts(bindings map[string][]string) string {
	items := make([]string, 0, len(bindings))
	for _, key := range slices.Sorted(maps.Keys(bindings)) {
		items = append(items, key+":"+strings.Join(bindings[key], "|"))
	}
	return strings.Join(items, ",")
}

// parseAPIKeyNames 解析逗号分隔的 API key:备注名，以最后一个冒号分隔
func parseAPIKeyNames(value string) (map[string]string, error) {
	names := map[string]string{}
	for _, item := range SplitList(value) {
		index := strings.LastIndexByte(item, ':')
		name := strings.TrimSpace(item[index+1:])
		if index <= 0 || name == "" {
			return nil, fmt.Errorf("API_KEY_NAMES 的每一项必须是 API key:备注名")
		}
		names[strings.TrimSpace(item[:index])] = name
	}
	return names, nil
}

// formatAPIKeyNames 按 API key 排序写出 API_KEY_NAMES
func formatAPIKeyNames(names map[string]string) string {
	items := make([]string, 0, len(names))
	for _, key := range slices.Sorted(maps.Keys(names)) {
		items = append(items, key+":"+names[key])
	}
	return strings.Join(items, ",")
}

// parseModelMapping 解析逗号分隔的 别名:模型 ID，别名可含冒号，以最后一个冒号分隔
func parseModelMapping(value string) ([]ModelAlias, error) {
	var mapping []ModelAlias
	for _, item := range SplitList(value) {
		index := strings.LastIndexByte(item, ':')
		alias, model := strings.TrimSpace(item[:max(index, 0)]), strings.TrimSpace(item[index+1:])
		if index < 0 || alias == "" || model == "" {
			return nil, fmt.Errorf("MODEL_MAPPING 的每一项写成 别名:模型 ID，%q 不符合", item)
		}
		mapping = append(mapping, ModelAlias{Alias: alias, Model: model})
	}
	return mapping, nil
}

// formatModelMapping 把映射写回 .env 文本
func formatModelMapping(mapping []ModelAlias) string {
	items := make([]string, len(mapping))
	for index, alias := range mapping {
		items[index] = alias.Alias + ":" + alias.Model
	}
	return strings.Join(items, ",")
}

// SplitList 把逗号分隔的文本拆成去空白的非空项
func SplitList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// ValidateProxies 校验逗号分隔的代理列表中的每一项
func ValidateProxies(value string) error {
	for _, proxy := range SplitList(value) {
		if err := ValidateProxy(proxy); err != nil {
			return err
		}
	}
	return nil
}

// ValidateProxy 校验 HTTP、HTTPS 或 SOCKS5 代理 URL，空值表示跟随系统代理
func ValidateProxy(value string) error {
	if value == "" {
		return nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || !slices.Contains([]string{"http", "https", "socks5"}, parsed.Scheme) {
		return fmt.Errorf("代理必须是 http、https 或 socks5 URL")
	}
	return nil
}

// formatOptionalBool 把三态布尔指针写成 env 文本，nil 为空串
func formatOptionalBool(value *bool) string {
	if value == nil {
		return ""
	}
	return strconv.FormatBool(*value)
}

// formatDuration 去掉时长文本末尾的零分零秒，例如 5m0s 写作 5m
func formatDuration(value time.Duration) string {
	text := value.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

// validateListen 要求 host:port 形式
func validateListen(value string) error {
	if _, _, err := net.SplitHostPort(value); err != nil {
		return fmt.Errorf("LISTEN 必须是 host:port")
	}
	return nil
}

// readEnvFile 读取 env 文件中的已知配置项，文件不存在时返回空集合
func readEnvFile(path string) (map[string]string, error) {
	values := map[string]string{}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return values, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取配置文件: %w", err)
	}
	line := 0
	for text := range strings.Lines(string(data)) {
		line++
		text = strings.TrimSpace(text)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		key, raw, ok := strings.Cut(text, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d 缺少等号", path, line)
		}
		key = strings.TrimSpace(key)
		if !slices.Contains(Keys, key) && !slices.Contains(deprecatedKeys, key) {
			continue
		}
		value, err := parseEnvValue(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		values[key] = value
	}
	return values, nil
}

// parseEnvValue 解析单引号、双引号或带行尾注释的裸值
func parseEnvValue(value string) (string, error) {
	switch {
	case value == "":
		return "", nil
	case value[0] == '\'':
		if len(value) < 2 || value[len(value)-1] != '\'' {
			return "", fmt.Errorf("单引号未闭合")
		}
		return value[1 : len(value)-1], nil
	case value[0] == '"':
		parsed, err := strconv.Unquote(value)
		if err != nil {
			return "", fmt.Errorf("双引号值无效")
		}
		return parsed, nil
	}
	if index := strings.Index(value, " #"); index >= 0 {
		value = strings.TrimSpace(value[:index])
	}
	return value, nil
}

// formatEnvValue 为含空白、注释符或引号的值加双引号
func formatEnvValue(value string) string {
	if strings.ContainsAny(value, " \t\r\n#\"'") {
		return strconv.Quote(value)
	}
	return value
}

// atomicWrite 经同目录临时文件替换目标文件，权限为 0600
func atomicWrite(path string, data []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".env-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时配置: %w", err)
	}
	defer os.Remove(temporary.Name())
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return fmt.Errorf("设置配置权限: %w", err)
	}
	if _, err := bytes.NewReader(data).WriteTo(temporary); err != nil {
		temporary.Close()
		return fmt.Errorf("写入配置: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return fmt.Errorf("同步配置: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("关闭配置: %w", err)
	}
	if err := robustio.Rename(temporary.Name(), path); err != nil {
		return fmt.Errorf("替换配置: %w", err)
	}
	return nil
}
