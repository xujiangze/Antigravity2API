package balancer

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
)

// sessionTTL 为会话粘连在最后一次使用后的保留时长
const sessionTTL = time.Hour

// CooldownError 表示支持该模型的账户都在冷却、额度耗尽或配速中，或已被本次请求排除
type CooldownError struct {
	Model string
	Until time.Time
	// Paced 为真时至少有一个账户因额度配速不可用，Cooling 为真时至少有一个账户因冷却或额度耗尽不可用
	Paced   bool
	Cooling bool
}

func (e *CooldownError) Error() string {
	if e.Until.IsZero() {
		return fmt.Sprintf("模型 %s 没有可用账户", e.Model)
	}
	switch {
	case e.Paced && e.Cooling:
		return fmt.Sprintf("模型 %s 的账户均在冷却或配速中，最早恢复时间 %s", e.Model, e.Until.Local().Format(time.RFC3339))
	case e.Paced:
		return fmt.Sprintf("模型 %s 的账户均在配速中，最早恢复时间 %s", e.Model, e.Until.Local().Format(time.RFC3339))
	}
	return fmt.Sprintf("模型 %s 的账户均在冷却，最早恢复时间 %s", e.Model, e.Until.Local().Format(time.RFC3339))
}

// ErrorCode 返回请求账本使用的原因码，账户只因额度配速不可调度时为 QUOTA_PACED
func (e *CooldownError) ErrorCode() string {
	if e.Paced && !e.Cooling {
		return "QUOTA_PACED"
	}
	return ""
}

// HTTPStatus 返回公开协议使用的状态码
func (e *CooldownError) HTTPStatus() int {
	return http.StatusTooManyRequests
}

// RetryAt 返回最早有账户恢复的时刻，没有冷却截止时间时为零值
func (e *CooldownError) RetryAt(time.Time) time.Time {
	return e.Until
}

// Status 表示一个账户的调度状态，Cooldown 为各额度组或模型的不可用截止时间，Exhausted 为其中按额度摘要判定用完的额度组与恢复时刻（不能清除）
type Status struct {
	Active    int
	Cooldown  map[string]time.Time
	Exhausted map[string]time.Time
}

// PacingMode 是账户对额度配速的覆盖方式
type PacingMode int

const (
	// PacingInherit 跟随全局默认，也是未设置时的取值
	PacingInherit PacingMode = iota
	// PacingCustom 用账户自己的回落速率、停派水位与恢复水位
	PacingCustom
	// PacingOff 关闭配速
	PacingOff
)

// PacingOverride 是账户对额度配速的覆盖：Mode 为 PacingCustom 时用 Rate、Stop 与 Resume，取值无效时按跟随全局处理
type PacingOverride struct {
	Mode   PacingMode
	Rate   float64
	Stop   int
	Resume int
}

// QuotaRead 是账户在一个时刻读到的一份额度摘要
type QuotaRead struct {
	At      time.Time
	Summary antigravity.QuotaSummary
}

// PacingStatus 是一个账户的额度配速状态：Enabled 为配速对该账户生效，Rate、Stop 与 Resume 为生效的回落速率、停派水位与恢复水位，PausedUntil 为尚未到期的暂停，Groups 按额度组列出配速水位与配速中的预计恢复时刻
type PacingStatus struct {
	Enabled     bool
	Rate        float64
	Stop        int
	Resume      int
	PausedUntil time.Time
	Groups      map[string]PacingGroup
}

// PacingGroup 是一个额度组的配速状态：Level 为配速水位（每周额度的百分点），Until 为配速中的预计恢复时刻，不在配速中时为零值
type PacingGroup struct {
	Level float64
	Until time.Time
}

// pacingKeep 是下降记录的保留时长，与账本中额度快照的保留期一致：回落速率的下限保证水位能在这段时间内放完
const pacingKeep = 9 * 24 * time.Hour

// pacingConfig 是全局额度配速设置：rate 为回落速率（每小时下降的百分点），stop 与 resume 为停派水位与恢复水位的百分点
type pacingConfig struct {
	enabled bool
	rate    float64
	stop    int
	resume  int
}

// pacingRule 是一个账户生效的配速规则，stop 与 resume 为配速水位的停派与恢复界线
type pacingRule struct {
	enabled bool
	rate    float64
	stop    float64
	resume  float64
}

// spend 是一次额度读取记下的某额度组每周额度下降量，单位是百分点，下调配速水位时记一条负值
type spend struct {
	at     time.Time
	amount float64
}

