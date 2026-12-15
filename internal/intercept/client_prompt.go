package intercept

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/prompt"
)

const (
	// KindClientPrompt 表示客户端身份未获准
	KindClientPrompt = "client_prompt_unrecognized"
	// clientPromptKeyword 是客户端准入写入账本的命中词
	clientPromptKeyword = "unrecognized"
	// DefaultClientPromptMessage 是客户端身份未获准时返回客户端的文案
	DefaultClientPromptMessage = "客户端身份未获准，未发往上游"

	// ClientPromptOff 关闭客户端识别关
	ClientPromptOff = "off"
	// ClientPromptObserve 在客户端系统提示未被识别时只记入待审清单，请求照常放行
	ClientPromptObserve = "observe"
	// ClientPromptEnforce 在客户端系统提示未被识别时拦截，不出站
	ClientPromptEnforce = "enforce"

	// MaxPromptMisses 是待审清单保留的不同客户端系统提示条数上限，超出时淘汰最近最久未出现的一条
	MaxPromptMisses = 1000
	// maxMissPromptBytes 是一条待审记录保存的系统提示字节数上限，超出部分不保存
	maxMissPromptBytes = 128 << 10
	// missFingerprintBytes 是计算待审记录指纹所取的系统提示开头的字节数
	missFingerprintBytes = 2048
	// missRecheckBatch 是后台重算待审清单识别结果时每批的条数
	missRecheckBatch = 32
)

// clientPromptSchema 是待审清单的表，接在 schema 之后建表
const clientPromptSchema = `
CREATE TABLE IF NOT EXISTS prompt_misses (
	fingerprint TEXT PRIMARY KEY,
	prompt TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	caller TEXT NOT NULL DEFAULT '',
	hit_count INTEGER NOT NULL DEFAULT 0,
	observed INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_prompt_misses_last_seen ON prompt_misses(last_seen_at DESC);
`

// ClientPrompt 是试跑检测与旧关卡收尾使用的客户端系统提示输入；身份准入由 Engine.Admit 对原始系统提示单独判定
type ClientPrompt struct {
	System    string
	UserAgent string
}

