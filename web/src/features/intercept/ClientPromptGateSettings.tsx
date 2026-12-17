import { Save, ScanSearch } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { FormRow } from '@/components/ui/form-row'
import { Segmented } from '@/components/ui/segmented'
import { ErrorState, Loading } from '@/components/ui/states'
import { toast } from '@/components/ui/toast'
import { ClientIdentityEditor } from '@/features/intercept/ClientIdentityEditor'
import { ClientUABypassCard } from '@/features/intercept/ClientUABypassCard'
import { PromptMissesTab } from '@/features/intercept/PromptMissesTab'
import type { ClientUABypass } from '@/features/intercept/types'
import { useSaveSettings, useSettings } from '@/features/settings/queries'
import { errorMessage } from '@/lib/api'
import { fill, useMessages } from '@/lib/i18n'

// ClientPromptMode 是第 6 关客户端识别的模式，同 .env 的 INTERCEPT_CLIENT_PROMPT
type ClientPromptMode = 'off' | 'observe' | 'enforce'

// readMode 返回已保存的模式，.env 中没有这一项时是默认的拦截
function readMode(values: Record<string, string>): ClientPromptMode {
  const value = values.INTERCEPT_CLIENT_PROMPT
  return value === 'off' || value === 'observe' ? value : 'enforce'
}

// ClientPromptGateSettings 是第 6 关客户端识别的面板：模式与待审清单；识别用的规则在系统提示设置的自定义规则里维护
export function ClientPromptGateSettings({
  onDirtyChange,
}: {
  onDirtyChange: (dirty: boolean) => void
}) {
  const m = useMessages('intercept')
  const config = useMessages('settings')
  const app = useMessages('app')
  const settings = useSettings()
  const save = useSaveSettings()
  const [edit, setEdit] = useState<ClientPromptMode | null>(null)
  const [uaBypassDraft, setUABypassDraft] = useState<ClientUABypass | null>(null)

  const saved = settings.data ? readMode(settings.data.values) : null
  const dirty = saved !== null && edit !== null && edit !== saved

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

  if (settings.data === undefined || saved === null) {
    return (
      <Card>
        <Loading label={app.loading} rows={4} />
      </Card>
    )
  }

  const locked = settings.data.environment.includes('INTERCEPT_CLIENT_PROMPT')
  const passthrough = settings.data.values.GEMINI_PASSTHROUGH === 'true'
  const mode = edit ?? saved
  const handleSave = () => {
    save.mutate(
      { INTERCEPT_CLIENT_PROMPT: mode },
      {
        onSuccess: () => {
          setEdit(null)
          toast({ title: m.policySaved, tone: 'success' })
        },
        onError: (err) => {
          toast({ title: fill(m.saveFailed, { message: errorMessage(err) }), tone: 'error' })
        },
      },
    )
  }

  return (
    <>
      {passthrough && <p className="text-sm text-foreground-muted">{config.standardOnly}</p>}
      <div inert={passthrough} className="flex flex-col gap-6 inert:opacity-50">
        <Card>
          <CardHeader
            icon={<ScanSearch size={18} aria-hidden />}
            title={m.clientPromptTitle}
            description={m.clientPromptDescription}
            actions={
              dirty ? (
                <div className="flex items-center gap-2">
                  <Button
                    size="sm"
                    onClick={() => {
                      setEdit(null)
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
              id="intercept-client-prompt-mode"
              label={m.clientPromptModeLabel}
              hint={m.clientPromptModeHint}
              tag={locked ? <Tag warning>{m.envLocked}</Tag> : undefined}
            >
              <Segmented
                label={m.clientPromptModeLabel}
                value={mode}
                onValueChange={(value) => {
                  if (!locked) setEdit(value)
                }}
                options={[
                  { value: 'off', label: m.clientPromptModeOff },
                  { value: 'observe', label: m.clientPromptModeObserve },
                  { value: 'enforce', label: m.clientPromptModeEnforce },
                ]}
              />
            </FormRow>
          </CardBody>
        </Card>
        <ClientUABypassCard onDraftChange={setUABypassDraft} />
        <ClientIdentityEditor uaBypassDraft={uaBypassDraft} />
        <PromptMissesTab />
      </div>
    </>
  )
}
