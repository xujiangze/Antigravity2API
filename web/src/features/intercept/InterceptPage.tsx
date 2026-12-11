import { useQueryClient } from '@tanstack/react-query'
import { ArrowUpRight, FlaskConical, RefreshCw } from 'lucide-react'
import { useCallback, useState } from 'react'

import { Badge, Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/callout'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { PageHeader } from '@/components/ui/page'
import { Segmented } from '@/components/ui/segmented'
import { Switch } from '@/components/ui/switch'
import { toast } from '@/components/ui/toast'
import { CheckLatencyCard } from '@/features/intercept/CheckLatencyCard'
import { ClientPromptGateSettings } from '@/features/intercept/ClientPromptGateSettings'
import { DeviceGateSettings } from '@/features/intercept/DeviceGateSettings'
import { DistillSettings } from '@/features/intercept/DistillSettings'
import { GateRail, type GateState } from '@/features/intercept/GateRail'
import { HardRegexSettings } from '@/features/intercept/HardRegexSettings'
import { HitTable } from '@/features/intercept/HitTable'
import { InterceptFeed } from '@/features/intercept/InterceptFeed'
import { NsfwSettings } from '@/features/intercept/NsfwSettings'
import {
  interceptKey,
  useInterceptFeed,
  useInterceptOverview,
  useInterceptStats,
} from '@/features/intercept/queries'
import { RefusalGateSettings } from '@/features/intercept/RefusalGateSettings'
import { TestInterceptDialog } from '@/features/intercept/TestInterceptDialog'
import {
  formatShare,
  type InterceptOverview,
  type InterceptPassRow,
  type InterceptRange,
  type StageId,
  STAGES,
  type ViewKey,
} from '@/features/intercept/types'
import { RequestDetailDialog } from '@/features/requests/RequestDetailDialog'
import { useSaveSettings, useSettings } from '@/features/settings/queries'
import { errorMessage } from '@/lib/api'
import { formatNumber } from '@/lib/format'
import { fill, useI18n, useMessages } from '@/lib/i18n'

function PassReasonsList({ rows, total }: { rows: InterceptPassRow[]; total: number }) {
  const m = useMessages('intercept')
  const { locale } = useI18n()

  const meta: Record<string, { label: string; hint: string; warning?: boolean }> = {
    clean: { label: m.passCleanLabel, hint: m.passCleanHint },
    shadow: { label: m.passShadowLabel, hint: m.passShadowHint, warning: true },
    unchecked: { label: m.passUncheckedLabel, hint: m.passUncheckedHint },
    upstream_refusal: {
      label: m.passUpstreamRefusalLabel,
      hint: m.passUpstreamRefusalHint,
      warning: true,
    },
    unknown: { label: m.passUnknownLabel, hint: m.passUnknownHint },
  }

  if (rows.length === 0) {
    return <p className="px-4 py-8 text-sm text-foreground-muted">{m.emptyPass}</p>
  }

  return (
    <ul className="divide-y divide-border">
      {rows.map((row) => {
        const info = meta[row.by] ?? { label: row.by, hint: '' }
        const risky = info.warning === true && row.count > 0
        return (
          <li key={row.by} className="flex items-center gap-3 px-4 py-3">
            <div className="min-w-0 flex-1">
              <p
                className={
                  risky ? 'text-sm font-medium text-warning-text' : 'text-sm text-foreground'
                }
              >
                {info.label}
              </p>
              {info.hint && <p className="text-xs text-foreground-muted">{info.hint}</p>}
            </div>
            <span className="text-sm font-medium text-foreground tabular-nums">
              {formatNumber(row.count, locale)}
            </span>
            <span className="w-12 text-right text-xs text-foreground-muted tabular-nums">
              {formatShare(row.count, total)}
            </span>
          </li>
        )
      })}
    </ul>
  )
}

function SettingTogglePill({
  id,
  label,
  checked,
  locked,
  envLockedLabel,
  pending,
  className,
  onCheckedChange,
}: {
  id: string
  label: string
  checked: boolean
  locked: boolean
  envLockedLabel: string
  pending: boolean
  className?: string
  onCheckedChange: (checked: boolean) => void
}) {
  return (
    <label
      htmlFor={id}
      className={
        className
          ? `flex cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-3 py-1 text-sm ${className}`
          : 'flex cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-3 py-1 text-sm'
      }
    >
      <span className="text-foreground">{label}</span>
      <Switch
        id={id}
        checked={checked}
        disabled={locked || pending}
        onCheckedChange={onCheckedChange}
      />
      {locked && <Tag warning>{envLockedLabel}</Tag>}
    </label>
  )
}

export function InterceptPage() {
  const m = useMessages('intercept')
  const client = useQueryClient()
  const [range, setRange] = useState<InterceptRange>('today')
  const [view, setView] = useState<ViewKey>('all')
  const [dirty, setDirty] = useState(false)
  const [focusRule, setFocusRule] = useState<string | null>(null)
  const [detailId, setDetailId] = useState<string | null>(null)
  const [testOpen, setTestOpen] = useState(false)

  const overview = useInterceptOverview()
  const stats = useInterceptStats(range)
  const feedGate = view === 'pass' ? 'upstream' : view
  const feed = useInterceptFeed(range, feedGate)
  const settings = useSettings()
  const saveSettings = useSaveSettings()

  const onDirtyChange = useCallback((next: boolean) => {
    setDirty(next)
  }, [])

  const go = (next: ViewKey) => {
    if (next === view) return
    if (dirty && !window.confirm(m.unsavedConfirm)) return
    setDirty(false)
    setFocusRule(null)
    setView(next)
  }

  const globalLocked = settings.data?.environment.includes('INTERCEPT_ENABLED') ?? false
  const globalEnabled = settings.data
    ? settings.data.values.INTERCEPT_ENABLED !== 'false'
    : (overview.data?.enabled ?? true)

  const deviceBanLocked =
    settings.data?.environment.includes('INTERCEPT_DEVICE_BAN_ENABLED') ?? false
  const deviceBanEnabled = settings.data
    ? settings.data.values.INTERCEPT_DEVICE_BAN_ENABLED !== 'false'
    : (overview.data?.device_ban_enabled ?? true)

  const toggleBoolSetting = (
    key: 'INTERCEPT_ENABLED' | 'INTERCEPT_DEVICE_BAN_ENABLED',
    overviewField: 'enabled' | 'device_ban_enabled',
    checked: boolean,
    enabledToast: string,
    disabledToast: string,
  ) => {
    saveSettings.mutate(
      { [key]: String(checked) },
      {
        onSuccess: () => {
          client.setQueryData<InterceptOverview>([...interceptKey, 'overview'], (prev) =>
            prev ? { ...prev, [overviewField]: checked } : prev,
          )
          toast({
            title: checked ? enabledToast : disabledToast,
            tone: 'success',
          })
          void client.invalidateQueries({ queryKey: interceptKey })
        },
        onError: (err) => {
          toast({ title: fill(m.saveFailed, { message: errorMessage(err) }), tone: 'error' })
        },
      },
    )
  }

  const ov = overview.data
  const states: Record<StageId, GateState> = {
    device: !ov && !settings.data ? 'loading' : globalEnabled && deviceBanEnabled ? 'on' : 'off',
    distill: !ov ? 'loading' : globalEnabled && ov.distill_enabled ? 'on' : 'off',
    nsfw: !ov
      ? 'loading'
      : !globalEnabled || !ov.nsfw_enabled
        ? 'off'
        : ov.nsfw_shadow
          ? 'shadow'
          : 'on',
    'hard-regex': !ov ? 'loading' : globalEnabled && ov.hard_regex_enabled ? 'on' : 'off',
    refusal: !ov ? 'loading' : globalEnabled && ov.refusal_enabled ? 'on' : 'off',
    'client-prompt': !ov
      ? 'loading'
      : ov.client_prompt_mode === 'enforce'
        ? 'on'
        : ov.client_prompt_mode === 'observe'
          ? 'shadow'
          : 'off',
  }

  const stageMeta: Record<StageId, { name: string; does: string }> = {
    device: { name: m.gateDevice, does: m.gateDeviceDesc },
    distill: { name: m.gateDistill, does: m.gateDistillDesc },
    nsfw: { name: m.gateNsfw, does: m.gateNsfwDesc },
    'hard-regex': { name: m.gateHardRegex, does: m.gateHardRegexDesc },
    refusal: { name: m.gateRefusal, does: m.gateRefusalDesc },
    'client-prompt': { name: m.gateClientPrompt, does: m.gateClientPromptDesc },
  }

  const stage: StageId | null = STAGES.includes(view as StageId) ? (view as StageId) : null
  const blocks = stats.data?.blocks ?? []
  const shadows = stats.data?.shadows ?? []
  const filteredBlocks =
    stage === 'nsfw'
      ? [
          ...blocks.filter((row) => row.by === 'nsfw'),
          ...shadows.filter((row) => row.by === 'nsfw'),
        ]
      : stage
        ? blocks.filter((row) => row.by === stage)
        : blocks
  const feedRows = feed.data?.rows ?? []

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title={m.title}
        description={m.description}
        actions={
          <div className="flex flex-wrap items-center gap-3">
            <SettingTogglePill
              id="intercept-global-toggle"
              label={m.globalSwitchLabel}
              checked={globalEnabled}
              locked={globalLocked}
              envLockedLabel={m.envLocked}
              pending={saveSettings.isPending}
              onCheckedChange={(checked) => {
                toggleBoolSetting(
                  'INTERCEPT_ENABLED',
                  'enabled',
                  checked,
                  m.globalEnabledToast,
                  m.globalDisabledToast,
                )
              }}
            />

            <Segmented<InterceptRange>
              label={m.rangeLabel}
              value={range}
              onValueChange={setRange}
              options={[
                { value: 'today', label: m.rangeToday },
                { value: '7d', label: m.range7d },
                { value: '30d', label: m.range30d },
              ]}
            />

            <Button
              size="sm"
              onClick={() => {
                setTestOpen(true)
              }}
            >
              <FlaskConical size={15} aria-hidden />
              {m.testButton}
            </Button>

            <Button
              size="sm"
              loading={overview.isFetching || stats.isFetching || feed.isFetching}
              onClick={() => {
                void client.invalidateQueries({ queryKey: interceptKey })
              }}
            >
              <RefreshCw size={15} aria-hidden />
              {m.refresh}
            </Button>
          </div>
        }
      />

      {!globalEnabled && <Callout tone="warning">{m.globalDisabledNotice}</Callout>}

      <GateRail stats={stats.data} states={states} view={view} onView={go} />

      <CheckLatencyCard range={range} stage={stage} />

      <div
        id="intercept-panel"
        role="tabpanel"
        aria-labelledby={`intercept-tab-${view}`}
        className="flex flex-col gap-6"
      >
        {stage && (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <h2 className="text-lg font-semibold text-foreground">{stageMeta[stage].name}</h2>
            <Badge
              tone={
                states[stage] === 'on'
                  ? 'success'
                  : states[stage] === 'shadow'
                    ? 'warning'
                    : 'neutral'
              }
            >
              {states[stage] === 'on'
                ? m.statusEnabled
                : states[stage] === 'shadow'
                  ? m.statusShadow
                  : m.statusDisabled}
            </Badge>
            {stage === 'device' && (
              <SettingTogglePill
                id="intercept-device-ban-toggle"
                label={m.deviceBanSwitchLabel}
                checked={deviceBanEnabled}
                locked={deviceBanLocked}
                envLockedLabel={m.envLocked}
                pending={saveSettings.isPending}
                className="ml-auto"
                onCheckedChange={(checked) => {
                  toggleBoolSetting(
                    'INTERCEPT_DEVICE_BAN_ENABLED',
                    'device_ban_enabled',
                    checked,
                    m.deviceBanEnabledToast,
                    m.deviceBanDisabledToast,
                  )
                }}
              />
            )}
            <p className="basis-full text-sm text-foreground-muted">{stageMeta[stage].does}</p>
          </div>
        )}

        {stage === 'device' && globalEnabled && !deviceBanEnabled && (
          <Callout tone="warning">{m.deviceBanDisabledNotice}</Callout>
        )}

        {view === 'pass' ? (
          <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
            <Card>
              <CardHeader title={m.passReasonsTitle} description={m.passReasonsHint} />
              <CardBody className="p-0">
                <PassReasonsList rows={stats.data?.passes ?? []} total={stats.data?.passed ?? 0} />
              </CardBody>
            </Card>

            <Card>
              <CardHeader title={m.upstreamLeakTitle} description={m.upstreamLeakHint} />
              <CardBody className="p-0">
                <div className="max-h-[480px] overflow-y-auto">
                  <InterceptFeed
                    rows={feedRows}
                    loading={feed.isLoading}
                    error={feed.error}
                    empty={m.emptyUpstreamLeak}
                    showKind={false}
                    onOpen={setDetailId}
                  />
                </div>
                {feedRows.length > 0 && (
                  <p className="border-t border-border px-4 py-2 text-xs text-foreground-muted">
                    {fill(feed.data?.more ? m.feedNoteMore : m.feedNoteTotal, {
                      count: feedRows.length,
                    })}
                  </p>
                )}
              </CardBody>
            </Card>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
            <Card>
              <CardHeader title={m.hitsTitle} description={m.hitsHint} />
              <CardBody className="p-0">
                <div className="max-h-[480px] overflow-y-auto">
                  <HitTable
                    rows={filteredBlocks}
                    showSource={!stage}
                    empty={stage ? m.emptyStageHits : m.emptyAllHits}
                    action={(row) => {
                      if (!stage) {
                        const target = STAGES.includes(row.by as StageId)
                          ? (row.by as StageId)
                          : null
                        if (!target) return null
                        return (
                          <Button
                            size="sm"
                            variant="ghost"
                            aria-label={fill(m.gotoGate, { gate: stageMeta[target].name })}
                            onClick={() => {
                              go(target)
                            }}
                          >
                            <ArrowUpRight size={15} aria-hidden />
                          </Button>
                        )
                      }
                      if (
                        (stage === 'hard-regex' || stage === 'distill' || stage === 'nsfw') &&
                        row.rule
                      ) {
                        return (
                          <Button
                            size="sm"
                            variant="ghost"
                            onClick={() => {
                              setFocusRule(row.rule)
                              document
                                .getElementById('intercept-stage-settings')
                                ?.scrollIntoView({ behavior: 'smooth' })
                            }}
                          >
                            {m.locateRule}
                          </Button>
                        )
                      }
                      return null
                    }}
                  />
                </div>
              </CardBody>
            </Card>

            <Card>
              <CardHeader
                title={stage ? m.stageFeedTitle : m.allFeedTitle}
                description={stage ? m.stageFeedHint : m.allFeedHint}
              />
              <CardBody className="p-0">
                <div className="max-h-[480px] overflow-y-auto">
                  <InterceptFeed
                    rows={feedRows}
                    loading={feed.isLoading}
                    error={feed.error}
                    empty={stage ? m.emptyStageHits : m.emptyAllHits}
                    showKind={!stage}
                    onOpen={setDetailId}
                  />
                </div>
                {feedRows.length > 0 && (
                  <p className="border-t border-border px-4 py-2 text-xs text-foreground-muted">
                    {fill(feed.data?.more ? m.feedNoteMore : m.feedNoteTotal, {
                      count: feedRows.length,
                    })}
                  </p>
                )}
              </CardBody>
            </Card>
          </div>
        )}

        {stage && (
          <div id="intercept-stage-settings" className="scroll-mt-4">
            {stage === 'device' ? (
              <DeviceGateSettings onDirtyChange={onDirtyChange} />
            ) : stage === 'distill' ? (
              <DistillSettings focusRule={focusRule} onDirtyChange={onDirtyChange} />
            ) : stage === 'nsfw' ? (
              <NsfwSettings focusRule={focusRule} onDirtyChange={onDirtyChange} />
            ) : stage === 'hard-regex' ? (
              <HardRegexSettings focusRule={focusRule} onDirtyChange={onDirtyChange} />
            ) : stage === 'refusal' ? (
              <RefusalGateSettings onDirtyChange={onDirtyChange} />
            ) : (
              <ClientPromptGateSettings onDirtyChange={onDirtyChange} />
            )}
          </div>
        )}
      </div>

      <RequestDetailDialog
        id={detailId}
        onClose={() => {
          setDetailId(null)
        }}
      />

      <TestInterceptDialog open={testOpen} onOpenChange={setTestOpen} />
    </div>
  )
}
