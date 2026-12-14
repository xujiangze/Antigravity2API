import { ExternalLink } from 'lucide-react'
import { Fragment } from 'react'

import { Badge } from '@/components/ui/badge'
import { Tooltip } from '@/components/ui/tooltip'
import { markVerifyOpened } from '@/features/accounts/actions'
import {
  earliest,
  errorReason,
  pacingNotes,
  statusOf,
  statusTone,
} from '@/features/accounts/status'
import type { Account } from '@/features/accounts/types'
import { nameOf } from '@/features/quota/quota'
import { formatRelative } from '@/lib/format'
import { fill, fillNodes, serverText, useI18n, useMessages } from '@/lib/i18n'

// AccountStatusBadge 是账户状态的文字标签
export function AccountStatusBadge({ account }: { account: Account }) {
  const m = useMessages('accounts')
  const status = statusOf(account)
  return <Badge tone={statusTone[status]}>{m[status]}</Badge>
}

// AccountReason 说明账户当前状态的原因：冷却或额度用完到何时、为何异常或被服务停用、验证入口或进行中的请求数，配速中时另说明配速中的额度组与预计恢复时间、配速暂停时说明暂停到何时；待验证账户只显示验证入口，原因在提示中；full 时异常账户另显示错误码
export function AccountReason({
  account,
  now,
  full = false,
}: {
  account: Account
  now: Date
  full?: boolean
}) {
  const m = useMessages('accounts')
  const q = useMessages('quota')
  const { locale } = useI18n()
  const status = statusOf(account)
  if (status === 'verify') {
    const isAge = account.error?.includes('RESTRICTED_AGE') ?? false
    return (
      <Tooltip label={isAge ? m.ageVerifyReason : m.verifyReason}>
        <a
          href={account.verify_url}
          target="_blank"
          rel="noopener noreferrer"
          onClick={() => {
            markVerifyOpened(account.id)
          }}
          className="rounded-sm text-xs text-primary hover:underline"
        >
          {m.verifyShort}
          <span className="whitespace-nowrap">
            {'\u2060'}
            <ExternalLink size={12} aria-hidden className="ml-1 inline align-[-1px]" />
          </span>
        </a>
      </Tooltip>
    )
  }
  if (status === 'error' || (status === 'disabled' && account.error)) {
    const reason = errorReason(account.error ?? '')
    if (!full)
      return (
        <span className="text-xs wrap-anywhere text-error-text">{serverText(reason.message)}</span>
      )
    return (
      <span className="flex flex-col gap-1 text-xs wrap-anywhere">
        <span className="text-error-text">{serverText(reason.message)}</span>
        {reason.code && <span className="font-mono text-foreground-muted">{reason.code}</span>}
      </span>
    )
  }
  // pacing 是额度配速的说明：配速暂停时为暂停截止时间，否则为各配速中额度组的名称与预计恢复时间（时间不换行），没有时为 undefined；接在冷却与进行中的请求数之后
  const notes = pacingNotes(account, now, m, q, locale)
  const pacing = notes.paused ? (
    <span className="text-xs text-foreground-muted">{notes.paused}</span>
  ) : notes.paced.length > 0 ? (
    <span className="text-xs text-warning-text">
      {notes.paced.map((note, index) => (
        <Fragment key={note.group}>
          {index > 0 && ' · '}
          {note.time
            ? fillNodes(m.pacingReason, {
                group: note.name,
                time: <span className="whitespace-nowrap">{note.time}</span>,
              })
            : note.text}
        </Fragment>
      ))}
    </span>
  ) : undefined
  const cooldown = status === 'cooling' ? earliest(account.cooldown) : undefined
  const exhausted =
    status === 'cooling' || status === 'ready' ? earliest(account.exhausted) : undefined
  const until = cooldown ?? exhausted
  if (until) {
    return (
      <span className="text-xs text-warning-text">
        {fillNodes(cooldown ? m.coolingReason : m.exhaustedReason, {
          group: nameOf(q, until[0]),
          time: (
            <span className="whitespace-nowrap">
              {formatRelative(new Date(until[1]), now, locale)}
            </span>
          ),
        })}
        {pacing && ' · '}
        {pacing}
      </span>
    )
  }
  if (status === 'disabled') {
    return <span className="text-xs text-foreground-muted">{m.disabledReason}</span>
  }
  if (status === 'pending') {
    return <span className="text-xs text-foreground-muted">{m.pendingReason}</span>
  }
  if (account.active > 0) {
    const active = fill(m.activeRequests, { count: account.active })
    if (!pacing) return <span className="text-xs text-primary">{active}</span>
    return (
      <span className="flex flex-wrap gap-x-2 text-xs">
        <span className="text-primary">{active}</span>
        {pacing}
      </span>
    )
  }
  return pacing ?? null
}
