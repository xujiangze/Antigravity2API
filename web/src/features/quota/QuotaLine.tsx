import { Meter } from '@/components/ui/meter'
import { Tooltip } from '@/components/ui/tooltip'
import type { PacingGroup } from '@/features/accounts/types'
import { formatCountdown, quotaText, quotaTone } from '@/features/quota/quota'
import { formatFullDateTime, formatPercent, formatWholePercent } from '@/lib/format'
import { fill, useI18n, useMessages } from '@/lib/i18n'

// QuotaLine 是一行额度：窗口名、比例条、剩余百分比与距重置的时间，容器窄于 200px 时倒计时换到比例条下方，悬停倒计时显示完整重置时刻；compact 时窄屏只显示窗口名与百分比
export function QuotaLine({
  label,
  fraction,
  reset,
  now,
  compact = false,
}: {
  label: string
  fraction: number
  reset?: string | undefined
  now: Date
  compact?: boolean
}) {
  const m = useMessages('quota')
  const { locale } = useI18n()
  const percent = formatPercent(fraction, locale)
  const countdown = reset ? formatCountdown(Date.parse(reset) - now.getTime()) : ''
  return (
    <div className={'@container ' + (compact ? 'max-sm:flex-1' : '')}>
      <div
        className={
          'grid grid-cols-[3rem_minmax(0,1fr)_3.25rem] items-center gap-x-2 gap-y-1 text-xs @min-[200px]:grid-cols-[3rem_minmax(1.75rem,1fr)_3.25rem_3.5rem] ' +
          (compact ? 'max-sm:flex max-sm:gap-1' : '')
        }
      >
        <span className="truncate text-foreground-muted">{label}</span>
        <span className={'contents ' + (compact ? 'max-sm:hidden' : '')}>
          <Meter
            thin
            value={fraction}
            tone={quotaTone(fraction)}
            label={label + ' ' + fill(m.remaining, { percent })}
          />
        </span>
        <span className={'text-right font-medium ' + quotaText(fraction)}>{percent}</span>
        {countdown && reset && (
          <Tooltip label={fill(m.resetAt, { time: formatFullDateTime(new Date(reset), locale) })}>
            <span
              className={
                'col-span-2 col-start-2 font-mono whitespace-nowrap text-foreground-subtle @min-[200px]:col-span-1 @min-[200px]:col-start-auto ' +
                (compact ? 'max-sm:hidden' : '')
              }
            >
              {countdown}
            </span>
          </Tooltip>
        )}
      </div>
    </div>
  )
}

// PacingLine 是额度配速的一行：配速窗口长度、比例条与窗口内花费（花费 / 配速比例），比例条在配速中时为警示色；容器窄于 200px 时花费换到比例条下方，悬停说明含义、配速中时另显示预计恢复时刻；compact 时窄屏只显示窗口长度与花费，另起一行排在额度行下方
export function PacingLine({
  windowHours,
  group,
  percent,
  compact = false,
}: {
  windowHours: number
  group: PacingGroup
  percent: number
  compact?: boolean
}) {
  const q = useMessages('quota')
  const { locale } = useI18n()
  const window = String(windowHours) + 'h'
  const spend = formatPercent(group.spend, locale)
  const allowance = formatWholePercent(percent, locale)
  const recover = group.until ? formatFullDateTime(new Date(group.until), locale) : ''
  const tip = fill(group.paced && recover ? q.pacingPaced : q.pacingSpent, {
    window,
    spend,
    percent: allowance,
    time: recover,
  })
  return (
    <div className={'@container ' + (compact ? 'max-sm:flex-1 max-sm:basis-full' : '')}>
      <Tooltip label={tip}>
        <div
          className={
            'grid grid-cols-[3rem_minmax(0,1fr)] items-center gap-x-2 gap-y-1 text-xs @min-[200px]:grid-cols-[3rem_minmax(0,1fr)_auto] ' +
            (compact ? 'max-sm:flex max-sm:gap-1' : '')
          }
        >
          <span className="truncate text-foreground-muted">{window}</span>
          <span className={'contents ' + (compact ? 'max-sm:hidden' : '')}>
            <Meter
              thin
              value={percent > 0 ? Math.min(group.spend / (percent / 100), 1) : 0}
              tone={group.paced ? 'warning' : 'info'}
              label={tip}
            />
          </span>
          <span
            className={
              'col-start-2 text-right font-medium @min-[200px]:col-start-auto ' +
              (group.paced ? 'text-warning-text' : '')
            }
          >
            {spend} / {allowance}
          </span>
        </div>
      </Tooltip>
    </div>
  )
}
