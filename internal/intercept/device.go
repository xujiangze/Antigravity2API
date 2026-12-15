// Package intercept 实现选号出站前的风控拦截、双轨拒答缓存与客户端设备封禁
package intercept

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

const (
	// minExplicitDeviceLen 是显式客户端设备标识的最短长度
	minExplicitDeviceLen = 4
	// maxExplicitDeviceLen 是显式客户端设备标识的最长长度
	maxExplicitDeviceLen = 200
)

var (
	// legacyClaudeUserID 匹配 Claude Code 旧式 user_<device>_account_<account>_session_<session>
	legacyClaudeUserID = regexp.MustCompile(`^user_([^_].*?)_account_.*?_session_.*$`)
	// uaProductPattern 匹配 User-Agent 中的 product/version 片段
	uaProductPattern = regexp.MustCompile(`([A-Za-z0-9._-]+)/[A-Za-z0-9._-]+`)
	// uaVersionPattern 匹配无标准产品段时的版本号
	uaVersionPattern = regexp.MustCompile(`(?i)\bv?\d+(?:\.\d+){1,3}\b`)
)

type deviceContextKey struct{}

// WithDevice 把客户端设备身份放入 context
func WithDevice(ctx context.Context, device ClientDevice) context.Context {
	return context.WithValue(ctx, deviceContextKey{}, device)
}

// DeviceFrom 从 context 读取客户端设备身份，未设置时返回零值
func DeviceFrom(ctx context.Context) ClientDevice {
	if ctx == nil {
		return ClientDevice{}
	}
	device, _ := ctx.Value(deviceContextKey{}).(ClientDevice)
	return device
}

// ClientDevice 表示发起公开 API 请求的客户端设备身份
type ClientDevice struct {
	// ID 是归一化后的稳定客户端设备标识（dev:<显式ID> 或 fp:<复合哈希>）
	ID string `json:"id"`
	// Source 是身份来源：explicit 为请求携带的显式设备标识，composite 为网络与客户端特征合成
	Source string `json:"source"`
	// Label 是供管理端展示的脱敏摘要（显式 ID 或 IP · 产品 UA），不含 API key 明文
	Label string `json:"label,omitempty"`
	// IP 是采信后的客户端 IP（不序列化对外暴露）
	IP string `json:"-"`
	// UserAgent 是请求的原始 User-Agent（不序列化对外暴露），供准入 UA 豁免判定使用
	UserAgent string `json:"-"`
	// DirectLoopback 表示请求来自本机回环地址且未携带任何反向代理转发头
	DirectLoopback bool `json:"direct_loopback,omitempty"`
}

// WithExplicit 在协议正文携带显式设备标识时优先采用它，同时保留原始 IP、User-Agent 与回环标记
func (d ClientDevice) WithExplicit(explicit string) ClientDevice {
	cleaned := cleanExplicitID(explicit)
	if cleaned == "" {
		return d
	}
	label := cleaned
	if d.IP != "" {
		label = cleaned + " (" + d.IP + ")"
	}
	return ClientDevice{
		ID:             "dev:" + cleaned,
		Source:         "explicit",
		Label:          label,
		IP:             d.IP,
		UserAgent:      d.UserAgent,
		DirectLoopback: d.DirectLoopback,
	}
}

// ParseAnthropicDeviceID 从 Anthropic metadata.user_id 提取 device_id，不存在时返回空串
func ParseAnthropicDeviceID(userID string) string {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return ""
	}
	var structured struct {
		DeviceID  string `json:"device_id"`
		DeviceID2 string `json:"deviceId"`
	}
	if json.Unmarshal([]byte(userID), &structured) == nil {
		if id := cleanExplicitID(structured.DeviceID); id != "" {
			return id
		}
		if id := cleanExplicitID(structured.DeviceID2); id != "" {
			return id
		}
	}
	if match := legacyClaudeUserID.FindStringSubmatch(userID); match != nil {
		return cleanExplicitID(match[1])
	}
	return ""
}

