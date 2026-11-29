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
import type { StageId } from '@/features/intercept/types'
import { errorMessage } from '@/lib/api'
import { useMessages } from '@/lib/i18n'

export function TestInterceptDialog({
  open,
  onOpenChange,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const runTest = useTestIntercept()

  const [model, setModel] = useState('claude-sonnet-5-5')
  const [system, setSystem] = useState('')
  const [user, setUser] = useState('')
  const [maxTokens, setMaxTokens] = useState('')
  const [thinkingBudget, setThinkingBudget] = useState('')
  const [effort, setEffort] = useState('none')
  const [hasTools, setHasTools] = useState(false)
  const [deviceId, setDeviceId] = useState('')

  const gateNames: Record<StageId, string> = {
    device: m.gateDevice,
    distill: m.gateDistill,
    'hard-regex': m.gateHardRegex,
    refusal: m.gateRefusal,
  }

  const handleRun = () => {
    const parsedMax = maxTokens.trim() ? Number(maxTokens) : null
    const parsedBudget = thinkingBudget.trim() ? Number(thinkingBudget) : null
    runTest.mutate({
      model: model.trim(),
      system,
      user,
      max_output_tokens: parsedMax && Number.isFinite(parsedMax) ? Math.floor(parsedMax) : null,
      thinking_budget:
        parsedBudget && Number.isFinite(parsedBudget) ? Math.floor(parsedBudget) : null,
      reasoning_effort: effort === 'none' ? '' : effort,
      has_tools: hasTools,
      ...(deviceId.trim() ? { device_id: deviceId.trim() } : {}),
    })
  }

  const result = runTest.data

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

          {runTest.isError && <Callout tone="error">{errorMessage(runTest.error)}</Callout>}

          {result && (
            <div className="flex flex-col gap-3 rounded-md border border-border bg-muted p-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <Badge tone={result.blocked ? 'error' : 'success'}>
                    {result.blocked ? m.testResultBlocked : m.testResultPassed}
                  </Badge>
                  {result.blocked && result.gate && (
                    <span className="text-sm font-medium text-foreground">
                      {gateNames[result.gate]} · HTTP {result.http_status}
                    </span>
                  )}
                </div>
                {result.blocked && result.action && (
                  <Badge tone={result.action === 'ban' ? 'error' : 'warning'}>
                    {result.action === 'ban' ? m.actionBan : m.actionStrike}
                  </Badge>
                )}
              </div>

              {result.blocked && result.message && (
                <p className="text-sm text-foreground">{result.message}</p>
              )}
              {result.blocked && result.rule && (
                <p className="font-mono text-xs break-all text-foreground-muted">
                  {m.testMatchedRule}: {result.rule}
                </p>
              )}

              <ul className="divide-y divide-border rounded-md border border-border bg-surface">
                {result.steps.map((step, idx) => (
                  <li
                    key={step.gate}
                    className="flex items-center justify-between gap-3 px-3 py-2 text-xs"
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <span className="font-mono text-foreground-subtle">{idx + 1}</span>
                      <span className="font-medium text-foreground">{gateNames[step.gate]}</span>
                      {step.detail && (
                        <span className="truncate font-mono text-foreground-muted">
                          {step.detail}
                        </span>
                      )}
                    </div>
                    <Badge
                      tone={
                        step.status === 'blocked'
                          ? 'error'
                          : step.status === 'passed'
                            ? 'success'
                            : 'neutral'
                      }
                    >
                      {step.status === 'blocked'
                        ? m.testStepBlocked
                        : step.status === 'passed'
                          ? m.testStepPassed
                          : m.testStepSkipped}
                    </Badge>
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
