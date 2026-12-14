import { FlaskConical } from 'lucide-react'
import { useState } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/callout'
import { Checkbox } from '@/components/ui/checkbox'
import { CopyButton } from '@/components/ui/copy-button'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { ErrorState, Loading } from '@/components/ui/states'
import { toast } from '@/components/ui/toast'
import { useAllowPromptMiss, usePromptMiss, useTestPromptMiss } from '@/features/intercept/queries'
import { errorMessage } from '@/lib/api'
import { fill, useMessages } from '@/lib/i18n'

// longOnes 返回去掉首尾空白后超过 10 个字符的句子：命中文字超过 10 个字符才算识别，更短的选了也放行不了
function longOnes(sentences: string[]) {
  return sentences.filter((sentence) => Array.from(sentence.trim()).length > 10)
}

// AllowPromptMissDialog 放行一份被拦下的客户端系统提示：查看全文，挑一句或自己写一句加进自定义规则，试算通过后保存；fingerprint 为空时关闭
export function AllowPromptMissDialog({
  fingerprint,
  onClose,
}: {
  fingerprint: string | null
  onClose: () => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  return (
    <Dialog
      open={fingerprint !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent
        width="detail"
        title={m.allowTitle}
        description={m.allowDescription}
        closeLabel={app.closeDialog}
      >
        {fingerprint !== null && (
          <AllowPromptMissForm key={fingerprint} fingerprint={fingerprint} onDone={onClose} />
        )}
      </DialogContent>
    </Dialog>
  )
}

// AllowPromptMissForm 是对话框的内容：换一条记录时整体重建，勾选、试算与名称回到初始状态
function AllowPromptMissForm({ fingerprint, onDone }: { fingerprint: string; onDone: () => void }) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const miss = usePromptMiss(fingerprint)
  const test = useTestPromptMiss()
  const allow = useAllowPromptMiss()
  // picked 为空值表示还没动过勾选：默认只勾开头第一句够长的句子
  const [picked, setPicked] = useState<string[] | null>(null)
  const [custom, setCustom] = useState('')
  const [label, setLabel] = useState('')

  const candidates = longOnes(miss.data?.sentences ?? [])
  const selected = picked ?? candidates.slice(0, 1)
  const sentences = [...selected, ...longOnes([custom])]
  // tested 表示试算结果对应的就是当前选中的句子
  const tested =
    test.variables?.sentences.join('\n') === sentences.join('\n') && test.data !== undefined
  const recognized = tested && test.data.recognized
  // already 表示这份系统提示按当前白名单已经获准，不必再加入
  const already = miss.data?.recognized === true
  const frozen = already
  const canConfirm = recognized && !frozen && !allow.isPending

  return (
    <div className="flex flex-col gap-4">
      {miss.isError ? (
        <ErrorState
          title={m.loadFailed}
          error={miss.error}
          retryLabel={app.retry}
          onRetry={() => {
            void miss.refetch()
          }}
        />
      ) : miss.data === undefined ? (
        <Loading label={app.loading} rows={6} />
      ) : (
        <>
          <div className="flex flex-col gap-1">
            <div className="flex items-center justify-between gap-2">
              <label
                htmlFor="allow-prompt-text"
                className="text-xs font-medium text-foreground-muted"
              >
                {m.allowFullPrompt}
              </label>
              <CopyButton value={miss.data.text} label={m.allowCopy} copiedLabel={m.allowCopied} />
            </div>
            <pre
              id="allow-prompt-text"
              className="max-h-[16rem] leading-normal overflow-auto rounded-md border border-border bg-muted px-3 py-2 font-mono text-xs break-words whitespace-pre-wrap"
            >
              {miss.data.text || '—'}
            </pre>
          </div>

          {already && <Callout tone="muted">{m.allowAlreadyRecognized}</Callout>}

          <fieldset disabled={frozen} className="flex flex-col gap-2">
            <legend className="text-xs font-medium text-foreground-muted">{m.allowPick}</legend>
            {candidates.length === 0 && (
              <p className="text-sm text-foreground-muted">{m.allowNoCandidate}</p>
            )}
            {candidates.map((sentence) => (
              <label
                key={sentence}
                className="flex cursor-pointer items-start gap-2 rounded-md border border-border bg-surface px-3 py-2 text-xs hover:bg-hover"
              >
                <Checkbox
                  className="mt-1"
                  checked={selected.includes(sentence)}
                  onCheckedChange={(checked) => {
                    setPicked(
                      checked === true
                        ? [...selected, sentence]
                        : selected.filter((item) => item !== sentence),
                    )
                  }}
                />
                <span className="min-w-0 font-mono break-all text-foreground">{sentence}</span>
              </label>
            ))}
            <Input
              className="font-mono text-xs"
              aria-label={m.allowCustom}
              value={custom}
              placeholder={m.allowCustomPlaceholder}
              onChange={(event) => {
                setCustom(event.target.value)
              }}
            />
          </fieldset>

          <div className="flex flex-col gap-1">
            <label htmlFor="allow-label" className="text-xs font-medium text-foreground-muted">
              {m.allowLabel}
            </label>
            <Input
              id="allow-label"
              value={label}
              placeholder={m.allowLabelPlaceholder}
              onChange={(event) => {
                setLabel(event.target.value)
              }}
            />
          </div>

          <div className="flex flex-col gap-2">
            <Button
              size="sm"
              className="w-fit"
              loading={test.isPending}
              disabled={frozen || sentences.length === 0}
              onClick={() => {
                test.mutate({ fingerprint, sentences })
              }}
            >
              <FlaskConical size={14} aria-hidden />
              {m.allowTest}
            </Button>
            {test.isError && (
              <Callout tone="error">
                {fill(m.actionFailed, { message: errorMessage(test.error) })}
              </Callout>
            )}
            {tested && (
              <Badge tone={recognized ? 'success' : 'warning'}>
                {recognized ? m.allowTestRecognized : m.allowTestUnrecognized}
              </Badge>
            )}
          </div>

          <div className="flex justify-end gap-2 border-t border-border pt-4">
            <Button size="sm" onClick={onDone}>
              {m.cancel}
            </Button>
            <Button
              variant="primary"
              size="sm"
              loading={allow.isPending}
              disabled={!canConfirm}
              onClick={() => {
                allow.mutate(
                  {
                    fingerprint,
                    sentences,
                    ...(label.trim() ? { label: label.trim() } : {}),
                  },
                  {
                    onSuccess: (result) => {
                      toast({
                        title: result.recognized ? m.allowDoneRecognized : m.allowDone,
                        tone: 'success',
                      })
                      onDone()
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
              {m.allowConfirm}
            </Button>
          </div>
        </>
      )}
    </div>
  )
}
