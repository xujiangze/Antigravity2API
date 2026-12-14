import { CircleCheck, ScanSearch, Trash2 } from 'lucide-react'
import { useState } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/callout'
import { Card, CardToolbar } from '@/components/ui/card'
import { SearchInput } from '@/components/ui/search-input'
import { Segmented } from '@/components/ui/segmented'
import { EmptyState, ErrorState, Loading } from '@/components/ui/states'
import { Table, Td, Th } from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import { AllowPromptMissDialog } from '@/features/intercept/AllowPromptMissDialog'
import { ConfirmActionDialog } from '@/features/intercept/ConfirmActionDialog'
import {
  useClearPromptMisses,
  useDeletePromptMiss,
  usePromptMisses,
} from '@/features/intercept/queries'
import { errorMessage } from '@/lib/api'
import { formatFullDateTime, formatNumber, formatRelative } from '@/lib/format'
import { fill, useI18n, useMessages } from '@/lib/i18n'
import { useNow } from '@/lib/time'

// PromptMissesTab 是客户端识别的待审清单：每份被拦下的客户端系统提示一条，供管理员查看、放行或删除
export function PromptMissesTab() {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const { locale } = useI18n()
  const now = useNow(30_000)

  const [search, setSearch] = useState('')
  const [status, setStatus] = useState<string>('')
  const [allow, setAllow] = useState<string | null>(null)
  const [confirmClear, setConfirmClear] = useState(false)

  const misses = usePromptMisses(search, status, 100, 0)
  const remove = useDeletePromptMiss()
  const clear = useClearPromptMisses()

  const total = misses.data?.total ?? 0
  const items = misses.data?.items ?? []

  return (
    <Card>
      <CardToolbar className="justify-between">
        <div className="flex flex-1 flex-wrap items-center gap-2">
          <SearchInput
            value={search}
            onChange={(event) => {
              setSearch(event.target.value)
            }}
            placeholder={m.searchPromptMisses}
            clearLabel={app.clearSearch}
            className="max-w-field w-full"
          />
          <Segmented
            label={m.missStatusFilter}
            value={status || 'all'}
            onValueChange={(value) => {
              setStatus(value === 'all' ? '' : value)
            }}
            options={[
              { value: 'all', label: m.missStatusAll },
              { value: 'pending', label: m.missStatusPending },
              { value: 'recognized', label: m.missStatusRecognized },
            ]}
          />
        </div>
        <Button
          size="sm"
          variant="secondary"
          disabled={total === 0}
          className="text-error-text"
          onClick={() => {
            setConfirmClear(true)
          }}
        >
          <Trash2 size={16} aria-hidden />
          {m.clearPromptMisses}
        </Button>
      </CardToolbar>

      {misses.data?.refreshing && <Callout tone="muted">{m.missRefreshing}</Callout>}

      {misses.isError ? (
        <ErrorState
          title={m.loadFailed}
          error={misses.error}
          retryLabel={app.retry}
          onRetry={() => {
            void misses.refetch()
          }}
        />
      ) : misses.isLoading ? (
        <Loading label={app.loading} rows={5} />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<ScanSearch size={22} aria-hidden />}
          title={m.emptyPromptMissesTitle}
          description={m.emptyPromptMissesDescription}
        />
      ) : (
        <Table label={m.tabPromptMisses} stack minWidth={880}>
          <thead>
            <tr>
              <Th>{m.colPrompt}</Th>
              <Th>{m.colStatus}</Th>
              <Th>{m.colHits}</Th>
              <Th>{m.colCaller}</Th>
              <Th>{m.colLastSeen}</Th>
              <Th className="text-right">{m.colActions}</Th>
            </tr>
          </thead>
          <tbody>
            {items.map((item) => {
              const lastSeen = new Date(item.last_seen_at)
              return (
                <tr key={item.fingerprint}>
                  <Td label={m.colPrompt} className="max-w-dialog">
                    <div className="flex flex-col gap-1">
                      <p className="line-clamp-2 text-sm break-words" title={item.preview}>
                        {item.preview || '—'}
                      </p>
                      <span className="font-mono text-xs text-foreground-subtle">
                        {item.fingerprint.slice(0, 16)}… ·{' '}
                        {fill(m.promptChars, { count: formatNumber(item.chars, locale) })}
                      </span>
                    </div>
                  </Td>
                  <Td label={m.colStatus}>
                    <Badge tone={item.recognized ? 'success' : item.observed ? 'warning' : 'error'}>
                      {item.recognized
                        ? m.missRecognized
                        : item.observed
                          ? m.missObserved
                          : m.missBlocked}
                    </Badge>
                  </Td>
                  <Td label={m.colHits} className="font-mono text-sm">
                    {formatNumber(item.hit_count, locale)}
                  </Td>
                  <Td label={m.colCaller}>
                    <div className="flex flex-col gap-1">
                      <span className="font-mono text-xs break-all">
                        {item.caller || m.anonymousCaller}
                      </span>
                      <span className="text-xs text-foreground-muted">{item.model || '—'}</span>
                    </div>
                  </Td>
                  <Td label={m.colLastSeen}>
                    <span
                      title={formatFullDateTime(lastSeen, locale)}
                      className="text-xs text-foreground-muted"
                    >
                      {formatRelative(
                        new Date(Math.min(lastSeen.getTime(), now.getTime())),
                        now,
                        locale,
                      )}
                    </span>
                  </Td>
                  <Td label={m.colActions} className="text-right">
                    <div className="flex justify-end gap-1">
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => {
                          setAllow(item.fingerprint)
                        }}
                      >
                        <CircleCheck size={14} aria-hidden />
                        {m.allowPrompt}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        className="text-error-text"
                        disabled={remove.isPending}
                        onClick={() => {
                          remove.mutate(item.fingerprint, {
                            onSuccess: () => {
                              toast({ title: m.deletedPromptMiss, tone: 'success' })
                            },
                            onError: (err) => {
                              toast({
                                title: fill(m.actionFailed, { message: errorMessage(err) }),
                                tone: 'error',
                              })
                            },
                          })
                        }}
                      >
                        <Trash2 size={14} aria-hidden />
                        {m.deletePromptMiss}
                      </Button>
                    </div>
                  </Td>
                </tr>
              )
            })}
          </tbody>
        </Table>
      )}

      <AllowPromptMissDialog
        fingerprint={allow}
        onClose={() => {
          setAllow(null)
        }}
      />

      <ConfirmActionDialog
        open={confirmClear}
        onOpenChange={setConfirmClear}
        title={m.clearPromptMissesTitle}
        description={fill(m.clearPromptMissesDescription, { count: total })}
        closeLabel={app.closeDialog}
        cancelLabel={m.cancel}
        confirmLabel={m.clearConfirm}
        loading={clear.isPending}
        onConfirm={() => {
          clear.mutate(undefined, {
            onSuccess: (res) => {
              setConfirmClear(false)
              toast({
                title: fill(m.clearDone, { count: res.cleared }),
                tone: 'success',
              })
            },
            onError: (err) => {
              toast({
                title: fill(m.actionFailed, { message: errorMessage(err) }),
                tone: 'error',
              })
            },
          })
        }}
      />
    </Card>
  )
}
