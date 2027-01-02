import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import type {
  ImportRuleMatchField,
  ImportRuleMatchType,
  ImportRuleScopeDto,
  ImportRuleSpecDto,
  ImportSuggestionDto,
  PreviewImportRuleDto,
  TransactionImportLinkDto,
} from '@/api/dto/imports'
import type { RuleDiff } from '@/lib/importMatch'
import { useUiStore } from '@/app/uiStore'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { Checkbox } from '@/components/ui/checkbox'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { useCategories, useLabels, usePayees, useTags } from '@/features/classifications/queries'
import { EntitySelect } from '@/features/transactions/EntitySelect'
import { SelectCard } from '@/features/transactions/SelectCard'
import { useAccessState, userAiActive, useUserData } from '@/features/user/queries'
import { apiErrorMessage } from '@/lib/apiError'
import { pluralPick } from '@/lib/plural'
import { suggestMatchValue } from '@/lib/importMatch'
import { isAiEnabled } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { isValidPayeeName } from '@/lib/validation'
import {
  useAcceptImportSuggestion,
  useApplyImportRule,
  useCreateImportRule,
  useCreateSuggestedPayee,
  useFreshPayees,
  useImportRules,
  useSuggestMatchText,
  usePreviewImportRule,
  useUpdateImportRule,
} from './queries'
import { RuleCondition } from './RuleCondition'
import { describeMatch } from './ruleSummary'
import { resolveSuggestedPayee, ruleSpec, suggestionSpec } from './suggestionRule'

const PREVIEW_DEBOUNCE_MS = 300
// mirrors model.MaxImportRuleLabels — the server rejects a longer set
const MAX_RULE_LABELS = 10

const ALL_SCOPE: ImportRuleScopeDto = { scope: 'all', runId: '', scopeSourceId: '' }
// the payee picker's entry for a suggested or typed payee that does not exist yet; never sent
const NEW_PAYEE = 'new-payee'

type Step = 'define' | 'apply' | 'all'

// what applying the rule would change; an older server sends only matched
const changesOf = (p: PreviewImportRuleDto) => p.changes ?? p.matched
// Apply leaves hand-edited rows alone unless asked, so a step whose every change is one of those
// would update nothing; it is skipped, as in the suggestion flow.
const offersChanges = (p: PreviewImportRuleDto) => changesOf(p) - p.alreadyEdited > 0

export function RulePromptDialog() {
  const params = useUiStore((s) => s.rulePrompt)
  const setRulePrompt = useUiStore((s) => s.setRulePrompt)
  if (!params) {
    return null
  }
  const onDone = () => setRulePrompt(null)
  // keyed so a new prompt always starts from a fresh form state
  return params.kind === 'edit'
    ? <RulePrompt key={`edit-${params.link.id}`} link={params.link} diff={params.diff} onDone={onDone} />
    : <SuggestionPrompt key={`suggestion-${params.suggestion.id}`} suggestion={params.suggestion} onDone={onDone} />
}

// The classification the user just saved, phrased for the prompt copy.
function useDiffSummary(diff: RuleDiff) {
  const { t } = useTranslation()
  const { data: categories = [] } = useCategories()
  const { data: payees = [] } = usePayees()
  const { data: tags = [] } = useTags()
  const { data: labels = [] } = useLabels()
  if (diff.categoryId) {
    return t('imports.rules.prompt.changed_category', { name: categories.find((c) => c.id === diff.categoryId)?.name ?? '' })
  }
  if (diff.payeeId) {
    return t('imports.rules.prompt.changed_payee', { name: payees.find((p) => p.id === diff.payeeId)?.name ?? '' })
  }
  if (diff.tagId) {
    return t('imports.rules.prompt.changed_tag', { name: tags.find((x) => x.id === diff.tagId)?.name ?? '' })
  }
  const names = (diff.labelIds ?? []).map((id) => labels.find((l) => l.id === id)?.name ?? '').filter(Boolean)
  return t('imports.rules.prompt.changed_labels', { names: names.join(', ') })
}