// Lease 表示占用中的一个账户并发槽位，Model 为该账户目录中的模型条目，Credits 为该账户是否开启 AI 积分超额使用
type Lease struct {
	ID      string
	Model   antigravity.CatalogModel
	Credits bool
	pool    *Pool
	entry   *entry
}

// Release 归还并发槽位
func (l *Lease) Release() {
	l.pool.mu.Lock()
	defer l.pool.mu.Unlock()
	l.entry.active--
	l.pool.notify()
}

// entry 表示一个就绪账户的目录、额度摘要、按额度组或模型 ID 记录的冷却与并发
type entry struct {
	id       string
	models   []antigravity.CatalogModel
	quota    antigravity.QuotaSummary
	cooldown map[string]time.Time
	active   int
	// priority 为账户优先级，越大越先使用
	priority int
	// tier 为套餐等级，取值见 auth.Account.Rank
	tier int
	// used 为最近一次被选中时的选择序号，从未被选中时为 0
	used uint64
	// credits 为真时额度用尽后以 AI 积分继续生成
	credits bool
}

// binding 表示会话到账户的粘连：id 为该会话最近一次成功生成所用的账户，since 为那次尝试开始的时刻
type binding struct {
	id      string
	since   time.Time
	expires time.Time
}

// Pool 按目录、额度、冷却与并发在账户之间调度请求，fillFirst 为真时先用满排在前面的账户
type Pool struct {
	mu      sync.Mutex
	entries []*entry
	// cooldowns 是各账户按额度组或模型记录的冷却，账户移出与重新加入后保留
	cooldowns map[string]map[string]time.Time
	// held 是各账户不随额度恢复解除的冷却范围（缺少许可等），由 Hold 记下，冷却被 Limit 延后、清除或重置时去掉
	held        map[string]map[string]bool
	sessions    map[string]binding
	sweptAt     time.Time
	concurrency int
	fillFirst   bool
	changed     chan struct{}
	now         func() time.Time
	// picks 为已完成的选择次数
	picks uint64
	// seeded 是 SeedRotation 按账本读回的各账户选择序号，账户加入账户池时作为它的 used
	seeded map[string]uint64
	// reserve 为额度保留比例，额度组剩余比例不高于它时视为耗尽
	reserve float64
	// pacing 为全局额度配速设置，未设置时不配速
	pacing pacingConfig
	// overrides 是各账户的额度配速覆盖，账户移出与重新加入后保留
	overrides map[string]PacingOverride
	// spends 是各账户各额度组每周额度剩余比例的下降记录，按读取时刻升序，账户移出与重新加入后保留
	spends map[string]map[string][]spend
	// weekly 是各账户最近一次读到的各每周额度桶剩余比例，是计算下降量的基线
	weekly map[string]map[string]float64
	// pauses 是各账户的配速暂停截止时间，账户移出与重新加入后保留
	pauses map[string]time.Time
}

// New 创建账户池，concurrency 为单账户并发上限
func New(concurrency int) *Pool {
	return &Pool{cooldowns: make(map[string]map[string]time.Time), held: make(map[string]map[string]bool), sessions: make(map[string]binding), overrides: make(map[string]PacingOverride), spends: make(map[string]map[string][]spend), weekly: make(map[string]map[string]float64), pauses: make(map[string]time.Time), concurrency: concurrency, changed: make(chan struct{}), now: time.Now}
}

// Configure 设置单账户并发上限与调度策略
func (p *Pool) Configure(concurrency int, fillFirst bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.concurrency != concurrency || p.fillFirst != fillFirst {
		p.concurrency, p.fillFirst = concurrency, fillFirst
		p.notify()
	}
}

// Set 加入账户或更新其目录与各模型的 quotaInfo，保留冷却与并发状态
func (p *Pool) Set(id string, models []antigravity.CatalogModel) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.entry(id); e != nil {
		e.models = models
	} else {
		p.entries = append(p.entries, &entry{id: id, models: models, cooldown: p.cooldown(id), used: p.seeded[id]})
	}
	p.notify()
}

// SeedRotation 按账本中各账户最近一次请求的时刻恢复 round-robin 的轮换顺序：越早用过的账户序号越小、越先被选中，账本里没有的账户最先被选中
func (p *Pool) SeedRotation(last map[string]time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ids := slices.SortedFunc(maps.Keys(last), func(a, b string) int { return last[a].Compare(last[b]) })
	p.seeded = make(map[string]uint64, len(ids))
	for _, id := range ids {
		p.picks++
		p.seeded[id] = p.picks
		if e := p.entry(id); e != nil {
			e.used = p.picks
		}
	}
}

