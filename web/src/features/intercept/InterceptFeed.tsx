import { twMerge } from 'tailwind-merge'

import { Loading } from '@/components/ui/states'
import { parseVerdict } from '@/features/intercept/types'
import type { RequestRecord } from '@/features/requests/types'
import { formatRelative } from '@/lib/format'
import { useI18n, useMessages } from '@/lib/i18n'
import { useNow } from '@/lib/time'

// InterceptFeed 展示最近被拦截或触发上游拒答的请求流水，点任意行打开 RequestDetailDialog 查看原文
export function InterceptFeed({
  rows,
  loading,
  error,
  empty,
  showKind,
  onOpen,
}: {
  rows: RequestRecord[]
  loading: boolean
  error: Error | null
  empty: string
  showKind: boolean
  onOpen: (id: string) => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const { locale } = useI18n()
  const now = useNow(30_000)

  const gateNames: Record<string, string> = {
    device: m.gateDevice,
    distill: m.gateDistill,
    nsfw: m.gateNsfw,
    'hard-regex': m.gateHardRegex,
    refusal: m.gateRefusal,
    'client-prompt': m.gateClientPrompt,
    upstream: m.upstreamRefusalTag,
  }

  const keywordLabels: Record<string, string> = {
    exact: m.matchExact,
    similar: m.matchSimilar,
    device: m.matchDevice,
    unrecognized: m.matchUnrecognized,
  }

  if (loading) {
    return (
      <div className="p-4">
        <Loading label={app.loading} rows={5} />
      </div>
    )
  }

  if (error) {
    return (
      <p className="px-4 py-6 text-sm text-error-text" role="alert">
        {error.message}
      </p>
    )
  }

  if (rows.length === 0) {
    return <p className="px-4 py-8 text-sm text-foreground-muted">{empty}</p>
  }

  return (
    <ul className="divide-y divide-border">
      {rows.map((row) => {
        const verdict = parseVerdict(row.intercept)
        const isShadow = verdict?.kind === 'shadow'
        const gateKey =
          verdict?.kind === 'upstream_refusal' ? 'upstream' : (verdict?.by ?? 'hard-regex')
        const isUpstream = gateKey === 'upstream'
        const rawKeyword = verdict?.keyword ?? ''
        const evidence =
          (gateKey === 'refusal' || gateKey === 'device' || gateKey === 'client-prompt') &&
          keywordLabels[rawKeyword]
            ? keywordLabels[rawKeyword]
            : rawKeyword || row.error || '—'
        const caller = row.api_key || row.client_ip || m.anonymousCaller

        return (
          <li key={row.id}>
            <button
              type="button"
              onClick={() => {
                onOpen(row.id)
              }}
              className="grid w-full cursor-pointer grid-cols-[68px_minmax(0,1fr)] items-baseline gap-x-3 gap-y-1 px-4 py-2 text-left transition-colors hover:bg-hover focus-visible:bg-hover focus-visible:outline-none md:grid-cols-[68px_auto_minmax(0,1fr)_minmax(0,180px)]"
            >
              <span className="text-xs text-foreground-subtle tabular-nums">
                {formatRelative(new Date(row.time), now, locale)}
              </span>
              {showKind || isShadow ? (
                <span
                  className={twMerge(
                    'w-fit rounded-sm px-2 py-1 text-xs whitespace-nowrap',
                    isUpstream || isShadow
                      ? 'bg-warning-soft text-warning-text'
                      : 'bg-muted text-foreground-muted',
                  )}
                >
                  {isShadow ? m.shadowTag : (gateNames[gateKey] ?? gateKey)}
                </span>
              ) : (
                <span className="hidden md:block" />
              )}
              <span
                className="col-start-2 min-w-0 truncate font-mono text-xs text-foreground md:col-start-auto"
                title={row.error || evidence}
              >
                {evidence}
              </span>
              <span className="col-start-2 min-w-0 truncate text-xs text-foreground-muted md:col-start-auto md:text-right">
                {caller}
                {row.model && <span className="text-foreground-subtle"> · {row.model}</span>}
              </span>
            </button>
          </li>
        )
      })}
    </ul>
  )
}