// Shown at whichever step is about to apply, scoped to THAT step's own
// already-edited count — the run-scoped and import-wide applies are
// separate actions, so each gets its own control.
function IncludeEditedControl({ count, checked, onChange }: { count: number; checked: boolean; onChange: (v: boolean) => void }) {
  const { t, i18n } = useTranslation()
  if (count <= 0) {
    return null
  }
  return (
    <>
      <p className="text-sm text-muted-foreground">{t('imports.rules.prompt.skipped_edited', { count })}</p>
      <label className="flex items-center gap-2 text-sm">
        <Checkbox checked={checked} onCheckedChange={(v) => onChange(v === true)} aria-label={pluralPick(t('imports.rules.prompt.include_edited'), count, i18n.language)} />
        {pluralPick(t('imports.rules.prompt.include_edited'), count, i18n.language)}
      </label>
    </>
  )
}

// The import-wide step. Its include-edited choice starts unchecked: the
// run-scoped choice must not silently carry over to this wider action.
function AllStep({ ruleId, preview, loading, onDone }: { ruleId: string | null; preview: PreviewImportRuleDto | undefined; loading: boolean; onDone: () => void }) {
  const { t } = useTranslation()
  const online = useOnline()
  const apply = useApplyImportRule()
  const [includeEdited, setIncludeEdited] = useState(false)
  const applyAll = async () => {
    if (!ruleId) {
      return
    }
    try {
      const result = await apply.mutateAsync({ ruleId, scope: ALL_SCOPE, includeEdited })
      toast.success(t('imports.rules.prompt.applied_toast', { count: result.updated }))
      onDone()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    }
  }
  return (
    <>
      <p className="text-sm">
        {loading || preview === undefined
          ? t('common.app.modal.loading.data_loading')
          : t('imports.rules.prompt.all_question', { count: changesOf(preview) })}
      </p>
      <IncludeEditedControl count={preview?.alreadyEdited ?? 0} checked={includeEdited} onChange={setIncludeEdited} />
      <div className={dialogActionsClass}>
        <Button type="button" variant="secondary" onClick={onDone}>{t('imports.rules.prompt.done')}</Button>
        <Button type="button" disabled={apply.isPending || loading || !online} onClick={() => void applyAll()}>{t('imports.rules.prompt.apply_all')}</Button>
      </div>
    </>
  )
}

