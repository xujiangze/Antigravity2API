import { FlaskConical, Play } from 'lucide-react'
import { useState } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/callout'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { Input, Textarea } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { useTestIntercept } from '@/features/intercept/queries'
import { type StageId, type TestTiming } from '@/features/intercept/types'
import { errorMessage } from '@/lib/api'
import { formatLatency } from '@/lib/format'
import { fill, useI18n, useMessages } from '@/lib/i18n'

export function TestInterceptDialog({
  open,
  onOpenChange,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const { locale } = useI18n()
  const runTest = useTestIntercept()

  const [model, setModel] = useState('claude-sonnet-5-5')
  const [system, setSystem] = useState('')
  const [user, setUser] = useState('')
  const [assistantPrefill, setAssistantPrefill] = useState('')
  const [maxTokens, setMaxTokens] = useState('')
  const [thinkingBudget, setThinkingBudget] = useState('')
  const [effort, setEffort] = useState('none')
  const [hasTools, setHasTools] = useState(false)
  const [deviceId, setDeviceId] = useState('')
  const [userAgent, setUserAgent] = useState('')

  const gateNames: Record<StageId, string> = {
    device: m.gateDevice,
    distill: m.gateDistill,
    nsfw: m.gateNsfw,
    'hard-regex': m.gateHardRegex,
    refusal: m.gateRefusal,
    'client-prompt': m.gateClientPrompt,
  }

  const handleRun = () => {
    const parsedMax = maxTokens.trim() ? Number(maxTokens) : null
    const parsedBudget = thinkingBudget.trim() ? Number(thinkingBudget) : null
    runTest.mutate({
      model: model.trim(),
      system,
      user,
      ...(assistantPrefill.trim() ? { assistant_prefill: assistantPrefill } : {}),
      max_output_tokens: parsedMax && Number.isFinite(parsedMax) ? Math.floor(parsedMax) : null,
      thinking_budget:
        parsedBudget && Number.isFinite(parsedBudget) ? Math.floor(parsedBudget) : null,
      reasoning_effort: effort === 'none' ? '' : effort,
      has_tools: hasTools,
      ...(deviceId.trim() ? { device_id: deviceId.trim() } : {}),
      ...(userAgent.trim() ? { user_agent: userAgent.trim() } : {}),
    })
  }

  const result = runTest.data
  // timingKeys 把关卡对应到试跑结果里的耗时字段，设备封禁只查内存表不计时
  const timingKeys: Partial<Record<StageId, keyof TestTiming>> = {
    distill: 'distill',
    nsfw: 'nsfw',
    'hard-regex': 'hard',
    refusal: 'refusal',
    'client-prompt': 'client',
  }
  // elapsedOf 返回某一关这次试跑的耗时，没有执行或耗时不足 1 微秒时不显示
  const elapsedOf = (gate: StageId) => {
    const key = timingKeys[gate]
    if (!key || !result) return undefined
    const us = result.timing[key]
    return us > 0 ? formatLatency(us / 1000, locale) : undefined
  }
  const checkTotal = result
    ? result.timing.prepare +
      result.timing.distill +
      result.timing.nsfw +
      result.timing.hard +
      result.timing.refusal +
      result.timing.client
    : 0

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        width="detail"
        title={
          <span className="inline-flex items-center gap-2">
            <FlaskConical size={18} aria-hidden />
            {m.testTitle}
          </span>
        }
        description={m.testDescription}
        closeLabel={app.closeDialog}
        footer={
          <>
            <Button
              size="sm"
              onClick={() => {
                onOpenChange(false)
              }}
            >
              {m.cancel}
            </Button>
            <Button variant="primary" size="sm" loading={runTest.isPending} onClick={handleRun}>
              <Play size={14} aria-hidden />
              {m.testRun}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="flex flex-col gap-1">
              <label htmlFor="test-model" className="text-xs font-medium text-foreground-muted">
                {m.testModel}
              </label>
              <Input
                id="test-model"
                className="font-mono text-xs"
                value={model}
                onChange={(e) => {
                  setModel(e.target.value)
                }}
              />
            </div>
            <div className="flex flex-col gap-1">
              <label htmlFor="test-device" className="text-xs font-medium text-foreground-muted">
                {m.testDeviceId}
              </label>
              <Input
                id="test-device"
                className="font-mono text-xs"
                value={deviceId}
                placeholder={m.banDeviceIdPlaceholder}
                onChange={(e) => {
                  setDeviceId(e.target.value)
                }}
              />
            </div>
          </div>

          <div className="flex flex-col gap-1">
            <label htmlFor="test-user-agent" className="text-xs font-medium text-foreground-muted">
              {m.testUserAgent}
            </label>
            <Input
              id="test-user-agent"
              className="font-mono text-xs"
              value={userAgent}
              placeholder={m.testUserAgentPlaceholder}
              onChange={(e) => {
                setUserAgent(e.target.value)
              }}
            />
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
            <div className="flex flex-col gap-1">
              <label
                htmlFor="test-max-tokens"
                className="text-xs font-medium text-foreground-muted"
              >
                max_tokens
              </label>
              <Input
                id="test-max-tokens"
                type="number"
                className="font-mono text-xs"
                placeholder="8192"
                value={maxTokens}
                onChange={(e) => {
                  setMaxTokens(e.target.value)
                }}
              />
            </div>
            <div className="flex flex-col gap-1">
              <label htmlFor="test-thinking" className="text-xs font-medium text-foreground-muted">
                thinking_budget
              </label>
              <Input
                id="test-thinking"
                type="number"
                className="font-mono text-xs"
                placeholder="8192"
                value={thinkingBudget}
                onChange={(e) => {
                  setThinkingBudget(e.target.value)
                }}
              />
            </div>
            <div className="flex flex-col gap-1">
              <span className="text-xs font-medium text-foreground-muted">reasoning_effort</span>
              <Select
                label="reasoning_effort"
                value={effort}
                onValueChange={setEffort}
                options={[
                  { value: 'none', label: '—' },
                  { value: 'low', label: 'low' },
                  { value: 'medium', label: 'medium' },
                  { value: 'high', label: 'high' },
                  { value: 'xhigh', label: 'xhigh' },
                  { value: 'max', label: 'max' },
                ]}
              />
            </div>
            <div className="flex flex-col justify-end gap-1 pb-1">
              <label
                htmlFor="test-has-tools"
                className="flex cursor-pointer items-center gap-2 text-xs text-foreground-muted"
              >
                <Switch id="test-has-tools" checked={hasTools} onCheckedChange={setHasTools} />
                <span>{m.testHasTools}</span>
              </label>
            </div>
          </div>

          <div className="flex flex-col gap-1">
            <label htmlFor="test-system" className="text-xs font-medium text-foreground-muted">
              {m.testSystem}
            </label>
            <Textarea
              id="test-system"
              rows={3}
              className="font-mono text-xs"
              value={system}
              placeholder={m.testSystemPlaceholder}
              onChange={(e) => {
                setSystem(e.target.value)
              }}
            />
          </div>

          <div className="flex flex-col gap-1">
            <label htmlFor="test-user" className="text-xs font-medium text-foreground-muted">
              {m.testUser}
            </label>
            <Textarea
              id="test-user"
              rows={4}
              className="font-mono text-xs"
              value={user}
              placeholder={m.testUserPlaceholder}
              onChange={(e) => {
                setUser(e.target.value)
              }}
            />
          </div>

          <div className="flex flex-col gap-1">
            <label htmlFor="test-prefill" className="text-xs font-medium text-foreground-muted">
              {m.testAssistantPrefill}
            </label>
            <Textarea
              id="test-prefill"
              rows={2}
              className="font-mono text-xs"
              value={assistantPrefill}
              placeholder={m.testAssistantPrefillPlaceholder}
              onChange={(e) => {
                setAssistantPrefill(e.target.value)
              }}
            />
          </div>

          {runTest.isError && <Callout tone="error">{errorMessage(runTest.error)}</Callout>}

          {result && (
            <div className="flex flex-col gap-3 rounded-md border border-border bg-muted p-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <Badge tone={result.blocked ? 'error' : result.shadow ? 'warning' : 'success'}>
                    {result.blocked
                      ? m.testResultBlocked
                      : result.shadow
                        ? m.testResultShadow
                        : m.testResultPassed}
                  </Badge>
                  {(result.blocked || result.shadow) && result.gate && (
                    <span className="text-sm font-medium text-foreground">
                      {gateNames[result.gate]}
                      {result.blocked && result.http_status
                        ? ' · HTTP ' + String(result.http_status)
                        : ''}
                    </span>
                  )}
                </div>
                {(result.blocked || result.shadow) && result.action && (
                  <Badge tone={result.action === 'ban' ? 'error' : 'warning'}>
                    {result.action === 'ban' ? m.actionBan : m.actionStrike}
                  </Badge>
                )}
              </div>

              {(result.blocked || result.shadow) && result.message && (
                <p className="text-sm text-foreground">{result.message}</p>
              )}
              {(result.blocked || result.shadow) && result.rule && (
                <p className="font-mono text-xs break-all text-foreground-muted">
                  {m.testMatchedRule}: {result.rule}
                </p>
              )}

              <p className="text-xs text-foreground-muted tabular-nums">
                {fill(m.testTiming, {
                  prepare: formatLatency(result.timing.prepare / 1000, locale),
                  total: formatLatency(checkTotal / 1000, locale),
                })}
              </p>

              <ul className="divide-y divide-border rounded-md border border-border bg-surface">
                {result.steps.map((step, idx) => (
                  <li key={step.gate} className="flex flex-col gap-1 px-3 py-2 text-xs">
                    <div className="flex items-center justify-between gap-3">
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="font-mono text-foreground-subtle">{idx + 1}</span>
                        <span className="font-medium text-foreground">{gateNames[step.gate]}</span>
                        {step.detail && (
                          <span className="truncate font-mono text-foreground-muted">
                            {step.detail}
                          </span>
                        )}
                      </div>
                      <span className="flex shrink-0 items-center gap-2">
                        {elapsedOf(step.gate) && (
                          <span className="font-mono text-foreground-muted tabular-nums">
                            {elapsedOf(step.gate)}
                          </span>
                        )}
                        <Badge
                          tone={
                            step.status === 'blocked'
                              ? 'error'
                              : step.status === 'shadow'
                                ? 'warning'
                                : step.status === 'passed'
                                  ? 'success'
                                  : 'neutral'
                          }
                        >
                          {step.status === 'blocked'
                            ? m.testStepBlocked
                            : step.status === 'shadow'
                              ? m.testStepShadow
                              : step.status === 'passed'
                                ? m.testStepPassed
                                : m.testStepSkipped}
                        </Badge>
                      </span>
                    </div>
                    {step.gate === 'nsfw' &&
                      ((step.matched_terms?.length ?? 0) > 0 ||
                        (step.exempted_terms?.length ?? 0) > 0) && (
                        <div className="flex flex-wrap gap-2 pl-4 font-mono text-[11px] text-foreground-muted">
                          {step.medium_threshold !== undefined && (
                            <span>
                              {m.testScoreSummary}: {step.score ?? 0} / {step.medium_threshold} (
                              {step.high_threshold})
                            </span>
                          )}
                          {step.matched_terms && step.matched_terms.length > 0 && (
                            <span className="text-error-text">
                              {m.testMatchedTerms}:{' '}
                              {step.matched_terms
                                .map((t) => t.term + '+' + String(t.effective_weight))
                                .join(', ')}
                            </span>
                          )}
                          {step.exempted_terms && step.exempted_terms.length > 0 && (
                            <span className="text-success-text">
                              {m.testExemptedTerms}:{' '}
                              {step.exempted_terms
                                .map((t) => t.term + '(' + t.reason + ')')
                                .join(', ')}
                            </span>
                          )}
                        </div>
                      )}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}