// PromptMiss 是待审清单中的一条：一份未获准的客户端系统提示
type PromptMiss struct {
	Fingerprint string `json:"fingerprint"`
	// Preview 是系统提示开头的摘要，全文只在读取单条时返回
	Preview string `json:"preview"`
	// Chars 是系统提示的字符数
	Chars int `json:"chars"`
	// Recognized 表示按当前身份白名单这份系统提示是否已能获准；白名单变化后由后台重算，重算期间沿用旧结果
	Recognized bool   `json:"recognized"`
	Observed   bool   `json:"observed"`
	HitCount   int64  `json:"hit_count"`
	Model      string `json:"model"`
	// Caller 是最近一次请求来源的脱敏摘要：客户端设备标识，或 IP · 产品 UA
	Caller     string    `json:"caller"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	// Prompt 是系统提示全文，不随列表输出
	Prompt string `json:"-"`
	// digest 是 Recognized 所依据的白名单摘要
	digest string
}

// PromptMissText 是待审清单单条记录的全文视图
type PromptMissText struct {
	PromptMiss
	// Text 是系统提示全文
	Text string `json:"text"`
	// Sentences 是系统提示开头的几句，供挑一句加入自定义规则
	Sentences []string `json:"sentences"`
}

// clientPromptOutcome 是客户端识别关对一份客户端系统提示的判定
type clientPromptOutcome int

const (
	// clientPromptSkip 表示关卡关闭或请求没有系统提示
	clientPromptSkip clientPromptOutcome = iota
	// clientPromptPass 表示系统提示被规则识别
	clientPromptPass
	// clientPromptObserve 表示系统提示未被识别，仅记录
	clientPromptObserve
	// clientPromptBlock 表示系统提示未被识别，拦截
	clientPromptBlock
)

// judgeClientPromptLocked 判定请求的客户端身份，调用方持有 mu；身份白名单不因系统提示为空或空白而放行
func (e *Engine) judgeClientPromptLocked(input CheckInput) (clientPromptOutcome, ClientAdmissionResult) {
	mode := e.policy.ClientPrompt
	switch {
	case mode != ClientPromptObserve && mode != ClientPromptEnforce, input.ClientPrompt == nil:
		return clientPromptSkip, ClientAdmissionResult{}
	}
	res := evaluateClientAdmission(e.identities, e.uaBypass, input.ClientPrompt.UserAgent, input.ClientPrompt.System)
	if res.Admitted {
		return clientPromptPass, res
	}
	if mode == ClientPromptObserve {
		return clientPromptObserve, res
	}
	return clientPromptBlock, res
}

// settleClientPromptLocked 按判定收尾，调用方持有 mu：未识别时写入待审清单，仅记录时在 prepared 上留观察标记（已有其他关的观察标记时保留原标记），拦截时返回 BlockedError
// 本关不计设备违规，也不写入拒答缓存
func (e *Engine) settleClientPromptLocked(now time.Time, outcome clientPromptOutcome, prepared PreparedPrompt, input CheckInput) (PreparedPrompt, error) {
	switch outcome {
	case clientPromptSkip, clientPromptPass:
		return prepared, nil
	case clientPromptObserve:
		e.recordAdmissionMissLocked(now, input.ClientPrompt.System, input.Model, input.Device.Label)
		if prepared.Shadow == nil {
			prepared.Shadow = &ShadowVerdict{Gate: GateClientPrompt, Keyword: clientPromptKeyword}
		}
		return prepared, nil
	}
	e.recordAdmissionMissLocked(now, input.ClientPrompt.System, input.Model, input.Device.Label)
	return prepared, &BlockedError{Kind: KindClientPrompt, Gate: GateClientPrompt, Keyword: clientPromptKeyword}
}

// clientPromptTestLocked 是试跑检测的客户端准入步骤，不写待审清单，调用方持有 mu；拦截时同时返回对应的 BlockedError
func (e *Engine) clientPromptTestLocked(input CheckInput) (TestGateStep, *BlockedError) {
	step := TestGateStep{Gate: GateClientPrompt, Status: "skipped"}
	outcome, res := e.judgeClientPromptLocked(input)
	switch outcome {
	case clientPromptPass:
		step.Status = "passed"
		if res.UABypassed {
			step.Detail = "ua-bypass"
		} else if res.TriggerKeyword != "" {
			step.Detail = "ua-trigger: " + res.TriggerKeyword
		}
	case clientPromptObserve:
		step.Status, step.Keyword, step.Shadow = "shadow", clientPromptKeyword, true
		if res.TriggerKeyword != "" {
			step.Detail = "ua-trigger: " + res.TriggerKeyword
		}
	case clientPromptBlock:
		step.Status, step.Keyword = "blocked", clientPromptKeyword
		if res.TriggerKeyword != "" {
			step.Detail = "ua-trigger: " + res.TriggerKeyword
		}
		return step, &BlockedError{Kind: KindClientPrompt, Gate: GateClientPrompt, Keyword: clientPromptKeyword}
	}
	return step, nil
}

// recordAdmissionMissLocked 把未获准的原始系统提示写入待审清单，调用方持有 mu：开头 missFingerprintBytes 字节相同的系统提示只记一条，累加次数并刷新最近时间、来源与是否仅记录
func (e *Engine) recordAdmissionMissLocked(now time.Time, raw, model, caller string) {
	system := strings.TrimSpace(raw)
	stored := system
	if len(stored) > maxMissPromptBytes {
		stored = strings.ToValidUTF8(stored[:maxMissPromptBytes], "")
	}
	fingerprint := promptMissFingerprint(system)
	observed := e.policy.ClientPrompt == ClientPromptObserve
	miss, exists := e.misses[fingerprint]
	if exists {
		miss.HitCount++
		miss.LastSeenAt, miss.Observed = now, observed
		miss.Model, miss.Caller = model, caller
	} else {
		e.evictPromptMissLocked()
		miss = &PromptMiss{
			Fingerprint: fingerprint,
			Prompt:      stored,
			Chars:       len([]rune(system)),
			Observed:    observed,
			HitCount:    1,
			Model:       model,
			Caller:      caller,
			CreatedAt:   now,
			LastSeenAt:  now,
			digest:      e.identityDigest,
		}
		e.misses[fingerprint] = miss
	}
	var err error
	if exists {
		_, err = e.db.Exec(`UPDATE prompt_misses SET model = ?, caller = ?, hit_count = ?, observed = ?, last_seen_at = ? WHERE fingerprint = ?`,
			miss.Model, miss.Caller, miss.HitCount, observed, now.UnixMilli(), fingerprint)
	} else {
		_, err = e.db.Exec(`INSERT INTO prompt_misses (fingerprint, prompt, model, caller, hit_count, observed, created_at, last_seen_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			fingerprint, miss.Prompt, miss.Model, miss.Caller, miss.HitCount, observed, now.UnixMilli(), now.UnixMilli())
	}
	if err != nil {
		slog.Warn("保存未获准的客户端身份失败 | 错误="+err.Error(), "source", "service")
	}
}

