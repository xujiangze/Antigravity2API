package prompt

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/rules"
)

// Rejected 是解析后的上游拒绝句规则：上游见到即以不带 reason 的 429 拒绝请求的文字；system 与 user 的规则都匹配客户端系统提示，user 的规则另外匹配 user 轮
type Rejected struct {
	// Version 是列表 `! Version:` 头的值，没有时为空
	Version string
	// Rules 是规则条数
	Rules int
	// Digest 是各份列表原文的 SHA-256
	Digest string
	system []*regexp.Regexp
	user   []*regexp.Regexp
}

// DefaultRejectedRules 是自定义规则（REJECTED_RULES）的默认值：常见客户端的身份句，语法同规则列表
const DefaultRejectedRules = `[system]
You are a helpful assistant
! Codex desktop
You are Codex, a coding agent
! ZCode
You are ZCode, an interactive agent
! Cline
You are Cline, an AI coding agent
! Other
as an AI assistant`

// rejected 是请求使用的拒绝句规则，初值为内置列表
var rejected atomic.Pointer[Rejected]

func init() {
	builtin, err := ParseRejected(string(rules.Rejected))
	if err != nil {
		panic(err)
	}
	rejected.Store(builtin)
}

// SetRejected 替换之后的请求使用的拒绝句规则
func SetRejected(r *Rejected) {
	rejected.Store(r)
}

// RejectedDigest 返回请求当前使用的拒绝句规则的摘要
func RejectedDigest() string {
	return rejected.Load().Digest
}

// Sanitize 按当前生效的拒绝句规则删去客户端系统提示与 user 轮中的上游拒绝句
func Sanitize(system string, contents []antigravity.Content) (string, []antigravity.Content) {
	cleaned, sanitized, _ := Scan(system, contents)
	return cleaned, sanitized
}

// Scan 按当前生效的拒绝句规则删去 system 与 contents 中的上游拒绝句，并判断删句前的 system 是否被规则识别，识别条件见 Rejected.Recognized
// 识别与删句共用规则在 system 上的同一次匹配，不额外扫描；C 一律同时按 [system] 与 [user] 规则删句，被识别的句子一定会被删去
func Scan(system string, contents []antigravity.Content) (string, []antigravity.Content, bool) {
	current := rejected.Load()
	hits := append(findMatches(current.system, system), findMatches(current.user, system)...)
	return dropMatches(system, hits), dropUserRejected(contents, current.user), anyLong(hits, system)
}

// MinMatchRunes 是命中文字算作识别所要超过的字符数：去掉首尾空白后必须比它长
const MinMatchRunes = 10

// Recognized 判断客户端系统提示是否被当前生效的规则识别，识别条件见 Rejected 的同名方法
func Recognized(system string) bool {
	return rejected.Load().Recognized(system)
}

// Recognized 判断 system 是否被这份规则识别：[system] 与 [user] 的任一规则命中，且命中文字去掉首尾空白后超过 MinMatchRunes 个字符；过短的命中不算识别，免得一条很短的规则把门放得太宽
func (r *Rejected) Recognized(system string) bool {
	return anyLong(findMatches(r.system, system), system) || anyLong(findMatches(r.user, system), system)
}

// findMatches 返回 patterns 在 text 中的全部命中区间
func findMatches(patterns []*regexp.Regexp, text string) [][2]int {
	var matches [][2]int
	for _, pattern := range patterns {
		for _, match := range pattern.FindAllStringIndex(text, -1) {
			matches = append(matches, [2]int{match[0], match[1]})
		}
	}
	return matches
}

// anyLong 判断命中中是否有去掉首尾空白后超过 MinMatchRunes 个字符的
func anyLong(matches [][2]int, text string) bool {
	for _, match := range matches {
		if utf8.RuneCountInString(strings.TrimSpace(text[match[0]:match[1]])) > MinMatchRunes {
			return true
		}
	}
	return false
}

// notableSentence 匹配只有一个标签的句子
var notableSentence = regexp.MustCompile(`^<[^<>]*>$`)

// LeadingSentences 返回 system 开头至多 count 句句子，句子边界同 dropRejected；只有空白、标点或单个标签的句子不计入
// 供管理端从未识别的系统提示里挑一句加入自定义规则
func LeadingSentences(system string, count int) []string {
	var sentences []string
	for start := 0; start < len(system) && len(sentences) < count; {
		for start < len(system) && strings.ContainsRune(" \t\r\n", rune(system[start])) {
			start++
		}
		if start == len(system) {
			break
		}
		span := sentence(system, start, start)
		raw := strings.TrimSpace(strings.TrimPrefix(system[span[0]:span[1]], listMarker.FindString(system[span[0]:span[1]])))
		if raw != "" && !notableSentence.MatchString(raw) && strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			sentences = append(sentences, raw)
		}
		start = span[1]
	}
	return sentences
}

