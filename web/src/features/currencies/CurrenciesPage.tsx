import { useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import type { CurrencyListItemDto, CurrencyRateDto } from '@/api/dto/currency'
import { apiErrorMessage } from '@/lib/apiError'
import { dayKey, formatDate, formatShortDay } from '@/lib/datetime'
import { useOnline } from '@/hooks/useOnline'
import { ClassificationList, type RowSwitchState } from '@/features/classifications/ClassificationList'
import { useUserData, userCurrencyId } from '@/features/user/queries'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { normalize, round } from '@/lib/decimal'
import { ratesProvider, type RatesProvider } from '@/lib/config'
import { CurrencyDialog } from './CurrencyDialog'
import {
  useCurrencies,
  useCurrencyRates,
  useCreateCurrency,
  useUpdateCurrency,
  useDeleteCurrency,
  useHideCurrency,
  useShowCurrency,
  useHideAllCurrencies,
  useShowAllCurrencies,
} from './queries'

// ClassificationItem wants a position (the index fills in — the server
// orders by code and the list is not user-orderable) and an isArchived flag
// (currencies have no archival, so it is constant 0).
type CurrencyRow = CurrencyListItemDto & { position: number; isArchived: 0 }

// The globals list is the whole ISO table, so the few a user actually enabled
// would otherwise be scattered through the alphabet: the base currency leads,
// then the enabled ones, server code order preserved inside each group.
const baseThenEnabled = (baseId: string | undefined) => (a: CurrencyListItemDto, b: CurrencyListItemDto) =>
  Number(b.id === baseId) - Number(a.id === baseId) || a.isHidden - b.isHidden

// A custom rate is shown with exactly the digits the user typed. A provider rate
// carries up to 8 decimals: it is rounded to 4, or to 4 significant digits below 1
// (0.0000613 stays whole rather than becoming 0.0001), and then loses the zeros
// the rounding left (0.04999999 reads 0.05, like a stored 0.05).
function shownRate(rate: string, scope: CurrencyListItemDto['scope']): string {
  const plain = normalize(rate)
  if (scope !== 'global') return plain
  const [int, frac = ''] = plain.split('.')
  const leadingZeros = int === '0' ? (frac.match(/^0*/)?.[0].length ?? 0) : 0
  return normalize(round(plain, leadingZeros + 4))
}

// Proper nouns, never translated. The ECB's terms ask that its reproduced
// rates cite it as the source.
const RATES_SOURCES: Record<RatesProvider, { name: string; href: string }> = {
  frankfurter: { name: 'Frankfurter', href: 'https://frankfurter.dev' },
  ecb: {
    name: 'European Central Bank',
    href: 'https://www.ecb.europa.eu/stats/policy_and_exchange_rates/euro_reference_exchange_rates/html/index.en.html',
  },
  openexchangerates: { name: 'Open Exchange Rates', href: 'https://openexchangerates.org' },
}

// The day the provider's rates were last downloaded. Only global currencies count:
// a custom currency's fixed rate is dated by its creation, and the server may date
// the base's own row from that. Days are UTC, so west of it the newest one can be
// the viewer's tomorrow: that download happened today.
function ratesUpdatedDay(rates: CurrencyRateDto[], globals: CurrencyListItemDto[], baseId: string | undefined): string | null {
  const ids = new Set(globals.map((c) => c.id).filter((id) => id !== baseId))
  const days = rates.filter((r) => ids.has(r.currencyId)).map((r) => dayKey(r.updatedAt)).sort()
  const latest = days.at(-1)
  if (!latest) return null
  const today = formatDate(new Date())
  return latest > today ? today : latest
}

export function CurrenciesPage() {
  const { t, i18n } = useTranslation()
  const money = useMoneyFormat()
  const online = useOnline()
  const { data: user } = useUserData()
  const { data: currencies } = useCurrencies()
  const { data: rates } = useCurrencyRates()

  const createCurrency = useCreateCurrency()
  const updateCurrency = useUpdateCurrency()
  const deleteCurrency = useDeleteCurrency()
  const hideCurrency = useHideCurrency()
  const showCurrency = useShowCurrency()
  const hideAllCurrencies = useHideAllCurrencies()
  const showAllCurrencies = useShowAllCurrencies()

  const [dialog, setDialog] = useState<{ open: boolean; currency: CurrencyListItemDto | null }>({ open: false, currency: null })
  const [error, setError] = useState<string | null>(null)

  // Own customs are not sorted by isHidden: they have no enable/disable switch,
  // so the flag would reorder them by something the user cannot see.
  // Rates are stored per base, so any rate row names the instance base. With no
  // rates loaded at all the base is unknown and the list keeps its plain order.
  const baseId = rates?.[0]?.baseCurrencyId
  const own = currencies?.filter((c) => c.scope === 'own' && c.isDeleted === 0) ?? []
  const globals = currencies?.filter((c) => c.scope === 'global' && c.isDeleted === 0).sort(baseThenEnabled(baseId)) ?? []
  const items: CurrencyRow[] = [...own, ...globals].map((c, i) => ({ ...c, position: i, isArchived: 0 as const }))
  const profileId = userCurrencyId(user)
  const rateFor = (id: string) => rates?.find((r) => r.currencyId === id)
  const baseCurrency = currencies?.find((c) => c.id === baseId)

  const mutate = (fn: { mutate: (id: string, opts: { onError: (e: unknown) => void }) => void }, id: string) => {
    setError(null)
    fn.mutate(id, { onError: (e) => setError(apiErrorMessage(e)) })
  }

  // The bulk link acts on the non-locked globals: with any still enabled it
  // disables all, otherwise it re-enables all. No non-locked globals = no link.
  const bulkTargets = globals.filter((c) => c.id !== baseId && c.id !== profileId)
  const anyGlobalEnabled = bulkTargets.some((c) => c.isHidden === 0)
  const bulkAction =
    bulkTargets.length === 0 ? null : (
      <button
        type="button"
        disabled={!online}
        className="cursor-pointer text-sm text-muted-foreground hover:text-foreground hover:underline disabled:cursor-default disabled:opacity-50 disabled:no-underline"
        onClick={() => {
          setError(null)
          ;(anyGlobalEnabled ? hideAllCurrencies : showAllCurrencies).mutate(undefined, {
            onError: (e) => setError(apiErrorMessage(e)),
          })
        }}
      >
        {anyGlobalEnabled
          ? t('classifications.currencies.pages.settings.disable_all')
          : t('classifications.currencies.pages.settings.enable_all')}
      </button>
    )

  const provider = ratesProvider()
  const source = provider ? RATES_SOURCES[provider] : null
  const updatedDay = ratesUpdatedDay(rates ?? [], globals, baseId)
  const sourceLine = source ? (
    <p className="-mt-1.5 mb-3 px-1 text-xs text-muted-foreground">
      <Trans
        i18nKey={
          updatedDay
            ? 'classifications.currencies.pages.settings.rates_source_updated'
            : 'classifications.currencies.pages.settings.rates_source'
        }
        values={{ provider: source.name, date: updatedDay ? formatShortDay(updatedDay, i18n.language) : undefined }}
        components={{ a: <a href={source.href} target="_blank" rel="noopener noreferrer" className="text-econumo-link underline-offset-2 hover:underline" /> }}
      />
    </p>
  ) : null

  const closeDialog = () => {
    setDialog({ open: false, currency: null })
    setError(null)
  }
  const openDialog = (currency: CurrencyListItemDto | null) => {
    setError(null)
    setDialog({ open: true, currency })
  }

  return (
    <>
      <ClassificationList<CurrencyRow>
        title={t('classifications.currencies.pages.settings.header')}
        heading={t('classifications.currencies.pages.settings.menu_item')}
        info={t('classifications.currencies.pages.settings.info')}
        alert={
          <>
            {sourceLine}
            {error && !dialog.open ? <p className="px-1 text-sm text-destructive">{error}</p> : null}
          </>
        }
        createLabel={t('classifications.currencies.pages.settings.create_currency')}
        deleteTitle={t('classifications.currencies.modals.delete.title')}
        archivedLabel="" // never rendered: CurrencyRow pins isArchived to 0
        items={items}
        analyticsType="currency"
        sections={[
          { label: t('classifications.currencies.pages.settings.my_currencies'), match: (c) => c.scope === 'own' },
          { label: t('classifications.currencies.pages.settings.global_currencies'), match: (c) => c.scope === 'global', action: bulkAction },
        ]}
        meta={(c) => {
          if (c.id === baseId) {
            return <span className="truncate text-xs text-muted-foreground">{t('classifications.currencies.pages.settings.base_caption', { code: c.code })}</span>
          }
          // A currency the rates provider does not cover has no row and so no
          // rate line, never 1:1. A rate line names the currency by its symbol,
          // so it replaces the code line; a row without one keeps the code.
          const rate = rateFor(c.id)
          if (!rate) {
            return <span className="truncate text-xs text-muted-foreground">{c.scope === 'own' ? `${c.code} · ${c.symbol}` : c.code}</span>
          }
          const shown = shownRate(rate.rate, c.scope)
          return (
            <span className="truncate text-xs text-muted-foreground">
              {t('classifications.currencies.pages.settings.rate_caption', {
                base: money.exact('1', baseCurrency ?? null, { decimals: 0 }),
                rate: money.exact(shown, c, { decimals: shown.split('.')[1]?.length ?? 0 }),
              })}
            </span>
          )
        }}
        rowActions={(c) => {
          if (c.scope === 'own') {
            return undefined // default Edit/Delete menu; Delete is the only lifecycle action
          }
          // Globals still need the kebab menu for the mobile sheet's
          // Enable/Disable action, since the switch itself isn't reachable there.
          const locked = c.id === baseId || c.id === profileId
          return [
            {
              label: c.isHidden === 0 ? t('classifications.currencies.pages.settings.disable_currency') : t('classifications.currencies.pages.settings.enable_currency'),
              disabled: locked,
              title:
                c.id === baseId
                  ? t('classifications.currencies.pages.settings.locked_base')
                  : c.id === profileId
                    ? t('classifications.currencies.pages.settings.locked_profile')
                    : undefined,
              onSelect: () => mutate(c.isHidden === 0 ? hideCurrency : showCurrency, c.id),
            },
          ]
        }}
        rowSwitch={(c): RowSwitchState | null => {
          // Own customs have one lifecycle action, Delete, so they carry no
          // switch. Globals keep the enable/disable toggle; the base and
          // profile currencies must stay enabled, so theirs are locked.
          if (c.scope === 'own') {
            return null
          }
          const locked = c.id === baseId || c.id === profileId
          return {
            checked: c.isHidden === 0,
            disabled: locked,
            title:
              c.id === baseId
                ? t('classifications.currencies.pages.settings.locked_base')
                : c.id === profileId
                  ? t('classifications.currencies.pages.settings.locked_profile')
                  : undefined,
            ariaLabel: `enable ${c.name}`,
            onToggle: () => mutate(c.isHidden === 0 ? hideCurrency : showCurrency, c.id),
          }
        }}
        onCreate={() => openDialog(null)}
        onEdit={(c) => openDialog(c)}
        onDelete={(id) => mutate(deleteCurrency, id)}
      />

      <CurrencyDialog
        open={dialog.open}
        currency={dialog.currency}
        currentRate={dialog.currency ? rateFor(dialog.currency.id)?.rate : undefined}
        baseCode={baseCurrency?.code}
        serverError={error}
        onClose={closeDialog}
        onSubmit={(form) => {
          setError(null)
          if (dialog.currency) {
            updateCurrency.mutate(
              { id: dialog.currency.id, name: form.name, symbol: form.symbol, fractionDigits: form.fractionDigits, rate: form.rate },
              { onSuccess: closeDialog, onError: (e) => setError(apiErrorMessage(e)) },
            )
          } else {
            createCurrency.mutate(
              { code: form.code, name: form.name, symbol: form.symbol || undefined, fractionDigits: form.fractionDigits, rate: form.rate },
              { onSuccess: closeDialog, onError: (e) => setError(apiErrorMessage(e)) },
            )
          }
        }}
      />

    </>
  )
}
