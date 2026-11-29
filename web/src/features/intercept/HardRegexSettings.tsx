import { Plus, RotateCcw, Save, Trash2, Upload } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { twMerge } from 'tailwind-merge'

import { Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { FormRow } from '@/components/ui/form-row'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { ErrorState, Loading } from '@/components/ui/states'
import { Switch } from '@/components/ui/switch'
import { toast } from '@/components/ui/toast'
import { BatchImportDialog } from '@/features/intercept/BatchImportDialog'
import { useHardRegexConfig, useSaveHardRegexConfig } from '@/features/intercept/queries'
import type {
  HardRegexCategory,
  HardRegexConfig,
  HardRegexRule,
  HardRegexView,
  RuleAction,
  RuleScope,
} from '@/features/intercept/types'
import { errorMessage } from '@/lib/api'
import { fill, useMessages } from '@/lib/i18n'

interface HardRegexDraft {
  enabled: boolean
  strip_reminders: boolean
  expand_base64: boolean
  rules: HardRegexRule[]
}

function toDraft(data: HardRegexView): HardRegexDraft {
  return {
    enabled: data.enabled,
    strip_reminders: data.strip_reminders,
    expand_base64: data.expand_base64,
    rules: data.rules.map((r) => ({ ...r })),
  }
}

function ruleKey(rules: HardRegexRule[]): string {
  return JSON.stringify(
    rules
      .filter((r) => r.pattern.trim())
      .map((r) => ({
        enabled: r.enabled,
        category: r.category,
        scope: r.scope,
        action: r.action,
        pattern: r.pattern.trim(),
      })),
  )
}

function draftDiffers(a: HardRegexDraft, b: HardRegexDraft): boolean {
  return (
    a.enabled !== b.enabled ||
    a.strip_reminders !== b.strip_reminders ||
    a.expand_base64 !== b.expand_base64 ||
    ruleKey(a.rules) !== ruleKey(b.rules)
  )
}

export function HardRegexSettings({
  focusRule,
  onDirtyChange,
}: {
  focusRule: string | null
  onDirtyChange: (dirty: boolean) => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const query = useHardRegexConfig()
  const save = useSaveHardRegexConfig()

  const [edits, setEdits] = useState<HardRegexDraft | null>(null)
  const [batchOpen, setBatchOpen] = useState(false)
  const listRef = useRef<HTMLUListElement>(null)

  const savedDraft = query.data ? toDraft(query.data) : null
  const draft = edits ?? savedDraft
  const dirty = draft !== null && savedDraft !== null && draftDiffers(draft, savedDraft)

  useEffect(() => {
    onDirtyChange(dirty)
  }, [dirty, onDirtyChange])

  const focusIndex =
    draft && focusRule ? draft.rules.findIndex((r) => r.pattern.trim() === focusRule.trim()) : -1

  useEffect(() => {
    if (focusIndex < 0) return
    listRef.current
      ?.querySelector(`[data-hard-rule='${focusIndex}']`)
      ?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }, [focusIndex, focusRule])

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

  if (!query.data || !draft) {
    return (
      <Card>
        <Loading label={app.loading} rows={6} />
      </Card>
    )
  }

  const serverData = query.data
  const patch = (next: Partial<HardRegexDraft>) => {
    setEdits({ ...draft, ...next })
  }

  const setRule = (index: number, next: Partial<HardRegexRule>) => {
    patch({
      rules: draft.rules.map((item, i) => (i === index ? { ...item, ...next } : item)),
    })
  }

  const handleSave = () => {
    const cleaned = draft.rules.filter((r) => r.pattern.trim().length > 0)
    const matchesBuiltin = ruleKey(cleaned) === ruleKey(serverData.builtin_rules)
    const payload: HardRegexConfig = {
      enabled: draft.enabled,
      strip_reminders: draft.strip_reminders,
      expand_base64: draft.expand_base64,
      rules: matchesBuiltin ? null : cleaned,
    }
    save.mutate(payload, {
      onSuccess: () => {
        setEdits(null)
        toast({ title: m.hardRegexSaved, tone: 'success' })
      },
      onError: (err) => {
        toast({ title: fill(m.saveFailed, { message: errorMessage(err) }), tone: 'error' })
      },
    })
  }

  const enabledCount = draft.rules.filter((r) => r.enabled && r.pattern.trim()).length

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader
          title={m.hardRegexTitle}
          description={m.hardRegexDescription}
          actions={serverData.rules_customized ? <Tag warning>{m.customizedTag}</Tag> : undefined}
        />
        <CardBody className="flex flex-col gap-6">
          <div className="flex flex-col">
            <FormRow
              id="hard-regex-enabled"
              label={m.hardRegexEnabledLabel}
              hint={m.hardRegexEnabledHint}
            >
              <Switch
                id="hard-regex-enabled"
                checked={draft.enabled}
                onCheckedChange={(checked) => {
                  patch({ enabled: checked })
                }}
              />
            </FormRow>
            <FormRow
              id="hard-regex-strip-reminders"
              label={m.stripRemindersLabel}
              hint={m.stripRemindersHint}
            >
              <Switch
                id="hard-regex-strip-reminders"
                checked={draft.strip_reminders}
                onCheckedChange={(checked) => {
                  patch({ strip_reminders: checked })
                }}
              />
            </FormRow>
            <FormRow
              id="hard-regex-expand-base64"
              label={m.expandBase64Label}
              hint={m.expandBase64Hint}
            >
              <Switch
                id="hard-regex-expand-base64"
                checked={draft.expand_base64}
                onCheckedChange={(checked) => {
                  patch({ expand_base64: checked })
                }}
              />
            </FormRow>
          </div>

          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h3 className="text-sm font-semibold text-foreground">{m.hardRegexRulesTitle}</h3>
                <p className="text-xs text-foreground-muted">
                  {fill(m.hardRegexRulesHint, {
                    enabled: enabledCount,
                    total: draft.rules.length,
                  })}
                </p>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  onClick={() => {
                    patch({
                      rules: [
                        ...draft.rules,
                        {
                          enabled: true,
                          category: 'custom',
                          scope: 'all',
                          action: 'strike',
                          pattern: '',
                        },
                      ],
                    })
                  }}
                >
                  <Plus size={14} aria-hidden />
                  {m.addRule}
                </Button>
                <Button
                  size="sm"
                  onClick={() => {
                    setBatchOpen(true)
                  }}
                >
                  <Upload size={14} aria-hidden />
                  {m.batchImport}
                </Button>
                <Button
                  size="sm"
                  onClick={() => {
                    patch({ rules: serverData.builtin_rules.map((r) => ({ ...r })) })
                  }}
                >
                  <RotateCcw size={14} aria-hidden />
                  {m.restoreBuiltin}
                </Button>
              </div>
            </div>

            {draft.rules.length === 0 ? (
              <p className="rounded-md border border-border px-4 py-6 text-sm text-foreground-muted">
                {m.emptyRuleList}
              </p>
            ) : (
              <ul
                ref={listRef}
                className="max-h-[460px] divide-y divide-border overflow-y-auto rounded-md border border-border"
              >
                {draft.rules.map((rule, index) => (
                  <li
                    key={index}
                    data-hard-rule={index}
                    className={twMerge(
                      'flex flex-wrap items-center gap-2 px-3 py-2 transition-colors lg:flex-nowrap',
                      index === focusIndex && 'bg-warning-soft',
                      !rule.enabled && 'opacity-60',
                    )}
                  >
                    <Switch
                      checked={rule.enabled}
                      aria-label={m.toggleRule}
                      onCheckedChange={(checked) => {
                        setRule(index, { enabled: checked })
                      }}
                    />
                    <Select<HardRegexCategory>
                      size="sm"
                      label={m.colCategory}
                      className="w-[104px] shrink-0"
                      value={rule.category}
                      onValueChange={(category) => {
                        setRule(index, { category })
                      }}
                      options={[
                        { value: 'jailbreak', label: m.catJailbreak },
                        { value: 'crack', label: m.catCrack },
                        { value: 'nsfw', label: m.catNsfw },
                        { value: 'custom', label: m.catCustom },
                      ]}
                    />
                    <Select<RuleScope>
                      size="sm"
                      label={m.colScope}
                      className="w-[104px] shrink-0"
                      value={rule.scope}
                      onValueChange={(scope) => {
                        setRule(index, { scope })
                      }}
                      options={[
                        { value: 'all', label: m.scopeAll },
                        { value: 'user', label: m.scopeUser },
                        { value: 'system', label: m.scopeSystem },
                      ]}
                    />
                    <Select<RuleAction>
                      size="sm"
                      label={m.colAction}
                      className="w-[112px] shrink-0"
                      value={rule.action}
                      onValueChange={(action) => {
                        setRule(index, { action })
                      }}
                      options={[
                        { value: 'strike', label: m.actionStrike },
                        { value: 'ban', label: m.actionBan },
                      ]}
                    />
                    <Input
                      aria-label={m.colPattern}
                      className="h-control-sm min-w-[200px] flex-1 font-mono text-xs"
                      value={rule.pattern}
                      placeholder={m.patternPlaceholder}
                      onChange={(event) => {
                        setRule(index, { pattern: event.target.value })
                      }}
                    />
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={m.deleteRule}
                      onClick={() => {
                        patch({ rules: draft.rules.filter((_, i) => i !== index) })
                      }}
                    >
                      <Trash2 size={15} aria-hidden />
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </div>

          {dirty && (
            <div className="sticky bottom-4 z-10 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-primary-border bg-surface px-4 py-3 shadow-raised">
              <span className="text-sm font-medium text-foreground">{m.unsavedChanges}</span>
              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  onClick={() => {
                    setEdits(null)
                  }}
                >
                  {m.discardChanges}
                </Button>
                <Button variant="primary" size="sm" loading={save.isPending} onClick={handleSave}>
                  <Save size={15} aria-hidden />
                  {m.saveChanges}
                </Button>
              </div>
            </div>
          )}
        </CardBody>
      </Card>

      <BatchImportDialog
        open={batchOpen}
        onOpenChange={setBatchOpen}
        showCategoryAndAction
        onImport={(items) => {
          patch({
            rules: [
              ...draft.rules,
              ...items.map((item) => ({
                enabled: true,
                category: item.category,
                scope: item.scope,
                action: item.action,
                pattern: item.pattern,
              })),
            ],
          })
        }}
      />
    </div>
  )
}
