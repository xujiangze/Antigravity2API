package intercept

import (
	"cmp"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 预筛：正则命中时，其中的字面量必然按顺序出现，相邻两个之间隔的内容也受正则约束（最多几个字符、是否只能是空白一类）。
// 请求路径上的正则几乎都不命中，却要在全文上逐条运行，Go 的正则在这种场合每条要花几毫秒到十几毫秒；
// strings.Index 有向量化，快两个量级。预筛先用它找必要的字面量，找不到就不运行正则。
// 条件只放宽不收紧：预筛说不可能命中时正则一定不命中，拿不准时照常运行正则。

// unbounded 表示两个必要的字面量之间可以隔任意多的字符
const unbounded = -1

// term 是正则命中所蕴含的一个必要条件
type term interface {
	// walk 在 text 里找出从 [lo, hi) 内开始的本条件的出现，把每个出现的起止交给 emit，emit 返回真时结束并返回真
	walk(text *searchText, lo, hi int, emit func(start, end int) bool) bool
}

// literal 是必须出现的一段字面量
type literal struct {
	needle string
	// fold 为真时字面量不区分大小写，在折叠后的文本上找
	fold bool
	// before、after 为真时出现的前后必须是单词边界，对应正则里字面量紧贴着 \b
	before bool
	after  bool
}

func (l literal) walk(text *searchText, lo, hi int, emit func(start, end int) bool) bool {
	hay, cached := text.raw, &text.rawPairs
	if l.fold {
		if !text.safe() {
			return true
		}
		hay, cached = text.folded, &text.foldedPairs
	}
	if absent(cached, hay, l.needle) {
		return false
	}
	// 出现只需从 [lo, hi) 内开始，最后一次可能开始的位置是 hi-1，找到它加上字面量长度为止；允许重叠的出现，每次从当前出现的首个字符之后继续找
	step := utf8.RuneLen([]rune(l.needle)[0])
	limit := min(len(hay), hi-1+len(l.needle))
	for pos := lo; pos < hi; {
		index := strings.Index(hay[pos:limit], l.needle)
		if index < 0 {
			return false
		}
		start := pos + index
		end := start + len(l.needle)
		pos = start + step
		if l.before && !boundaryBefore(text.raw, start) {
			continue
		}
		if l.after && !boundaryAfter(text.raw, end) {
			continue
		}
		if emit(start, end) {
			return true
		}
	}
	return false
}

// anyOf 是若干条件满足其一
type anyOf []term

func (options anyOf) walk(text *searchText, lo, hi int, emit func(start, end int) bool) bool {
	for _, option := range options {
		if option.walk(text, lo, hi, emit) {
			return true
		}
	}
	return false
}

// sequence 是若干条件依次出现
type sequence struct {
	stages []term
	// gaps[i] 是第 i 段的末尾到第 i+1 段的开头之间可以隔的内容
	gaps []gap
	// order 是各段的检查顺序，分支少的段在前
	order []int
}

// newSequence 返回依次出现的各段，gaps 的项数比 stages 少一
func newSequence(stages []term, gaps []gap) sequence {
	order := make([]int, len(stages))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(left, right int) int { return cmp.Compare(breadth(stages[left]), breadth(stages[right])) })
	return sequence{stages: stages, gaps: gaps, order: order}
}

// breadth 返回条件首个位置上的字面量分支数
func breadth(need term) int {
	switch current := need.(type) {
	case anyOf:
		count := 0
		for _, option := range current {
			count += breadth(option)
		}
		return count
	case sequence:
		return breadth(current.stages[0])
	}
	return 1
}

