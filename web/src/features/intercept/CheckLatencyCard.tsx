import { LineChart } from 'lucide-react'
import { type PointerEvent as ReactPointerEvent, type ReactNode, useState } from 'react'

import { Callout } from '@/components/ui/callout'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { ErrorState, Loading } from '@/components/ui/states'
import { checkStageLabel } from '@/features/intercept/latency'
import { useInterceptLatency } from '@/features/intercept/queries'
import {
  type CheckLatency,
  type CheckLatencyBucket,
  type CheckStageKey,
  checkStageOf,
  formatShare,
  type InterceptRange,
  type StageId,
} from '@/features/intercept/types'
import { dateFormat, formatLatency, formatNumber, niceCeil } from '@/lib/format'
import { fill, useI18n, useMessages } from '@/lib/i18n'

// chartWidth、chartHeight 是折线图坐标系的宽高，y 轴向下
const chartWidth = 1000
const chartHeight = 100

// Metric 取一个时间段里某条线的值（毫秒），没有耗时时为 null
type Metric = (bucket: CheckLatencyBucket) => number | null

// stageMetric 返回某个阶段在时间段内的平均或最大耗时
function stageMetric(stage: CheckStageKey, field: 'avg_ms' | 'max_ms'): Metric {
  return (bucket) => bucket.stages.find((item) => item.stage === stage)?.[field] ?? null
}

// lineOf 返回一条线在整个统计范围各时间槽的取值，没有请求的槽为 null
function lineOf(
  bySlot: Map<number, CheckLatencyBucket>,
  slots: number,
  metric: Metric,
): (number | null)[] {
  return Array.from({ length: slots }, (_, index) => {
    const bucket = bySlot.get(index)
    return bucket && bucket.requests > 0 ? metric(bucket) : null
  })
}

// segments 把含 null 的序列拆成连续的折线，返回每一段的路径；x 取时间槽的中点，y 按纵轴上限 peak 缩放
// 只有一个点的段画出一段极短的线，配合圆头线帽成为一个圆点（零长度线段在非缩放描线下画不出来）
function segments(values: (number | null)[], peak: number) {
  const paths: { d: string; lone: boolean }[] = []
  let current: string | undefined
  values.forEach((value, index) => {
    if (value === null) {
      if (current !== undefined) paths.push({ d: current, lone: !current.includes(' L ') })
      current = undefined
      return
    }
    const point =
      String(((index + 0.5) / values.length) * chartWidth) +
      ' ' +
      String(chartHeight - (value / peak) * chartHeight)
    current = current === undefined ? 'M ' + point : current + ' L ' + point
  })
  if (current !== undefined) paths.push({ d: current, lone: !current.includes(' L ') })
  return paths
}

// LegendItem 是图例里的一条线样与名称
function LegendItem({ dashed, label }: { dashed?: boolean; label: string }) {
  return (
    <li className="flex items-center gap-2">
      <svg aria-hidden viewBox="0 0 24 4" className="h-1 w-6">
        <line
          x1={0}
          x2={24}
          y1={2}
          y2={2}
          strokeWidth={3}
          strokeDasharray={dashed ? '5 4' : undefined}
          className={dashed ? 'stroke-warning' : 'stroke-primary'}
        />
      </svg>
      <span>{label}</span>
    </li>
  )
}

// TipRow 是悬停说明里的一行名称与数值
function TipRow({ label, value }: { label: string; value: ReactNode }) {
  return (
    <span className="flex items-center gap-3">
      <span className="text-foreground-muted">{label}</span>
      <span className="ml-auto font-medium tabular-nums">{value}</span>
    </span>
  )
}

