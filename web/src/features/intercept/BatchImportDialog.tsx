import { useState } from 'react'

import { Button } from '@/components/ui/button'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/input'
import { Segmented } from '@/components/ui/segmented'
import { Select } from '@/components/ui/select'
import type { HardRegexCategory, RuleAction, RuleScope } from '@/features/intercept/types'
import { useMessages } from '@/lib/i18n'

export interface ImportedRuleItem {
  pattern: string
  scope: RuleScope
  category: HardRegexCategory
  action: RuleAction
}

type ImportMode = 'regex' | 'legacy'

function escapeRegex(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function phraseToRegex(line: string): string {
  return line.trim().split(/\s+/).filter(Boolean).map(escapeRegex).join('\\s+')
}

function parseLines(
  text: string,
  mode: ImportMode,
  defaultScope: RuleScope,
  defaultCategory: HardRegexCategory,
  defaultAction: RuleAction,
): ImportedRuleItem[] {
  const out: ImportedRuleItem[] = []
  let scope: RuleScope = defaultScope
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    if (!line) continue
    if (mode === 'legacy') {
      if (line.startsWith('!')) continue
      if (line.toLowerCase() === '[system]') {
        scope = 'system'
        continue
      }
      if (line.toLowerCase() === '[user]') {
        scope = 'user'
        continue
      }
      if (line.length > 2 && line.startsWith('/') && line.endsWith('/')) {
        const inner = line.slice(1, -1).trim()
        if (inner) {
          out.push({ pattern: inner, scope, category: defaultCategory, action: defaultAction })
        }
        continue
      }
      const pat = phraseToRegex(line)
      if (pat) {
        out.push({ pattern: pat, scope, category: defaultCategory, action: defaultAction })
      }
      continue
    }
    out.push({
      pattern: line,
      scope: defaultScope,
      category: defaultCategory,
      action: defaultAction,
    })
  }
  return out
}

// BatchImportDialog 支持一行一条快速粘贴并转换为结构化规则行（支持纯正则与旧 [system]/[user] 语法）
export function BatchImportDialog({
  open,
  onOpenChange,
  showCategoryAndAction,
  onImport,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  showCategoryAndAction: boolean
  onImport: (items: ImportedRuleItem[]) => void
}) {
  const m = useMessages('intercept')
  const app = useMessages('app')
  const [mode, setMode] = useState<ImportMode>('regex')
  const [scope, setScope] = useState<RuleScope>('all')
  const [category, setCategory] = useState<HardRegexCategory>('custom')
  const [action, setAction] = useState<RuleAction>('strike')
  const [text, setText] = useState('')

  const preview = parseLines(text, mode, scope, category, action)

  const handleConfirm = () => {
    if (preview.length === 0) return
    onImport(preview)
    setText('')
    onOpenChange(false)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        width="wide"
        title={m.batchImportTitle}
        description={m.batchImportDescription}
        closeLabel={app.closeDialog}
        footer={
          <>
            <Button
              size="sm"
              onClick={() => {
                onOpenChange(false)
              }}
            >
              {m.cancel}
            </Button>
            <Button
              variant="primary"
              size="sm"
              disabled={preview.length === 0}
              onClick={handleConfirm}
            >
              {m.batchImportConfirm} ({preview.length})
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-4">
          <div className="flex flex-wrap items-center gap-3">
            <Segmented
              label={m.batchImportMode}
              value={mode}
              onValueChange={setMode}
              options={[
                { value: 'regex', label: m.batchModeRegex },
                { value: 'legacy', label: m.batchModeLegacy },
              ]}
            />
            <Select
              size="sm"
              label={m.colScope}
              value={scope}
              onValueChange={setScope}
              options={[
                { value: 'all', label: m.scopeAll },
                { value: 'user', label: m.scopeUser },
                { value: 'system', label: m.scopeSystem },
              ]}
            />
            {showCategoryAndAction && (
              <>
                <Select
                  size="sm"
                  label={m.colCategory}
                  value={category}
                  onValueChange={setCategory}
                  options={[
                    { value: 'jailbreak', label: m.catJailbreak },
                    { value: 'crack', label: m.catCrack },
                    { value: 'nsfw', label: m.catNsfw },
                    { value: 'custom', label: m.catCustom },
                  ]}
                />
                <Select
                  size="sm"
                  label={m.colAction}
                  value={action}
                  onValueChange={setAction}
                  options={[
                    { value: 'strike', label: m.actionStrike },
                    { value: 'ban', label: m.actionBan },
                  ]}
                />
              </>
            )}
          </div>

          <Textarea
            aria-label={m.batchImportTitle}
            rows={8}
            className="font-mono text-xs"
            value={text}
            placeholder={mode === 'regex' ? m.batchPlaceholderRegex : m.batchPlaceholderLegacy}
            onChange={(event) => {
              setText(event.target.value)
            }}
          />
        </div>
      </DialogContent>
    </Dialog>
  )
}
