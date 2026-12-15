import { RotateCcw, Save, ShieldCheck } from 'lucide-react'
import { useState } from 'react'

import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/callout'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { FormRow } from '@/components/ui/form-row'
import { Textarea } from '@/components/ui/input'
import { ErrorState, Loading } from '@/components/ui/states'
import { Switch } from '@/components/ui/switch'
import { toast } from '@/components/ui/toast'
import { useClientIdentities, useSaveClientUABypass } from '@/features/intercept/queries'
import type { ClientUABypass } from '@/features/intercept/types'
import { errorMessage } from '@/lib/api'
import { fill, useMessages } from '@/lib/i18n'

function parseKeywords(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0)
}

function sameKeywords(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((item, index) => item === b[index])
}

// ClientUABypassCard 管理准入 UA 豁免的开关与豁免触发词，独立保存而不覆盖未保存的白名单草稿
export function ClientUABypassCard({
  onDraftChange,
}: {
  onDraftChange: (draft: ClientUABypass | null) => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const query = useClientIdentities()
  const save = useSaveClientUABypass()
  const [draft, setDraft] = useState<{ key: number; enabled: boolean; text: string } | null>(null)

  if (query.isError) {
    return (
      <Card>
        <ErrorState
          title={m.loadFailed}
          error={query.error}
          retryLabel={app.retry}
          onRetry={() => {
            void query.refetch()
          }}
        />
      </Card>
    )
  }

  if (query.data === undefined) {
    return (
      <Card>
        <Loading label={app.loading} rows={4} />
      </Card>
    )
  }

  const saved = query.data.ua_bypass
  const defaults = query.data.ua_bypass_defaults
  const activeDraft = draft?.key === query.dataUpdatedAt ? draft : null
  const enabled = activeDraft ? activeDraft.enabled : saved.enabled
  const text = activeDraft ? activeDraft.text : saved.keywords.join('\n')
  const keywords = parseKeywords(text)
  const isDefaultKeywords = sameKeywords(keywords, defaults)

  const updateDraft = (nextEnabled: boolean, nextText: string) => {
    setDraft({ key: query.dataUpdatedAt, enabled: nextEnabled, text: nextText })
    onDraftChange({ enabled: nextEnabled, keywords: parseKeywords(nextText) })
  }

  const handleReset = () => {
    updateDraft(enabled, defaults.join('\n'))
  }

  const handleSave = () => {
    save.mutate(
      { enabled, keywords },
      {
        onSuccess: () => {
          setDraft(null)
          onDraftChange(null)
          toast({ title: m.uaBypassSaved, tone: 'success' })
        },
        onError: (err) => {
          toast({ title: fill(m.saveFailed, { message: errorMessage(err) }), tone: 'error' })
        },
      },
    )
  }

  return (
    <Card>
      <CardHeader
        icon={<ShieldCheck size={18} aria-hidden />}
        title={m.uaBypassTitle}
        description={m.uaBypassDescription}
        actions={
          <div className="flex items-center gap-2">
            <Button size="sm" disabled={isDefaultKeywords} onClick={handleReset}>
              <RotateCcw size={14} aria-hidden />
              {m.uaBypassResetDefault}
            </Button>
            <Button variant="primary" size="sm" loading={save.isPending} onClick={handleSave}>
              <Save size={15} aria-hidden />
              {m.uaBypassSave}
            </Button>
          </div>
        }
      />
      <CardBody className="flex flex-col gap-4">
        <FormRow
          id="intercept-ua-bypass-enabled"
          label={m.uaBypassEnabledLabel}
          hint={m.uaBypassEnabledHint}
        >
          <Switch
            id="intercept-ua-bypass-enabled"
            checked={enabled}
            onCheckedChange={(checked) => {
              updateDraft(checked, text)
            }}
          />
        </FormRow>

        <div className="flex flex-col gap-2 border-t border-border pt-4">
          <label
            htmlFor="intercept-ua-bypass-keywords"
            className="text-sm font-medium text-foreground"
          >
            {m.uaBypassKeywordsLabel}
          </label>
          <p className="text-xs text-foreground-muted">{m.uaBypassKeywordsHint}</p>
          <Textarea
            id="intercept-ua-bypass-keywords"
            rows={4}
            className="font-mono text-xs"
            placeholder={m.uaBypassKeywordsPlaceholder}
            value={text}
            onChange={(event) => {
              updateDraft(enabled, event.target.value)
            }}
          />
          <p className="text-xs text-foreground-muted">
            {query.data.ua_bypass_customized ? m.uaBypassCustomized : m.uaBypassUsingDefaults}
          </p>
          {keywords.length === 0 && <Callout tone="warning">{m.uaBypassEmptyHint}</Callout>}
        </div>
      </CardBody>
    </Card>
  )
}