func (s sequence) walk(text *searchText, lo, hi int, emit func(start, end int) bool) bool {
	// 每一段都得出现：先各自找一遍，哪一段完全没有出现就不必按顺序找了。分支少的段先找，缺的往往是它；
	// 不这样做的话，正文里常见的词会让后面每一段都从它的每个出现处找起。
	// 窗口 [lo, hi) 只限定第一段的开始位置，后面的段可以开始在窗口之后，所以它们只往下限 lo 之后找
	found := func(int, int) bool { return true }
	for _, index := range s.order {
		until := len(text.raw)
		if index == 0 {
			until = hi
		}
		if !s.stages[index].walk(text, lo, until, found) {
			return false
		}
	}
	total := len(text.raw)
	var step func(index, low, high, start int) bool
	step = func(index, low, high, start int) bool {
		return s.stages[index].walk(text, low, high, func(_, end int) bool {
			if index == len(s.stages)-1 {
				return emit(start, end)
			}
			next, until := s.gaps[index].window(text.raw, end, total)
			if next >= until {
				return false
			}
			return step(index+1, next, until, start)
		})
	}
	return step(0, lo, hi, 0)
}

// gap 是相邻两个必要的字面量之间可以隔的内容
type gap struct {
	// limit 是最多隔的字符数，unbounded 表示不限
	limit int
	// class 不为 nil 时中间只能隔这一类字符（如 \s+），这时下一段只能紧接在这一串字符之后
	class *syntax.Inst
	// open 为真时中间还没有出现不限字符的部分，class 还可以由后续的填充节点确定
	open bool
}

// window 返回上一段在 end 结束后下一段可以开始的字节范围 [lo, hi)，high 是允许到达的最远位置；范围为空时下一段不可能开始
func (g gap) window(raw string, end, high int) (int, int) {
	limit := high
	if g.limit != unbounded {
		limit = runeLimit(raw, end, g.limit, high)
	}
	if g.class == nil {
		return end, min(limit+1, high)
	}
	for end < limit && g.class.MatchRune(firstRune(raw[end:])) {
		_, size := utf8.DecodeRuneInString(raw[end:])
		end += size
	}
	// 停在上限时仍在这一类字符里，说明隔得比正则允许的还多
	if end < high && g.class.MatchRune(firstRune(raw[end:])) {
		return 0, 0
	}
	return end, min(end+1, high)
}

// runeLimit 返回 from 之后数 count 个字符后的字节偏移，不超过 high
func runeLimit(raw string, from, count, high int) int {
	for count > 0 && from < high {
		_, size := utf8.DecodeRuneInString(raw[from:])
		from += size
		count--
	}
	return from
}

// pairFilterMin 是文本达到这个字节数才值得先统计字节对：更短的文本直接搜更快
const pairFilterMin = 2048

// pairs 是文本中出现过的相邻字节对，共 65536 位
type pairs struct{ words [1024]uint64 }

// build 统计 text 中出现过的相邻字节对
func (p *pairs) build(text string) {
	for index := 0; index+1 < len(text); index++ {
		slot := uint(text[index])<<8 | uint(text[index+1])
		p.words[slot>>6] |= 1 << (slot & 63)
	}
}

// has 判断 text 的每个相邻字节对是否都在统计中出现过
func (p *pairs) has(text string) bool {
	for index := 0; index+1 < len(text); index++ {
		slot := uint(text[index])<<8 | uint(text[index+1])
		if p.words[slot>>6]&(1<<(slot&63)) == 0 {
			return false
		}
	}
	return true
}

// absent 报告 needle 在 hay 上是否肯定不出现：按 hay 中出现过的相邻字节对粗筛，统计结果记在 cached 里供同一文本反复使用；
// needle 不足两个字节或文本太短时不筛，直接搜不比统计慢
func absent(cached **pairs, hay, needle string) bool {
	if len(needle) < 2 || len(hay) < pairFilterMin {
		return false
	}
	if *cached == nil {
		*cached = new(pairs)
		(*cached).build(hay)
	}
	return !(*cached).has(needle)
}

