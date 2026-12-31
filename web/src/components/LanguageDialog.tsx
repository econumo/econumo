import { Check } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { getLocaleOptions, locale } from '@/lib/config'
import { getToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import { updateLanguage } from '@/api/user'
import i18n from '@/app/i18n'

export function applyLocale(value: string): void {
  locale(value)
  trackEvent(METRICS.USER_UPDATE_LANGUAGE)
  void i18n.changeLanguage(value)
  document.documentElement.lang = value
  // Best-effort server-side persist for future background emails; login
  // capture self-corrects if this is offline/fails.
  if (getToken() !== null) {
    updateLanguage(value).catch(() => {})
  }
}

// Two languages, pick-one: a short list of buttons with a check on the
// active one, same idiom as SortDialog.
export function LanguageDialog({ open, onClose, onChanged }: { open: boolean; onClose: () => void; onChanged?: () => void }) {
  const { t } = useTranslation()
  return (
    <ResponsiveDialog open={open} onOpenChange={(o) => !o && onClose()} title={t('settings.language.menu_item')}>
      <div className="flex flex-col gap-2 [&_button]:h-11">
        {getLocaleOptions().map((option) => (
          <Button
            key={option.value}
            type="button"
            variant={option.value === i18n.language ? 'secondary' : 'ghost'}
            className="justify-between"
            onClick={() => {
              applyLocale(option.value)
              onChanged?.()
              onClose()
            }}
          >
            {option.label}
            {option.value === i18n.language ? <Check className="size-4" /> : null}
          </Button>
        ))}
      </div>
    </ResponsiveDialog>
  )
}