// evictPromptMissLocked 在待审清单达到 MaxPromptMisses 时淘汰最近最久未出现的一条，调用方持有 mu
func (e *Engine) evictPromptMissLocked() {
	if len(e.misses) < MaxPromptMisses {
		return
	}
	var oldestKey string
	var oldest time.Time
	for key, item := range e.misses {
		if oldestKey == "" || item.LastSeenAt.Before(oldest) {
			oldestKey, oldest = key, item.LastSeenAt
		}
	}
	delete(e.misses, oldestKey)
	_, _ = e.db.Exec(`DELETE FROM prompt_misses WHERE fingerprint = ?`, oldestKey)
}

// recheckPromptMisses 在规则摘要与上次重算所用的一致时什么都不做，否则在后台按 digest 重算全部待审记录的识别结果
// 一份长系统提示的全量匹配要十几毫秒，放在请求路径或界面请求里同步算会拖慢两者；重算期间沿用旧结果
// 后台重算进行期间规则又变了时不另起一次，只记下新的摘要，由运行中的重算在结束前按它再算一遍，这次变化不会被丢掉
func (e *Engine) recheckPromptMisses(digest string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.missDigest == digest {
		return
	}
	if e.missRefreshing {
		e.missQueued = digest
		return
	}
	e.missRefreshing = true
	go e.recheckPromptMissesLoop(digest)
}

// recheckPromptMissesLoop 按 digest 分批重算待审记录的识别结果；结束时重算期间又来过新的规则摘要，就换成它再算一遍
func (e *Engine) recheckPromptMissesLoop(digest string) {
	for {
		for {
			e.mu.RLock()
			var stale []*PromptMiss
			for _, miss := range e.misses {
				if miss.digest != digest {
					stale = append(stale, miss)
					if len(stale) >= missRecheckBatch {
						break
					}
				}
			}
			texts := make([]struct{ fingerprint, prompt string }, len(stale))
			for index, miss := range stale {
				texts[index].fingerprint, texts[index].prompt = miss.Fingerprint, miss.Prompt
			}
			e.mu.RUnlock()
			if len(stale) == 0 {
				break
			}
			for _, text := range texts {
				e.rememberPromptMiss(text.fingerprint, digest, e.identityRecognized(text.prompt))
			}
		}
		e.mu.Lock()
		e.missDigest = digest
		if e.missQueued == "" {
			e.missRefreshing = false
			e.mu.Unlock()
			return
		}
		digest, e.missQueued = e.missQueued, ""
		e.mu.Unlock()
	}
}

// PromptMissesRefreshing 表示待审清单的识别结果正在按新规则后台重算，期间列表里的已能识别标记是旧规则的结论
func (e *Engine) PromptMissesRefreshing() bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.missRefreshing
}

// RecheckPromptMiss 立即按当前规则重算一条待审记录的识别结果，返回是否已能识别
func (e *Engine) RecheckPromptMiss(fingerprint string) bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	miss, ok := e.misses[fingerprint]
	var text string
	if ok {
		text = miss.Prompt
	}
	e.mu.RUnlock()
	if !ok {
		return false
	}
	digest, recognized := e.identityDigestValue(), e.identityRecognized(text)
	e.rememberPromptMiss(fingerprint, digest, recognized)
	return recognized
}

// rememberPromptMiss 记下一条待审记录在 digest 规则下的识别结果，记录已被删除时不动
func (e *Engine) rememberPromptMiss(fingerprint, digest string, recognized bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if miss, ok := e.misses[fingerprint]; ok {
		miss.digest, miss.Recognized = digest, recognized
	}
}

