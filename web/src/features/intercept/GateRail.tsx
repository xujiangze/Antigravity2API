import { ChevronRight } from 'lucide-react'
import type { ReactNode } from 'react'
import { twMerge } from 'tailwind-merge'

import { Badge } from '@/components/ui/badge'
import {
  formatShare,
  type InterceptStats,
  type StageId,
  STAGES,
  VIEW_ORDER,
  type ViewKey,
} from '@/features/intercept/types'
import { formatNumber } from '@/lib/format'
import { fill, useI18n, useMessages } from '@/lib/i18n'

export type GateState = 'on' | 'shadow' | 'off' | 'loading'

function GateCell({
  view,
  current,
  onView,
  step,
  name,
  state,
  value,
  foot,
  alert,
}: {
  view: ViewKey
  current: ViewKey
  onView: (view: ViewKey) => void
  step?: number
  name: string
  state?: GateState
  value: number | null
  foot: ReactNode
  alert?: ReactNode
}) {
  const m = useMessages('intercept')
  const { locale } = useI18n()
  const selected = view === current

  return (
    <button
      type="button"
      role="tab"
      id={`intercept-tab-${view}`}
      aria-selected={selected}
      aria-controls="intercept-panel"
      tabIndex={selected ? 0 : -1}
      title={name}
      onKeyDown={(event) => {
        const delta = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0
        if (!delta) return
        event.preventDefault()
        const next =
          VIEW_ORDER[(VIEW_ORDER.indexOf(current) + delta + VIEW_ORDER.length) % VIEW_ORDER.length]
        if (next) {
          onView(next)
          document.getElementById(`intercept-tab-${next}`)?.focus()
        }
      }}
      onClick={() => {
        onView(view)
      }}
      className={twMerge(
        'group relative flex min-h-chart cursor-pointer flex-col gap-2 bg-surface px-4 pt-3 pb-4 text-left transition-colors outline-none hover:bg-hover focus-visible:z-20 focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-inset lg:px-3',
        selected && 'bg-primary-soft shadow-[inset_0_-2px_0_var(--color-primary)]',
      )}
    >
      {step !== undefined && (
        <span
          aria-hidden="true"
          className="absolute top-1/2 left-0 z-10 hidden size-6 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full border border-border bg-surface text-foreground-muted lg:flex"
        >
          <ChevronRight size={14} aria-hidden />
        </span>
      )}
      <span className="flex items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-1 text-sm font-medium text-foreground">
          {step !== undefined && (
            <span className="font-mono text-xs text-foreground-muted tabular-nums">{step}</span>
          )}
          {/* 8 列时每列很窄：桌面宽度下名称缩一号，放不下时省略，完整名称看 title */}
          <span className="truncate lg:text-xs 2xl:text-sm">{name}</span>
        </span>
        {state && (
          <Badge tone={state === 'on' ? 'success' : state === 'shadow' ? 'warning' : 'neutral'}>
            {state === 'on'
              ? m.gateOn
              : state === 'shadow'
                ? m.gateShadow
                : state === 'off'
                  ? m.gateOff
                  : '…'}
          </Badge>
        )}
      </span>
      <span className="text-2xl leading-none font-semibold tracking-tight text-foreground tabular-nums">
        {value === null ? '—' : formatNumber(value, locale)}
      </span>
      <span className="mt-auto text-xs text-foreground-muted tabular-nums">{foot}</span>
      {alert}
    </button>
  )
}

// GateRail 是 8 列横向漏斗条：入站总量 → 1 设备封禁 → 2 蒸馏检测 → 3 成人内容检测 → 4 硬正则 → 5 拒答缓存 → 6 客户端识别 → 放行出站
export function GateRail({
  stats,
  states,
  view,
  onView,
}: {
  stats: InterceptStats | undefined
  states: Record<StageId, GateState>
  view: ViewKey
  onView: (view: ViewKey) => void
}) {
  const m = useMessages('intercept')
  const { locale } = useI18n()

  const stageNames: Record<StageId, string> = {
    device: m.gateDevice,
    distill: m.gateDistill,
    nsfw: m.gateNsfw,
    'hard-regex': m.gateHardRegex,
    refusal: m.gateRefusal,
    'client-prompt': m.gateClientPrompt,
  }

  const blocks = stats?.blocks ?? []
  const shadows = stats?.shadows ?? []
  const total = stats ? stats.total : null
  const blocked = stats ? stats.blocked : null
  const passed = stats ? stats.passed : null
  const upstreamRefusals = stats ? stats.upstream_refusals : 0

  return (
    <div
      role="tablist"
      aria-label={m.railLabel}
      className="grid grid-cols-2 gap-px overflow-hidden rounded-lg border border-card-border bg-border shadow-card sm:grid-cols-4 lg:grid-cols-8"
    >
      <GateCell
        view="all"
        current={view}
        onView={onView}
        name={m.railInbound}
        value={total}
        foot={
          total === null
            ? m.loadingShort
            : fill(m.railInboundFoot, {
                blocked: formatNumber(blocked ?? 0, locale),
                share: formatShare(blocked ?? 0, total),
              })
        }
      />

      {STAGES.map((stageId, index) => {
        const count = blocks
          .filter((row) => row.by === stageId)
          .reduce((sum, row) => sum + row.count, 0)
        const shadowCount = shadows
          .filter((row) => row.by === stageId)
          .reduce((sum, row) => sum + row.count, 0)
        return (
          <GateCell
            key={stageId}
            view={stageId}
            current={view}
            onView={onView}
            step={index + 1}
            name={stageNames[stageId]}
            state={states[stageId]}
            value={stats ? count : null}
            foot={
              stats
                ? fill(m.railGateFoot, { share: formatShare(count, stats.total) })
                : m.loadingShort
            }
            alert={
              shadowCount > 0 ? (
                <span className="w-fit rounded-sm bg-warning-soft px-2 py-1 text-xs font-medium text-warning-text tabular-nums">
                  {fill(m.railShadowHits, { count: formatNumber(shadowCount, locale) })}
                </span>
              ) : undefined
            }
          />
        )
      })}

      <GateCell
        view="pass"
        current={view}
        onView={onView}
        step={STAGES.length + 1}
        name={m.railPass}
        value={passed}
        foot={
          total === null
            ? m.loadingShort
            : fill(m.railPassFoot, { share: formatShare(passed ?? 0, total) })
        }
        alert={
          upstreamRefusals > 0 ? (
            <span className="w-fit rounded-sm bg-warning-soft px-2 py-1 text-xs font-medium text-warning-text tabular-nums">
              {fill(m.railUpstreamLeak, { count: formatNumber(upstreamRefusals, locale) })}
            </span>
          ) : undefined
        }
      />
    </div>
  )
}
