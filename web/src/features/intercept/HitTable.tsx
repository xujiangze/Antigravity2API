import type { ReactNode } from 'react'

import type { InterceptHitRow } from '@/features/intercept/types'
import { formatNumber } from '@/lib/format'
import { useI18n, useMessages } from '@/lib/i18n'

// HitTable 按触发词和规则归并展示命中排行，带比例背景条便于第一时间发现异常高误伤规则
export function HitTable({
  rows,
  empty,
  showSource,
  action,
}: {
  rows: InterceptHitRow[]
  empty: string
  showSource: boolean
  action?: (row: InterceptHitRow) => ReactNode
}) {
  const m = useMessages('intercept')
  const { locale } = useI18n()

  const gateLabels: Record<string, string> = {
    device: m.gateDevice,
    distill: m.gateDistill,
    nsfw: m.gateNsfw,
    'hard-regex': m.gateHardRegex,
    refusal: m.gateRefusal,
    'client-prompt': m.gateClientPrompt,
  }

  const keywordLabels: Record<string, string> = {
    exact: m.matchExact,
    similar: m.matchSimilar,
    device: m.matchDevice,
    unrecognized: m.matchUnrecognized,
  }

  if (rows.length === 0) {
    return <p className="px-4 py-8 text-sm text-foreground-muted">{empty}</p>
  }

  const top = Math.max(...rows.map((row) => row.count), 1)

  return (
    <ul className="divide-y divide-border">
      {rows.map((row) => {
        const displayKeyword =
          (row.by === 'refusal' || row.by === 'device' || row.by === 'client-prompt') &&
          keywordLabels[row.keyword]
            ? keywordLabels[row.keyword]
            : row.keyword || '—'
        const widthPct = Math.max(2, (row.count / top) * 100)
        return (
          <li
            key={`${row.by}:${row.keyword}:${row.rule}`}
            className="relative isolate flex items-center gap-3 px-4 py-2"
          >
            <span
              aria-hidden="true"
              className="absolute inset-y-1 left-0 -z-10 rounded-r-sm bg-muted"
              style={{ width: `${widthPct}%` }}
            />
            <div className="min-w-0 flex-1">
              <p className="truncate text-sm">
                {showSource && (
                  <span className="mr-2 text-xs text-foreground-muted">
                    {gateLabels[row.by] ?? row.by}
                  </span>
                )}
                <span className="font-mono text-xs text-foreground">{displayKeyword}</span>
              </p>
              {row.rule && (
                <p className="truncate font-mono text-xs text-foreground-subtle" title={row.rule}>
                  {row.rule}
                </p>
              )}
            </div>
            <span className="shrink-0 text-sm font-medium text-foreground tabular-nums">
              {formatNumber(row.count, locale)}
            </span>
            {action ? action(row) : null}
          </li>
        )
      })}
    </ul>
  )
}
