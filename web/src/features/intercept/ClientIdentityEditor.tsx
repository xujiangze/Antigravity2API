import { FlaskConical, Plus, Save, Trash2 } from 'lucide-react'
import { useState } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/callout'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { Input, Textarea } from '@/components/ui/input'
import { ErrorState, Loading } from '@/components/ui/states'
import { toast } from '@/components/ui/toast'
import {
  useClientIdentities,
  useSaveClientIdentities,
  useTestClientIdentities,
} from '@/features/intercept/queries'
import type { ClientIdentity, ClientUABypass } from '@/features/intercept/types'
import { errorMessage } from '@/lib/api'
import { fill, useMessages } from '@/lib/i18n'

// ClientIdentityEditor 维护客户端身份白名单：每条为客户端名称与完整身份句，保存后对新请求立即生效
export function ClientIdentityEditor({ uaBypassDraft }: { uaBypassDraft?: ClientUABypass | null }) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const query = useClientIdentities()
  const save = useSaveClientIdentities()
  const test = useTestClientIdentities()
  // draft 只在当前数据版本上覆盖编辑内容，重新读取后回到服务端保存的列表
  const [draft, setDraft] = useState<{ key: number; rows: ClientIdentity[] } | null>(null)
  const [system, setSystem] = useState('')
  const [userAgent, setUserAgent] = useState('')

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
        <Loading label={app.loading} rows={5} />
      </Card>
    )
  }

  const rows = draft?.key === query.dataUpdatedAt ? draft.rows : query.data.identities
  const setRows = (next: ClientIdentity[]) => {
    setDraft({ key: query.dataUpdatedAt, rows: next })
  }

  const update = (index: number, patch: Partial<ClientIdentity>) => {
    setRows(rows.map((item, position) => (position === index ? { ...item, ...patch } : item)))
  }

  const submit = () => {
    save.mutate(rows, {
      onSuccess: () => {
        setDraft(null)
        toast({ title: m.identitiesSaved, tone: 'success' })
      },
      onError: (err) => {
        toast({ title: fill(m.saveFailed, { message: errorMessage(err) }), tone: 'error' })
      },
    })
  }

  const effectiveBypass = uaBypassDraft ?? query.data.ua_bypass

  return (
    <Card>
      <CardHeader
        title={m.clientIdentitiesTitle}
        description={m.clientIdentitiesDescription}
        actions={
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              onClick={() => {
                setRows([...rows, { name: '', sentence: '' }])
              }}
            >
              <Plus size={15} aria-hidden />
              {m.identityAdd}
            </Button>
            <Button variant="primary" size="sm" loading={save.isPending} onClick={submit}>
              <Save size={15} aria-hidden />
              {m.identitySave}
            </Button>
          </div>
        }
      />
      <CardBody className="flex flex-col gap-4">
        <p className="text-sm text-foreground-muted">
          {query.data.customized ? m.identityCustomized : m.identityUsingDefaults}
        </p>
        {rows.length === 0 ? (
          <Callout tone="warning">{m.identityEmptyHint}</Callout>
        ) : (
          rows.map((row, index) => (
            <div key={index} className="flex flex-col gap-2 rounded-md border border-border p-3">
              <div className="flex items-center gap-2">
                <Input
                  aria-label={m.identityName}
                  placeholder={m.identityName}
                  value={row.name}
                  onChange={(event) => {
                    update(index, { name: event.target.value })
                  }}
                />
                <Button
                  size="sm"
                  aria-label={m.identityRemove}
                  onClick={() => {
                    setRows(rows.filter((_, position) => position !== index))
                  }}
                >
                  <Trash2 size={14} aria-hidden />
                  {m.identityRemove}
                </Button>
              </div>
              <Input
                className="font-mono text-xs"
                aria-label={m.identitySentence}
                placeholder={m.identitySentence}
                value={row.sentence}
                onChange={(event) => {
                  update(index, { sentence: event.target.value })
                }}
              />
            </div>
          ))
        )}

        <div className="flex flex-col gap-2 border-t border-border pt-4">
          <label htmlFor="identity-test-ua" className="text-xs font-medium text-foreground-muted">
            {m.identityTestUserAgentLabel}
          </label>
          <Input
            id="identity-test-ua"
            className="font-mono text-xs"
            placeholder={m.identityTestUserAgentPlaceholder}
            value={userAgent}
            onChange={(event) => {
              setUserAgent(event.target.value)
            }}
          />
          <label htmlFor="identity-test" className="text-xs font-medium text-foreground-muted">
            {m.identityTestLabel}
          </label>
          <Textarea
            id="identity-test"
            rows={3}
            className="font-mono text-xs"
            placeholder={m.identityTestPlaceholder}
            value={system}
            onChange={(event) => {
              setSystem(event.target.value)
            }}
          />
          <Button
            size="sm"
            className="w-fit"
            loading={test.isPending}
            onClick={() => {
              test.mutate({
                system,
                ...(userAgent.trim() ? { user_agent: userAgent.trim() } : {}),
                identities: rows,
                ua_bypass: effectiveBypass,
              })
            }}
          >
            <FlaskConical size={14} aria-hidden />
            {m.identityTestRun}
          </Button>
          {test.isError && (
            <Callout tone="error">
              {fill(m.actionFailed, { message: errorMessage(test.error) })}
            </Callout>
          )}
          {test.data !== undefined && (
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <Badge tone={test.data.admitted ? 'success' : 'warning'}>
                {test.data.ua_bypassed
                  ? m.identityTestBypassed
                  : test.data.matched
                    ? m.identityTestMatched
                    : m.identityTestUnmatched}
              </Badge>
              {test.data.matched && (
                <span className="font-mono text-xs break-all text-foreground-muted">
                  {test.data.identity.name}
                </span>
              )}
              {test.data.trigger_keyword && (
                <span className="text-xs text-foreground-muted">
                  {fill(m.identityTestTriggeredFallback, { keyword: test.data.trigger_keyword })}
                </span>
              )}
            </div>
          )}
        </div>
      </CardBody>
    </Card>
  )
}