// ParseRejected 依次解析并合并多份拒绝句规则文本，列表语法见 docs/protocol.md「系统提示与 user 轮」
// 版本只取第一份文本中的首个 `! Version:` 头
func ParseRejected(texts ...string) (*Rejected, error) {
	result := &Rejected{}
	var system, user []string
	hash := sha256.New()
	for index, text := range texts {
		hash.Write(append([]byte(text), 0))
		section := &system
		for number, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case line == "":
			case strings.HasPrefix(line, "!"):
				if version, ok := strings.CutPrefix(strings.TrimSpace(line[1:]), "Version:"); ok && index == 0 && result.Version == "" {
					result.Version = strings.TrimSpace(version)
				}
			case line == "[system]":
				section = &system
			case line == "[user]":
				section = &user
			case len(line) > 2 && strings.HasPrefix(line, "/") && strings.HasSuffix(line, "/"):
				pattern, err := regexp.Compile(line[1 : len(line)-1])
				if err != nil {
					return nil, fmt.Errorf("第 %d 份列表第 %d 行: %w", index+1, number+1, err)
				}
				if section == &system {
					result.system = append(result.system, pattern)
				} else {
					result.user = append(result.user, pattern)
				}
				result.Rules++
			default:
				*section = append(*section, line)
				result.Rules++
			}
		}
	}
	if len(system) > 0 {
		result.system = append(result.system, phrases(system...))
	}
	if len(user) > 0 {
		result.user = append(result.user, phrases(user...))
	}
	result.Digest = hex.EncodeToString(hash.Sum(nil))
	return result, nil
}

// listMarker 匹配行首的缩进与列表符号
var listMarker = regexp.MustCompile(`^[ \t]*(?:[-*+]|\d+[.)])?[ \t]*`)

// phrases 把短语编译为一个正则：不区分大小写，短语中的空格可对应任意空白序列
func phrases(list ...string) *regexp.Regexp {
	alternatives := make([]string, len(list))
	for index, phrase := range list {
		words := strings.Fields(phrase)
		for position, word := range words {
			words[position] = regexp.QuoteMeta(word)
		}
		alternatives[index] = strings.Join(words, `\s+`)
	}
	return regexp.MustCompile(`(?i)` + strings.Join(alternatives, "|"))
}

// dropUserRejected 返回删去 patterns 所匹配整句后的 contents，只改 user 轮的文本，删句后为空的文本 part 一并去掉，没有匹配时原样返回
func dropUserRejected(contents []antigravity.Content, patterns []*regexp.Regexp) []antigravity.Content {
	var dropped []antigravity.Content
	for index, content := range contents {
		if content.Role != antigravity.RoleUser || !slices.ContainsFunc(content.Parts, func(part antigravity.Part) bool { return matches(patterns, part.Text) }) {
			continue
		}
		if dropped == nil {
			dropped = slices.Clone(contents)
		}
		parts := make([]antigravity.Part, 0, len(content.Parts))
		for _, part := range content.Parts {
			if part.Text != "" {
				if part.Text = dropRejected(part.Text, patterns); part.Text == "" {
					continue
				}
			}
			parts = append(parts, part)
		}
		dropped[index].Parts = parts
	}
	if dropped == nil {
		return contents
	}
	return dropped
}

// matches 判断 text 是否含 patterns 中任一正则的匹配
func matches(patterns []*regexp.Regexp, text string) bool {
	return slices.ContainsFunc(patterns, func(pattern *regexp.Regexp) bool { return pattern.MatchString(text) })
}

// dropRejected 删去 text 中含 patterns 所匹配文字的整句，其余原文不变；删去后只剩缩进与列表符号的行连同换行一起删去
func dropRejected(text string, patterns []*regexp.Regexp) string {
	return dropMatches(text, findMatches(patterns, text))
}

// dropMatches 删去 text 中含 hits 所在整句的文字，其余原文不变
func dropMatches(text string, hits [][2]int) string {
	spans := rejectedSpans(text, hits)
	var builder strings.Builder
	last := 0
	for _, span := range spans {
		builder.WriteString(text[last:span[0]])
		last = span[1]
	}
	builder.WriteString(text[last:])
	return builder.String()
}

