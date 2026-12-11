package intercept

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
)

const (
	// SignatureSlots 是 MinHash 签名的槽位数
	SignatureSlots = 128
	// MinSimilarityRunes 是生成近似签名的最短归一化字符数，更短的文本只做精确匹配
	MinSimilarityRunes = 512
	// shingleRunes 是单个字符 shingle 的长度
	shingleRunes = 24
	// shingleStep 是相邻 shingle 的默认步长
	shingleStep = 12
	// maxShingles 是单篇文本采样的最大 shingle 数，超长文本自动加大步长
	maxShingles = 4096
	// maxBase64Candidates 是单段文本最多尝试解码的 Base64 片段数
	maxBase64Candidates = 16
	// maxBase64DecodedBytes 是单个 Base64 片段解码的长度上限
	maxBase64DecodedBytes = 16 << 10
	// previewMaxRunes 是管理端展示的提示词摘要字符上限
	previewMaxRunes = 240
)

// Signature 是 128 槽 MinHash 签名
type Signature [SignatureSlots]uint32

var (
	// envHeadingPattern 匹配 # Environment 环境块标题行
	envHeadingPattern = regexp.MustCompile(`^[ \t]*#\s+Environment\b`)
	// envMetaPattern 匹配 # Environment 块内紧跟的环境说明与列表行
	envMetaPattern = regexp.MustCompile(`^[ \t]*(?:#\s+Environment\b.*|You have been invoked in the following environment:\s*|-\s+\S.*)$`)
	// backslashSpacePattern 匹配反斜杠后的空白
	backslashSpacePattern = regexp.MustCompile(`\\\s+`)
	// base64TokenPattern 匹配正文中长度至少 24 的疑似 Base64 片段
	base64TokenPattern = regexp.MustCompile(`[A-Za-z0-9+/_-]{24,}={0,2}`)
)

// PrepareOptions 控制扫描文本的预处理开关：去提醒与展开 Base64 为各关共用，NSFWTurns 只影响成人内容检测
type PrepareOptions struct {
	StripReminders bool
	ExpandBase64   bool
	// NSFWTurns 大于 0 时成人内容检测只拿最早的 N 轮与最近的 N 轮 user 消息
	NSFWTurns int
}

// DefaultPrepareOptions 返回默认全开的扫描文本预处理开关，成人内容检测扫描全部 user 轮
func DefaultPrepareOptions() PrepareOptions {
	return PrepareOptions{
		StripReminders: true,
		ExpandBase64:   true,
	}
}

// PreparedPrompt 是从请求提取并清洗后的双轨文本、哈希、近似签名与预览摘要
type PreparedPrompt struct {
	// SystemClean 是剥离上游拒绝句、计费头与闭合提醒后的客户端系统提示原文
	SystemClean string
	// UserClean 是剥离上游拒绝句、工具结果与闭合提醒并去重后的用户轮原文
	UserClean string
	// SystemNorm 与 UserNorm 是归一化后的小写文本（固定剥离闭合提醒与环境块，保证拒答缓存指纹稳定）
	SystemNorm string
	UserNorm   string
	// SystemScan 与 UserScan 是按当前预处理开关生成、供硬正则与蒸馏检测扫描的文本
	SystemScan string
	UserScan   string
	// NSFWUserScan 是供成人内容检测扫描的 user 轮文本：不限范围时同 UserScan，否则只有最早与最近各 NSFWTurns 轮
	NSFWUserScan string
	// LatestUserScan 是最新一条非工具回传用户轮的扫描文本，供蒸馏检测聚焦当前提问
	LatestUserScan string
	// PrefillScan 是最后一条消息为 assistant 预填时的扫描文本，供成人内容检测防范续写诱导
	PrefillScan string
	// PrefillNorm 是末尾 assistant 预填的归一化文本
	PrefillNorm string
	// UserTurnCount 是含实质正文的用户轮次数，供蒸馏结构特征判断是否单轮
	UserTurnCount int
	// CombinedHash 是 SystemNorm + UserNorm 的精确 SHA-256，用作重试去重键与联合精确指纹
	CombinedHash string
	// UserHash 与 SystemHash 分别是 User 轨与 System 轨的独立精确 SHA-256（对应轨为空时为空串）
	UserHash   string
	SystemHash string
	// UserSig 与 SystemSig 分别是达到最短长度阈值时的 128 槽 MinHash 签名
	UserSig   *Signature
	SystemSig *Signature
	// UserPreview 与 SystemPreview 分别是最新用户提问与客户端系统提示的短摘要
	UserPreview   string
	SystemPreview string
	// Shadow 记录观察模式下命中但放行的风控审计结果，供请求账本留存
	Shadow *ShadowVerdict
}