function RulePrompt({ link, diff, onDone }: { link: TransactionImportLinkDto; diff: RuleDiff; onDone: () => void }) {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const rulesQuery = useImportRules()
  const rules = rulesQuery.data ?? []
  const existing = link.appliedRuleId ? rules.find((r) => r.id === link.appliedRuleId) ?? null : null
  const summary = useDiffSummary(diff)

  const [matchField, setMatchField] = useState<ImportRuleMatchField>('external_payee')
  const [matchType, setMatchType] = useState<ImportRuleMatchType>('contains')
  const [matchValue, setMatchValue] = useState(() => suggestMatchValue(link.externalPayee))
  const [step, setStep] = useState<Step>('define')
  const [includeEdited, setIncludeEdited] = useState(false)
  const [ruleId, setRuleId] = useState<string | null>(null)
  const [touched, setTouched] = useState(false)
  const [aiPick, setAiPick] = useState<{ field: ImportRuleMatchField; text: string } | null>(null)
  // covers the save AND the count refreshes after it, so a second tap cannot create a second rule
  const [busy, setBusy] = useState(false)

  const { data: user } = useUserData()
  // a lapsed-trial user's POST would only answer 402; wait until the access level is known. A
  // link a rule classified updates that rule and keeps its match, so the paid call is never made
  // for it, nor while the rules (and so `existing`) are still loading, nor for a user who opted out.
  const aiOn =
    !link.appliedRuleId && rulesQuery.isSuccess && isAiEnabled() && online && user !== undefined && userAiActive(user)
  const aiMatch = useSuggestMatchText(link.id, aiOn)
  const aiAnswer = aiOn ? aiMatch.data : undefined
  useEffect(() => {
    // once the save has started the spec is fixed: a late answer must not rewrite what was saved
    if (!aiAnswer || aiAnswer.matchText === '' || touched || busy || step !== 'define') {
      return
    }
    const field = aiAnswer.matchField || 'external_payee'
    setMatchField(field)
    setMatchValue(aiAnswer.matchText)
    setAiPick({ field, text: aiAnswer.matchText })
  }, [aiAnswer, touched, busy, step])

  // The rule spec: the existing rule's match (when updating) or the editable
  // one, with the classification the user just chose layered over it.
  const spec: ImportRuleSpecDto = useMemo(() => {
    const base: ImportRuleSpecDto = existing
      ? { ...existing }
      : { sourceId: '', action: 'classify', matchField, matchType, matchValue, isCaseSensitive: false, categoryId: '', payeeId: '', tagId: '', labelIds: [], priority: 0 }
    return {
      ...base,
      categoryId: diff.categoryId ?? base.categoryId,
      payeeId: diff.payeeId ?? base.payeeId,
      tagId: diff.tagId ?? base.tagId,
      // labels are the one asymmetric field: the diff carries only the ADDED
      // ids while update-rule REPLACES the rule's whole label set, so they
      // must be unioned — assigning the diff would silently drop every label
      // the rule already sets. Capped like the server's own limit.
      labelIds: diff.labelIds ? [...new Set([...base.labelIds, ...diff.labelIds])].slice(0, MAX_RULE_LABELS) : base.labelIds,
    }
  }, [existing, matchField, matchType, matchValue, diff])

  const runScope: ImportRuleScopeDto = useMemo(
    () => (link.runId ? { scope: 'run', runId: link.runId, scopeSourceId: link.sourceId } : ALL_SCOPE),
    [link.runId, link.sourceId],
  )


  const preview = usePreviewImportRule()
  const allPreview = usePreviewImportRule()
  const create = useCreateImportRule()
  const update = useUpdateImportRule()
  const apply = useApplyImportRule()
  const { mutate: runPreview } = preview

  useEffect(() => {
    if (step !== 'define') {
      return
    }
    const handle = setTimeout(() => runPreview({ spec, scope: runScope }), PREVIEW_DEBOUNCE_MS)
    return () => clearTimeout(handle)
  }, [spec, step, runPreview, runScope])

  const fieldLabel = matchField === 'description' ? t('imports.rules.field.description') : t('imports.rules.field.external_payee')
  const typeLabel = t(`imports.rules.type.${matchType}`)
  const matched = preview.data?.matched ?? 0
  const changes = preview.data ? changesOf(preview.data) : 0
  const alreadyEdited = preview.data?.alreadyEdited ?? 0

  // The import-wide step: shown only when the rule would change something
  // there, else the prompt is finished. A failed count also finishes it, as in
  // the suggestion flow: the rule is saved, and a step with no count would
  // wait forever.
  const goToAll = async () => {
    if (!link.runId) {
      onDone()
      return
    }
    const all = await allPreview.mutateAsync({ spec, scope: ALL_SCOPE }).catch(() => undefined)
    if (all === undefined || !offersChanges(all)) {
      onDone()
      return
    }
    setStep('all')
  }

  const save = async () => {
    setBusy(true)
    setTouched(true)
    try {
      // the create/update and the count refresh are independent outcomes: if
      // the rule is saved but the refresh then fails, we must still record
      // ruleId and advance — otherwise a second click on "Create rule" would
      // create a SECOND rule (this call site passes no id, so the hook mints a
      // fresh one), which is exactly the near-duplicate stacking appliedRuleId
      // exists to avoid.
      const saved = existing ? await update.mutateAsync({ id: existing.id, spec }) : await create.mutateAsync({ spec })
      setRuleId(saved.id)
      if (!existing && aiPick !== null && matchValue === aiPick.text && matchField === aiPick.field) {
        trackEvent(METRICS.IMPORT_RULE_AI_MATCH_USED)
      }
      // the debounced live-count preview may not have settled yet (e.g. the
      // user clicked Create right away) — refresh it so the apply step's
      // count is never stale; a refresh failure just leaves the count at 0,
      // it must not undo the save that already succeeded
      const refreshed = await preview.mutateAsync({ spec, scope: runScope }).catch(() => undefined)
      if (refreshed !== undefined && !offersChanges(refreshed)) {
        // the run step (or, with no run, the only step) has nothing to apply
        await goToAll()
        return
      }
      setStep('apply')
    } catch (err) {
      toast.error(apiErrorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const applyToRun = async () => {
    if (!ruleId) {
      return
    }
    try {
      const result = await apply.mutateAsync({ ruleId, scope: runScope, includeEdited })
      toast.success(t('imports.rules.prompt.applied_toast', { count: result.updated }))
      await goToAll()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    }
  }

  const body = () => {
    if (step === 'apply') {
      return (
        <>
          <p className="text-sm">{pluralPick(t(link.runId ? 'imports.rules.prompt.apply_question' : 'imports.rules.prompt.apply_all_question'), changes, i18n.language)}</p>
          <IncludeEditedControl count={alreadyEdited} checked={includeEdited} onChange={setIncludeEdited} />
          <div className={dialogActionsClass}>
            <Button type="button" variant="secondary" onClick={onDone}>{t('imports.rules.prompt.skip_apply')}</Button>
            {/* stays disabled while goToAll waits for the import-wide count */}
            <Button type="button" disabled={apply.isPending || allPreview.isPending || !online} onClick={() => void applyToRun()}>{t('imports.rules.prompt.apply')}</Button>
          </div>
        </>
      )
    }
    if (step === 'all') {
      return <AllStep ruleId={ruleId} preview={allPreview.data} loading={allPreview.isPending} onDone={onDone} />
    }
    return (
      <>
        <p className="text-sm">{summary}</p>
        {existing ? (
          <p className="text-sm text-muted-foreground">
            {t('imports.rules.prompt.existing_rule', { rule: describeMatch(existing, t) })}
          </p>
        ) : (
          <RuleCondition id="rule-prompt-value" matchField={matchField} matchType={matchType} matchValue={matchValue}
            valueLabel={`${fieldLabel} ${typeLabel}`}
            onChange={(p) => {
              setTouched(true)
              if (p.matchField) {
                setMatchField(p.matchField)
              }
              if (p.matchType) {
                setMatchType(p.matchType)
              }
              if (p.matchValue !== undefined) {
                setMatchValue(p.matchValue)
              }
            }} />
        )}
        <p className="min-h-4 px-1 text-xs text-muted-foreground" aria-live="polite">
          {preview.isError
            ? ''
            : preview.data === undefined || preview.isPending
              ? t('common.app.modal.loading.data_loading')
              : t('imports.rules.prompt.match_count', { count: matched })}
        </p>
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={onDone}>{t('imports.rules.prompt.not_now')}</Button>
          <Button type="button" disabled={busy || create.isPending || update.isPending || !online || spec.matchValue.trim() === ''} onClick={() => void save()}>
            {existing ? t('imports.rules.prompt.update_rule') : t('imports.rules.prompt.create_rule')}
          </Button>
        </div>
      </>
    )
  }

  return (
    <ResponsiveDialog open onOpenChange={(o) => !o && onDone()} title={t('imports.rules.prompt.title')}>
      <div className="flex flex-col gap-3">{body()}</div>
    </ResponsiveDialog>
  )
}

// A rule the server proposed for a group of imported transactions: the match
// and the classification arrive prefilled and stay editable. Saving creates
// the rule and accepts the suggestion, which fills the group's empty fields.
function SuggestionPrompt({ suggestion, onDone }: { suggestion: ImportSuggestionDto; onDone: () => void }) {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const { data: categories = [] } = useCategories()
  const { data: payees = [] } = usePayees()
  const { data: user } = useUserData()
  const { state: accessState } = useAccessState()

  const [matchField, setMatchField] = useState<ImportRuleMatchField>(suggestion.matchField)
  const [matchType, setMatchType] = useState<ImportRuleMatchType>('contains')
  const [matchValue, setMatchValue] = useState(suggestion.matchText)
  const [categoryId, setCategoryId] = useState(suggestion.categoryId)
  const [payeeId, setPayeeId] = useState(suggestion.payeeId)
  // the payee to create on Save, suggested or typed by the user; picking any payee drops it
  const [newPayeeName, setNewPayeeName] = useState(suggestion.payeeName || '')
  // the user asked for that name, so Save never leaves it out without saying so
  const [payeeTyped, setPayeeTyped] = useState(false)
  const [step, setStep] = useState<'define' | 'all'>('define')
  const [ruleId, setRuleId] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  // Save found the suggested payee archived and the rule would set nothing: nothing was posted
  const [payeeArchived, setPayeeArchived] = useState(false)
  // Save found the chosen existing payee archived, deleted or merged away since the list loaded:
  // nothing was posted
  const [chosenPayeeLost, setChosenPayeeLost] = useState<'' | 'archived' | 'gone'>('')

  const ownerId = user?.id
  // a payee of that name made since the suggestion was written (or on another device) is used as is;
  // one archived meanwhile means no payee, and nothing to create
  const named = newPayeeName ? resolveSuggestedPayee(payees, newPayeeName, ownerId) : undefined
  const proposedName = named?.kind === 'archived' ? '' : newPayeeName
  const knownPayeeId = newPayeeName ? (named?.kind === 'active' ? named.payee.id : '') : payeeId

  const spec: ImportRuleSpecDto = useMemo(() => ({
    sourceId: '', action: 'classify', matchField, matchType, matchValue, isCaseSensitive: false,
    categoryId, payeeId: knownPayeeId, tagId: '', labelIds: [], priority: 0,
  }), [matchField, matchType, matchValue, categoryId, knownPayeeId])
  // the server refuses (and will not preview) a classify rule that sets nothing; a payee still to
  // be created is set only once Save makes it, so it allows Save but no preview
  const previewable = spec.matchValue.trim() !== '' && (categoryId !== '' || knownPayeeId !== '')
  const complete = previewable || (spec.matchValue.trim() !== '' && proposedName !== '')

  const preview = usePreviewImportRule()
  const allPreview = usePreviewImportRule()
  const create = useCreateImportRule()
  const update = useUpdateImportRule()
  const accept = useAcceptImportSuggestion()
  const createPayee = useCreateSuggestedPayee()
  const freshPayees = useFreshPayees()
  const { mutate: runPreview } = preview

  useEffect(() => {
    if (step !== 'define' || !previewable) {
      return
    }
    const handle = setTimeout(() => runPreview({ spec, scope: ALL_SCOPE }), PREVIEW_DEBOUNCE_MS)
    return () => clearTimeout(handle)
  }, [spec, step, previewable, runPreview])

  const own = <T extends { ownerUserId: string }>(rows: T[]) => rows.filter((r) => !ownerId || r.ownerUserId === ownerId)
  const fieldLabel = matchField === 'description' ? t('imports.rules.field.description') : t('imports.rules.field.external_payee')
  const typeLabel = t(`imports.rules.type.${matchType}`)
  const payeeValue = named?.kind === 'new' ? NEW_PAYEE : knownPayeeId
  const payeeOptions = [
    ...own(payees).filter((p) => !p.isArchived || p.id === knownPayeeId).map((p) => ({ value: p.id, label: p.name })),
    ...(payeeValue === NEW_PAYEE ? [{ value: NEW_PAYEE, label: t('imports.suggestions.new_payee', { name: newPayeeName }) }] : []),
  ]

  const payeeProblem = (() => {
    if (knownPayeeId !== '') {
      return ''
    }
    if (chosenPayeeLost !== '') {
      return chosenPayeeLost === 'gone' ? 'payee_gone' : 'payee_archived'
    }
    if (payeeTyped && named?.kind === 'archived') {
      return 'payee_name_archived'
    }
    return (payeeArchived || named?.kind === 'archived') && categoryId === '' ? 'payee_archived' : ''
  })()

  // The rule takes the suggestion's own id: a Save after a failed accept, a reload or a Cancel
  // replays the rule already stored (create-rule answers it as stored) and brings what this dialog
  // edits up to date, keeping what the rules page may have changed on it since, so one suggestion
  // never leaves two rules behind. A rule deleted meanwhile is simply created again under that id.
  // A new payee is created first, so the rule can name it.
  const saveAndAccept = async () => {
    let saving = spec
    let newPayee = false
    if (!newPayeeName && payeeId !== '') {
      const chosen = (await freshPayees()).find((p) => p.id === payeeId)
      if (!chosen) {
        return 'chosen-payee-gone' as const
      }
      if (chosen.isArchived) {
        return 'chosen-payee-archived' as const
      }
    }
    if (proposedName) {
      const made = await createPayee.mutateAsync({ suggestionId: suggestion.id, name: proposedName, ownerUserId: ownerId })
      if (made.payee === null && payeeTyped) {
        return 'typed-payee-archived' as const
      }
      saving = { ...spec, payeeId: made.payee?.id ?? '' }
      newPayee = made.created && proposedName === suggestion.payeeName
    }
    // the server refuses a classify rule that sets nothing
    if (saving.categoryId === '' && saving.payeeId === '') {
      return undefined
    }
    let rule = await create.mutateAsync({ spec: saving, id: suggestion.id })
    const changed = suggestionSpec(rule, saving)
    if (changed) {
      rule = await update.mutateAsync({ id: rule.id, spec: changed })
    }
    setRuleId(rule.id)
    const accepted = await accept.mutateAsync({
      id: suggestion.id,
      ruleId: rule.id,
      changes: {
        changedMatch: matchField !== suggestion.matchField || matchType !== 'contains' || matchValue !== suggestion.matchText,
        changedCategory: categoryId !== suggestion.categoryId,
        changedPayee: suggestion.payeeName ? newPayeeName !== suggestion.payeeName : saving.payeeId !== suggestion.payeeId,
        ...(newPayee ? { newPayee: true as const } : {}),
      },
    })
    return { accepted, stored: ruleSpec(rule) }
  }

  const save = async () => {
    setBusy(true)
    try {
      const saved = await saveAndAccept()
      if (saved === undefined) {
        setNewPayeeName('')
        setPayeeArchived(true)
        return
      }
      if (saved === 'typed-payee-archived') {
        // the list Save just read shows the archived payee, so the field empties and says why
        return
      }
      if (saved === 'chosen-payee-archived' || saved === 'chosen-payee-gone') {
        setPayeeId('')
        setChosenPayeeLost(saved === 'chosen-payee-gone' ? 'gone' : 'archived')
        return
      }
      const { accepted, stored } = saved
      // the stored rule may carry more than the dialog edits, so the preview uses the rule itself
      // the accept filled the suggestion's own rows, so this counts the others; a row the user
      // edited by hand (one of the suggestion's own included) is left for them, never offered
      const all = await allPreview.mutateAsync({ spec: stored, scope: ALL_SCOPE }).catch(() => undefined)
      if (all !== undefined && offersChanges(all)) {
        setStep('all')
        return
      }
      // an accept that had already landed (its answer lost) has no count to report, and one that
      // updated nothing (the AI job had already filled the rows) has nothing to report
      if (!accepted.alreadyGone && accepted.updated > 0) {
        toast.success(t('imports.rules.prompt.applied_toast', { count: accepted.updated }))
      }
      onDone()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  if (step === 'all') {
    return (
      <ResponsiveDialog open onOpenChange={(o) => !o && onDone()} title={t('imports.rules.prompt.title')}>
        <div className="flex flex-col gap-3">
          <AllStep ruleId={ruleId} preview={allPreview.data} loading={allPreview.isPending} onDone={onDone} />
        </div>
      </ResponsiveDialog>
    )
  }

  return (
    <ResponsiveDialog open onOpenChange={(o) => !o && onDone()} title={t('imports.rules.prompt.title')}>
      <div className="flex flex-col gap-3">
        <p className="text-sm">{pluralPick(t('imports.suggestions.prompt_summary'), suggestion.transactions.length, i18n.language)}</p>
        <RuleCondition id="rule-prompt-value" matchField={matchField} matchType={matchType} matchValue={matchValue}
          valueLabel={`${fieldLabel} ${typeLabel}`}
          onChange={(p) => {
            if (p.matchField) {
              setMatchField(p.matchField)
            }
            if (p.matchType) {
              setMatchType(p.matchType)
            }
            if (p.matchValue !== undefined) {
              setMatchValue(p.matchValue)
            }
          }} />
        <SelectCard label={t('imports.rules.editor.category')}>
          <EntitySelect aria-label={t('imports.rules.editor.category')} value={categoryId || null} clearable placeholder={t('imports.rules.editor.not_set')}
            onChange={(id) => setCategoryId(id ?? '')}
            options={own(categories).filter((c) => (!c.isArchived || c.id === categoryId) && (!suggestion.type || c.type === suggestion.type)).map((c) => ({ value: c.id, label: c.name, icon: c.icon || 'pending' }))} />
        </SelectCard>
        <SelectCard label={t('imports.rules.editor.payee')}>
          <EntitySelect aria-label={t('imports.rules.editor.payee')} value={payeeValue || null} clearable placeholder={t('imports.rules.editor.not_set')}
            onChange={(id) => {
              if (id === NEW_PAYEE) {
                return
              }
              setPayeeId(id ?? '')
              setNewPayeeName('')
              setPayeeTyped(false)
              setPayeeArchived(false)
              setChosenPayeeLost('')
            }}
            options={payeeOptions}
            onCreate={online && accessState !== 'readonly' ? (name) => {
              // an existing payee is kept by id, so Save checks it is still there instead of making it again
              const existing = resolveSuggestedPayee(payees, name, ownerId)
              setPayeeId(existing.kind === 'active' ? existing.payee.id : '')
              setNewPayeeName(existing.kind === 'active' ? '' : name)
              setPayeeTyped(existing.kind !== 'active')
              setPayeeArchived(false)
              setChosenPayeeLost('')
            } : undefined}
            createValidator={isValidPayeeName} />
        </SelectCard>
        {payeeProblem !== '' && (
          <p className="px-1 text-sm text-destructive" role="alert">{t(`imports.suggestions.${payeeProblem}`)}</p>
        )}
        <p className="min-h-4 px-1 text-xs text-muted-foreground" aria-live="polite">
          {!previewable || preview.isError
            ? ''
            : preview.data === undefined || preview.isPending
              ? t('common.app.modal.loading.data_loading')
              : t('imports.rules.editor.match_count', { count: preview.data.matched })}
        </p>
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={onDone}>{t('common.button.cancel.label')}</Button>
          <Button type="button" disabled={busy || !online || !complete || (newPayeeName !== '' && ownerId === undefined)} onClick={() => void save()}>{t('common.button.save.label')}</Button>
        </div>
      </div>
    </ResponsiveDialog>
  )
}