// searchText 是预筛搜索的文本：原文与不区分大小写搜索用的折叠文本
type searchText struct {
	raw    string
	folded string
	// rawPairs 与 foldedPairs 是两份文本各自出现过的相邻字节对，用到时才统计
	rawPairs    *pairs
	foldedPairs *pairs
	// judged 为真时已判断过能否折叠；unsafe 为真表示原文含开尔文记号或长 s：它们与 K、S 大小写等价但字节数不同，折叠后位置对不上，这时不预筛
	judged bool
	unsafe bool
}

func newSearch(text string) *searchText {
	return &searchText{raw: text}
}

// safe 报告能否在折叠文本上搜索不区分大小写的字面量
func (t *searchText) safe() bool {
	t.judge()
	return !t.unsafe
}

// judge 把原文的 ASCII 小写字母换成大写：正则语法树里不区分大小写的字面量就以这种形式保存，折叠前后的字节位置一致
func (t *searchText) judge() {
	if t.judged {
		return
	}
	t.judged = true
	t.folded = t.raw
	lower := false
	for index := 0; index < len(t.raw); index++ {
		switch char := t.raw[index]; {
		case 'a' <= char && char <= 'z':
			lower = true
		case char == 0xC5 && index+1 < len(t.raw) && t.raw[index+1] == 0xBF,
			char == 0xE2 && index+2 < len(t.raw) && t.raw[index+1] == 0x84 && t.raw[index+2] == 0xAA:
			t.unsafe = true
			return
		}
	}
	if !lower {
		return
	}
	folded := []byte(t.raw)
	for index, char := range folded {
		if 'a' <= char && char <= 'z' {
			folded[index] = char - 'a' + 'A'
		}
	}
	t.folded = string(folded)
}

// boundaryBefore 判断 text 的 start 处是不是单词边界，口径同正则的 \b
func boundaryBefore(text string, start int) bool {
	return syntax.IsWordChar(lastRune(text[:start])) != syntax.IsWordChar(firstRune(text[start:]))
}

// boundaryAfter 判断 text 的 end 处是不是单词边界，口径同正则的 \b
func boundaryAfter(text string, end int) bool {
	return boundaryBefore(text, end)
}

// firstRune 返回 text 的首个字符，空文本或无效字节返回 U+FFFD，不是单词字符
func firstRune(text string) rune {
	first, _ := utf8.DecodeRuneInString(text)
	return first
}

// lastRune 返回 text 的末个字符，空文本或无效字节返回 U+FFFD
func lastRune(text string) rune {
	last, _ := utf8.DecodeLastRuneInString(text)
	return last
}

// requirement 是一个正则节点命中时必然满足的条件，term 为 nil 表示没有可用的字面量条件
type requirement struct {
	term term
	// lead 是本节点的一次匹配里，首个必要的字面量之前最多还有几个字符
	lead int
	// trail 是末个必要的字面量之后最多还有几个字符
	trail int
}

// prefilter 是一条正则的预筛
type prefilter struct {
	term term
}

// newPrefilter 为按 compileCaseInsensitive 的写法编译的正则建预筛
func newPrefilter(pattern string) prefilter {
	parsed, err := syntax.Parse("(?i)"+pattern, syntax.Perl)
	if err != nil {
		return prefilter{}
	}
	return prefilter{term: joinLiterals(requirementOf(parsed).term)}
}

// mayMatch 报告正则是否可能命中 text；没有可用的条件时恒为真
func (p prefilter) mayMatch(text *searchText) bool {
	if p.term == nil {
		return true
	}
	return p.term.walk(text, 0, len(text.raw), func(int, int) bool { return true })
}

// scanTarget 是一次正则扫描的文本及其预筛缓存
type scanTarget struct {
	text   string
	search *searchText
}

// targetOf 返回一段待扫描文本
func targetOf(text string) scanTarget {
	return scanTarget{text: text, search: newSearch(text)}
}