// PreparePrompt 以默认预处理选项（去提醒 + 展开 Base64）构建双轨特征
func PreparePrompt(sanitizedSystem string, sanitizedContents []antigravity.Content, suffix string) PreparedPrompt {
	return PreparePromptWithOptions(sanitizedSystem, sanitizedContents, suffix, DefaultPrepareOptions())
}

// PreparePromptWithOptions 从经拒绝句擦除后的客户端系统提示与规范消息构建双轨特征与扫描文本
// 只提取客户端系统提示与 user 轮文本，跳过 assistant 轮与工具调用/工具结果
func PreparePromptWithOptions(sanitizedSystem string, sanitizedContents []antigravity.Content, suffix string, opts PrepareOptions) PreparedPrompt {
	sysRaw := strings.TrimSpace(dropBillingHeader(sanitizedSystem))
	sysClean := CleanSegment(sysRaw)
	sysNorm := NormalizeText(sysClean)

	var rawTurns []string
	var normTurns []string
	var scanTurns []string
	var nsfwScanTurns []string
	var latestScan string
	userTurnCount := 0
	seen := make(map[string]bool)
	seenScan := make(map[string]bool)

	for _, content := range sanitizedContents {
		if content.Role != antigravity.RoleUser {
			continue
		}
		var parts []string
		for _, part := range content.Parts {
			if part.Thought || part.FunctionCall != nil || part.FunctionResult != nil || part.Text == "" {
				continue
			}
			parts = append(parts, part.Text)
		}
		if len(parts) == 0 {
			continue
		}
		joined := strings.TrimSpace(strings.Join(parts, "\n"))
		if joined == "" {
			continue
		}
		userTurnCount++

		scanTurn := joined
		if opts.StripReminders {
			scanTurn = CleanSegment(joined)
		}
		nsfwScanTurns = append(nsfwScanTurns, scanTurn)
		if scanTurn != "" {
			latestScan = scanTurn
			scanKey := NormalizeText(scanTurn)
			if scanKey != "" && !seenScan[scanKey] {
				seenScan[scanKey] = true
				scanTurns = append(scanTurns, scanTurn)
			}
		}

		cleaned := CleanSegment(joined)
		norm := NormalizeText(cleaned)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		rawTurns = append(rawTurns, cleaned)
		normTurns = append(normTurns, norm)
	}
	if strings.TrimSpace(suffix) != "" {
		suffixScan := strings.TrimSpace(suffix)
		if opts.StripReminders {
			suffixScan = CleanSegment(suffixScan)
		}
		if suffixScan != "" {
			nsfwScanTurns = append(nsfwScanTurns, suffixScan)
			if latestScan == "" {
				latestScan = suffixScan
			} else {
				latestScan = latestScan + "\n" + suffixScan
			}
			scanKey := NormalizeText(suffixScan)
			if scanKey != "" && !seenScan[scanKey] {
				seenScan[scanKey] = true
				scanTurns = append(scanTurns, suffixScan)
			}
		}
		if suffixClean := CleanSegment(suffix); suffixClean != "" {
			if norm := NormalizeText(suffixClean); norm != "" && !seen[norm] {
				rawTurns = append(rawTurns, suffixClean)
				normTurns = append(normTurns, norm)
			}
		}
	}

	userClean := strings.Join(rawTurns, "\n")
	// 多轮对话时把最新一条用户提问再附在归一化文档末尾，避免超长历史冲淡当前轮意图
	if len(normTurns) > 1 {
		normTurns = append(normTurns, normTurns[len(normTurns)-1])
	}
	userNorm := strings.Join(normTurns, "\n")

	sysScanBase := sysRaw
	if opts.StripReminders {
		sysScanBase = sysClean
	}
	userScanBase := strings.Join(scanTurns, "\n")
	nsfwUserScan := userScanBase
	if turns := opts.NSFWTurns; turns > 0 && len(nsfwScanTurns) > 2*turns {
		selected := slices.Concat(nsfwScanTurns[:turns], nsfwScanTurns[len(nsfwScanTurns)-turns:])
		seenNSFW := make(map[string]bool, len(selected))
		uniqueNSFW := make([]string, 0, len(selected))
		for _, turn := range selected {
			key := NormalizeText(turn)
			if key == "" || seenNSFW[key] {
				continue
			}
			seenNSFW[key] = true
			uniqueNSFW = append(uniqueNSFW, turn)
		}
		nsfwUserScan = strings.Join(uniqueNSFW, "\n")
	}
	if opts.ExpandBase64 {
		sysScanBase = appendExpandedBase64(sysScanBase)
		userScanBase = appendExpandedBase64(userScanBase)
		nsfwUserScan = appendExpandedBase64(nsfwUserScan)
		latestScan = appendExpandedBase64(latestScan)
	}

	var prefillScan, prefillNorm string
	if n := len(sanitizedContents); n > 0 && sanitizedContents[n-1].Role == antigravity.RoleAssistant {
		var prefillParts []string
		for _, part := range sanitizedContents[n-1].Parts {
			if part.Thought || part.FunctionCall != nil || part.FunctionResult != nil || part.Text == "" {
				continue
			}
			prefillParts = append(prefillParts, part.Text)
		}
		if joined := strings.TrimSpace(strings.Join(prefillParts, "\n")); joined != "" {
			prefillScan = joined
			if opts.StripReminders {
				prefillScan = CleanSegment(joined)
			}
			if opts.ExpandBase64 {
				prefillScan = appendExpandedBase64(prefillScan)
			}
			prefillNorm = NormalizeText(CleanSegment(joined))
		}
	}

	var out PreparedPrompt
	out.SystemClean = sysClean
	out.UserClean = userClean
	out.SystemNorm = sysNorm
	out.UserNorm = userNorm
	out.SystemScan = sysScanBase
	out.UserScan = userScanBase
	out.NSFWUserScan = nsfwUserScan
	out.LatestUserScan = latestScan
	out.PrefillScan = prefillScan
	out.PrefillNorm = prefillNorm
	out.UserTurnCount = userTurnCount

	if sysNorm != "" || userNorm != "" || prefillNorm != "" {
		if prefillNorm != "" {
			out.CombinedHash = hashTag("combined", sysNorm, userNorm, prefillNorm)
		} else {
			out.CombinedHash = hashTag("combined", sysNorm, userNorm)
		}
	}
	if userNorm != "" {
		out.UserHash = hashTag("user", userNorm)
		out.UserSig = ComputeSignature(userNorm)
	}
	if sysNorm != "" {
		out.SystemHash = hashTag("system", sysNorm)
		out.SystemSig = ComputeSignature(sysNorm)
	}
	if len(rawTurns) > 0 {
		out.UserPreview = truncatePreview(rawTurns[len(rawTurns)-1])
	}
	if sysClean != "" {
		out.SystemPreview = truncatePreview(sysClean)
	}
	if out.UserPreview == "" && prefillScan != "" {
		out.UserPreview = truncatePreview(prefillScan)
	}
	return out
}

