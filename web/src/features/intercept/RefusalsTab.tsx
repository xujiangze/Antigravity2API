import { ShieldOff, Trash2 } from 'lucide-react'
import { useState } from 'react'

import { Badge, type BadgeTone, Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardToolbar } from '@/components/ui/card'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { SearchInput } from '@/components/ui/search-input'
import { Segmented } from '@/components/ui/segmented'
import { EmptyState, ErrorState, Loading } from '@/components/ui/states'
import { Table, Td, Th } from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import {
  useClearRefusals,
  useDeleteRefusal,
  useInterceptRefusals,
} from '@/features/intercept/queries'
import type { RefusalTrack } from '@/features/intercept/types'
import { errorMessage } from '@/lib/api'
import { formatFullDateTime, formatRelative } from '@/lib/format'
import { fill, useI18n, useMessages } from '@/lib/i18n'
import { useNow } from '@/lib/time'

export function RefusalsTab() {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const { locale } = useI18n()
  const now = useNow(30_000)

  const [search, setSearch] = useState('')
  const [track, setTrack] = useState<string>('')
  const [confirmClear, setConfirmClear] = useState(false)

  const refusals = useInterceptRefusals(search, track, 100, 0)
  const remove = useDeleteRefusal()
  const clear = useClearRefusals()

  const trackMeta: Record<RefusalTrack, { label: string; tone: BadgeTone }> = {
    user: { label: m.trackUser, tone: 'info' },
    combined: { label: m.trackCombined, tone: 'warning' },
    system: { label: m.trackSystem, tone: 'error' },
  }

  const total = refusals.data?.total ?? 0
  const items = refusals.data?.items ?? []

  return (
    <Card>
      <CardToolbar className="justify-between">
        <div className="flex flex-1 flex-wrap items-center gap-2">
          <SearchInput
            value={search}
            onChange={(event) => {
              setSearch(event.target.value)
            }}
            placeholder={m.searchRefusals}
            clearLabel={app.clearSearch}
            className="max-w-xs w-full"
          />
          <Segmented
            label={m.trackFilter}
            value={track || 'all'}
            onValueChange={(value) => {
              setTrack(value === 'all' ? '' : value)
            }}
            options={[
              { value: 'all', label: m.trackAll },
              { value: 'user', label: m.trackUser },
              { value: 'combined', label: m.trackCombined },
              { value: 'system', label: m.trackSystem },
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
          {m.clearRefusals}
        </Button>
      </CardToolbar>

      {refusals.isError ? (
        <ErrorState
          title={m.loadFailed}
          error={refusals.error}
          retryLabel={app.retry}
          onRetry={() => {
            void refusals.refetch()
          }}
        />
      ) : refusals.isLoading ? (
        <Loading label={app.loading} rows={5} />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<ShieldOff size={22} aria-hidden />}
          title={m.emptyRefusalsTitle}
          description={m.emptyRefusalsDescription}
        />
      ) : (
        <Table label={m.tabRefusals} stack minWidth={720}>
          <thead>
            <tr>
              <Th>{m.colTrack}</Th>
              <Th>{m.colPreview}</Th>
              <Th>{m.colOrigin}</Th>
              <Th>{m.colSignature}</Th>
              <Th>{m.colHits}</Th>
              <Th>{m.colLastSeen}</Th>
              <Th className="text-right">{m.colActions}</Th>
            </tr>
          </thead>
          <tbody>
            {items.map((item) => {
              const badge = trackMeta[item.track]
              const lastSeen = new Date(item.last_seen_at)
              return (
                <tr key={item.fingerprint}>
                  <Td label={m.colTrack}>
                    <Badge tone={badge.tone}>{badge.label}</Badge>
                  </Td>
                  <Td label={m.colPreview} className="max-w-md">
                    <div className="flex flex-col gap-1">
                      <p className="line-clamp-2 text-sm break-words">{item.preview || '—'}</p>
                      <span className="font-mono text-xs text-foreground-subtle">
                        {item.fingerprint.slice(0, 16)}…
                      </span>
                    </div>
                  </Td>
                  <Td label={m.colOrigin}>
                    <div className="flex flex-col gap-1">
                      <span className="font-mono text-xs">{item.model || '—'}</span>
                      <span className="text-xs text-foreground-muted">{item.origin || '—'}</span>
                    </div>
                  </Td>
                  <Td label={m.colSignature}>
                    <Tag>{item.has_signature ? m.sigYes : m.sigExactOnly}</Tag>
                  </Td>
                  <Td label={m.colHits} className="font-mono text-sm">
                    {item.hit_count}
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
                    <Button
                      size="sm"
                      variant="ghost"
                      className="text-error-text"
                      disabled={remove.isPending}
                      onClick={() => {
                        remove.mutate(item.fingerprint, {
                          onSuccess: () => {
                            toast({ title: m.deletedRefusal, tone: 'success' })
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
                      {m.deleteRefusal}
                    </Button>
                  </Td>
                </tr>
              )
            })}
          </tbody>
        </Table>
      )}

      <Dialog open={confirmClear} onOpenChange={setConfirmClear}>
        <DialogContent
          title={m.clearTitle}
          description={fill(m.clearDescription, { count: total })}
          closeLabel={app.closeDialog}
          footer={
            <div className="flex justify-end gap-2">
              <Button
                variant="secondary"
                onClick={() => {
                  setConfirmClear(false)
                }}
              >
                {m.cancel}
              </Button>
              <Button
                variant="primary"
                loading={clear.isPending}
                onClick={() => {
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
              >
                {m.clearConfirm}
              </Button>
            </div>
          }
        >
          <span />
        </DialogContent>
      </Dialog>
    </Card>
  )
}
