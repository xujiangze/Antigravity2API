import { Save, ShieldCheck } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { FormRow } from '@/components/ui/form-row'
import { Segmented } from '@/components/ui/segmented'
import { ErrorState, Loading } from '@/components/ui/states'
import { Switch } from '@/components/ui/switch'
import { toast } from '@/components/ui/toast'
import { RefusalsTab } from '@/features/intercept/RefusalsTab'
import { useSaveSettings, useSettings } from '@/features/settings/queries'
import { errorMessage } from '@/lib/api'
import { fill, useMessages } from '@/lib/i18n'

interface RefusalPolicyDraft {
  INTERCEPT_REFUSAL_ENABLED: boolean
  INTERCEPT_SIMILARITY_ENABLED: boolean
  INTERCEPT_SIMILARITY: string
}

function readDraft(values: Record<string, string>): RefusalPolicyDraft {
  const sim = values.INTERCEPT_SIMILARITY
  return {
    INTERCEPT_REFUSAL_ENABLED: values.INTERCEPT_REFUSAL_ENABLED !== 'false',
    INTERCEPT_SIMILARITY_ENABLED: values.INTERCEPT_SIMILARITY_ENABLED !== 'false',
    INTERCEPT_SIMILARITY: sim && sim.length > 0 ? sim : '90',
  }
}

export function RefusalGateSettings({
  onDirtyChange,
}: {
  onDirtyChange: (dirty: boolean) => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const settings = useSettings()
  const save = useSaveSettings()
  const [edits, setEdits] = useState<Partial<RefusalPolicyDraft>>({})

  const saved = settings.data ? readDraft(settings.data.values) : null
  const draft = saved ? { ...saved, ...edits } : null
  const dirty =
    draft !== null &&
    saved !== null &&
    (draft.INTERCEPT_REFUSAL_ENABLED !== saved.INTERCEPT_REFUSAL_ENABLED ||
      draft.INTERCEPT_SIMILARITY_ENABLED !== saved.INTERCEPT_SIMILARITY_ENABLED ||
      draft.INTERCEPT_SIMILARITY !== saved.INTERCEPT_SIMILARITY)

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
  const patch = (next: Partial<RefusalPolicyDraft>) => {
    setEdits((cur) => ({ ...cur, ...next }))
  }

  const handleSave = () => {
    save.mutate(
      {
        INTERCEPT_REFUSAL_ENABLED: String(draft.INTERCEPT_REFUSAL_ENABLED),
        INTERCEPT_SIMILARITY_ENABLED: String(draft.INTERCEPT_SIMILARITY_ENABLED),
        INTERCEPT_SIMILARITY: draft.INTERCEPT_SIMILARITY,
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
          icon={<ShieldCheck size={18} aria-hidden />}
          title={m.refusalPolicyTitle}
          description={m.refusalPolicyDescription}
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
            id="intercept-refusal-enabled"
            label={m.refusalEnabledLabel}
            hint={m.refusalEnabledHint}
            tag={envTag('INTERCEPT_REFUSAL_ENABLED')}
          >
            <Switch
              id="intercept-refusal-enabled"
              checked={draft.INTERCEPT_REFUSAL_ENABLED}
              disabled={locked('INTERCEPT_REFUSAL_ENABLED')}
              onCheckedChange={(checked) => {
                patch({ INTERCEPT_REFUSAL_ENABLED: checked })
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
              disabled={!draft.INTERCEPT_REFUSAL_ENABLED || locked('INTERCEPT_SIMILARITY_ENABLED')}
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
        </CardBody>
      </Card>

      <RefusalsTab />
    </div>
  )
}
