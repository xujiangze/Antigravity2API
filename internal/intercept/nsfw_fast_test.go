package intercept

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// 以下 reference 函数是提速前的实现，逐字保留，用来与提速后的实现做差分

// referenceDeobfuscateClause 是提速前的 deobfuscateClause
func referenceDeobfuscateClause(clause string) string {
	if clause == "" {
		return ""
	}
	s := clause
	for range 4 {
		next := nsfwSingleCJKObfRe.ReplaceAllString(s, "$1$2")
		if next == s {
			break
		}
		s = next
	}
	s = nsfwSingleLatinObfRe.ReplaceAllStringFunc(s, func(match string) string {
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
	s = nsfwLeetTokenRe.ReplaceAllStringFunc(s, func(tok string) string {
		if tok == "r18" || strings.HasPrefix(tok, "utf") || strings.HasPrefix(tok, "sha") ||
			strings.HasPrefix(tok, "base") || strings.HasPrefix(tok, "http") || strings.HasPrefix(tok, "es") {
			return tok
		}
		hasAlpha := false
		hasLeet := false
		for i := 0; i < len(tok); i++ {
			ch := tok[i]
			if ch >= 'a' && ch <= 'z' {
				hasAlpha = true
			} else if ch == '0' || ch == '1' || ch == '3' || ch == '4' || ch == '5' || ch == '7' || ch == '@' || ch == '$' {
				hasLeet = true
			}
		}
		if !hasAlpha || !hasLeet {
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
	})
	return s
}

// referenceKeywordLocations 是提速前的 findKeywordLocations
func referenceKeywordLocations(kw compiledNSFWKeyword, text string) [][2]int {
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

// referenceMaskExclusions 是提速前的 maskExclusions
func referenceMaskExclusions(exclusions []string, text string) string {
	if text == "" || len(exclusions) == 0 {
		return text
	}
	out := text
	for _, ex := range exclusions {
		if strings.Contains(out, ex) {
			out = strings.ReplaceAll(out, ex, strings.Repeat(" ", len([]rune(ex))))
		}
	}
	return out
}

// randomRunes 返回从 alphabet 里随机取的 count 个字符
func randomRunes(r *rand.Rand, alphabet []rune, count int) string {
	var builder strings.Builder
	for ; count > 0; count-- {
		builder.WriteRune(alphabet[r.IntN(len(alphabet))])
	}
	return builder.String()
}

// TestDeobfuscateClauseMatchesReference 用随机子句验证抗混淆的快速判断与逐条运行正则结果一致
func TestDeobfuscateClauseMatchesReference(t *testing.T) {
	r := rand.New(rand.NewPCG(6, 20261206))
	// 字母、Leet 字符、干扰符、汉字、保留前缀与句读
	alphabet := []rune("abcdeprs13 45 7@$*·•._-~|/\\^色情小小说中, ()XYZ0928")
	changed := 0
	for count := 0; count < 400000; count++ {
		clause := randomRunes(r, alphabet, r.IntN(26))
		for _, prefix := range []string{"utf", "sha", "base", "http", "es", "r18"} {
			if r.IntN(20) == 0 {
				clause = prefix + randomRunes(r, alphabet, r.IntN(12)) + " " + clause
			}
		}
		want := referenceDeobfuscateClause(clause)
		if got := deobfuscateClause(clause); got != want {
			t.Fatalf("抗混淆结果不同 | 子句=%q | 期望=%q | 实际=%q", clause, want, got)
		}
		if want != clause {
			changed++
		}
	}
	if changed < 1000 {
		t.Fatalf("随机子句里发生还原的太少（%d），差分没有意义", changed)
	}
	t.Logf("40 万条随机子句里 %d 条发生还原，结果全部一致", changed)
}

// TestDeobfuscateScannersAreExact 验证三个快速判断与对应的正则口径一致：判断说有时正则确实改变文本，判断说没有时文本不变
func TestDeobfuscateScannersAreExact(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 1))
	alphabet := []rune("abcpsx13*·•._-~|/\\^色情小 ,")
	for count := 0; count < 200000; count++ {
		clause := randomRunes(r, alphabet, r.IntN(18))
		if han := hanObfuscated(clause); han != (nsfwSingleCJKObfRe.MatchString(clause)) {
			t.Fatalf("汉字干扰符判断与正则不一致 | 子句=%q | 判断=%t", clause, han)
		}
		one := nsfwSingleLatinObfRe.ReplaceAllStringFunc(clause, func(string) string { return "" })
		if latin := latinObfuscated(clause); latin != (one != clause) {
			t.Fatalf("拉丁干扰符判断与正则不一致 | 子句=%q | 判断=%t", clause, latin)
		}
		leet := nsfwLeetTokenRe.ReplaceAllStringFunc(clause, decodeLeetToken)
		if changes := leetChanges(clause); changes != (leet != clause) {
			t.Fatalf("Leet 判断与正则不一致 | 子句=%q | 判断=%t | 还原后=%q", clause, changes, leet)
		}
	}
}

// TestKeywordLocationsMatchReference 用随机词条与文本验证字节对粗筛不漏掉任何出现
func TestKeywordLocationsMatchReference(t *testing.T) {
	r := rand.New(rand.NewPCG(8, 2))
	alphabet := []rune("abcdns+_-色情 成人 1")
	for count := 0; count < 30000; count++ {
		kw := compiledNSFWKeyword{normTerm: randomRunes(r, alphabet, 1+r.IntN(4)), wordBound: r.IntN(2) == 0}
		// 短文本直接搜，长文本走字节对粗筛
		length := r.IntN(40)
		if r.IntN(5) == 0 {
			length = pairFilterMin + r.IntN(200)
		}
		text := randomRunes(r, alphabet, length)
		want := referenceKeywordLocations(kw, text)
		got := findKeywordLocations(kw, newSearch(text))
		if len(want) != len(got) {
			t.Fatalf("出现次数不同 | 词条=%q 词边界=%t | 文本长度=%d | 期望=%v | 实际=%v", kw.normTerm, kw.wordBound, len(text), want, got)
		}
		for index := range want {
			if want[index] != got[index] {
				t.Fatalf("出现位置不同 | 词条=%q | 期望=%v | 实际=%v", kw.normTerm, want, got)
			}
		}
	}
}

// TestMaskExclusionsMatchesReference 用随机排除词表验证字节对粗筛后的掩码结果不变
func TestMaskExclusionsMatchesReference(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 3))
	alphabet := []rune("abcd 成人色情之*")
	for count := 0; count < 20000; count++ {
		var exclusions []string
		for size := 1 + r.IntN(8); size > 0; size-- {
			exclusions = append(exclusions, randomRunes(r, alphabet, 1+r.IntN(4)))
		}
		// 与编译时一样按长度降序排列
		slices.SortFunc(exclusions, func(a, b string) int {
			return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b))
		})
		length := r.IntN(60)
		if r.IntN(4) == 0 {
			length = pairFilterMin + r.IntN(300)
		}
		text := randomRunes(r, alphabet, length)
		compiled := &compiledNSFW{exclusions: exclusions}
		if got, want := compiled.maskExclusions(text), referenceMaskExclusions(exclusions, text); got != want {
			t.Fatalf("掩码结果不同 | 排除词=%q | 文本长度=%d", exclusions, len(text))
		}
	}
}
