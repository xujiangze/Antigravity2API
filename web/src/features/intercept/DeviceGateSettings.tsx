import { Save, ShieldAlert } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { DurationInput } from '@/components/ui/duration-input'
import { FormRow } from '@/components/ui/form-row'
import { NumberInput } from '@/components/ui/number-input'
import { ErrorState, Loading } from '@/components/ui/states'
import { Switch } from '@/components/ui/switch'
import { toast } from '@/components/ui/toast'
import { DevicesTab } from '@/features/intercept/DevicesTab'
import { useSaveSettings, useSettings } from '@/features/settings/queries'
import { errorMessage } from '@/lib/api'
import { fill, useMessages } from '@/lib/i18n'

interface DevicePolicyDraft {
  INTERCEPT_DEVICE_BAN_ENABLED: boolean
  INTERCEPT_STRIKE_LIMIT: number
  INTERCEPT_STRIKE_WINDOW: string
  INTERCEPT_EXEMPT_LOOPBACK: boolean
}

function readDraft(values: Record<string, string>): DevicePolicyDraft {
  const win = values.INTERCEPT_STRIKE_WINDOW
  return {
    INTERCEPT_DEVICE_BAN_ENABLED: values.INTERCEPT_DEVICE_BAN_ENABLED !== 'false',
    INTERCEPT_STRIKE_LIMIT: Number(values.INTERCEPT_STRIKE_LIMIT) || 3,
    INTERCEPT_STRIKE_WINDOW: win && win.length > 0 ? win : '24h',
    INTERCEPT_EXEMPT_LOOPBACK: values.INTERCEPT_EXEMPT_LOOPBACK !== 'false',
  }
}