// Reserve 设置额度保留比例
func (p *Pool) Reserve(fraction float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reserve != fraction {
		p.reserve = fraction
		p.notify()
	}
}

// Credits 设置账户是否开启 AI 积分超额使用，账户不在池中时忽略
func (p *Pool) Credits(id string, enabled bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.entry(id); e != nil && e.credits != enabled {
		e.credits = enabled
		p.notify()
	}
}

// Profile 设置账户的优先级与套餐等级，账户不在池中时忽略
func (p *Pool) Profile(id string, priority, tier int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.entry(id); e != nil {
		e.priority, e.tier = priority, tier
	}
}

// Remove 移出账户
func (p *Pool) Remove(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for index, e := range p.entries {
		if e.id == id {
			p.entries = append(p.entries[:index], p.entries[index+1:]...)
			break
		}
	}
	p.notify()
}

// SetQuota 记录账户最新的额度摘要，把本次读到的每周额度剩余比例相对上次的下降计入配速水位，返回因此新进入配速中的额度组
func (p *Pool) SetQuota(id string, summary antigravity.QuotaSummary) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if e := p.entry(id); e != nil {
		e.quota = summary
	}
	before := p.paced(id, now)
	p.record(id, summary, now)
	var entered []string
	for group := range p.paced(id, now) {
		if !before[group] {
			entered = append(entered, group)
		}
	}
	slices.Sort(entered)
	p.notify()
	return entered
}

// ReplayQuota 按读取时刻重放账本中账户的额度读取以重建配速水位；账户已有读数时不重放，以免旧读数覆盖现行基线
func (p *Pool) ReplayQuota(id string, reads []QuotaRead) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.weekly[id]) != 0 {
		return
	}
	for _, read := range reads {
		p.record(id, read.Summary, read.At)
	}
}

// Pacing 设置全局额度配速：开关、回落速率（每小时下降的百分点）、停派水位与恢复水位的百分点
func (p *Pool) Pacing(enabled bool, rate float64, stop, resume int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if setting := (pacingConfig{enabled, rate, stop, resume}); setting != p.pacing {
		p.pacing = setting
		p.notify()
	}
}

// PacingOverride 设置账户的额度配速覆盖，账户不在池中时留待它加入后生效
func (p *Pool) PacingOverride(id string, override PacingOverride) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.overrides[id] != override {
		p.overrides[id] = override
		p.notify()
	}
}

// PausePacing 把账户的额度配速暂停到 until，按墙上时钟比较
func (p *Pool) PausePacing(id string, until time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	until = until.Round(0)
	if !until.Equal(p.pauses[id]) {
		p.pauses[id] = until
		p.notify()
	}
}

// ResumePacing 结束账户的额度配速暂停，返回之前是否有暂停
func (p *Pool) ResumePacing(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.pauses[id]; !ok {
		return false
	}
	delete(p.pauses, id)
	p.notify()
	return true
}

// PacingPauses 返回各账户尚未到期的配速暂停
func (p *Pool) PacingPauses() map[string]time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	pauses := make(map[string]time.Time)
	for id, until := range p.pauses {
		if now.Before(until) {
			pauses[id] = until
		}
	}
	return pauses
}

// RestorePacingPauses 恢复先前保存的配速暂停，已到期的忽略
func (p *Pool) RestorePacingPauses(saved map[string]time.Time) {
	for id, until := range saved {
		if p.now().Before(until) {
			p.PausePacing(id, until)
		}
	}
}

// PacingStatus 返回账户的额度配速状态：生效的回落速率、停派水位与恢复水位，尚未到期的暂停，以及读过的每个额度组的配速水位与配速中的预计恢复时刻
func (p *Pool) PacingStatus(id string) PacingStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	rule := p.rule(p.overrides[id])
	status := PacingStatus{Enabled: rule.enabled, Rate: rule.rate, Stop: int(rule.stop), Resume: int(rule.resume), Groups: make(map[string]PacingGroup)}
	if until := p.pauses[id]; now.Before(until) {
		status.PausedUntil = until
	}
	for bucket := range p.weekly[id] {
		group := antigravity.BucketGroup(bucket)
		if _, seen := status.Groups[group]; seen {
			continue
		}
		level, until := p.pacingState(id, group, rule, now)
		status.Groups[group] = PacingGroup{Level: level, Until: until}
	}
	return status
}

