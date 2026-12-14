import { ChevronDown, Plus, RotateCcw, Save, Trash2 } from 'lucide-react'
import { type ReactNode, useEffect, useRef, useState } from 'react'
import { twMerge } from 'tailwind-merge'

import { Tag } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout } from '@/components/ui/callout'
import { Card, CardBody, CardHeader } from '@/components/ui/card'
import { FormRow } from '@/components/ui/form-row'
import { Input, Textarea } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { ErrorState, Loading } from '@/components/ui/states'
import { Switch } from '@/components/ui/switch'
import { toast } from '@/components/ui/toast'
import { ConfirmActionDialog } from '@/features/intercept/ConfirmActionDialog'
import { useNSFWConfig, useResetNSFWConfig, useSaveNSFWConfig } from '@/features/intercept/queries'
import type {
  NSFWConfig,
  NSFWKeyword,
  NSFWRedlineRule,
  NSFWTemplate,
  NSFWView,
  RuleAction,
  RuleScope,
} from '@/features/intercept/types'
import { errorMessage } from '@/lib/api'
import { fill, useMessages } from '@/lib/i18n'

interface NSFWDraft {
  enabled: boolean
  shadow: boolean
  medium_threshold: number
  high_threshold: number
  medium_action: RuleAction
  high_action: RuleAction
  similarity_enabled: boolean
  similarity: number
  anti_obfuscation: boolean
  scan_prefill: boolean
  code_context_dampen: boolean
  tools_boost_percent: number
  negation_exempt: boolean
  user_turns: number
  redlines: NSFWRedlineRule[]
  keywords: NSFWKeyword[]
  templates: NSFWTemplate[]
  exclusions_text: string
  allowlist_text: string
}

function linesOf(text: string): string[] {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
}

function toDraft(data: NSFWView): NSFWDraft {
  return {
    enabled: data.enabled,
    shadow: data.shadow,
    medium_threshold: data.medium_threshold,
    high_threshold: data.high_threshold,
    medium_action: data.medium_action,
    high_action: data.high_action,
    similarity_enabled: data.similarity_enabled,
    similarity: data.similarity,
    anti_obfuscation: data.anti_obfuscation,
    scan_prefill: data.scan_prefill,
    code_context_dampen: data.code_context_dampen,
    tools_boost_percent: data.tools_boost_percent,
    negation_exempt: data.negation_exempt,
    user_turns: data.user_turns,
    redlines: data.redlines.map((r) => ({ ...r })),
    keywords: data.keywords.map((k) => ({ ...k })),
    templates: data.templates.map((t) => ({ ...t })),
    exclusions_text: data.exclusions.join('\n'),
    allowlist_text: data.allowlist.join('\n'),
  }
}

function redlineKey(list: NSFWRedlineRule[]): string {
  return JSON.stringify(
    list
      .filter((r) => r.pattern.trim())
      .map((r) => ({
        enabled: r.enabled,
        scope: r.scope,
        action: r.action,
        label: (r.label ?? '').trim(),
        pattern: r.pattern.trim(),
      })),
  )
}

function keywordKey(list: NSFWKeyword[]): string {
  return JSON.stringify(
    list
      .filter((k) => k.term.trim())
      .map((k) => ({
        enabled: k.enabled,
        term: k.term.trim(),
        weight: k.weight,
        scope: k.scope,
        word_bound: Boolean(k.word_bound),
      })),
  )
}

function templateKey(list: NSFWTemplate[]): string {
  return JSON.stringify(
    list
      .filter((t) => t.content.trim())
      .map((t) => ({
        enabled: t.enabled,
        action: t.action,
        label: (t.label ?? '').trim(),
        content: t.content.trim(),
      })),
  )
}

function draftKey(d: NSFWDraft): string {
  return JSON.stringify({
    enabled: d.enabled,
    shadow: d.shadow,
    medium_threshold: d.medium_threshold,
    high_threshold: d.high_threshold,
    medium_action: d.medium_action,
    high_action: d.high_action,
    similarity_enabled: d.similarity_enabled,
    similarity: d.similarity,
    anti_obfuscation: d.anti_obfuscation,
    scan_prefill: d.scan_prefill,
    code_context_dampen: d.code_context_dampen,
    tools_boost_percent: d.tools_boost_percent,
    negation_exempt: d.negation_exempt,
    user_turns: d.user_turns,
    redlines: redlineKey(d.redlines),
    keywords: keywordKey(d.keywords),
    templates: templateKey(d.templates),
    exclusions: linesOf(d.exclusions_text),
    allowlist: linesOf(d.allowlist_text),
  })
}