export function DeviceGateSettings({ onDirtyChange }: { onDirtyChange: (dirty: boolean) => void }) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const settings = useSettings()
  const save = useSaveSettings()
  const [edits, setEdits] = useState<Partial<DevicePolicyDraft>>({})

  const saved = settings.data ? readDraft(settings.data.values) : null
  const draft = saved ? { ...saved, ...edits } : null
  const dirty =
    draft !== null &&
    saved !== null &&
    (draft.INTERCEPT_DEVICE_BAN_ENABLED !== saved.INTERCEPT_DEVICE_BAN_ENABLED ||
      draft.INTERCEPT_STRIKE_LIMIT !== saved.INTERCEPT_STRIKE_LIMIT ||
      draft.INTERCEPT_STRIKE_WINDOW.trim() !== saved.INTERCEPT_STRIKE_WINDOW.trim() ||
      draft.INTERCEPT_EXEMPT_LOOPBACK !== saved.INTERCEPT_EXEMPT_LOOPBACK)

  useEffect(() => {
    onDirtyChange(dirty)
  }, [dirty, onDirtyChange])

  if (settings.isError) {
    return (
      <Card>
        <ErrorState
          title={m.loadFailed}
          error={settings.error}
          retryLabel={app.retry}
          onRetry={() => {
            void settings.refetch()
          }}
        />
      </Card>
    )
  }

  if (!settings.data || !draft) {
    return (
      <Card>
        <Loading label={app.loading} rows={4} />
      </Card>
    )
  }

  const envSet = new Set(settings.data.environment)
  const locked = (key: string) => envSet.has(key)
  const envTag = (key: string) => (locked(key) ? <Tag warning>{m.envLocked}</Tag> : undefined)
  const patch = (next: Partial<DevicePolicyDraft>) => {
    setEdits((cur) => ({ ...cur, ...next }))
  }

  const handleSave = () => {
    const trimmedWindow = draft.INTERCEPT_STRIKE_WINDOW.trim()
    save.mutate(
      {
        INTERCEPT_DEVICE_BAN_ENABLED: String(draft.INTERCEPT_DEVICE_BAN_ENABLED),
        INTERCEPT_STRIKE_LIMIT: String(
          Number.isFinite(draft.INTERCEPT_STRIKE_LIMIT) && draft.INTERCEPT_STRIKE_LIMIT > 0
            ? draft.INTERCEPT_STRIKE_LIMIT
            : 3,
        ),
        INTERCEPT_STRIKE_WINDOW: trimmedWindow.length > 0 ? trimmedWindow : '24h',
        INTERCEPT_EXEMPT_LOOPBACK: String(draft.INTERCEPT_EXEMPT_LOOPBACK),
      },
      {
        onSuccess: () => {
          setEdits({})
          toast({ title: m.policySaved, tone: 'success' })
        },
        onError: (err) => {
          toast({ title: fill(m.saveFailed, { message: errorMessage(err) }), tone: 'error' })
        },
      },
    )
  }

  return (
    <div className="flex flex-col gap-6">
      <Card>
        <CardHeader
          icon={<ShieldAlert size={18} aria-hidden />}
          title={m.devicePolicyTitle}
          description={m.devicePolicyDescription}
          actions={
            dirty ? (
              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  onClick={() => {
                    setEdits({})
                  }}
                >
                  {m.discardChanges}
                </Button>
                <Button variant="primary" size="sm" loading={save.isPending} onClick={handleSave}>
                  <Save size={15} aria-hidden />
                  {m.savePolicy}
                </Button>
              </div>
            ) : undefined
          }
        />
        <CardBody className="flex flex-col">
          <FormRow
            id="intercept-device-ban-enabled"
            label={m.deviceBanEnabledLabel}
            hint={m.deviceBanEnabledHint}
            tag={envTag('INTERCEPT_DEVICE_BAN_ENABLED')}
          >
            <Switch
              id="intercept-device-ban-enabled"
              checked={draft.INTERCEPT_DEVICE_BAN_ENABLED}
              disabled={locked('INTERCEPT_DEVICE_BAN_ENABLED')}
              onCheckedChange={(checked) => {
                patch({ INTERCEPT_DEVICE_BAN_ENABLED: checked })
              }}
            />
          </FormRow>

          <FormRow
            id="intercept-strike-limit"
            label={m.strikeLimitLabel}
            hint={m.strikeLimitHint}
            tag={envTag('INTERCEPT_STRIKE_LIMIT')}
          >
            <NumberInput
              id="intercept-strike-limit"
              value={draft.INTERCEPT_STRIKE_LIMIT}
              min={1}
              max={100}
              disabled={!draft.INTERCEPT_DEVICE_BAN_ENABLED || locked('INTERCEPT_STRIKE_LIMIT')}
              decreaseLabel={m.decrease}
              increaseLabel={m.increase}
              minReason={m.minReason}
              maxReason={m.maxReason}
              onChange={(value) => {
                patch({ INTERCEPT_STRIKE_LIMIT: value })
              }}
            />
          </FormRow>

          <FormRow
            id="intercept-strike-window"
            label={m.strikeWindowLabel}
            hint={m.strikeWindowHint}
            tag={envTag('INTERCEPT_STRIKE_WINDOW')}
          >
            <DurationInput
              id="intercept-strike-window"
              value={draft.INTERCEPT_STRIKE_WINDOW}
              disabled={!draft.INTERCEPT_DEVICE_BAN_ENABLED || locked('INTERCEPT_STRIKE_WINDOW')}
              units={{ s: m.unitSec, m: m.unitMin, h: m.unitHour }}
              unitLabel={m.unitLabel}
              onChange={(value) => {
                patch({ INTERCEPT_STRIKE_WINDOW: value })
              }}
            />
          </FormRow>

          <FormRow
            id="intercept-exempt-loopback"
            label={m.exemptLoopbackLabel}
            hint={m.exemptLoopbackHint}
            tag={envTag('INTERCEPT_EXEMPT_LOOPBACK')}
          >
            <Switch
              id="intercept-exempt-loopback"
              checked={draft.INTERCEPT_EXEMPT_LOOPBACK}
              disabled={!draft.INTERCEPT_DEVICE_BAN_ENABLED || locked('INTERCEPT_EXEMPT_LOOPBACK')}
              onCheckedChange={(checked) => {
                patch({ INTERCEPT_EXEMPT_LOOPBACK: checked })
              }}
            />
          </FormRow>
        </CardBody>
      </Card>

      <DevicesTab />
    </div>
  )
}