// record 把一次额度读取记入配速水位：每周额度桶的剩余比例比上次读到的低时记下下降量，不低于时只把本次读数作为之后的基线（周额度重置或补额不记负数），调用方持有 p.mu
func (p *Pool) record(id string, summary antigravity.QuotaSummary, at time.Time) {
	if p.weekly[id] == nil {
		p.weekly[id] = make(map[string]float64)
		p.spends[id] = make(map[string][]spend)
	}
	for _, group := range summary.Groups {
		for _, bucket := range group.Buckets {
			if bucket.Window != "weekly" {
				continue
			}
			previous := p.weekly[id][bucket.BucketID]
			p.weekly[id][bucket.BucketID] = bucket.RemainingFraction
			if bucket.RemainingFraction >= previous {
				continue
			}
			name := antigravity.BucketGroup(bucket.BucketID)
			drops := slices.DeleteFunc(p.spends[id][name], func(drop spend) bool { return at.Sub(drop.at) > pacingKeep })
			p.spends[id][name] = append(drops, spend{at: at, amount: (previous - bucket.RemainingFraction) * 100})
		}
	}
}

// LowerPacing 把账户各额度组的配速水位一次性下调 points 个百分点，按当前时刻记一条负向下降，返回下调后各组的配速水位
func (p *Pool) LowerPacing(id string, points float64) map[string]float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	rule := p.rule(p.overrides[id])
	levels := make(map[string]float64)
	if p.spends[id] == nil {
		return levels
	}
	for bucket := range p.weekly[id] {
		group := antigravity.BucketGroup(bucket)
		drops := slices.DeleteFunc(p.spends[id][group], func(drop spend) bool { return now.Sub(drop.at) > pacingKeep })
		p.spends[id][group] = append(drops, spend{at: now, amount: -points})
	}
	for bucket := range p.weekly[id] {
		group := antigravity.BucketGroup(bucket)
		levels[group], _ = p.level(id, group, rule, now)
	}
	p.notify()
	return levels
}

// rule 返回一个覆盖在当前全局设置下生效的配速规则：自定义的回落速率、停派水位或恢复水位无效时按跟随全局处理，调用方持有 p.mu
func (p *Pool) rule(override PacingOverride) pacingRule {
	setting := p.pacing
	if override.Mode == PacingCustom && override.Rate > 0 && override.Stop >= 1 && override.Stop <= 100 && override.Resume >= 0 && override.Resume < override.Stop {
		setting.rate, setting.stop, setting.resume = override.Rate, override.Stop, override.Resume
	}
	rate := setting.rate
	if rate <= 0 {
		rate = 1
	}
	return pacingRule{enabled: setting.enabled && override.Mode != PacingOff, rate: rate, stop: float64(setting.stop), resume: float64(setting.resume)}
}

// level 返回账户某额度组在 now 的配速水位与是否处于停派中：下降记录按读取时刻依次累加，记录之间按回落速率线性下降、下限 0，达到停派水位进入停派中，低于恢复水位解除，调用方持有 p.mu
func (p *Pool) level(id, group string, rule pacingRule, now time.Time) (float64, bool) {
	var level float64
	var previous time.Time
	stopped := false
	for _, drop := range p.spends[id][group] {
		level = decay(level, rule.rate, drop.at.Sub(previous))
		level = roundLevel(min(max(level+drop.amount, 0), 100))
		if level >= rule.stop {
			stopped = true
		} else if level < rule.resume {
			stopped = false
		}
		previous = drop.at
	}
	level = decay(level, rule.rate, now.Sub(previous))
	if level < rule.resume {
		stopped = false
	}
	return level, stopped
}

// decay 让配速水位按回落速率线性下降，时长非正时不下降
func decay(level, rate float64, elapsed time.Duration) float64 {
	if elapsed <= 0 {
		return level
	}
	return roundLevel(max(0, level-rate*elapsed.Hours()))
}

// roundLevel 把配速水位四舍五入到百万分之一，避免额度比例的浮点误差让水位差一点点到不了整数界线
func roundLevel(level float64) float64 {
	return math.Round(level*1e6) / 1e6
}