// targetsForScope 返回作用域对应的待扫描文本，依次为 user 与 system
func targetsForScope(scope string, user, system scanTarget) []scanTarget {
	switch scope {
	case ScopeUser:
		return []scanTarget{user}
	case ScopeSystem:
		return []scanTarget{system}
	default:
		return []scanTarget{user, system}
	}
}

// joinLimit 是把紧挨的字面量并回一个时最多的分支数，防止层层嵌套的多选组合起来数量失控
const joinLimit = 128

// joinLiterals 把紧挨着的两个字面量段并回一个：语法分析会把 previous|prior 因式分解成 p(?:revious|rior)，
// 单个字母在正文里到处都是，按它找会一次次触发后面的检查；并回去之后仍然只是正则命中的必要条件
func joinLiterals(need term) term {
	switch current := need.(type) {
	case anyOf:
		options := make(anyOf, len(current))
		for index, option := range current {
			options[index] = joinLiterals(option)
		}
		return options
	case sequence:
		stages := make([]term, len(current.stages))
		for index, stage := range current.stages {
			stages[index] = joinLiterals(stage)
		}
		joined, gaps := []term{}, []gap{}
		for index := 0; index < len(stages); index++ {
			stage, before := stages[index], gap{}
			if index > 0 {
				before = current.gaps[index-1]
			}
			if index+1 < len(stages) && current.gaps[index].limit == 0 {
				if merged, ok := prependLiteral(stage, stages[index+1]); ok {
					stage, index = merged, index+1
				}
			}
			if len(joined) > 0 {
				gaps = append(gaps, before)
			}
			joined = append(joined, stage)
		}
		if len(joined) == 1 {
			return joined[0]
		}
		return newSequence(joined, gaps)
	}
	return need
}

// prependLiteral 把字面量 head 接到 need 各个出现的开头，need 以别的条件开头时不接
func prependLiteral(head term, need term) (term, bool) {
	prefix, ok := head.(literal)
	if !ok {
		return nil, false
	}
	if options, ok := need.(anyOf); ok && len(options) > joinLimit {
		return nil, false
	}
	switch current := need.(type) {
	case literal:
		if current.fold != prefix.fold {
			return nil, false
		}
		return literal{needle: prefix.needle + current.needle, fold: prefix.fold, before: prefix.before, after: current.after}, true
	case anyOf:
		options := make(anyOf, len(current))
		for index, option := range current {
			merged, ok := prependLiteral(head, option)
			if !ok {
				return nil, false
			}
			options[index] = merged
		}
		return options, true
	case sequence:
		first, ok := prependLiteral(head, current.stages[0])
		if !ok {
			return nil, false
		}
		stages := append([]term(nil), current.stages...)
		stages[0] = first
		return newSequence(stages, current.gaps), true
	}
	return nil, false
}

// requirementOf 求节点命中时必然满足的条件
func requirementOf(node *syntax.Regexp) requirement {
	switch node.Op {
	case syntax.OpLiteral:
		needle, ok := needleOf(node)
		if !ok {
			return requirement{}
		}
		return requirement{term: literal{needle: needle, fold: node.Flags&syntax.FoldCase != 0}}
	case syntax.OpCapture:
		return requirementOf(node.Sub[0])
	case syntax.OpConcat:
		return concatRequirement(node.Sub)
	case syntax.OpAlternate:
		options := anyOf{}
		result := requirement{}
		for _, branch := range node.Sub {
			part := requirementOf(branch)
			if part.term == nil {
				return requirement{}
			}
			options = append(options, part.term)
			result.lead, result.trail = widest(result.lead, part.lead), widest(result.trail, part.trail)
		}
		return requirement{term: options, lead: result.lead, trail: result.trail}
	case syntax.OpPlus:
		part := requirementOf(node.Sub[0])
		part.trail = unbounded
		return part
	case syntax.OpRepeat:
		part := requirementOf(node.Sub[0])
		if node.Min < 1 {
			return requirement{}
		}
		// 至少重复一次：首个必要的字面量之后还可以再重复 Max-1 次
		if node.Max < 0 {
			part.trail = unbounded
		} else {
			part.trail = addWidth(part.trail, multiplyWidth(node.Max-1, maxWidth(node.Sub[0])))
		}
		return part
	}
	return requirement{}
}

