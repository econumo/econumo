import { useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Info } from 'lucide-react'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { useOnline } from '@/hooks/useOnline'
import { isAiDecisionsEnabled, isAiEnabled } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'

export interface AiSuggestionSwitches {
  suggestRules: boolean
  suggestFill: boolean
  suggestIcons: boolean
  importFiles: boolean
}

type AiInfoFeature = 'suggest_rules' | 'suggest_fill' | 'suggest_icons' | 'import_files'

function SwitchRow({ id, feature, label, onOpenInfo, infoButtonRef, children }: {
  id: string
  feature?: AiInfoFeature
  label: string
  onOpenInfo?: (feature: AiInfoFeature) => void
  infoButtonRef?: (el: HTMLButtonElement | null) => void
  children: ReactNode
}) {
  const { t } = useTranslation()
  return (
    <div className="rounded-lg bg-econumo-card px-4 py-3.5">
      <div className="flex items-center justify-between gap-4">
        <div className="flex min-w-0 items-center gap-1">
          <label id={`${id}-label`} htmlFor={id} className="text-sm">
            {label}
          </label>
          {feature && onOpenInfo ? (
          <button
            ref={infoButtonRef}
            type="button"
            aria-label={t('user.page.settings.profile.ai.info_button')}
            aria-describedby={`${id}-label`}
            aria-haspopup="dialog"
            onClick={() => onOpenInfo(feature)}
            className="inline-flex size-7 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <Info className="size-4" aria-hidden="true" />
          </button>
          ) : null}
        </div>
        {children}
      </div>
    </div>
  )
}

function ImportsInfo({ summary, newPayee }: { summary: string; newPayee: string }) {
  const { t } = useTranslation()
  return (
    <>
      <p>{summary}</p>
      <p>{newPayee}</p>
      <div>
        <p>{t('user.page.settings.profile.ai.info_sees')}</p>
        <ul className="list-disc pl-5">
          <li>{t('user.page.settings.profile.ai.info_payee')}</li>
          <li>{t('user.page.settings.profile.ai.info_type')}</li>
          <li>{t('user.page.settings.profile.ai.info_account')}</li>
          <li>{t('user.page.settings.profile.ai.info_categories')}</li>
          <li>{t('user.page.settings.profile.ai.info_payees')}</li>
          <li>{t('user.page.settings.profile.ai.info_locale')}</li>
        </ul>
      </div>
      <p>{t('user.page.settings.profile.ai.info_never')}</p>
      <p>{t('user.page.settings.profile.ai.info_imports_shared')}</p>
    </>
  )
}

// sourced from the icon prompt builders (internal/onboarding/prompts.go): the item's name, a
// category's type, an account's currency code, the language and the time zone
function IconsInfo() {
  const { t } = useTranslation()
  return (
    <>
      <p>{t('user.page.settings.profile.ai.suggest_icons_info')}</p>
      <div>
        <p>{t('user.page.settings.profile.ai.info_sees')}</p>
        <ul className="list-disc pl-5">
          <li>{t('user.page.settings.profile.ai.info_icon_name')}</li>
          <li>{t('user.page.settings.profile.ai.info_icon_type')}</li>
          <li>{t('user.page.settings.profile.ai.info_icon_currency')}</li>
          <li>{t('user.page.settings.profile.ai.info_locale')}</li>
        </ul>
      </div>
      <p>{t('user.page.settings.profile.ai.info_never')}</p>
    </>
  )
}

// sourced from the column guesser's payload (internal/transaction/suggest_columns.go): the header
// names, each column's kind of values and negatives flag, and the language; a statement read is the
// separate, consented whole-file exception stated in info_import_files_never
function ImportFilesInfo() {
  const { t } = useTranslation()
  return (
    <>
      <p>{t('user.page.settings.profile.ai.import_files_info')}</p>
      <div>
        <p>{t('user.page.settings.profile.ai.info_sees')}</p>
        <ul className="list-disc pl-5">
          <li>{t('user.page.settings.profile.ai.info_import_files_row')}</li>
          <li>{t('user.page.settings.profile.ai.info_import_files_types')}</li>
          <li>{t('user.page.settings.profile.ai.info_language')}</li>
        </ul>
      </div>
      <p>{t('user.page.settings.profile.ai.info_import_files_never')}</p>
    </>
  )
}

