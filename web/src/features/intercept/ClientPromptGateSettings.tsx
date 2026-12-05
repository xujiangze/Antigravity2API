import { Link as LinkIcon, Save, ScanSearch } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Link } from 'react-router'

import { Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { FormRow } from '@/components/ui/form-row'
import { Segmented } from '@/components/ui/segmented'
import { ErrorState, Loading } from '@/components/ui/states'
import { toast } from '@/components/ui/toast'
import { PromptMissesTab } from '@/features/intercept/PromptMissesTab'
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
  const app = useMessages('app')
  const settings = useSettings()
  const save = useSaveSettings()
  const [edit, setEdit] = useState<ClientPromptMode | null>(null)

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
    <div className="flex flex-col gap-6">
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
          <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-foreground-muted">
            {m.clientPromptRulesHint}
            <Link
              to="/settings/prompt"
              className="inline-flex items-center gap-1 text-primary underline-offset-4 hover:underline"
            >
              <LinkIcon size={14} aria-hidden />
              {m.clientPromptRulesLink}
            </Link>
          </p>
        </CardBody>
      </Card>
      <PromptMissesTab />
    </div>
  )
}