// pacingState 返回账户某额度组在 now 的配速水位与配速中的预计恢复时刻：不在停派中、配速关闭或暂停中时恢复时刻为零值，调用方持有 p.mu
func (p *Pool) pacingState(id, group string, rule pacingRule, now time.Time) (float64, time.Time) {
	level, stopped := p.level(id, group, rule, now)
	if !stopped || !rule.enabled || now.Before(p.pauses[id]) {
		return level, time.Time{}
	}
	return level, now.Add(time.Duration((level - rule.resume) / rule.rate * float64(time.Hour)))
}

// pacedUntil 返回账户某额度组配速中的预计恢复时刻，不在配速中时为零值，调用方持有 p.mu
func (p *Pool) pacedUntil(id, group string, rule pacingRule, now time.Time) time.Time {
	_, until := p.pacingState(id, group, rule, now)
	return until
}

// paced 返回账户当前配速中的额度组集合，调用方持有 p.mu
func (p *Pool) paced(id string, now time.Time) map[string]bool {
	rule, paced := p.rule(p.overrides[id]), map[string]bool{}
	for bucket := range p.weekly[id] {
		group := antigravity.BucketGroup(bucket)
		if now.Before(p.pacedUntil(id, group, rule, now)) {
			paced[group] = true
		}
	}
	return paced
}

// Replenish 按刚读到的额度摘要解除冷却：一个额度组的桶全部满额时解除该账户在该组与组内模型上的冷却（Hold 记下的除外），模型目录 quotaInfo 显示耗尽的模型仍按耗尽判定；返回是否解除了冷却
func (p *Pool) Replenish(id string, summary antigravity.QuotaSummary) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.entry(id)
	if e == nil {
		return false
	}
	cleared := false
	full := map[string]bool{}
	for _, group := range summary.Groups {
		for _, bucket := range group.Buckets {
			scope := antigravity.BucketGroup(bucket.BucketID)
			if previous, seen := full[scope]; !seen || previous {
				full[scope] = bucket.RemainingFraction >= 1
			}
		}
	}
	for group, replenished := range full {
		if !replenished {
			continue
		}
		for scope := range p.cooldowns[id] {
			if p.held[id][scope] {
				continue
			}
			if model, ok := e.model(scope); scope == group || ok && e.group(model) == group {
				delete(p.cooldowns[id], scope)
				cleared = true
			}
		}
	}
	p.notify()
	return cleared
}

// Reset 解除账户的全部冷却，返回清除前是否有冷却
func (p *Pool) Reset(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	cleared := len(p.cooldowns[id]) > 0
	clear(p.cooldowns[id])
	delete(p.held, id)
	p.notify()
	return cleared
}

// Limit 把账户的一个额度组或一个模型冷却到 until，按墙上时钟比较，系统睡眠期间冷却照常计时
func (p *Pool) Limit(id, scope string, until time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	until = until.Round(0)
	if cooldown := p.cooldown(id); until.After(cooldown[scope]) {
		cooldown[scope] = until
		delete(p.held[id], scope)
	}
	p.notify()
}

// Hold 与 Limit 相同地冷却账户的一个范围，并让这项冷却不随 Replenish 读到的满额额度解除，用于缺少产品许可这类与额度无关的冷却
func (p *Pool) Hold(id, scope string, until time.Time) {
	p.Limit(id, scope, until)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.held[id] == nil {
		p.held[id] = make(map[string]bool)
	}
	p.held[id][scope] = true
}

// Clear 清除账户在一个额度组或模型上的冷却，返回清除前是否有该项冷却
func (p *Pool) Clear(id, scope string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.cooldowns[id][scope]; !ok {
		return false
	}
	delete(p.cooldowns[id], scope)
	delete(p.held[id], scope)
	p.notify()
	return true
}

// Cooldowns 返回各账户尚未到期的冷却
func (p *Pool) Cooldowns() map[string]map[string]time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	result := make(map[string]map[string]time.Time)
	for id, cooldown := range p.cooldowns {
		for scope, until := range cooldown {
			if now.Before(until) {
				if result[id] == nil {
					result[id] = make(map[string]time.Time)
				}
				result[id][scope] = until
			}
		}
	}
	return result
}

// RestoreCooldowns 恢复先前保存的冷却，已到期的忽略
func (p *Pool) RestoreCooldowns(saved map[string]map[string]time.Time) {
	for id, cooldown := range saved {
		for scope, until := range cooldown {
			p.Limit(id, scope, until)
		}
	}
}

// cooldown 返回账户的冷却表，没有时创建，调用方持有 p.mu
func (p *Pool) cooldown(id string) map[string]time.Time {
	if p.cooldowns[id] == nil {
		p.cooldowns[id] = make(map[string]time.Time)
	}
	return p.cooldowns[id]
}