// ListPromptMisses 按最近出现时间倒序分页返回待审清单与总数：q 匹配系统提示、模型、来源与指纹；status 取 pending 或 recognized 时只返回按当前规则仍未识别或已能识别的记录
// 识别结果取上次重算的缓存，规则变化后由后台重算
func (e *Engine) ListPromptMisses(q, status string, limit, offset int) ([]PromptMiss, int) {
	if e == nil {
		return []PromptMiss{}, 0
	}
	e.recheckPromptMisses(e.identityDigestValue())
	query := strings.ToLower(strings.TrimSpace(q))
	status = strings.ToLower(strings.TrimSpace(status))
	e.mu.RLock()
	defer e.mu.RUnlock()
	kept := make([]PromptMiss, 0, len(e.misses))
	for _, miss := range e.misses {
		if query != "" &&
			!strings.Contains(strings.ToLower(miss.Prompt), query) &&
			!strings.Contains(strings.ToLower(miss.Model), query) &&
			!strings.Contains(strings.ToLower(miss.Caller), query) &&
			!strings.Contains(miss.Fingerprint, query) {
			continue
		}
		switch status {
		case "pending":
			if miss.Recognized {
				continue
			}
		case "recognized":
			if !miss.Recognized {
				continue
			}
		}
		item := *miss
		item.Preview = truncatePreview(item.Prompt)
		item.Prompt = ""
		kept = append(kept, item)
	}
	slices.SortFunc(kept, func(a, b PromptMiss) int {
		if !a.LastSeenAt.Equal(b.LastSeenAt) {
			return b.LastSeenAt.Compare(a.LastSeenAt)
		}
		return strings.Compare(a.Fingerprint, b.Fingerprint)
	})
	total := len(kept)
	if offset >= total {
		return []PromptMiss{}, total
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return kept[offset:end], total
}

// GetPromptMiss 返回待审清单中一条记录的全文、是否已能识别与开头的几句
func (e *Engine) GetPromptMiss(fingerprint string) (PromptMissText, bool) {
	if e == nil || fingerprint == "" {
		return PromptMissText{}, false
	}
	e.recheckPromptMisses(e.identityDigestValue())
	e.mu.RLock()
	item, ok := e.misses[fingerprint]
	var miss PromptMiss
	if ok {
		miss = *item
	}
	e.mu.RUnlock()
	if !ok {
		return PromptMissText{}, false
	}
	miss.Preview = truncatePreview(miss.Prompt)
	return PromptMissText{PromptMiss: miss, Text: miss.Prompt, Sentences: prompt.LeadingSentences(miss.Prompt, 8)}, true
}

// DeletePromptMiss 删除一条待审记录
func (e *Engine) DeletePromptMiss(fingerprint string) bool {
	if e == nil || fingerprint == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.misses[fingerprint]; !ok {
		return false
	}
	delete(e.misses, fingerprint)
	_, _ = e.db.Exec(`DELETE FROM prompt_misses WHERE fingerprint = ?`, fingerprint)
	return true
}

// ClearPromptMisses 清空待审清单，返回清空的条数
func (e *Engine) ClearPromptMisses() int {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	removed := len(e.misses)
	e.misses = make(map[string]*PromptMiss)
	_, _ = e.db.Exec(`DELETE FROM prompt_misses`)
	return removed
}

// loadPromptMisses 读入持久化的待审清单，至多 MaxPromptMisses 条；识别结果在第一次读取清单时重算
func (e *Engine) loadPromptMisses() error {
	rows, err := e.db.Query(`SELECT fingerprint, prompt, model, caller, hit_count, observed, created_at, last_seen_at
		FROM prompt_misses ORDER BY last_seen_at DESC LIMIT ?`, MaxPromptMisses)
	if err != nil {
		return err
	}
	for rows.Next() {
		var miss PromptMiss
		var observed, createdMS, seenMS int64
		if err := rows.Scan(&miss.Fingerprint, &miss.Prompt, &miss.Model, &miss.Caller, &miss.HitCount, &observed, &createdMS, &seenMS); err != nil {
			_ = rows.Close()
			return err
		}
		miss.Observed = observed != 0
		miss.CreatedAt, miss.LastSeenAt = time.UnixMilli(createdMS).UTC(), time.UnixMilli(seenMS).UTC()
		miss.Chars = len([]rune(strings.TrimSpace(miss.Prompt)))
		e.misses[miss.Fingerprint] = &miss
	}
	return errors.Join(rows.Err(), rows.Close())
}

// promptMissFingerprint 返回客户端系统提示的待审指纹：去首尾空白后开头 missFingerprintBytes 字节的 SHA-256 前 16 字节
func promptMissFingerprint(system string) string {
	head := system
	if len(head) > missFingerprintBytes {
		head = head[:missFingerprintBytes]
	}
	sum := sha256.Sum256([]byte("client-prompt\x00" + head))
	return hex.EncodeToString(sum[:16])
}