// needleOf 返回字面量节点的待搜文本；不区分大小写的字面量含 ASCII 以外有大小写的字符时折叠文本处理不了，返回 false
func needleOf(node *syntax.Regexp) (string, bool) {
	if len(node.Rune) == 0 {
		return "", false
	}
	runes := append([]rune(nil), node.Rune...)
	if node.Flags&syntax.FoldCase != 0 {
		for index, char := range runes {
			switch {
			case 'a' <= char && char <= 'z':
				runes[index] = char - 'a' + 'A'
			case char >= utf8.RuneSelf && unicode.SimpleFold(char) != char:
				return "", false
			}
		}
	}
	needle := string(runes)
	// 正则把文本里的无效字节也当作 U+FFFD 匹配，按文本搜会漏
	if strings.ContainsRune(needle, utf8.RuneError) {
		return "", false
	}
	return needle, true
}

// concatRequirement 求依次匹配的各子节点命中时必然满足的条件：各子节点的条件按原顺序出现，相邻两个之间隔的内容由夹在中间的节点决定
func concatRequirement(parts []*syntax.Regexp) requirement {
	var stages []term
	var gaps []gap
	// lead 是首个必要的字面量之前最多隔的字符数，current 是上一个必要的字面量之后到目前为止可以隔的内容
	lead, current, started := 0, gap{open: true}, false
	for index, part := range parts {
		need := requirementOf(part)
		if need.term == nil {
			current = fillGap(current, part)
			continue
		}
		if need.lead != 0 {
			current.limit, current.class, current.open = addWidth(current.limit, need.lead), nil, false
		}
		between := current
		// 下一段以这一类字符开头时，它可以开始在这一串字符的中间
		if between.class != nil && startsInClass(need.term, between.class) {
			between.class = nil
		}
		if started {
			gaps = append(gaps, between)
		} else {
			lead = between.limit
		}
		// \b 紧贴在字面量前后时，字面量以单词边界开始或结束；中间隔着别的字符时不算紧贴
		if index > 0 && parts[index-1].Op == syntax.OpWordBoundary && need.lead == 0 {
			need.term = startingAtBoundary(need.term)
		}
		if index+1 < len(parts) && parts[index+1].Op == syntax.OpWordBoundary && need.trail == 0 {
			need.term = endingAtBoundary(need.term)
		}
		stages = append(stages, need.term)
		current, started = gap{limit: need.trail, open: need.trail == 0}, true
	}
	if !started {
		return requirement{}
	}
	if len(stages) == 1 {
		return requirement{term: stages[0], lead: lead, trail: current.limit}
	}
	return requirement{term: newSequence(stages, gaps), lead: lead, trail: current.limit}
}

// fillGap 把一个没有字面量约束的子节点计入中间可以隔的内容
func fillGap(current gap, part *syntax.Regexp) gap {
	width := maxWidth(part)
	current.limit = addWidth(current.limit, width)
	// 断言这类零宽节点不影响
	if !current.open || width == 0 {
		return current
	}
	class, ok := classOf(part)
	switch {
	case !ok:
		current.class, current.open = nil, false
	case current.class == nil:
		current.class = class
	case !sameClass(current.class, class):
		current.class, current.open = nil, false
	}
	return current
}