// Peers 返回与账户 id 共用该组额度池的其他就绪账户，判定规则见 docs/development.md「共享额度池」
func (p *Pool) Peers(id, group string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	self := p.entry(id)
	if self == nil {
		return nil
	}
	own := weekly(self.buckets(group))
	if len(own) == 0 {
		return nil
	}
	var peers []string
	for _, e := range p.entries {
		if e != self && pooled(own, weekly(e.buckets(group))) {
			peers = append(peers, e.id)
		}
	}
	return peers
}

// poolSkew 为同一额度桶在不同账户上读到的重置时刻的最大差
const poolSkew = 2 * time.Second

// weekly 返回已开始计时的每周额度桶；尚未开始计时的桶剩余比例为 1，重置时刻随读取时间顺延
func weekly(buckets []antigravity.QuotaBucket) map[string]antigravity.QuotaBucket {
	started := make(map[string]antigravity.QuotaBucket)
	for _, bucket := range buckets {
		if bucket.Window == "weekly" && bucket.RemainingFraction < 1 {
			started[bucket.BucketID] = bucket
		}
	}
	return started
}

// pooled 判断 other 是否有 own 中的每个桶，且重置时刻相差不超过 poolSkew、剩余比例相同
func pooled(own, other map[string]antigravity.QuotaBucket) bool {
	for id, bucket := range own {
		peer, ok := other[id]
		if !ok || peer.RemainingFraction != bucket.RemainingFraction {
			return false
		}
		reset, err := time.Parse(time.RFC3339, bucket.ResetTime)
		peerReset, peerErr := time.Parse(time.RFC3339, peer.ResetTime)
		if err != nil || peerErr != nil || reset.Sub(peerReset).Abs() > poolSkew {
			return false
		}
	}
	return true
}

// Models 按账户顺序合并各账户目录并按 ID 去重
func (p *Pool) Models() []antigravity.CatalogModel {
	return p.ModelsFor(nil)
}

// ModelsFor 在合并目录之前对每个账户应用权限，避免另一账户的同名模型造成越权可见。
func (p *Pool) ModelsFor(allow func(string, antigravity.CatalogModel) bool) []antigravity.CatalogModel {
	p.mu.Lock()
	defer p.mu.Unlock()
	var models []antigravity.CatalogModel
	seen := make(map[string]bool)
	for _, e := range p.entries {
		for _, model := range e.models {
			if !seen[model.ID] && (allow == nil || allow(e.id, model)) {
				seen[model.ID] = true
				models = append(models, model)
			}
		}
	}
	return models
}

// Model 返回首个包含该模型的账户目录条目
func (p *Pool) Model(id string) (antigravity.CatalogModel, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.entries {
		if model, ok := e.model(id); ok {
			return model, true
		}
	}
	return antigravity.CatalogModel{}, false
}

// Len 返回就绪账户数
func (p *Pool) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

// Status 返回账户的调度状态，账户不在池中时 ok 为 false
func (p *Pool) Status(id string) (Status, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.entry(id)
	if e == nil {
		return Status{}, false
	}
	now := p.now()
	status := Status{Active: e.active, Cooldown: make(map[string]time.Time), Exhausted: make(map[string]time.Time)}
	for scope, until := range e.cooldown {
		if now.Before(until) {
			status.Cooldown[scope] = until
		}
	}
	for _, model := range e.models {
		if reset := e.exhausted(model, p.reserve); now.Before(reset) && reset.After(status.Cooldown[e.group(model)]) {
			status.Cooldown[e.group(model)] = reset
			status.Exhausted[e.group(model)] = reset
		}
	}
	return status, true
}