// TrustedClientIP 返回客户端 IP 及是否为本机无转发头直连
// 仅当直连对端为回环、私网或链路本地地址时采信 CF-Connecting-IP、X-Real-IP 与 X-Forwarded-For 首跳；公网直连忽略伪造转发头
func TrustedClientIP(r *http.Request) (ip string, directLoopback bool) {
	if r == nil {
		return "", false
	}
	remoteHost := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(remoteHost); err == nil {
		remoteHost = host
	}
	remoteHost = strings.Trim(remoteHost, "[]")
	remoteIP := net.ParseIP(remoteHost)
	if remoteIP != nil {
		remoteHost = remoteIP.String()
	}

	hasForward := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")) != "" ||
		strings.TrimSpace(r.Header.Get("X-Real-IP")) != "" ||
		strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" ||
		strings.TrimSpace(r.Header.Get("Forwarded")) != ""

	isLoopback := remoteIP != nil && remoteIP.IsLoopback()
	trustedProxy := remoteIP != nil && (isLoopback || remoteIP.IsPrivate() || remoteIP.IsLinkLocalUnicast())

	if trustedProxy && hasForward {
		for _, candidate := range []string{
			r.Header.Get("CF-Connecting-IP"),
			r.Header.Get("X-Real-IP"),
			firstForwardedFor(r.Header.Get("X-Forwarded-For")),
		} {
			if parsed := parseHeaderIP(candidate); parsed != "" {
				return parsed, false
			}
		}
	}
	return remoteHost, isLoopback && !hasForward
}

// NormalizeUserAgent 提取去版本号且按字典序排列的客户端产品名，避免客户端小版本升级改变复合指纹
func NormalizeUserAgent(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	matches := uaProductPattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		cleaned := uaVersionPattern.ReplaceAllString(strings.ToLower(text), "")
		return strings.Join(strings.Fields(cleaned), " ")
	}
	var products []string
	seen := make(map[string]bool, len(matches))
	for _, match := range matches {
		product := strings.ToLower(strings.TrimSpace(match[1]))
		if product == "" || seen[product] {
			continue
		}
		seen[product] = true
		products = append(products, product)
	}
	slices.Sort(products)
	return strings.Join(products, "+")
}

// ResolveDevice 提取请求的客户端设备身份：优先采用协议显式设备标识与显式设备请求头，缺失时以 APIKey + ClientIP + 归一化 UA 合成指纹
func ResolveDevice(r *http.Request, apiKey string, explicitCandidates ...string) ClientDevice {
	ip, directLoopback := TrustedClientIP(r)
	rawUA := ""
	if r != nil {
		rawUA = strings.TrimSpace(r.UserAgent())
	}
	var candidates []string
	candidates = append(candidates, explicitCandidates...)
	if r != nil {
		candidates = append(candidates,
			r.Header.Get("X-Client-Device-Id"),
			r.Header.Get("X-Device-Id"),
			r.Header.Get("X-Kin-Device-Id"),
		)
	}
	for _, raw := range candidates {
		if cleaned := cleanExplicitID(raw); cleaned != "" {
			label := cleaned
			if ip != "" {
				label = cleaned + " (" + ip + ")"
			}
			return ClientDevice{
				ID:             "dev:" + cleaned,
				Source:         "explicit",
				Label:          label,
				IP:             ip,
				UserAgent:      rawUA,
				DirectLoopback: directLoopback,
			}
		}
	}
	ua := NormalizeUserAgent(rawUA)
	if ip == "" && ua == "" && apiKey == "" {
		return ClientDevice{UserAgent: rawUA}
	}
	sum := sha256.Sum256([]byte("composite\x00" + apiKey + "\x00" + ip + "\x00" + ua))
	id := "fp:" + hex.EncodeToString(sum[:16])
	label := ip
	if ua != "" {
		if label != "" {
			label += " · " + ua
		} else {
			label = ua
		}
	}
	return ClientDevice{
		ID:             id,
		Source:         "composite",
		Label:          label,
		IP:             ip,
		UserAgent:      rawUA,
		DirectLoopback: directLoopback,
	}
}

func cleanExplicitID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < minExplicitDeviceLen || len(trimmed) > maxExplicitDeviceLen {
		return ""
	}
	for _, r := range trimmed {
		if r < 0x21 || r == 0x7f {
			return ""
		}
	}
	return trimmed
}

func firstForwardedFor(value string) string {
	first, _, _ := strings.Cut(value, ",")
	return strings.TrimSpace(first)
}

func parseHeaderIP(raw string) string {
	candidate := strings.TrimSpace(raw)
	if candidate == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(candidate); err == nil {
		candidate = host
	}
	candidate = strings.Trim(candidate, "[]")
	if ip := net.ParseIP(candidate); ip != nil {
		return ip.String()
	}
	return ""
}