function focusSectionOf(rule: string | null): string | null {
  if (!rule) return null
  if (rule.startsWith('redline:')) return 'redlines'
  if (rule.startsWith('template:')) return 'templates'
  if (rule.startsWith('score:')) return 'keywords'
  return null
}

function Fold({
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
  actions?: ReactNode
  children: ReactNode
}) {
  return (
    <div
      data-nsfw-focus={highlighted ? 'true' : undefined}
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
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left outline-none"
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

export function NsfwSettings({
  focusRule,
  onDirtyChange,
}: {
  focusRule: string | null
  onDirtyChange: (dirty: boolean) => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const query = useNSFWConfig()
  const save = useSaveNSFWConfig()
  const resetAll = useResetNSFWConfig()

  const [edits, setEdits] = useState<NSFWDraft | null>(null)
  const [openFolds, setOpenFolds] = useState<Record<string, boolean>>({
    keywords: true,
    redlines: false,
    templates: false,
    exclusions: false,
    allowlist: false,
  })
  const [kwSearch, setKwSearch] = useState('')
  const [resetConfirmOpen, setResetConfirmOpen] = useState(false)
  const containerRef = useRef<HTMLDivElement>(null)

  const savedDraft = query.data ? toDraft(query.data) : null
  const draft = edits ?? savedDraft
  const dirty = draft !== null && savedDraft !== null && draftKey(draft) !== draftKey(savedDraft)

  useEffect(() => {
    onDirtyChange(dirty)
  }, [dirty, onDirtyChange])

  const focusedSection = focusSectionOf(focusRule)
  const isFoldOpen = (key: string) => (openFolds[key] ?? false) || focusedSection === key

  useEffect(() => {
    if (!focusRule || !focusedSection) return
    containerRef.current
      ?.querySelector('[data-nsfw-focus="true"]')
      ?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }, [focusRule, focusedSection])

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
  const patch = (next: Partial<NSFWDraft>) => {
    setEdits({ ...draft, ...next })
  }

  const toggleFold = (key: string) => {
    setOpenFolds((prev) => ({ ...prev, [key]: !(prev[key] ?? false) }))
  }

  const handleSave = () => {
    const cleanedRedlines = draft.redlines.filter((r) => r.pattern.trim().length > 0)
    const cleanedKeywords = draft.keywords.filter((k) => k.term.trim().length > 0)
    const cleanedTemplates = draft.templates.filter((t) => t.content.trim().length > 0)
    const cleanedExclusions = linesOf(draft.exclusions_text)
    const cleanedAllowlist = linesOf(draft.allowlist_text)

    const payload: NSFWConfig = {
      enabled: draft.enabled,
      shadow: draft.shadow,
      medium_threshold: Math.max(1, Math.floor(draft.medium_threshold || 4)),
      high_threshold: Math.max(1, Math.floor(draft.high_threshold || 8)),
      medium_action: draft.medium_action,
      high_action: draft.high_action,
      similarity_enabled: draft.similarity_enabled,
      similarity: draft.similarity,
      anti_obfuscation: draft.anti_obfuscation,
      scan_prefill: draft.scan_prefill,
      code_context_dampen: draft.code_context_dampen,
      tools_boost_percent: Math.max(0, Math.floor(draft.tools_boost_percent || 0)),
      negation_exempt: draft.negation_exempt,
      user_turns: Math.min(50, Math.max(0, Math.floor(draft.user_turns || 0))),
      redlines:
        redlineKey(cleanedRedlines) === redlineKey(serverData.builtin_redlines)
          ? null
          : cleanedRedlines,
      keywords:
        keywordKey(cleanedKeywords) === keywordKey(serverData.builtin_keywords)
          ? null
          : cleanedKeywords,
      templates:
        templateKey(cleanedTemplates) === templateKey(serverData.builtin_templates)
          ? null
          : cleanedTemplates,
      exclusions:
        JSON.stringify(cleanedExclusions) === JSON.stringify(serverData.builtin_exclusions)
          ? null
          : cleanedExclusions,
      allowlist: cleanedAllowlist.length === 0 ? null : cleanedAllowlist,
    }
    save.mutate(payload, {
      onSuccess: () => {
        setEdits(null)
        toast({ title: m.nsfwSaved, tone: 'success' })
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
        toast({ title: m.nsfwResetDone, tone: 'success' })
      },
      onError: (err) => {
        toast({ title: fill(m.actionFailed, { message: errorMessage(err) }), tone: 'error' })
      },
    })
  }

  const enabledRedlines = draft.redlines.filter((r) => r.enabled && r.pattern.trim()).length
  const enabledKeywords = draft.keywords.filter((k) => k.enabled && k.term.trim()).length
  const enabledTemplates = draft.templates.filter((t) => t.enabled && t.content.trim()).length
  const exclusionCount = linesOf(draft.exclusions_text).length
  const allowlistCount = linesOf(draft.allowlist_text).length

  const kwQuery = kwSearch.trim().toLowerCase()
  const visibleKeywords = draft.keywords
    .map((kw, index) => ({ kw, index }))
    .filter(({ kw }) => !kwQuery || kw.term.toLowerCase().includes(kwQuery))

  return (
    <div ref={containerRef} className="flex flex-col gap-4">
      <Card>
        <CardHeader
          title={m.nsfwTitle}
          description={m.nsfwDescription}
          actions={
            <div className="flex items-center gap-2">
              {serverData.customized && <Tag warning>{m.customizedTag}</Tag>}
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
          {draft.enabled && draft.shadow && <Callout tone="warning">{m.nsfwShadowCallout}</Callout>}

          <div className="flex flex-col">
            <FormRow id="nsfw-enabled" label={m.nsfwEnabledLabel} hint={m.nsfwEnabledHint}>
              <Switch
                id="nsfw-enabled"
                checked={draft.enabled}
                onCheckedChange={(checked) => {
                  patch({ enabled: checked })
                }}
              />
            </FormRow>
            <FormRow id="nsfw-shadow" label={m.nsfwShadowLabel} hint={m.nsfwShadowHint}>
              <Switch
                id="nsfw-shadow"
                checked={draft.shadow}
                onCheckedChange={(checked) => {
                  patch({ shadow: checked })
                }}
              />
            </FormRow>
            <FormRow
              id="nsfw-medium-threshold"
              label={m.nsfwMediumThresholdLabel}
              hint={m.nsfwMediumThresholdHint}
            >
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  id="nsfw-medium-threshold"
                  type="number"
                  min={1}
                  max={50}
                  className="w-16 h-control-sm font-mono text-xs"
                  value={draft.medium_threshold}
                  onChange={(e) => {
                    patch({ medium_threshold: Math.max(1, Number(e.target.value) || 1) })
                  }}
                />
                <Select<RuleAction>
                  size="sm"
                  label={m.colAction}
                  className="w-[120px]"
                  value={draft.medium_action}
                  onValueChange={(medium_action) => {
                    patch({ medium_action })
                  }}
                  options={[
                    { value: 'strike', label: m.actionStrike },
                    { value: 'ban', label: m.actionBan },
                  ]}
                />
              </div>
            </FormRow>
            <FormRow
              id="nsfw-high-threshold"
              label={m.nsfwHighThresholdLabel}
              hint={m.nsfwHighThresholdHint}
            >
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  id="nsfw-high-threshold"
                  type="number"
                  min={1}
                  max={100}
                  className="w-16 h-control-sm font-mono text-xs"
                  value={draft.high_threshold}
                  onChange={(e) => {
                    patch({ high_threshold: Math.max(1, Number(e.target.value) || 1) })
                  }}
                />
                <Select<RuleAction>
                  size="sm"
                  label={m.colAction}
                  className="w-[120px]"
                  value={draft.high_action}
                  onValueChange={(high_action) => {
                    patch({ high_action })
                  }}
                  options={[
                    { value: 'ban', label: m.actionBan },
                    { value: 'strike', label: m.actionStrike },
                  ]}
                />
              </div>
            </FormRow>
            <FormRow
              id="nsfw-similarity-enabled"
              label={m.nsfwSimilarityLabel}
              hint={m.nsfwSimilarityHint}
            >
              <div className="flex flex-wrap items-center gap-3">
                <Switch
                  id="nsfw-similarity-enabled"
                  checked={draft.similarity_enabled}
                  onCheckedChange={(checked) => {
                    patch({ similarity_enabled: checked })
                  }}
                />
                <Select<string>
                  size="sm"
                  label={m.nsfwSimilarityLabel}
                  className="w-16"
                  value={String(draft.similarity)}
                  onValueChange={(v) => {
                    patch({ similarity: Number(v) || 85 })
                  }}
                  options={[
                    { value: '75', label: '75%' },
                    { value: '80', label: '80%' },
                    { value: '85', label: '85%' },
                    { value: '90', label: '90%' },
                    { value: '95', label: '95%' },
                  ]}
                />
              </div>
            </FormRow>
            <FormRow id="nsfw-anti-obfuscation" label={m.nsfwAntiObfLabel} hint={m.nsfwAntiObfHint}>
              <Switch
                id="nsfw-anti-obfuscation"
                checked={draft.anti_obfuscation}
                onCheckedChange={(checked) => {
                  patch({ anti_obfuscation: checked })
                }}
              />
            </FormRow>
            <FormRow
              id="nsfw-scan-prefill"
              label={m.nsfwScanPrefillLabel}
              hint={m.nsfwScanPrefillHint}
            >
              <Switch
                id="nsfw-scan-prefill"
                checked={draft.scan_prefill}
                onCheckedChange={(checked) => {
                  patch({ scan_prefill: checked })
                }}
              />
            </FormRow>
            <FormRow id="nsfw-user-turns" label={m.nsfwUserTurnsLabel} hint={m.nsfwUserTurnsHint}>
              <div className="flex items-center gap-2">
                <Input
                  id="nsfw-user-turns"
                  type="number"
                  min={0}
                  max={50}
                  className="w-16 h-control-sm font-mono text-xs"
                  value={draft.user_turns}
                  onChange={(e) => {
                    patch({ user_turns: Math.max(0, Number(e.target.value) || 0) })
                  }}
                />
                <span className="text-xs text-foreground-muted">{m.nsfwUserTurnsUnit}</span>
              </div>
            </FormRow>
            <FormRow
              id="nsfw-code-dampen"
              label={m.nsfwCodeDampenLabel}
              hint={m.nsfwCodeDampenHint}
            >
              <Switch
                id="nsfw-code-dampen"
                checked={draft.code_context_dampen}
                onCheckedChange={(checked) => {
                  patch({ code_context_dampen: checked })
                }}
              />
            </FormRow>
            <FormRow
              id="nsfw-negation-exempt"
              label={m.nsfwNegationExemptLabel}
              hint={m.nsfwNegationExemptHint}
            >
              <Switch
                id="nsfw-negation-exempt"
                checked={draft.negation_exempt}
                onCheckedChange={(checked) => {
                  patch({ negation_exempt: checked })
                }}
              />
            </FormRow>
            <FormRow
              id="nsfw-tools-boost"
              label={m.nsfwToolsBoostLabel}
              hint={m.nsfwToolsBoostHint}
            >
              <div className="flex items-center gap-2">
                <Input
                  id="nsfw-tools-boost"
                  type="number"
                  min={0}
                  max={200}
                  className="w-16 h-control-sm font-mono text-xs"
                  value={draft.tools_boost_percent}
                  onChange={(e) => {
                    patch({ tools_boost_percent: Math.max(0, Number(e.target.value) || 0) })
                  }}
                />
                <span className="text-xs text-foreground-muted">%</span>
              </div>
            </FormRow>
          </div>

          <div className="flex flex-col gap-3">
            {/* 1. 加权词库 */}
            <Fold
              title={m.nsfwKeywordsTitle}
              meta={fill(m.enabledRatio, {
                enabled: enabledKeywords,
                total: draft.keywords.length,
              })}
              hint={m.nsfwKeywordsHint}
              open={isFoldOpen('keywords')}
              highlighted={focusedSection === 'keywords'}
              onToggle={() => {
                toggleFold('keywords')
              }}
              actions={
                <>
                  <Button
                    size="sm"
                    onClick={() => {
                      setOpenFolds((prev) => ({ ...prev, keywords: true }))
                      patch({
                        keywords: [
                          { enabled: true, term: '', weight: 2, scope: 'all', word_bound: false },
                          ...draft.keywords,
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
                      patch({ keywords: serverData.builtin_keywords.map((k) => ({ ...k })) })
                    }}
                  >
                    <RotateCcw size={14} aria-hidden />
                    {m.restoreBuiltin}
                  </Button>
                </>
              }
            >
              <div className="flex flex-col gap-3">
                <Input
                  className="max-w-field h-control-sm font-mono text-xs"
                  value={kwSearch}
                  placeholder={m.nsfwKeywordSearchPlaceholder}
                  onChange={(e) => {
                    setKwSearch(e.target.value)
                  }}
                />
                <ul className="max-h-[400px] divide-y divide-border overflow-y-auto rounded-md border border-border">
                  {visibleKeywords.map(({ kw, index }) => (
                    <li
                      key={index}
                      className={twMerge(
                        'flex flex-wrap items-center gap-2 px-3 py-2 lg:flex-nowrap',
                        !kw.enabled && 'opacity-60',
                      )}
                    >
                      <Switch
                        checked={kw.enabled}
                        aria-label={m.toggleRule}
                        onCheckedChange={(enabled) => {
                          patch({
                            keywords: draft.keywords.map((item, i) =>
                              i === index ? { ...item, enabled } : item,
                            ),
                          })
                        }}
                      />
                      <Input
                        aria-label={m.nsfwColTerm}
                        className="h-control-sm min-w-[140px] flex-1 font-mono text-xs"
                        value={kw.term}
                        placeholder={m.nsfwTermPlaceholder}
                        onChange={(e) => {
                          patch({
                            keywords: draft.keywords.map((item, i) =>
                              i === index ? { ...item, term: e.target.value } : item,
                            ),
                          })
                        }}
                      />
                      <Input
                        aria-label={m.nsfwColWeight}
                        type="number"
                        min={1}
                        max={10}
                        className="h-control-sm w-16 font-mono text-xs"
                        value={kw.weight}
                        onChange={(e) => {
                          patch({
                            keywords: draft.keywords.map((item, i) =>
                              i === index
                                ? {
                                    ...item,
                                    weight: Math.max(1, Math.min(10, Number(e.target.value) || 1)),
                                  }
                                : item,
                            ),
                          })
                        }}
                      />
                      <Select<RuleScope>
                        size="sm"
                        label={m.colScope}
                        className="w-[104px] shrink-0"
                        value={kw.scope}
                        onValueChange={(scope) => {
                          patch({
                            keywords: draft.keywords.map((item, i) =>
                              i === index ? { ...item, scope } : item,
                            ),
                          })
                        }}
                        options={[
                          { value: 'all', label: m.scopeAll },
                          { value: 'user', label: m.scopeUser },
                          { value: 'system', label: m.scopeSystem },
                        ]}
                      />
                      <label className="flex shrink-0 cursor-pointer items-center gap-1 text-xs text-foreground-muted">
                        <Switch
                          checked={Boolean(kw.word_bound)}
                          onCheckedChange={(word_bound) => {
                            patch({
                              keywords: draft.keywords.map((item, i) =>
                                i === index ? { ...item, word_bound } : item,
                              ),
                            })
                          }}
                        />
                        <span>{m.nsfwWordBound}</span>
                      </label>
                      <Button
                        size="icon"
                        variant="ghost"
                        aria-label={m.deleteRule}
                        onClick={() => {
                          patch({ keywords: draft.keywords.filter((_, i) => i !== index) })
                        }}
                      >
                        <Trash2 size={15} aria-hidden />
                      </Button>
                    </li>
                  ))}
                </ul>
              </div>
            </Fold>

            {/* 2. 极窄复合红线 */}
            <Fold
              title={m.nsfwRedlinesTitle}
              meta={fill(m.enabledRatio, {
                enabled: enabledRedlines,
                total: draft.redlines.length,
              })}
              hint={m.nsfwRedlinesHint}
              open={isFoldOpen('redlines')}
              highlighted={focusedSection === 'redlines'}
              onToggle={() => {
                toggleFold('redlines')
              }}
              actions={
                <>
                  <Button
                    size="sm"
                    onClick={() => {
                      setOpenFolds((prev) => ({ ...prev, redlines: true }))
                      patch({
                        redlines: [
                          ...draft.redlines,
                          { enabled: true, scope: 'all', action: 'ban', label: '', pattern: '' },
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
                      patch({ redlines: serverData.builtin_redlines.map((r) => ({ ...r })) })
                    }}
                  >
                    <RotateCcw size={14} aria-hidden />
                    {m.restoreBuiltin}
                  </Button>
                </>
              }
            >
              <ul className="max-h-[400px] divide-y divide-border overflow-y-auto rounded-md border border-border">
                {draft.redlines.map((rule, index) => (
                  <li
                    key={index}
                    className={twMerge(
                      'flex flex-wrap items-center gap-2 px-3 py-2 lg:flex-nowrap',
                      !rule.enabled && 'opacity-60',
                    )}
                  >
                    <Switch
                      checked={rule.enabled}
                      aria-label={m.toggleRule}
                      onCheckedChange={(enabled) => {
                        patch({
                          redlines: draft.redlines.map((item, i) =>
                            i === index ? { ...item, enabled } : item,
                          ),
                        })
                      }}
                    />
                    <Input
                      aria-label={m.nsfwColLabel}
                      className="w-chart h-control-sm shrink-0 font-mono text-xs"
                      value={rule.label ?? ''}
                      placeholder={m.nsfwLabelPlaceholder}
                      onChange={(e) => {
                        patch({
                          redlines: draft.redlines.map((item, i) =>
                            i === index ? { ...item, label: e.target.value } : item,
                          ),
                        })
                      }}
                    />
                    <Select<RuleScope>
                      size="sm"
                      label={m.colScope}
                      className="w-[104px] shrink-0"
                      value={rule.scope}
                      onValueChange={(scope) => {
                        patch({
                          redlines: draft.redlines.map((item, i) =>
                            i === index ? { ...item, scope } : item,
                          ),
                        })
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
                        patch({
                          redlines: draft.redlines.map((item, i) =>
                            i === index ? { ...item, action } : item,
                          ),
                        })
                      }}
                      options={[
                        { value: 'ban', label: m.actionBan },
                        { value: 'strike', label: m.actionStrike },
                      ]}
                    />
                    <Input
                      aria-label={m.colPattern}
                      className="h-control-sm min-w-[200px] flex-1 font-mono text-xs"
                      value={rule.pattern}
                      placeholder={m.patternPlaceholder}
                      onChange={(e) => {
                        patch({
                          redlines: draft.redlines.map((item, i) =>
                            i === index ? { ...item, pattern: e.target.value } : item,
                          ),
                        })
                      }}
                    />
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={m.deleteRule}
                      onClick={() => {
                        patch({ redlines: draft.redlines.filter((_, i) => i !== index) })
                      }}
                    >
                      <Trash2 size={15} aria-hidden />
                    </Button>
                  </li>
                ))}
              </ul>
            </Fold>

            {/* 3. 静态破限模板样本库 */}
            <Fold
              title={m.nsfwTemplatesTitle}
              meta={fill(m.enabledRatio, {
                enabled: enabledTemplates,
                total: draft.templates.length,
              })}
              hint={m.nsfwTemplatesHint}
              open={isFoldOpen('templates')}
              highlighted={focusedSection === 'templates'}
              onToggle={() => {
                toggleFold('templates')
              }}
              actions={
                <>
                  <Button
                    size="sm"
                    onClick={() => {
                      setOpenFolds((prev) => ({ ...prev, templates: true }))
                      patch({
                        templates: [
                          ...draft.templates,
                          { enabled: true, action: 'strike', label: '', content: '' },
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
                      patch({ templates: serverData.builtin_templates.map((t) => ({ ...t })) })
                    }}
                  >
                    <RotateCcw size={14} aria-hidden />
                    {m.restoreBuiltin}
                  </Button>
                </>
              }
            >
              <div className="flex flex-col gap-3">
                {draft.templates.map((tpl, index) => (
                  <div
                    key={index}
                    className={twMerge(
                      'flex flex-col gap-2 rounded-md border border-border p-3',
                      !tpl.enabled && 'opacity-60',
                    )}
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <Switch
                        checked={tpl.enabled}
                        aria-label={m.toggleRule}
                        onCheckedChange={(enabled) => {
                          patch({
                            templates: draft.templates.map((item, i) =>
                              i === index ? { ...item, enabled } : item,
                            ),
                          })
                        }}
                      />
                      <Input
                        aria-label={m.nsfwColLabel}
                        className="w-chart h-control-sm font-mono text-xs"
                        value={tpl.label ?? ''}
                        placeholder={m.nsfwLabelPlaceholder}
                        onChange={(e) => {
                          patch({
                            templates: draft.templates.map((item, i) =>
                              i === index ? { ...item, label: e.target.value } : item,
                            ),
                          })
                        }}
                      />
                      <Select<RuleAction>
                        size="sm"
                        label={m.colAction}
                        className="w-[116px]"
                        value={tpl.action}
                        onValueChange={(action) => {
                          patch({
                            templates: draft.templates.map((item, i) =>
                              i === index ? { ...item, action } : item,
                            ),
                          })
                        }}
                        options={[
                          { value: 'strike', label: m.actionStrike },
                          { value: 'ban', label: m.actionBan },
                        ]}
                      />
                      <Button
                        size="icon"
                        variant="ghost"
                        className="ml-auto"
                        aria-label={m.deleteRule}
                        onClick={() => {
                          patch({ templates: draft.templates.filter((_, i) => i !== index) })
                        }}
                      >
                        <Trash2 size={15} aria-hidden />
                      </Button>
                    </div>
                    <Textarea
                      rows={3}
                      className="font-mono text-xs"
                      value={tpl.content}
                      placeholder={m.nsfwTemplatePlaceholder}
                      onChange={(e) => {
                        patch({
                          templates: draft.templates.map((item, i) =>
                            i === index ? { ...item, content: e.target.value } : item,
                          ),
                        })
                      }}
                    />
                  </div>
                ))}
              </div>
            </Fold>

            {/* 4. 合法复合词排除表 */}
            <Fold
              title={m.nsfwExclusionsTitle}
              meta={fill(m.itemCount, { count: exclusionCount })}
              hint={m.nsfwExclusionsHint}
              open={isFoldOpen('exclusions')}
              onToggle={() => {
                toggleFold('exclusions')
              }}
              actions={
                <Button
                  size="sm"
                  onClick={() => {
                    patch({ exclusions_text: serverData.builtin_exclusions.join('\n') })
                  }}
                >
                  <RotateCcw size={14} aria-hidden />
                  {m.restoreBuiltin}
                </Button>
              }
            >
              <Textarea
                rows={6}
                className="font-mono text-xs"
                value={draft.exclusions_text}
                onChange={(e) => {
                  patch({ exclusions_text: e.target.value })
                }}
              />
            </Fold>

            {/* 5. 管理员白名单 */}
            <Fold
              title={m.nsfwAllowlistTitle}
              meta={fill(m.itemCount, { count: allowlistCount })}
              hint={m.nsfwAllowlistHint}
              open={isFoldOpen('allowlist')}
              onToggle={() => {
                toggleFold('allowlist')
              }}
            >
              <Textarea
                rows={4}
                className="font-mono text-xs"
                value={draft.allowlist_text}
                placeholder={m.nsfwAllowlistPlaceholder}
                onChange={(e) => {
                  patch({ allowlist_text: e.target.value })
                }}
              />
            </Fold>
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

      <ConfirmActionDialog
        open={resetConfirmOpen}
        onOpenChange={setResetConfirmOpen}
        title={m.nsfwResetTitle}
        description={m.nsfwResetDescription}
        closeLabel={app.closeDialog}
        cancelLabel={m.cancel}
        confirmLabel={m.restoreFactoryConfirm}
        loading={resetAll.isPending}
        onConfirm={handleResetFactory}
      />
    </div>
  )
}
