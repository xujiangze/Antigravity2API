import { Save, ShieldCheck } from 'lucide-react'
import { useState } from 'react'

import { Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { DurationInput } from '@/components/ui/duration-input'
import { FormRow } from '@/components/ui/form-row'
import { Textarea } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { Segmented } from '@/components/ui/segmented'
import { ErrorState, Loading } from '@/components/ui/states'
import { Switch } from '@/components/ui/switch'
import { toast } from '@/components/ui/toast'
import { useSaveSettings, useSettings } from '@/features/settings/queries'
import { errorMessage } from '@/lib/api'
import { codeText, fill, useMessages } from '@/lib/i18n'

interface PolicyDraft {
  INTERCEPT_ENABLED: boolean
  INTERCEPT_HARD_RULES_ENABLED: boolean
  INTERCEPT_HARD_RULES: string
  INTERCEPT_SIMILARITY_ENABLED: boolean
  INTERCEPT_SIMILARITY: string
  INTERCEPT_DEVICE_BAN_ENABLED: boolean
  INTERCEPT_STRIKE_LIMIT: number
  INTERCEPT_STRIKE_WINDOW: string
  INTERCEPT_EXEMPT_LOOPBACK: boolean
}

function readDraft(values: Record<string, string>): PolicyDraft {
  const sim = values.INTERCEPT_SIMILARITY
  const win = values.INTERCEPT_STRIKE_WINDOW
  return {
    INTERCEPT_ENABLED: values.INTERCEPT_ENABLED !== 'false',
    INTERCEPT_HARD_RULES_ENABLED: values.INTERCEPT_HARD_RULES_ENABLED !== 'false',
    INTERCEPT_HARD_RULES: values.INTERCEPT_HARD_RULES ?? '',
    INTERCEPT_SIMILARITY_ENABLED: values.INTERCEPT_SIMILARITY_ENABLED !== 'false',
    INTERCEPT_SIMILARITY: sim && sim.length > 0 ? sim : '90',
    INTERCEPT_DEVICE_BAN_ENABLED: values.INTERCEPT_DEVICE_BAN_ENABLED !== 'false',
    INTERCEPT_STRIKE_LIMIT: Number(values.INTERCEPT_STRIKE_LIMIT) || 3,
    INTERCEPT_STRIKE_WINDOW: win && win.length > 0 ? win : '24h',
    INTERCEPT_EXEMPT_LOOPBACK: values.INTERCEPT_EXEMPT_LOOPBACK !== 'false',
  }
}

export function InterceptPolicyCard() {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const settings = useSettings()
  const save = useSaveSettings()
  const [edits, setEdits] = useState<Partial<PolicyDraft>>({})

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

  if (!settings.data) {
    return (
      <Card>
        <Loading label={app.loading} rows={6} />
      </Card>
    )
  }

  const draft: PolicyDraft = { ...readDraft(settings.data.values), ...edits }
  const patch = (next: Partial<PolicyDraft>) => {
    setEdits((current) => ({ ...current, ...next }))
  }

  const envSet = new Set(settings.data.environment)
  const locked = (key: string) => envSet.has(key)
  const envTag = (key: string) => (locked(key) ? <Tag warning>{m.envLocked}</Tag> : undefined)

  const handleSave = () => {
    const trimmedWindow = draft.INTERCEPT_STRIKE_WINDOW.trim()
    const payload: Record<string, string> = {
      INTERCEPT_ENABLED: String(draft.INTERCEPT_ENABLED),
      INTERCEPT_HARD_RULES_ENABLED: String(draft.INTERCEPT_HARD_RULES_ENABLED),
      INTERCEPT_HARD_RULES: draft.INTERCEPT_HARD_RULES,
      INTERCEPT_SIMILARITY_ENABLED: String(draft.INTERCEPT_SIMILARITY_ENABLED),
      INTERCEPT_SIMILARITY: draft.INTERCEPT_SIMILARITY,
      INTERCEPT_DEVICE_BAN_ENABLED: String(draft.INTERCEPT_DEVICE_BAN_ENABLED),
      INTERCEPT_STRIKE_LIMIT: String(
        Number.isFinite(draft.INTERCEPT_STRIKE_LIMIT) && draft.INTERCEPT_STRIKE_LIMIT > 0
          ? draft.INTERCEPT_STRIKE_LIMIT
          : 3,
      ),
      INTERCEPT_STRIKE_WINDOW: trimmedWindow.length > 0 ? trimmedWindow : '24h',
      INTERCEPT_EXEMPT_LOOPBACK: String(draft.INTERCEPT_EXEMPT_LOOPBACK),
    }
    save.mutate(payload, {
      onSuccess: () => {
        setEdits({})
        toast({ title: m.policySaved, tone: 'success' })
      },
      onError: (err) => {
        toast({
          title: fill(m.saveFailed, { message: errorMessage(err) }),
          tone: 'error',
        })
      },
    })
  }

  return (
    <Card>
      <CardHeader
        icon={<ShieldCheck size={18} aria-hidden />}
        title={m.policyTitle}
        description={m.policyDescription}
        actions={
          <Button variant="primary" size="sm" loading={save.isPending} onClick={handleSave}>
            <Save size={16} aria-hidden />
            {m.savePolicy}
          </Button>
        }
      />
      <CardBody className="flex flex-col">
        <FormRow
          id="intercept-enabled"
          label={m.enabledLabel}
          hint={m.enabledHint}
          tag={envTag('INTERCEPT_ENABLED')}
        >
          <Switch
            id="intercept-enabled"
            checked={draft.INTERCEPT_ENABLED}
            disabled={locked('INTERCEPT_ENABLED')}
            onCheckedChange={(checked) => {
              patch({ INTERCEPT_ENABLED: checked })
            }}
          />
        </FormRow>

        <FormRow
          id="intercept-hard-rules-enabled"
          label={m.hardRulesEnabledLabel}
          hint={m.hardRulesEnabledHint}
          tag={envTag('INTERCEPT_HARD_RULES_ENABLED')}
        >
          <Switch
            id="intercept-hard-rules-enabled"
            checked={draft.INTERCEPT_HARD_RULES_ENABLED}
            disabled={!draft.INTERCEPT_ENABLED || locked('INTERCEPT_HARD_RULES_ENABLED')}
            onCheckedChange={(checked) => {
              patch({ INTERCEPT_HARD_RULES_ENABLED: checked })
            }}
          />
        </FormRow>

        <FormRow
          id="intercept-similarity-enabled"
          label={m.similarityEnabledLabel}
          hint={m.similarityEnabledHint}
          tag={envTag('INTERCEPT_SIMILARITY_ENABLED')}
        >
          <Switch
            id="intercept-similarity-enabled"
            checked={draft.INTERCEPT_SIMILARITY_ENABLED}
            disabled={!draft.INTERCEPT_ENABLED || locked('INTERCEPT_SIMILARITY_ENABLED')}
            onCheckedChange={(checked) => {
              patch({ INTERCEPT_SIMILARITY_ENABLED: checked })
            }}
          />
        </FormRow>

        <FormRow
          id="intercept-similarity"
          label={m.similarityLabel}
          hint={m.similarityHint}
          tag={envTag('INTERCEPT_SIMILARITY')}
        >
          <Segmented
            label={m.similarityLabel}
            value={draft.INTERCEPT_SIMILARITY}
            onValueChange={(value) => {
              if (!locked('INTERCEPT_SIMILARITY')) {
                patch({ INTERCEPT_SIMILARITY: value })
              }
            }}
            options={[
              { value: '80', label: '80%' },
              { value: '85', label: '85%' },
              { value: '90', label: '90%' },
              { value: '95', label: '95%' },
            ]}
          />
        </FormRow>

        <FormRow
          id="intercept-device-ban-enabled"
          label={m.deviceBanEnabledLabel}
          hint={m.deviceBanEnabledHint}
          tag={envTag('INTERCEPT_DEVICE_BAN_ENABLED')}
        >
          <Switch
            id="intercept-device-ban-enabled"
            checked={draft.INTERCEPT_DEVICE_BAN_ENABLED}
            disabled={!draft.INTERCEPT_ENABLED || locked('INTERCEPT_DEVICE_BAN_ENABLED')}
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
            disabled={
              !draft.INTERCEPT_ENABLED ||
              !draft.INTERCEPT_DEVICE_BAN_ENABLED ||
              locked('INTERCEPT_STRIKE_LIMIT')
            }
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
            disabled={
              !draft.INTERCEPT_ENABLED ||
              !draft.INTERCEPT_DEVICE_BAN_ENABLED ||
              locked('INTERCEPT_STRIKE_WINDOW')
            }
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
            disabled={
              !draft.INTERCEPT_ENABLED ||
              !draft.INTERCEPT_DEVICE_BAN_ENABLED ||
              locked('INTERCEPT_EXEMPT_LOOPBACK')
            }
            onCheckedChange={(checked) => {
              patch({ INTERCEPT_EXEMPT_LOOPBACK: checked })
            }}
          />
        </FormRow>

        <FormRow
          id="intercept-hard-rules"
          label={m.customRulesLabel}
          hint={codeText(m.customRulesHint)}
          tag={envTag('INTERCEPT_HARD_RULES')}
        >
          <Textarea
            id="intercept-hard-rules"
            rows={6}
            className="font-mono text-xs"
            value={draft.INTERCEPT_HARD_RULES}
            disabled={
              !draft.INTERCEPT_ENABLED ||
              !draft.INTERCEPT_HARD_RULES_ENABLED ||
              locked('INTERCEPT_HARD_RULES')
            }
            placeholder={m.customRulesPlaceholder}
            onChange={(event) => {
              patch({ INTERCEPT_HARD_RULES: event.target.value })
            }}
          />
        </FormRow>
      </CardBody>
    </Card>
  )
}