// Acquire 为模型选择账户并占用一个并发槽位，候选并发已满时等待槽位或 ctx 取消，选择顺序见 docs/development.md「选择账户」
// session 非空时优先沿用粘连账户；skip 不为 nil 时跳过其返回 true 的账户；lowerTier 为真时同优先级内优先低套餐账户；unpaced 为真时不按额度配速排除账户
func (p *Pool) Acquire(ctx context.Context, model, session string, skip func(string) bool, lowerTier, unpaced bool) (*Lease, error) {
	for {
		p.mu.Lock()
		lease, err := p.pick(model, session, skip, lowerTier, unpaced)
		if lease != nil || err != nil {
			p.mu.Unlock()
			return lease, err
		}
		changed := p.changed
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

// Until 返回该模型最早有账户不在冷却的时刻，已有账户可用时为零值
func (p *Pool) Until(id string) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	var earliest time.Time
	for _, e := range p.entries {
		model, ok := e.model(id)
		if !ok {
			continue
		}
		until := p.until(e, model, now, false)
		if !now.Before(until) {
			return time.Time{}
		}
		if earliest.IsZero() || until.Before(earliest) {
			earliest = until
		}
	}
	return earliest
}

// pick 选出账户并占用槽位，有候选但并发全满时返回两个 nil；unpaced 为真时不按额度配速排除账户
func (p *Pool) pick(id, session string, skip func(string) bool, lowerTier, unpaced bool) (*Lease, error) {
	now := p.now()
	p.sweep(now)
	var candidates []*entry
	var earliest time.Time
	paced, cooling := false, false
	for _, e := range p.entries {
		model, ok := e.model(id)
		if !ok || skip != nil && skip(e.id) {
			continue
		}
		until, limit := p.coolingUntil(e, model), time.Time{}
		if !unpaced {
			limit = p.pacedUntil(e.id, e.group(model), p.rule(p.overrides[e.id]), now)
		}
		cooling = cooling || now.Before(until)
		if limit.After(until) {
			until, paced = limit, true
		}
		if now.Before(until) {
			if earliest.IsZero() || until.Before(earliest) {
				earliest = until
			}
			continue
		}
		candidates = append(candidates, e)
	}
	if len(candidates) == 0 {
		return nil, &CooldownError{Model: id, Until: earliest, Paced: paced, Cooling: cooling}
	}
	chosen := p.sticky(session, candidates, now)
	if chosen == nil {
		chosen = p.best(candidates, lowerTier)
	}
	if chosen == nil {
		return nil, nil
	}
	chosen.active++
	p.picks++
	chosen.used = p.picks
	if bound, ok := p.sessions[session]; ok && bound.id == chosen.id {
		bound.expires = now.Add(sessionTTL)
		p.sessions[session] = bound
	}
	model, _ := chosen.model(id)
	return &Lease{ID: chosen.id, Model: model, Credits: chosen.credits, pool: p, entry: chosen}, nil
}

// Bind 把会话粘连到在 started 开始的一次尝试中成功生成的账户，会话已粘连到更晚开始的成功尝试时不改动
func (p *Pool) Bind(session, id string, started time.Time) {
	if session == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if bound, ok := p.sessions[session]; ok && bound.since.After(started) {
		return
	}
	p.sessions[session] = binding{id: id, since: started, expires: p.now().Add(sessionTTL)}
}

// Bound 返回尚未过期的原账户。续接必须使用它，不能像普通会话粘连一样回退到其他账户。
func (p *Pool) Bound(session string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if b, ok := p.sessions[session]; ok && p.now().Before(b.expires) {
		return b.id
	}
	return ""
}

// sticky 返回会话粘连且仍有空闲槽位的候选账户
func (p *Pool) sticky(session string, candidates []*entry, now time.Time) *entry {
	bound, ok := p.sessions[session]
	if !ok || !now.Before(bound.expires) {
		return nil
	}
	for _, e := range candidates {
		if e.id == bound.id && e.active < p.concurrency {
			return e
		}
	}
	return nil
}

// best 在有空闲槽位的候选中选账户：先取优先级最高的一组，lowerTier 时再取其中套餐最低的一组；fillFirst 时取账户顺序中的第一个，否则取进行中请求最少者，并列时取最久未被选中者
func (p *Pool) best(candidates []*entry, lowerTier bool) *entry {
	var free []*entry
	for _, e := range candidates {
		if e.active < p.concurrency {
			free = append(free, e)
		}
	}
	if len(free) == 0 {
		return nil
	}
	top := slices.MaxFunc(free, func(a, b *entry) int { return a.priority - b.priority }).priority
	free = slices.DeleteFunc(free, func(e *entry) bool { return e.priority != top })
	if lowerTier {
		low := slices.MinFunc(free, func(a, b *entry) int { return a.tier - b.tier }).tier
		free = slices.DeleteFunc(free, func(e *entry) bool { return e.tier != low })
	}
	if p.fillFirst {
		return free[0]
	}
	return slices.MinFunc(free, func(a, b *entry) int {
		if a.active != b.active {
			return a.active - b.active
		}
		return cmp.Compare(a.used, b.used)
	})
}

// sweep 每分钟清理一次过期的会话粘连
func (p *Pool) sweep(now time.Time) {
	if now.Sub(p.sweptAt) < time.Minute {
		return
	}
	for session, bound := range p.sessions {
		if !now.Before(bound.expires) {
			delete(p.sessions, session)
		}
	}
	p.sweptAt = now
}

// entry 返回指定账户
func (p *Pool) entry(id string) *entry {
	for _, e := range p.entries {
		if e.id == id {
			return e
		}
	}
	return nil
}

// notify 唤醒等待槽位的请求
func (p *Pool) notify() {
	close(p.changed)
	p.changed = make(chan struct{})
}

// model 返回账户目录中的模型，目录未列出默认图像模型时视为每个账户都有它（官方 2.39.0 的生图回退）
func (e *entry) model(id string) (antigravity.CatalogModel, bool) {
	for _, model := range e.models {
		if model.ID == id {
			return model, true
		}
	}
	if id == antigravity.DefaultImageModel {
		return antigravity.CatalogModel{ID: id, ModelProvider: antigravity.ProviderGoogle, Kind: antigravity.KindImage}, true
	}
	return antigravity.CatalogModel{}, false
}

// until 返回账户对一个模型的不可用截止时间，取冷却与额度耗尽的截止时间与配速恢复时刻中最晚者；unpaced 为真时不算配速
func (p *Pool) until(e *entry, model antigravity.CatalogModel, now time.Time, unpaced bool) time.Time {
	until := p.coolingUntil(e, model)
	if !unpaced {
		if limit := p.pacedUntil(e.id, e.group(model), p.rule(p.overrides[e.id]), now); limit.After(until) {
			until = limit
		}
	}
	return until
}

// coolingUntil 返回账户对一个模型因冷却与额度耗尽的不可用截止时间，取额度组冷却、模型冷却与额度耗尽的重置时间中最晚者
func (p *Pool) coolingUntil(e *entry, model antigravity.CatalogModel) time.Time {
	until := e.exhausted(model, p.reserve)
	for _, cooldown := range []time.Time{e.cooldown[e.group(model)], e.cooldown[model.ID]} {
		if cooldown.After(until) {
			until = cooldown
		}
	}
	return until
}

// exhausted 返回该组剩余比例不高于 reserve 的摘要桶与模型 quotaInfo 的重置时间中最晚者；开启 AI 积分且 reserve 为 0 的账户额度用尽后以积分生成，不按额度判定耗尽
func (e *entry) exhausted(model antigravity.CatalogModel, reserve float64) time.Time {
	var until time.Time
	if e.credits && reserve == 0 {
		return until
	}
	resets := []antigravity.QuotaInfo{model.QuotaInfo}
	for _, bucket := range e.buckets(e.group(model)) {
		resets = append(resets, antigravity.QuotaInfo{RemainingFraction: bucket.RemainingFraction, ResetTime: bucket.ResetTime})
	}
	for _, info := range resets {
		if reset, err := time.Parse(time.RFC3339, info.ResetTime); err == nil && info.RemainingFraction <= reserve && reset.After(until) {
			until = reset
		}
	}
	return until
}

// Group 返回模型在账户上的额度组，见 entry.group；账户不在池中时为目录给出的组
func (p *Pool) Group(id string, model antigravity.CatalogModel) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.entry(id); e != nil {
		return e.group(model)
	}
	return model.QuotaGroup()
}

// group 返回模型在该账户上的额度组：Argon 模型在账户额度摘要中没有 gemini-argon-wtu 桶而有 gemini 桶时（Ultra 与 Ultra-lite 套餐）与 Gemini 模型共用 gemini 组，其余同目录
func (e *entry) group(model antigravity.CatalogModel) string {
	group := model.QuotaGroup()
	if group == antigravity.QuotaGroupArgon && len(e.buckets(group)) == 0 && len(e.buckets(antigravity.QuotaGroupGemini)) > 0 {
		return antigravity.QuotaGroupGemini
	}
	return group
}

// buckets 返回额度摘要中属于该组的桶，组名取 bucketId 的前缀
func (e *entry) buckets(group string) []antigravity.QuotaBucket {
	var buckets []antigravity.QuotaBucket
	for _, quotaGroup := range e.quota.Groups {
		for _, bucket := range quotaGroup.Buckets {
			if antigravity.BucketGroup(bucket.BucketID) == group {
				buckets = append(buckets, bucket)
			}
		}
	}
	return buckets
}