// rejectedSpans 返回 text 中含 hits 的整句的字节区间：按起点排序，相互重叠的区间已合并
// 删去后只剩缩进与列表符号的行，区间扩到整行连同换行
func rejectedSpans(text string, hits [][2]int) [][2]int {
	var sentences [][2]int
	for _, hit := range hits {
		sentences = append(sentences, sentence(text, hit[0], hit[1]))
	}
	if len(sentences) == 0 {
		return nil
	}
	slices.SortFunc(sentences, func(a, b [2]int) int { return a[0] - b[0] })
	spans := make([][2]int, 0, len(sentences))
	for index := 0; index < len(sentences); {
		start, end := sentences[index][0], sentences[index][1]
		for index++; index < len(sentences) && sentences[index][0] <= end; index++ {
			end = max(end, sentences[index][1])
		}
		lineStart := strings.LastIndexByte(text[:start], '\n') + 1
		lineEnd := len(text)
		if newline := strings.IndexByte(text[end:], '\n'); newline >= 0 {
			lineEnd = end + newline
		}
		if listMarker.FindString(text[lineStart:start]) == text[lineStart:start] && strings.TrimSpace(text[end:lineEnd]) == "" {
			start, end = lineStart, min(lineEnd+1, len(text))
		}
		spans = append(spans, [2]int{start, end})
	}
	return spans
}

// Dropped 返回这份规则的 [system] 与 [user] 部分会从 system 中删去的句子，去掉行首的列表符号与首尾空白后按原文顺序排列
func (r *Rejected) Dropped(system string) []string {
	var dropped []string
	for _, span := range rejectedSpans(system, findMatches(append(slices.Clone(r.system), r.user...), system)) {
		if text := strings.TrimSpace(strings.TrimPrefix(system[span[0]:span[1]], listMarker.FindString(system[span[0]:span[1]]))); text != "" {
			dropped = append(dropped, text)
		}
	}
	return dropped
}

// AppendRules 把 sentences 作为短语规则加进规则文本 rules 的 [system] 节：有 [user] 节时插在它之前，否则接在末尾；label 不为空时在首句前记一行 `! label` 注释
// 句子里的空白序列压成一个空格；没有可加入的句子时返回错误
func AppendRules(rules string, sentences []string, label string) (string, error) {
	var added []string
	label = strings.TrimSpace(label)
	for _, sentence := range sentences {
		sentence = strings.Join(strings.Fields(sentence), " ")
		switch {
		case sentence == "":
		case strings.HasPrefix(sentence, "!"):
			return "", fmt.Errorf("句子不能以 ! 开头: %.60s", sentence)
		case len(sentence) > 2 && strings.HasPrefix(sentence, "/") && strings.HasSuffix(sentence, "/"):
			return "", fmt.Errorf("以 / 开头结尾的句子会被当作正则: %.60s", sentence)
		default:
			if label != "" {
				added = append(added, "! "+label)
				label = ""
			}
			added = append(added, sentence)
		}
	}
	if len(added) == 0 {
		return "", fmt.Errorf("没有可加入自定义规则的句子")
	}
	lines := strings.Split(strings.TrimSuffix(rules, "\n"), "\n")
	if rules == "" {
		lines = nil
	}
	at := len(lines)
	for index, line := range lines {
		if strings.TrimSpace(line) == "[user]" {
			at = index
			break
		}
	}
	lines = slices.Replace(lines, at, at, added...)
	return strings.Join(lines, "\n"), nil
}

// fullStops 为全角句末标点，其后不需要空白即结束一句
var fullStops = []string{"。", "！", "？"}

// sentence 返回包含 text[start:end] 的整句字节区间，句子边界规则见 docs/protocol.md「系统提示与 user 轮」
// 句末标点包含后接空白的 .!? 与全角 。！？，CRLF 行尾落在 \r 之前
func sentence(text string, start, end int) [2]int {
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	from := lineStart + len(listMarker.FindString(text[lineStart:start]))
	for index := start - 1; index > from; index-- {
		if strings.ContainsRune(".!?", rune(text[index])) && (text[index+1] == ' ' || text[index+1] == '\t') || slices.ContainsFunc(fullStops, func(stop string) bool { return strings.HasSuffix(text[:index+1], stop) }) {
			from = index + 1
			break
		}
	}
	for from < start && (text[from] == ' ' || text[from] == '\t') {
		from++
	}
	to := len(text)
	for index := start; index < len(text); index++ {
		if (text[index] == '\n' || strings.HasPrefix(text[index:], "\r\n")) && index >= end {
			to = index
			break
		}
		if stop := slices.IndexFunc(fullStops, func(stop string) bool { return strings.HasPrefix(text[index:], stop) }); stop >= 0 {
			to = index + len(fullStops[stop])
			break
		}
		if strings.ContainsRune(".!?", rune(text[index])) && (index+1 == len(text) || strings.ContainsRune(" \t\r\n", rune(text[index+1]))) {
			to = index + 1
			for to < len(text) && (text[to] == ' ' || text[to] == '\t') {
				to++
			}
			break
		}
	}
	return [2]int{from, to}
}