// CheckLatencyChart 是检查耗时的折线图：实线为总耗时的 P50 或所选阶段的平均耗时，虚线为总耗时的 P95 或所选阶段的最大耗时；
// 横轴默认是整个统计范围，有记录的时段不到范围的一半时收窄到该时段；左侧为耗时刻度，悬停显示该时间段的请求数与耗时
function CheckLatencyChart({
  data,
  stage,
  primaryLabel,
  secondaryLabel,
}: {
  data: CheckLatency
  stage: CheckStageKey | null
  primaryLabel: string
  secondaryLabel: string
}) {
  const m = useMessages('intercept')
  const { locale } = useI18n()
  const [active, setActive] = useState<number>()
  const since = Date.parse(data.since)
  const until = Date.parse(data.until)
  const step = data.bucket_seconds * 1000
  // 有记录的时段不到统计范围的一半时横轴收窄到它，否则折线挤在边上看不清
  let axisSince = since
  let axisUntil = until
  const first = data.buckets[0]
  const last = data.buckets[data.buckets.length - 1]
  if (first && last) {
    const from = Date.parse(first.at)
    const to = Date.parse(last.at) + step
    if (to - from < (until - since) / 2) {
      axisSince = from
      axisUntil = to
    }
  }
  const slots = Math.max(1, Math.ceil((axisUntil - axisSince) / step))
  const bySlot = new Map<number, CheckLatencyBucket>()
  for (const bucket of data.buckets) {
    bySlot.set(Math.floor((Date.parse(bucket.at) - axisSince) / step), bucket)
  }
  const metrics: [Metric, Metric] = stage
    ? [stageMetric(stage, 'avg_ms'), stageMetric(stage, 'max_ms')]
    : [(bucket) => bucket.p50_ms, (bucket) => bucket.p95_ms]
  // 虚线画在实线下方
  const series = [
    { key: 'secondary', values: lineOf(bySlot, slots, metrics[1]), dashed: true },
    { key: 'primary', values: lineOf(bySlot, slots, metrics[0]), dashed: false },
  ]
  const peak = niceCeil(
    Math.max(
      0,
      ...series.flatMap((item) => item.values).filter((value): value is number => value !== null),
    ),
  )
  // 分桶不短于 1 小时时时间带上日期
  const timeFormat = dateFormat(locale, {
    ...(data.bucket_seconds >= 3600 ? { month: '2-digit', day: '2-digit' } : {}),
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
  const shown = active === undefined ? undefined : bySlot.get(active)
  const slotAt = (event: ReactPointerEvent<HTMLDivElement>) => {
    const rect = event.currentTarget.getBoundingClientRect()
    const ratio = (event.clientX - rect.left) / rect.width
    return Math.min(slots - 1, Math.max(0, Math.floor(ratio * slots)))
  }
  return (
    <div className="flex flex-col gap-2">
      <div className="flex gap-2">
        <div
          aria-hidden
          className="flex h-chart w-16 shrink-0 flex-col justify-between text-right text-xs leading-none text-foreground-muted tabular-nums"
        >
          <span>{formatLatency(peak, locale)}</span>
          <span>{formatLatency(peak / 2, locale)}</span>
          <span>0</span>
        </div>
        <div
          className="relative h-chart min-w-0 flex-1 touch-none select-none"
          onPointerMove={(event) => {
            setActive(slotAt(event))
          }}
          onPointerLeave={() => {
            setActive(undefined)
          }}
        >
          <svg
            role="img"
            aria-label={fill(m.latencyChartLabel, { peak: formatLatency(peak, locale) })}
            viewBox={`0 0 ${String(chartWidth)} ${String(chartHeight)}`}
            preserveAspectRatio="none"
            className="h-chart w-full overflow-visible"
          >
            {[0, 50, 100].map((y) => (
              <line
                key={y}
                x1={0}
                x2={chartWidth}
                y1={y}
                y2={y}
                className="stroke-border"
                vectorEffect="non-scaling-stroke"
              />
            ))}
            {series.map((item) =>
              segments(item.values, peak).map((segment, index) => (
                <path
                  key={item.key + String(index)}
                  d={segment.lone ? segment.d + ' h0.5' : segment.d}
                  fill="none"
                  strokeWidth={segment.lone ? 4 : item.dashed ? 1.5 : 2}
                  strokeDasharray={item.dashed && !segment.lone ? '5 4' : undefined}
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  vectorEffect="non-scaling-stroke"
                  className={item.dashed ? 'stroke-warning' : 'stroke-primary'}
                />
              )),
            )}
          </svg>
          {shown && active !== undefined && (
            <div
              aria-hidden
              className="pointer-events-none absolute top-0 z-popover flex w-max max-w-[260px] flex-col gap-1 rounded-sm bg-surface px-3 py-2 text-xs text-foreground shadow-popover"
              style={
                (active + 0.5) / slots < 0.5
                  ? { left: `calc(${String(((active + 1) / slots) * 100)}% + 8px)` }
                  : {
                      right: `calc(${String(((slots - active) / slots) * 100)}% + 8px)`,
                    }
              }
            >
              <span className="font-medium">
                {timeFormat.format(axisSince + active * step)} –{' '}
                {timeFormat.format(Math.min(axisSince + (active + 1) * step, axisUntil))}
              </span>
              <span className="text-foreground-muted">
                {fill(m.latencyBucketRequests, {
                  count: formatNumber(shown.requests, locale),
                })}
              </span>
              <TipRow label={primaryLabel} value={formatLatency(metrics[0](shown) ?? 0, locale)} />
              <TipRow
                label={secondaryLabel}
                value={formatLatency(metrics[1](shown) ?? 0, locale)}
              />
              {!stage && (
                <TipRow label={m.latencyMax} value={formatLatency(shown.max_ms, locale)} />
              )}
            </div>
          )}
        </div>
      </div>
      <div className="ml-[64px] flex justify-between text-xs text-foreground-muted tabular-nums">
        <span>{timeFormat.format(axisSince)}</span>
        <span>{axisUntil >= until ? m.latencyNow : timeFormat.format(axisUntil)}</span>
      </div>
      <ul className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-foreground-muted">
        <LegendItem label={primaryLabel} />
        <LegendItem dashed label={secondaryLabel} />
      </ul>
    </div>
  )
}

// CheckLatencyCard 是风控页的检查耗时卡片：一段时间内出站前本地检查总耗时的分布、按时间的走势与各阶段的平均耗时；
// 选中某一关时走势改为该关的平均与最大耗时
export function CheckLatencyCard({
  range,
  stage,
}: {
  range: InterceptRange
  stage: StageId | null
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const { locale } = useI18n()
  const latency = useInterceptLatency(range)
  const data = latency.data
  const stageKey = stage ? checkStageOf(stage) : null
  const primaryLabel = stageKey ? m.latencyAvg : m.latencyP50
  const secondaryLabel = stageKey ? m.latencyMax : m.latencyP95
  const stages = data ? [...data.stages].sort((a, b) => b.avg_ms - a.avg_ms) : []
  const stageTotal = stages.reduce((sum, item) => sum + item.avg_ms, 0)
  // 各阶段在占比条与列表里按排名取逐渐变浅的主色
  const shade = (index: number) => String(Math.max(1 - index * 0.11, 0.25))
  return (
    <Card>
      <CardHeader
        icon={<LineChart size={16} aria-hidden />}
        title={m.latencyTitle}
        description={m.latencyDescription}
      />
      <CardBody className="flex flex-col gap-4">
        {latency.isPending ? (
          <Loading label={app.loading} />
        ) : latency.isError ? (
          <ErrorState
            title={m.latencyLoadFailed}
            error={latency.error}
            retryLabel={app.retry}
            onRetry={() => void latency.refetch()}
          />
        ) : !data || data.requests === 0 ? (
          <Callout tone="muted">
            <p>{m.latencyEmpty}</p>
          </Callout>
        ) : (
          <>
            <div className="flex flex-col gap-1">
              <h3 className="text-sm font-medium">{m.latencyTotalTitle}</h3>
              <dl className="grid grid-cols-2 gap-x-6 gap-y-3 text-sm sm:grid-cols-5">
                {[
                  [m.latencyRequests, formatNumber(data.requests, locale)],
                  [m.latencyAvg, formatLatency(data.avg_ms, locale)],
                  [m.latencyP50, formatLatency(data.p50_ms, locale)],
                  [m.latencyP95, formatLatency(data.p95_ms, locale)],
                  [m.latencyMax, formatLatency(data.max_ms, locale)],
                ].map(([label, value]) => (
                  <div key={label} className="flex min-w-0 flex-col gap-1">
                    <dt className="text-xs text-foreground-muted">{label}</dt>
                    <dd className="text-lg font-semibold tabular-nums">{value}</dd>
                  </div>
                ))}
              </dl>
            </div>
            <div className="flex flex-col gap-1">
              <h3 className="text-sm font-medium">
                {stageKey
                  ? fill(m.latencyStageTrend, { stage: checkStageLabel(m, stageKey) })
                  : m.latencyTotalTrend}
              </h3>
              <CheckLatencyChart
                data={data}
                stage={stageKey}
                primaryLabel={primaryLabel}
                secondaryLabel={secondaryLabel}
              />
            </div>
            {stages.length > 0 && (
              <div className="flex flex-col gap-2">
                <h3 className="text-sm font-medium">{m.latencyStagesTitle}</h3>
                <div
                  role="img"
                  aria-label={m.latencyStagesTitle}
                  className="flex h-2 gap-px overflow-hidden rounded-full bg-muted"
                >
                  {stages.map((item, index) => (
                    <span
                      key={item.stage}
                      className="bg-primary"
                      style={{
                        width: `${String((item.avg_ms / stageTotal) * 100)}%`,
                        opacity: shade(index),
                      }}
                    />
                  ))}
                </div>
                <ul className="grid grid-cols-1 gap-x-8 gap-y-1 text-sm sm:grid-cols-2">
                  {stages.map((item, index) => (
                    <li key={item.stage} className="flex items-center gap-2">
                      <span
                        aria-hidden
                        className="size-2 shrink-0 rounded-full bg-primary"
                        style={{ opacity: shade(index) }}
                      />
                      <span className="min-w-0 flex-1 truncate">
                        {checkStageLabel(m, item.stage)}
                      </span>
                      <span className="tabular-nums">
                        {formatLatency(item.avg_ms, locale)}
                        <span className="ml-1 text-xs text-foreground-muted">
                          {fill(m.latencyStagePeak, {
                            peak: formatLatency(item.max_ms, locale),
                          })}
                        </span>
                      </span>
                      <span className="w-12 text-right text-xs text-foreground-muted tabular-nums">
                        {formatShare(Math.round(item.avg_ms * 1000), Math.round(stageTotal * 1000))}
                      </span>
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </>
        )}
      </CardBody>
    </Card>
  )
}