export function AiDialog({ open, onClose, enabled, onChange, suggestRules, suggestFill, suggestIcons, importFiles, onSuggestionsChange }: {
  open: boolean
  onClose: () => void
  enabled: boolean
  onChange: (enabled: boolean) => void
  suggestRules: boolean
  suggestFill: boolean
  suggestIcons: boolean
  importFiles: boolean
  onSuggestionsChange: (change: Partial<AiSuggestionSwitches>) => void
}) {
  const { t } = useTranslation()
  const online = useOnline()
  // a switch shows only when the server has the model its feature needs: the import jobs and
  // the column guess ask the chat model, icons the decision model
  const chat = isAiEnabled()
  const decisions = isAiDecisionsEnabled()
  // the feature stays set after closing so the sheet keeps its text while it animates out
  const [infoOpen, setInfoOpen] = useState(false)
  const [shownInfo, setShownInfo] = useState<AiInfoFeature>('suggest_rules')
  // the info dialog has no Radix trigger, so focus is handed back to its button by hand
  const infoButtons = useRef<Partial<Record<AiInfoFeature, HTMLButtonElement | null>>>({})
  const infoButtonRef = (feature: AiInfoFeature) => (el: HTMLButtonElement | null) => {
    infoButtons.current[feature] = el
  }
  const openInfo = (feature: AiInfoFeature) => {
    trackEvent(METRICS.USER_AI_INFO_OPEN, { feature })
    setShownInfo(feature)
    setInfoOpen(true)
  }
  const infoTitles: Record<AiInfoFeature, string> = {
    suggest_rules: t('user.page.settings.profile.ai.suggest_rules_label'),
    suggest_fill: t('user.page.settings.profile.ai.suggest_fill_label'),
    suggest_icons: t('user.page.settings.profile.ai.suggest_icons_label'),
    import_files: t('user.page.settings.profile.ai.import_files_label'),
  }
  return (
    <ResponsiveDialog open={open} onOpenChange={(o) => !o && onClose()} title={t('user.page.settings.profile.ai.menu_item')}>
      <div className="flex flex-col gap-4">
        {/* laid out like the analytics dialog: the privacy promise leads */}
        <div className="flex flex-col gap-2 text-sm">
          <p>{t('user.page.settings.profile.ai.promise')}</p>
          <p className="text-muted-foreground">{t('user.page.settings.profile.ai.description')}</p>
        </div>
        <SwitchRow
          id="profile-ai"
          label={t('user.page.settings.profile.ai.label')}
        >
          <Switch id="profile-ai" disabled={!online} checked={enabled} onCheckedChange={onChange} />
        </SwitchRow>
        {enabled ? (
          <div className="flex flex-col gap-2">
            {chat ? (
              <SwitchRow
                id="profile-ai-suggest-fill"
                feature="suggest_fill"
                label={t('user.page.settings.profile.ai.suggest_fill_label')}
                onOpenInfo={openInfo}
                infoButtonRef={infoButtonRef('suggest_fill')}
              >
                <Switch
                  id="profile-ai-suggest-fill"
                  disabled={!online}
                  checked={suggestFill}
                  onCheckedChange={(checked) => onSuggestionsChange({ suggestFill: checked })}
                />
              </SwitchRow>
            ) : null}
            {chat ? (
              <SwitchRow
                id="profile-ai-suggest-rules"
                feature="suggest_rules"
                label={t('user.page.settings.profile.ai.suggest_rules_label')}
                onOpenInfo={openInfo}
                infoButtonRef={infoButtonRef('suggest_rules')}
              >
                <Switch
                  id="profile-ai-suggest-rules"
                  disabled={!online}
                  checked={suggestRules}
                  onCheckedChange={(checked) => onSuggestionsChange({ suggestRules: checked })}
                />
              </SwitchRow>
            ) : null}
            {decisions ? (
              <SwitchRow
                id="profile-ai-suggest-icons"
                feature="suggest_icons"
                label={t('user.page.settings.profile.ai.suggest_icons_label')}
                onOpenInfo={openInfo}
                infoButtonRef={infoButtonRef('suggest_icons')}
              >
                <Switch
                  id="profile-ai-suggest-icons"
                  disabled={!online}
                  checked={suggestIcons}
                  onCheckedChange={(checked) => onSuggestionsChange({ suggestIcons: checked })}
                />
              </SwitchRow>
            ) : null}
            {chat ? (
              <SwitchRow
                id="profile-ai-import-files"
                feature="import_files"
                label={t('user.page.settings.profile.ai.import_files_label')}
                onOpenInfo={openInfo}
                infoButtonRef={infoButtonRef('import_files')}
              >
                <Switch
                  id="profile-ai-import-files"
                  disabled={!online}
                  checked={importFiles}
                  onCheckedChange={(checked) => onSuggestionsChange({ importFiles: checked })}
                />
              </SwitchRow>
            ) : null}
          </div>
        ) : null}
      </div>
      <ResponsiveDialog
        open={infoOpen}
        onOpenChange={setInfoOpen}
        title={infoTitles[shownInfo]}
        onCloseAutoFocus={(e) => {
          e.preventDefault()
          infoButtons.current[shownInfo]?.focus()
        }}
      >
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-2 text-sm text-muted-foreground">
            {shownInfo === 'suggest_icons' ? (
              <IconsInfo />
            ) : shownInfo === 'import_files' ? (
              <ImportFilesInfo />
            ) : (
              <ImportsInfo
                summary={t(shownInfo === 'suggest_rules' ? 'user.page.settings.profile.ai.suggest_rules_info' : 'user.page.settings.profile.ai.suggest_fill_info')}
                newPayee={t(shownInfo === 'suggest_rules' ? 'user.page.settings.profile.ai.suggest_rules_info_new_payee' : 'user.page.settings.profile.ai.suggest_fill_info_new_payee')}
              />
            )}
          </div>
          <Button type="button" variant="secondary" className="h-11 w-full" onClick={() => setInfoOpen(false)}>
            {t('common.button.close.label')}
          </Button>
        </div>
      </ResponsiveDialog>
    </ResponsiveDialog>
  )
}