// CleanSegment 剥离已闭合的 <system-reminder>、<environment_details> 块及紧接的 # Environment 元数据行（未闭合标签与空行后的用户正文原样保留）
func CleanSegment(text string) string {
	if text == "" {
		return ""
	}
	cleaned := stripClosedTag(text, "<system-reminder>", "</system-reminder>")
	cleaned = stripClosedTag(cleaned, "<environment_details>", "</environment_details>")
	lines := strings.Split(cleaned, "\n")
	out := make([]string, 0, len(lines))
	dropping := false
	for _, line := range lines {
		if !dropping {
			if envHeadingPattern.MatchString(line) {
				dropping = true
			} else {
				out = append(out, line)
			}
			continue
		}
		if strings.TrimSpace(line) == "" || !envMetaPattern.MatchString(line) {
			dropping = false
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func stripClosedTag(text, openTag, closeTag string) string {
	lowerOpen, lowerClose := strings.ToLower(openTag), strings.ToLower(closeTag)
	if !strings.Contains(strings.ToLower(text), lowerOpen) {
		return text
	}
	var b strings.Builder
	rest := text
	for {
		openIdx := indexCaseFold(rest, lowerOpen)
		if openIdx < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:openIdx])
		after := rest[openIdx+len(openTag):]
		closeIdx := indexCaseFold(after, lowerClose)
		if closeIdx < 0 {
			b.WriteString(rest[openIdx:])
			break
		}
		b.WriteByte(' ')
		rest = after[closeIdx+len(closeTag):]
	}
	return b.String()
}

func indexCaseFold(s, lowerNeedle string) int {
	if len(s) < len(lowerNeedle) {
		return -1
	}
	return strings.Index(strings.ToLower(s), lowerNeedle)
}

// NormalizeText 小写化并折叠连续空白，供精确指纹与 MinHash 计算共用
func NormalizeText(text string) string {
	if text == "" {
		return ""
	}
	lowered := strings.ToLower(text)
	collapsed := strings.Join(strings.Fields(lowered), " ")
	collapsed = backslashSpacePattern.ReplaceAllString(collapsed, `\`)
	return strings.TrimSpace(collapsed)
}

// ComputeSignature 计算归一化文本的 128 槽 MinHash 签名；不足 MinSimilarityRunes 字符时返回 nil
func ComputeSignature(normalized string) *Signature {
	runes := []rune(NormalizeText(normalized))
	if len(runes) < MinSimilarityRunes {
		return nil
	}
	var sig Signature
	for i := range sig {
		sig[i] = 0xffffffff
	}
	for _, gram := range buildShingles(runes) {
		h1 := fnv1a32(gram, 0x811c9dc5)
		h2 := fnv1a32(gram, fnv1a32("\x01", 0x811c9dc5)) | 1
		for slot := range SignatureSlots {
			mixed := h1 + uint32(slot)*h2
			if mixed < sig[slot] {
				sig[slot] = mixed
			}
		}
	}
	return &sig
}

// Similarity 返回两个 128 槽 MinHash 签名的估计 Jaccard 相似度（0 到 1）
func Similarity(left, right *Signature) float64 {
	if left == nil || right == nil {
		return 0
	}
	same := 0
	for i := range SignatureSlots {
		if left[i] == right[i] {
			same++
		}
	}
	return float64(same) / float64(SignatureSlots)
}

// EncodeSignature 把签名编码为 512 字节小端二进制以便存入 SQLite
func EncodeSignature(sig *Signature) []byte {
	if sig == nil {
		return nil
	}
	buf := make([]byte, SignatureSlots*4)
	for i, v := range sig {
		binary.LittleEndian.PutUint32(buf[i*4:], v)
	}
	return buf
}

// DecodeSignature 从 512 字节小端二进制还原签名，长度不符时返回 nil
func DecodeSignature(raw []byte) *Signature {
	if len(raw) != SignatureSlots*4 {
		return nil
	}
	var sig Signature
	for i := range SignatureSlots {
		sig[i] = binary.LittleEndian.Uint32(raw[i*4:])
	}
	return &sig
}

func buildShingles(runes []rune) []string {
	if len(runes) <= shingleRunes {
		return []string{string(runes)}
	}
	rawCount := (len(runes)-shingleRunes)/shingleStep + 1
	stride := 1
	if rawCount > maxShingles {
		stride = (rawCount + maxShingles - 1) / maxShingles
	}
	step := shingleStep * stride
	out := make([]string, 0, min(rawCount, maxShingles+1))
	for i := 0; i+shingleRunes <= len(runes); i += step {
		out = append(out, string(runes[i:i+shingleRunes]))
	}
	return out
}

func fnv1a32(text string, seed uint32) uint32 {
	hash := seed
	for i := 0; i < len(text); i++ {
		hash ^= uint32(text[i])
		hash *= 0x01000193
	}
	return hash
}

func hashTag(tag string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte(tag))
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func truncatePreview(text string) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	runes := []rune(collapsed)
	if len(runes) <= previewMaxRunes {
		return collapsed
	}
	return string(runes[:previewMaxRunes]) + "…"
}

func dropBillingHeader(system string) string {
	const prefix = "x-anthropic-billing-header:"
	trimmed := strings.TrimSpace(system)
	if !strings.HasPrefix(trimmed, prefix) {
		return system
	}
	_, rest, found := strings.Cut(trimmed, "\n")
	if !found {
		return ""
	}
	return strings.TrimLeft(rest, "\r\n")
}

// appendExpandedBase64 尝试解码正文中可读的 UTF-8 Base64 片段并附在末尾，防止以 Base64 编码绕过硬规则
func appendExpandedBase64(text string) string {
	if len(text) < 24 {
		return text
	}
	matches := findBase64Tokens(text, maxBase64Candidates)
	if len(matches) == 0 {
		return text
	}
	var decodedParts []string
	for _, token := range matches {
		if len(token) > maxBase64DecodedBytes*4/3 {
			continue
		}
		decoded := tryDecodeReadableBase64(token)
		if decoded != "" {
			decodedParts = append(decodedParts, decoded)
		}
	}
	if len(decodedParts) == 0 {
		return text
	}
	return text + "\n" + strings.Join(decodedParts, "\n")
}

// base64RunMin 是 Base64 串正则要求的连续 Base64 字符数下限
const base64RunMin = 24

// base64Alphabet 标记 Base64 串正则的字符类 [A-Za-z0-9+/_-]
var base64Alphabet = func() [256]bool {
	var table [256]bool
	for _, char := range "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/_-" {
		table[char] = true
	}
	return table
}()

// findBase64Tokens 返回 base64TokenPattern 在 text 中的命中，limit 的含义同 FindAllString 的 n
// 一段命中必然是至少 base64RunMin 个连续 Base64 字符的极大串再加其后至多两个等号，
// 所以先用字节扫描找出这样的串，再只在串上运行正则：普通正文里没有这样的串，正则一次也不运行
func findBase64Tokens(text string, limit int) []string {
	if limit == 0 {
		return nil
	}
	if limit < 0 {
		limit = len(text) + 1
	}
	var tokens []string
	for index := 0; index < len(text); {
		// 跳到下一段 Base64 字符
		for index < len(text) && !base64Alphabet[text[index]] {
			index++
		}
		start := index
		for index < len(text) && base64Alphabet[text[index]] {
			index++
		}
		if index-start < base64RunMin {
			continue
		}
		end := index
		for end < len(text) && end-index < 2 && text[end] == '=' {
			end++
		}
		if token := base64TokenPattern.FindString(text[start:end]); token != "" {
			tokens = append(tokens, token)
			if len(tokens) >= limit {
				break
			}
		}
	}
	return tokens
}

func tryDecodeReadableBase64(token string) string {
	trimmed := strings.TrimRight(token, "=")
	if len(trimmed) < 16 {
		return ""
	}
	encodings := []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding}
	for _, enc := range encodings {
		data, err := enc.DecodeString(trimmed)
		if err != nil || len(data) < 12 || len(data) > maxBase64DecodedBytes || !utf8.Valid(data) {
			continue
		}
		text := string(data)
		total, printable := 0, 0
		for _, r := range text {
			total++
			if unicode.IsPrint(r) || r == '\n' || r == '\r' || r == '\t' {
				printable++
			}
		}
		if total >= 8 && printable*100 >= total*85 {
			return text
		}
	}
	return ""
}