// classOf 返回节点作为字符类（或字符类的重复）时的匹配指令
func classOf(part *syntax.Regexp) (*syntax.Inst, bool) {
	switch part.Op {
	case syntax.OpCharClass:
	case syntax.OpStar, syntax.OpQuest, syntax.OpPlus, syntax.OpRepeat:
		if len(part.Sub) != 1 || part.Sub[0].Op != syntax.OpCharClass {
			return nil, false
		}
		part = part.Sub[0]
	default:
		return nil, false
	}
	program, err := syntax.Compile(part)
	if err != nil || program.Start >= len(program.Inst) || program.Inst[program.Start].Op != syntax.InstRune {
		return nil, false
	}
	return &program.Inst[program.Start], true
}

// sameClass 判断两条匹配指令是不是同一个字符类
func sameClass(left, right *syntax.Inst) bool {
	return slices.Equal(left.Rune, right.Rune)
}

// startsInClass 判断条件的出现是否可能以这一类字符开头
func startsInClass(need term, class *syntax.Inst) bool {
	switch current := need.(type) {
	case literal:
		first := []rune(current.needle)[0]
		if class.MatchRune(first) {
			return true
		}
		// 不区分大小写的字面量以大写保存，文本里可以是小写
		return current.fold && 'A' <= first && first <= 'Z' && class.MatchRune(first+'a'-'A')
	case anyOf:
		return slices.ContainsFunc(current, func(option term) bool { return startsInClass(option, class) })
	case sequence:
		return startsInClass(current.stages[0], class)
	}
	return false
}

// startingAtBoundary 返回各出现的首个字面量以单词边界开始的同样条件
func startingAtBoundary(need term) term {
	switch current := need.(type) {
	case literal:
		current.before = true
		return current
	case anyOf:
		options := make(anyOf, len(current))
		for index, option := range current {
			options[index] = startingAtBoundary(option)
		}
		return options
	case sequence:
		stages := append([]term(nil), current.stages...)
		stages[0] = startingAtBoundary(stages[0])
		return newSequence(stages, current.gaps)
	}
	return need
}

// endingAtBoundary 返回各出现的末个字面量以单词边界结束的同样条件
func endingAtBoundary(need term) term {
	switch current := need.(type) {
	case literal:
		current.after = true
		return current
	case anyOf:
		options := make(anyOf, len(current))
		for index, option := range current {
			options[index] = endingAtBoundary(option)
		}
		return options
	case sequence:
		stages := append([]term(nil), current.stages...)
		stages[len(stages)-1] = endingAtBoundary(stages[len(stages)-1])
		return newSequence(stages, current.gaps)
	}
	return need
}

// maxWidth 返回节点一次匹配最多的字符数，可以任意长时为 unbounded
func maxWidth(node *syntax.Regexp) int {
	switch node.Op {
	case syntax.OpLiteral:
		return len(node.Rune)
	case syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return 1
	case syntax.OpQuest, syntax.OpCapture:
		return maxWidth(node.Sub[0])
	case syntax.OpConcat:
		width := 0
		for _, part := range node.Sub {
			width = addWidth(width, maxWidth(part))
		}
		return width
	case syntax.OpAlternate:
		width := 0
		for _, branch := range node.Sub {
			width = widest(width, maxWidth(branch))
		}
		return width
	case syntax.OpStar, syntax.OpPlus:
		return unbounded
	case syntax.OpRepeat:
		if node.Max < 0 {
			return unbounded
		}
		return multiplyWidth(node.Max, maxWidth(node.Sub[0]))
	}
	return 0
}

// multiplyWidth 返回 count 份字符数上限之和，可以任意长且 count 大于 0 时为 unbounded
func multiplyWidth(count, width int) int {
	if count == 0 {
		return 0
	}
	if width == unbounded {
		return unbounded
	}
	return count * width
}

// addWidth 相加两个字符数上限，任一可以任意长时结果为 unbounded
func addWidth(left, right int) int {
	if left == unbounded || right == unbounded {
		return unbounded
	}
	return left + right
}

// widest 取两个字符数上限中较大的一个
func widest(left, right int) int {
	if left == unbounded || right == unbounded {
		return unbounded
	}
	return max(left, right)
}
