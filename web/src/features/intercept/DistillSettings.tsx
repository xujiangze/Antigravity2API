import { ChevronDown, Plus, RotateCcw, Save, Trash2, Upload } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { twMerge } from 'tailwind-merge'

import { Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { FormRow } from '@/components/ui/form-row'
import { Input, Textarea } from '@/components/ui/input'
import { Segmented } from '@/components/ui/segmented'
import { Select } from '@/components/ui/select'
import { ErrorState, Loading } from '@/components/ui/states'
import { Switch } from '@/components/ui/switch'
import { toast } from '@/components/ui/toast'
import { BatchImportDialog } from '@/features/intercept/BatchImportDialog'
import {
  useDistillConfig,
  useResetDistillConfig,
  useSaveDistillConfig,
} from '@/features/intercept/queries'
import type {
  DistillConfig,
  DistillRule,
  DistillView,
  RuleAction,
  RuleScope,
} from '@/features/intercept/types'
import { errorMessage } from '@/lib/api'
import { fill, useMessages } from '@/lib/i18n'

interface DistillDraft {
  enabled: boolean
  high_action: RuleAction
  medium_action: RuleAction
  status: number
  message: string
  min_max_tokens: number
  require_no_tools: boolean
  require_single_turn: boolean
  contest_pattern: string
  hard_text: string
  needles_text: string
  fp_text: string
  rules: DistillRule[]
}

function linesOf(text: string): string[] {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
}

function fingerprintsOf(text: string): string[] {
  return text
    .split(/\n---\n/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function toDraft(data: DistillView): DistillDraft {
  return {
    enabled: data.enabled,
    high_action: data.high_action,
    medium_action: data.medium_action,
    status: data.error.status,
    message: data.error.message,
    min_max_tokens: data.structure.min_max_tokens,
    require_no_tools: data.structure.require_no_tools,
    require_single_turn: data.structure.require_single_turn,
    contest_pattern: data.structure.contest_pattern,
    hard_text: data.hard_needles.join('\n'),
    needles_text: data.needles.join('\n'),
    fp_text: data.fingerprints.join('\n---\n'),
    rules: data.rules.map((r) => ({ ...r })),
  }
}

function ruleKey(rules: DistillRule[]): string {
  return JSON.stringify(
    rules
      .filter((r) => r.pattern.trim())
      .map((r) => ({ enabled: r.enabled, scope: r.scope, pattern: r.pattern.trim() })),
  )
}

function draftKey(d: DistillDraft): string {
  return JSON.stringify({
    enabled: d.enabled,
    high_action: d.high_action,
    medium_action: d.medium_action,
    status: d.status,
    message: d.message.trim(),
    min_max_tokens: d.min_max_tokens,
    require_no_tools: d.require_no_tools,
    require_single_turn: d.require_single_turn,
    contest_pattern: d.contest_pattern.trim(),
    hard_needles: linesOf(d.hard_text),
    needles: linesOf(d.needles_text),
    fingerprints: fingerprintsOf(d.fp_text),
    rules: ruleKey(d.rules),
  })
}

function focusSectionOf(focusRule: string | null): string | null {
  if (!focusRule) return null
  if (focusRule.startsWith('hard_needle:')) return 'hard'
  if (focusRule.startsWith('needle:')) return 'needles'
  if (focusRule.startsWith('fingerprint:')) return 'fingerprints'
  if (focusRule.startsWith('structure:')) return 'structure'
  return 'rules'
}

function FoldBlock({
  title,
  meta,
  hint,
  open,
  highlighted,
  onToggle,
  actions,
  children,
}: {
  title: string
  meta: string
  hint?: string
  open: boolean
  highlighted?: boolean
  onToggle: () => void
  actions?: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <div
      data-distill-focus={highlighted ? 'true' : undefined}
      className={twMerge(
        'overflow-hidden rounded-md border border-border bg-surface transition-colors',
        highlighted && 'border-warning bg-warning-soft/30',
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
        <button
          type="button"
          aria-expanded={open}
          onClick={onToggle}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left"
        >
          <ChevronDown
            size={16}
            aria-hidden
            className={twMerge(
              'shrink-0 text-foreground-muted transition-transform',
              !open && '-rotate-90',
            )}
          />
          <span className="text-sm font-medium text-foreground">{title}</span>
          <span className="rounded-sm bg-muted px-2 py-px text-xs text-foreground-muted tabular-nums">
            {meta}
          </span>
        </button>
        {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
      </div>
      {open && (
        <div className="border-t border-border px-4 py-3">
          {hint && <p className="mb-3 text-xs text-foreground-muted">{hint}</p>}
          {children}
        </div>
      )}
    </div>
  )
}

export function DistillSettings({
  focusRule,
  onDirtyChange,
}: {
  focusRule: string | null
  onDirtyChange: (dirty: boolean) => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const query = useDistillConfig()
  const save = useSaveDistillConfig()
  const resetAll = useResetDistillConfig()

  const [edits, setEdits] = useState<DistillDraft | null>(null)
  const [openFolds, setOpenFolds] = useState<Record<string, boolean>>({ rules: true })
  const [batchOpen, setBatchOpen] = useState(false)
  const [resetConfirmOpen, setResetConfirmOpen] = useState(false)
  const containerRef = useRef<HTMLDivElement>(null)

  const savedDraft = query.data ? toDraft(query.data) : null
  const draft = edits ?? savedDraft
  const dirty = draft !== null && savedDraft !== null && draftKey(draft) !== draftKey(savedDraft)

  useEffect(() => {
    onDirtyChange(dirty)
  }, [dirty, onDirtyChange])

  const focusedSection = focusSectionOf(focusRule)
  const focusRuleIndex =
    draft && focusRule && focusedSection === 'rules'
      ? draft.rules.findIndex((r) => r.pattern.trim() === focusRule.trim())
      : -1

  useEffect(() => {
    if (!focusRule) return
    const target =
      focusRuleIndex >= 0
        ? containerRef.current?.querySelector(`[data-distill-rule='${focusRuleIndex}']`)
        : containerRef.current?.querySelector('[data-distill-focus="true"]')
    target?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }, [focusRule, focusRuleIndex])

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
  const patch = (next: Partial<DistillDraft>) => {
    setEdits({ ...draft, ...next })
  }

  const setRule = (index: number, next: Partial<DistillRule>) => {
    patch({
      rules: draft.rules.map((item, i) => (i === index ? { ...item, ...next } : item)),
    })
  }

  const toggleFold = (key: string) => {
    setOpenFolds((prev) => ({ ...prev, [key]: !(prev[key] ?? false) }))
  }

  const handleSave = () => {
    const cleanedRules = draft.rules.filter((r) => r.pattern.trim().length > 0)
    const rulesMatchBuiltin = ruleKey(cleanedRules) === ruleKey(serverData.builtin_rules)
    const payload: DistillConfig = {
      enabled: draft.enabled,
      high_action: draft.high_action,
      medium_action: draft.medium_action,
      error: {
        status: draft.status,
        message: draft.message.trim(),
      },
      structure: {
        min_max_tokens: draft.min_max_tokens,
        require_no_tools: draft.require_no_tools,
        require_single_turn: draft.require_single_turn,
        contest_pattern: draft.contest_pattern.trim(),
      },
      hard_needles: linesOf(draft.hard_text),
      needles: linesOf(draft.needles_text),
      fingerprints: fingerprintsOf(draft.fp_text),
      rules: rulesMatchBuiltin ? null : cleanedRules,
    }
    save.mutate(payload, {
      onSuccess: () => {
        setEdits(null)
        toast({ title: m.distillSaved, tone: 'success' })
      },
      onError: (err) => {
        toast({ title: fill(m.saveFailed, { message: errorMessage(err) }), tone: 'error' })
      },
    })
  }

  const handleResetFactory = () => {
    resetAll.mutate(undefined, {
      onSuccess: () => {
        setEdits(null)
        setResetConfirmOpen(false)
        toast({ title: m.distillResetDone, tone: 'success' })
      },
      onError: (err) => {
        toast({ title: fill(m.actionFailed, { message: errorMessage(err) }), tone: 'error' })
      },
    })
  }

  const enabledRuleCount = draft.rules.filter((r) => r.enabled && r.pattern.trim()).length
  const hardCount = linesOf(draft.hard_text).length
  const needleCount = linesOf(draft.needles_text).length
  const fpCount = fingerprintsOf(draft.fp_text).length

  return (
    <div ref={containerRef} className="flex flex-col gap-4">
      <Card>
        <CardHeader
          title={m.distillTitle}
          description={m.distillDescription}
          actions={
            <div className="flex flex-wrap items-center gap-2">
              {serverData.rules_customized && <Tag warning>{m.customizedTag}</Tag>}
              <Button
                size="sm"
                onClick={() => {
                  setResetConfirmOpen(true)
                }}
              >
                <RotateCcw size={14} aria-hidden />
                {m.restoreFactory}
              </Button>
            </div>
          }
        />
        <CardBody className="flex flex-col gap-6">
          <div className="flex flex-col">
            <FormRow id="distill-enabled" label={m.distillEnabledLabel} hint={m.distillEnabledHint}>
              <Switch
                id="distill-enabled"
                checked={draft.enabled}
                onCheckedChange={(checked) => {
                  patch({ enabled: checked })
                }}
              />
            </FormRow>

            <FormRow
              id="distill-high-action"
              label={m.distillHighActionLabel}
              hint={m.distillHighActionHint}
            >
              <Segmented<RuleAction>
                label={m.distillHighActionLabel}
                value={draft.high_action}
                onValueChange={(value) => {
                  patch({ high_action: value })
                }}
                options={[
                  { value: 'ban', label: m.actionBan },
                  { value: 'strike', label: m.actionStrike },
                ]}
              />
            </FormRow>

            <FormRow
              id="distill-medium-action"
              label={m.distillMediumActionLabel}
              hint={m.distillMediumActionHint}
            >
              <Segmented<RuleAction>
                label={m.distillMediumActionLabel}
                value={draft.medium_action}
                onValueChange={(value) => {
                  patch({ medium_action: value })
                }}
                options={[
                  { value: 'strike', label: m.actionStrike },
                  { value: 'ban', label: m.actionBan },
                ]}
              />
            </FormRow>
          </div>

          <div
            data-distill-focus={focusedSection === 'structure' ? 'true' : undefined}
            className={twMerge(
              'flex flex-col rounded-md border border-border px-4',
              focusedSection === 'structure' && 'border-warning bg-warning-soft/30',
            )}
          >
            <div className="py-3">
              <h3 className="text-sm font-semibold text-foreground">{m.distillStructureTitle}</h3>
              <p className="text-xs text-foreground-muted">{m.distillStructureHint}</p>
            </div>
            <FormRow
              id="distill-no-tools"
              label={m.distillRequireNoToolsLabel}
              hint={m.distillRequireNoToolsHint}
            >
              <Switch
                id="distill-no-tools"
                checked={draft.require_no_tools}
                onCheckedChange={(checked) => {
                  patch({ require_no_tools: checked })
                }}
              />
            </FormRow>
            <FormRow
              id="distill-single-turn"
              label={m.distillRequireSingleTurnLabel}
              hint={m.distillRequireSingleTurnHint}
            >
              <Switch
                id="distill-single-turn"
                checked={draft.require_single_turn}
                onCheckedChange={(checked) => {
                  patch({ require_single_turn: checked })
                }}
              />
            </FormRow>
            <FormRow
              id="distill-min-tokens"
              label={m.distillMinTokensLabel}
              hint={m.distillMinTokensHint}
            >
              <Input
                id="distill-min-tokens"
                type="number"
                min={1}
                className="w-[140px] font-mono tabular-nums"
                value={draft.min_max_tokens}
                onChange={(event) => {
                  const n = Number(event.target.value)
                  if (Number.isFinite(n) && n > 0) {
                    patch({ min_max_tokens: Math.floor(n) })
                  }
                }}
              />
            </FormRow>
            <FormRow
              id="distill-contest-pattern"
              label={m.distillContestPatternLabel}
              hint={m.distillContestPatternHint}
            >
              <Input
                id="distill-contest-pattern"
                className="font-mono text-xs"
                value={draft.contest_pattern}
                onChange={(event) => {
                  patch({ contest_pattern: event.target.value })
                }}
              />
            </FormRow>
          </div>

          <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1">
              <h3 className="text-sm font-semibold text-foreground">{m.distillRulesGroupTitle}</h3>
              <p className="text-xs text-foreground-muted">{m.distillRulesGroupHint}</p>
            </div>

            <FoldBlock
              title={m.distillHardNeedlesTitle}
              meta={fill(m.itemCount, { count: hardCount })}
              hint={m.distillHardNeedlesHint}
              open={(openFolds.hard ?? false) || focusedSection === 'hard'}
              highlighted={focusedSection === 'hard'}
              onToggle={() => {
                toggleFold('hard')
              }}
            >
              <Textarea
                aria-label={m.distillHardNeedlesTitle}
                rows={5}
                className="font-mono text-xs"
                value={draft.hard_text}
                onChange={(event) => {
                  patch({ hard_text: event.target.value })
                }}
              />
            </FoldBlock>

            <FoldBlock
              title={m.distillRegexTitle}
              meta={fill(m.enabledRatio, { enabled: enabledRuleCount, total: draft.rules.length })}
              hint={m.distillRegexHint}
              open={(openFolds.rules ?? true) || focusedSection === 'rules'}
              highlighted={focusedSection === 'rules' && focusRuleIndex < 0}
              onToggle={() => {
                toggleFold('rules')
              }}
              actions={
                <>
                  <Button
                    size="sm"
                    onClick={() => {
                      setOpenFolds((prev) => ({ ...prev, rules: true }))
                      patch({
                        rules: [...draft.rules, { enabled: true, scope: 'all', pattern: '' }],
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
                </>
              }
            >
              {draft.rules.length === 0 ? (
                <p className="py-4 text-sm text-foreground-muted">{m.emptyRuleList}</p>
              ) : (
                <ul className="max-h-[420px] divide-y divide-border overflow-y-auto rounded-md border border-border">
                  {draft.rules.map((rule, index) => (
                    <li
                      key={index}
                      data-distill-rule={index}
                      className={twMerge(
                        'flex flex-wrap items-center gap-2 px-3 py-2 transition-colors sm:flex-nowrap',
                        index === focusRuleIndex && 'bg-warning-soft',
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
                      <Input
                        aria-label={m.colPattern}
                        className="h-control-sm min-w-[180px] flex-1 font-mono text-xs"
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
            </FoldBlock>

            <FoldBlock
              title={m.distillNeedlesTitle}
              meta={fill(m.itemCount, { count: needleCount })}
              hint={m.distillNeedlesHint}
              open={(openFolds.needles ?? false) || focusedSection === 'needles'}
              highlighted={focusedSection === 'needles'}
              onToggle={() => {
                toggleFold('needles')
              }}
            >
              <Textarea
                aria-label={m.distillNeedlesTitle}
                rows={6}
                className="font-mono text-xs"
                value={draft.needles_text}
                onChange={(event) => {
                  patch({ needles_text: event.target.value })
                }}
              />
            </FoldBlock>

            <FoldBlock
              title={m.distillFingerprintsTitle}
              meta={fill(m.itemCount, { count: fpCount })}
              hint={m.distillFingerprintsHint}
              open={(openFolds.fingerprints ?? false) || focusedSection === 'fingerprints'}
              highlighted={focusedSection === 'fingerprints'}
              onToggle={() => {
                toggleFold('fingerprints')
              }}
            >
              <Textarea
                aria-label={m.distillFingerprintsTitle}
                rows={6}
                className="font-mono text-xs"
                value={draft.fp_text}
                onChange={(event) => {
                  patch({ fp_text: event.target.value })
                }}
              />
            </FoldBlock>
          </div>

          <div className="flex flex-col rounded-md border border-border px-4">
            <div className="py-3">
              <h3 className="text-sm font-semibold text-foreground">{m.distillResponseTitle}</h3>
              <p className="text-xs text-foreground-muted">{m.distillResponseHint}</p>
            </div>
            <FormRow id="distill-status" label={m.distillStatusLabel} hint={m.distillStatusHint}>
              <Input
                id="distill-status"
                type="number"
                min={400}
                max={599}
                className="w-[120px] font-mono tabular-nums"
                value={draft.status}
                onChange={(event) => {
                  const n = Number(event.target.value)
                  if (Number.isFinite(n)) {
                    patch({ status: Math.floor(n) })
                  }
                }}
              />
            </FormRow>
            <FormRow id="distill-message" label={m.distillMessageLabel} hint={m.distillMessageHint}>
              <Input
                id="distill-message"
                value={draft.message}
                onChange={(event) => {
                  patch({ message: event.target.value })
                }}
              />
            </FormRow>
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
        showCategoryAndAction={false}
        onImport={(items) => {
          setOpenFolds((prev) => ({ ...prev, rules: true }))
          patch({
            rules: [
              ...draft.rules,
              ...items.map((item) => ({
                enabled: true,
                scope: item.scope,
                pattern: item.pattern,
              })),
            ],
          })
        }}
      />

      <Dialog open={resetConfirmOpen} onOpenChange={setResetConfirmOpen}>
        <DialogContent
          title={m.restoreFactoryTitle}
          description={m.restoreFactoryDescription}
          closeLabel={app.closeDialog}
          footer={
            <>
              <Button
                size="sm"
                onClick={() => {
                  setResetConfirmOpen(false)
                }}
              >
                {m.cancel}
              </Button>
              <Button
                variant="primary"
                size="sm"
                loading={resetAll.isPending}
                onClick={handleResetFactory}
              >
                {m.restoreFactoryConfirm}
              </Button>
            </>
          }
        >
          <p className="text-sm text-foreground-muted">{m.restoreFactoryDetail}</p>
        </DialogContent>
      </Dialog>
    </div>
  )
}
