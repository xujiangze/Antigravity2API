import { Ban, RotateCcw, ShieldAlert, ShieldCheck, Trash2 } from 'lucide-react'
import { useState } from 'react'

import { Badge, Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardHeader, CardToolbar } from '@/components/ui/card'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { SearchInput } from '@/components/ui/search-input'
import { EmptyState, ErrorState, Loading } from '@/components/ui/states'
import { Table, Td, Th } from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import { ConfirmActionDialog } from '@/features/intercept/ConfirmActionDialog'
import {
  useBanDevice,
  useClearDeviceBans,
  useInterceptDevices,
  useInterceptOverview,
  useUnbanDevice,
} from '@/features/intercept/queries'
import { errorMessage } from '@/lib/api'
import { formatFullDateTime, formatRelative } from '@/lib/format'
import { fill, useI18n, useMessages } from '@/lib/i18n'
import { useNow } from '@/lib/time'

export function DevicesTab() {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const { locale } = useI18n()
  const now = useNow(30_000)

  const [search, setSearch] = useState('')
  const [banOpen, setBanOpen] = useState(false)
  const [clearOpen, setClearOpen] = useState(false)
  const [deviceId, setDeviceId] = useState('')
  const [label, setLabel] = useState('')
  const [reason, setReason] = useState('')

  const overview = useInterceptOverview()
  const devices = useInterceptDevices(search, 100, 0)
  const ban = useBanDevice()
  const unban = useUnbanDevice()
  const clearBans = useClearDeviceBans()

  const bans = devices.data?.bans ?? []
  const active = devices.data?.active ?? []
  const bannedTotal =
    overview.data?.banned_device_count ??
    (search.trim() ? bans.length : (devices.data?.total ?? bans.length))

  const submitManualBan = () => {
    const trimmed = deviceId.trim()
    if (!trimmed) return
    ban.mutate(
      { device_id: trimmed, label: label.trim(), reason: reason.trim() },
      {
        onSuccess: (created) => {
          setBanOpen(false)
          setDeviceId('')
          setLabel('')
          setReason('')
          toast({ title: fill(m.bannedToast, { id: created.device_id }), tone: 'success' })
        },
        onError: (err) => {
          toast({ title: fill(m.actionFailed, { message: errorMessage(err) }), tone: 'error' })
        },
      },
    )
  }

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardToolbar className="justify-between">
          <SearchInput
            value={search}
            onChange={(event) => {
              setSearch(event.target.value)
            }}
            placeholder={m.searchDevices}
            clearLabel={app.clearSearch}
            className="max-w-field w-full"
          />
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              variant="secondary"
              disabled={bannedTotal === 0 || clearBans.isPending}
              className="text-error-text"
              onClick={() => {
                setClearOpen(true)
              }}
            >
              <Trash2 size={15} aria-hidden />
              {m.clearDeviceBans}
            </Button>
            <Button
              size="sm"
              variant="primary"
              onClick={() => {
                setBanOpen(true)
              }}
            >
              <Ban size={16} aria-hidden />
              {m.banDevice}
            </Button>
          </div>
        </CardToolbar>

        {devices.isError ? (
          <ErrorState
            title={m.loadFailed}
            error={devices.error}
            retryLabel={app.retry}
            onRetry={() => {
              void devices.refetch()
            }}
          />
        ) : devices.isLoading ? (
          <Loading label={app.loading} rows={4} />
        ) : bans.length === 0 ? (
          <EmptyState
            icon={<ShieldCheck size={22} aria-hidden />}
            title={m.emptyBansTitle}
            description={m.emptyBansDescription}
          />
        ) : (
          <Table label={m.tabDevices} stack minWidth={760}>
            <thead>
              <tr>
                <Th>{m.colDevice}</Th>
                <Th>{m.colSource}</Th>
                <Th>{m.colReason}</Th>
                <Th>{m.colBanMode}</Th>
                <Th>{m.colStrikes}</Th>
                <Th>{m.colHits}</Th>
                <Th>{m.colLastSeen}</Th>
                <Th className="text-right">{m.colActions}</Th>
              </tr>
            </thead>
            <tbody>
              {bans.map((item) => {
                const seenAt = new Date(item.last_seen_at)
                return (
                  <tr key={item.device_id}>
                    <Td label={m.colDevice}>
                      <div className="gap-1 flex flex-col">
                        <span className="font-mono text-xs break-all">{item.device_id}</span>
                        {item.label && item.label !== item.device_id && (
                          <span className="text-xs text-foreground-muted">{item.label}</span>
                        )}
                      </div>
                    </Td>
                    <Td label={m.colSource}>
                      <Tag>{item.source === 'explicit' ? m.sourceExplicit : m.sourceComposite}</Tag>
                    </Td>
                    <Td label={m.colReason} className="max-w-field">
                      <span className="line-clamp-2 text-xs break-words">{item.reason || '—'}</span>
                    </Td>
                    <Td label={m.colBanMode}>
                      <Badge tone={item.manual ? 'warning' : 'error'}>
                        {item.manual ? m.modeManual : m.modeAuto}
                      </Badge>
                    </Td>
                    <Td label={m.colStrikes} className="font-mono text-sm">
                      {item.strike_count}
                    </Td>
                    <Td label={m.colHits} className="font-mono text-sm">
                      {item.hit_count}
                    </Td>
                    <Td label={m.colLastSeen}>
                      <span
                        title={formatFullDateTime(seenAt, locale)}
                        className="text-xs text-foreground-muted"
                      >
                        {formatRelative(
                          new Date(Math.min(seenAt.getTime(), now.getTime())),
                          now,
                          locale,
                        )}
                      </span>
                    </Td>
                    <Td label={m.colActions} className="text-right">
                      <Button
                        size="sm"
                        variant="secondary"
                        disabled={unban.isPending}
                        onClick={() => {
                          unban.mutate(item.device_id, {
                            onSuccess: () => {
                              toast({
                                title: fill(m.unbannedToast, { id: item.device_id }),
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
                        <RotateCcw size={14} aria-hidden />
                        {m.unban}
                      </Button>
                    </Td>
                  </tr>
                )
              })}
            </tbody>
          </Table>
        )}
      </Card>

      <Card>
        <CardHeader
          icon={<ShieldAlert size={18} aria-hidden />}
          title={m.activeDevicesTitle}
          description={m.activeDevicesDescription}
        />
        {active.length === 0 ? (
          <p className="px-4 pb-4 text-sm text-foreground-muted">{m.emptyActive}</p>
        ) : (
          <Table label={m.activeDevicesTitle} stack minWidth={680}>
            <thead>
              <tr>
                <Th>{m.colDevice}</Th>
                <Th>{m.colSource}</Th>
                <Th>{m.colStrikes}</Th>
                <Th>{m.colReason}</Th>
                <Th>{m.colLastSeen}</Th>
                <Th className="text-right">{m.colActions}</Th>
              </tr>
            </thead>
            <tbody>
              {active.map((item) => {
                const seenAt = new Date(item.last_seen_at)
                return (
                  <tr key={item.device_id}>
                    <Td label={m.colDevice}>
                      <div className="gap-1 flex flex-col">
                        <span className="font-mono text-xs break-all">{item.device_id}</span>
                        {item.label && item.label !== item.device_id && (
                          <span className="text-xs text-foreground-muted">{item.label}</span>
                        )}
                      </div>
                    </Td>
                    <Td label={m.colSource}>
                      <Tag>{item.source === 'explicit' ? m.sourceExplicit : m.sourceComposite}</Tag>
                    </Td>
                    <Td label={m.colStrikes}>
                      <Badge tone="warning">{item.strikes}</Badge>
                    </Td>
                    <Td label={m.colReason} className="max-w-field">
                      <span className="line-clamp-2 text-xs break-words">
                        {item.last_reason || '—'}
                      </span>
                    </Td>
                    <Td label={m.colLastSeen}>
                      <span
                        title={formatFullDateTime(seenAt, locale)}
                        className="text-xs text-foreground-muted"
                      >
                        {formatRelative(
                          new Date(Math.min(seenAt.getTime(), now.getTime())),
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
                          disabled={ban.isPending}
                          className="text-error-text"
                          onClick={() => {
                            ban.mutate(
                              {
                                device_id: item.device_id,
                                label: item.label,
                                reason: item.last_reason,
                              },
                              {
                                onSuccess: (created) => {
                                  toast({
                                    title: fill(m.bannedToast, { id: created.device_id }),
                                    tone: 'success',
                                  })
                                },
                                onError: (err) => {
                                  toast({
                                    title: fill(m.actionFailed, { message: errorMessage(err) }),
                                    tone: 'error',
                                  })
                                },
                              },
                            )
                          }}
                        >
                          <Ban size={14} aria-hidden />
                          {m.banConfirm}
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={unban.isPending}
                          onClick={() => {
                            unban.mutate(item.device_id, {
                              onSuccess: () => {
                                toast({
                                  title: fill(m.clearedStrikesToast, { id: item.device_id }),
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
                          {m.clearStrikes}
                        </Button>
                      </div>
                    </Td>
                  </tr>
                )
              })}
            </tbody>
          </Table>
        )}
      </Card>

      <Dialog open={banOpen} onOpenChange={setBanOpen}>
        <DialogContent
          title={m.banDialogTitle}
          description={m.banDialogDescription}
          closeLabel={app.closeDialog}
          footer={
            <div className="flex justify-end gap-2">
              <Button
                variant="secondary"
                onClick={() => {
                  setBanOpen(false)
                }}
              >
                {m.cancel}
              </Button>
              <Button
                variant="primary"
                disabled={!deviceId.trim()}
                loading={ban.isPending}
                onClick={submitManualBan}
              >
                {m.banConfirm}
              </Button>
            </div>
          }
        >
          <div className="flex flex-col gap-3">
            <label className="flex flex-col gap-1 text-sm">
              <span className="font-medium">{m.banDeviceId}</span>
              <Input
                value={deviceId}
                placeholder={m.banDeviceIdPlaceholder}
                onChange={(event) => {
                  setDeviceId(event.target.value)
                }}
              />
            </label>
            <label className="flex flex-col gap-1 text-sm">
              <span className="font-medium">{m.banLabel}</span>
              <Input
                value={label}
                placeholder={m.banLabelPlaceholder}
                onChange={(event) => {
                  setLabel(event.target.value)
                }}
              />
            </label>
            <label className="flex flex-col gap-1 text-sm">
              <span className="font-medium">{m.banReason}</span>
              <Input
                value={reason}
                placeholder={m.banReasonPlaceholder}
                onChange={(event) => {
                  setReason(event.target.value)
                }}
              />
            </label>
          </div>
        </DialogContent>
      </Dialog>

      <ConfirmActionDialog
        open={clearOpen}
        onOpenChange={setClearOpen}
        title={m.clearDeviceBansTitle}
        description={fill(m.clearDeviceBansDescription, { count: bannedTotal })}
        closeLabel={app.closeDialog}
        cancelLabel={m.cancel}
        confirmLabel={m.clearDeviceBansConfirm}
        loading={clearBans.isPending}
        onConfirm={() => {
          clearBans.mutate(undefined, {
            onSuccess: (res) => {
              setClearOpen(false)
              toast({
                title: fill(m.clearDeviceBansDone, { count: res.cleared }),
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
    </div>
  )
}
