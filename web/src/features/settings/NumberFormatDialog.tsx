import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { CommandEmpty, CommandItem } from '@/components/ui/command'
import { PickerSheet } from '@/components/PickerSheet'
import { useOnline } from '@/hooks/useOnline'
import { rankByName } from '@/lib/search'
import { applyRecipe } from '@/lib/numberFormat/apply'
import { currencyLabel, deriveRecipe, recipeJson } from '@/lib/numberFormat/recipe'
import type { MoneyCurrency } from '@/lib/money'
import { UserOptions } from '@/api/dto/user'
import { useUserData, userOption } from '@/features/user/queries'
import { localeEntries } from '@/features/numberFormat/locales'
import { useNumberRecipe, useUpdateNumberFormat } from '@/features/numberFormat/useNumberFormat'

interface NumberFormatDialogProps {
  open: boolean
  onClose: () => void
  currency: MoneyCurrency | null
}

const SAMPLE = '1234.56'

export function NumberFormatDialog({ open, onClose, currency }: NumberFormatDialogProps) {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const { data: user } = useUserData()
  const stored = userOption(user, UserOptions.NUMBER_FORMAT)
  const recipe = useNumberRecipe()
  const update = useUpdateNumberFormat()
  const lang = i18n.language

  const entries = useMemo(() => {
    if (!open) return []
    const label = currency ? currencyLabel(currency.symbol, currency.code) : ''
    const decimals = currency?.fractionDigits ?? 2
    return localeEntries(lang, recipe.locale).map((entry) => {
      const derived = deriveRecipe(entry.tag)
      return { ...entry, recipe: derived, sample: applyRecipe(SAMPLE, derived, label, decimals) }
    })
  }, [open, lang, recipe.locale, currency])

  const pick = (next: (typeof entries)[number]) => {
    if (!online) return
    if (stored !== recipeJson(next.recipe)) update.mutate(next.recipe)
    onClose()
  }

  return (
    <PickerSheet
      open={open}
      onClose={onClose}
      title={t('user.page.settings.profile.number_format.title')}
      searchLabel={t('user.page.settings.profile.number_format.search_placeholder')}
      currentValue={recipe.locale}
    >
      {(search) => (
        <>
          <CommandEmpty />
          {rankByName(entries, (e) => e.names, search).map((entry) => (
            <CommandItem
              key={entry.tag}
              value={entry.tag}
              disabled={!online}
              data-checked={entry.tag === recipe.locale}
              onSelect={() => pick(entry)}
            >
              <span className="flex-1">{entry.label}</span>
              <span className="text-xs text-muted-foreground tabular-nums">{entry.sample}</span>
            </CommandItem>
          ))}
        </>
      )}
    </PickerSheet>
  )
}
