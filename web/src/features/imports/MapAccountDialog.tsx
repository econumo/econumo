import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useUiStore } from '@/app/uiStore'
import type { ImportCardDto, ImportProvider } from '@/api/dto/imports'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { useAccounts } from '@/features/accounts/queries'
import { useCurrencies } from '@/features/currencies/queries'
import { usableIdForCode } from '@/features/currencies/selectable'
import { canWriteToAccount } from '@/features/connections/shared'
import { useUserData } from '@/features/user/queries'
import { apiErrorMessage } from '@/lib/apiError'
import { isValidAccountName } from '@/lib/validation'
import { EntitySelect } from '@/features/transactions/EntitySelect'
import { SelectCard } from '@/features/transactions/SelectCard'
import { isBankProvider } from './providers'
import { useLinkImportAccount } from './queries'
import { useBankAccountName, useKnownBankName } from './useBankAccountName'

export function MapAccountDialog({ sourceId, provider, card, onClose }: { sourceId: string; provider: ImportProvider | undefined; card: ImportCardDto | null; onClose: () => void }) {
  const { t } = useTranslation()
  const online = useOnline()
  const bankName = useBankAccountName()
  const knownName = useKnownBankName()
  const ns = isBankProvider(provider) ? 'imports.simplefin.accounts' : 'imports.apple_wallet.cards'
  const { data: accounts = [] } = useAccounts()
  const { data: user } = useUserData()
  const { data: currencies } = useCurrencies()
  const openAccountModal = useUiStore((s) => s.openAccountModal)
  const link = useLinkImportAccount()
  // a remap starts from the card's current account; null = nothing picked yet
  const [picked, setPicked] = useState<string | null>(null)
  const current = card?.state === 'mapped' ? card.accountId : ''
  const accountId = picked ?? current
  // link-account takes any account I can add transactions to (mine, or shared
  // with me as admin/user), so the picker lists exactly those. Within that,
  // accounts already in the card's currency come first (Array#sort is stable,
  // so ties keep their original account-list order).
  const writableAccounts = accounts.filter((a) => canWriteToAccount(a, user?.id))
  const pickerAccounts = card
    ? [...writableAccounts].sort((a, b) => Number(b.currency.code === card.externalCurrency) - Number(a.currency.code === card.externalCurrency))
    : writableAccounts
  // A bank account's rows carry its own currency. Once it has synced, the server
  // refuses a mapping in another currency; before that it cannot tell, and the
  // first sync converts every amount, so the user is told instead.
  const pickedCurrency = accounts.find((a) => a.id === accountId)?.currency.code ?? ''
  const bankCurrency = card?.externalCurrency ?? ''
  const convertWarning = isBankProvider(provider) && card !== null && card.tapCount === 0 &&
    bankCurrency !== '' && pickedCurrency !== '' && bankCurrency.toUpperCase() !== pickedCurrency.toUpperCase()

  const cardName = !card ? '' : isBankProvider(provider) ? bankName({ id: sourceId, cards: [card] }, card.externalAccountId) : card.externalName
  // a made-up name is no name for an account
  const suggestedName = !card ? '' : isBankProvider(provider) ? knownName({ id: sourceId, cards: [card] }, card.externalAccountId) ?? '' : card.externalName
  const createAccount = (name: string) => openAccountModal({
    name,
    // an Apple Wallet card's currency is that of its last merchant
    currencyId: isBankProvider(provider) ? usableIdForCode(bankCurrency, currencies ?? []) ?? undefined : undefined,
    onCreated: (account) => setPicked(account.id),
  })

  const close = () => {
    setPicked(null)
    onClose()
  }

  const submit = () => {
    if (!card || !accountId || accountId === current) {
      return
    }
    link.mutate(
      { sourceId, externalAccountId: card.externalAccountId, accountId, externalName: knownName({ id: sourceId, cards: [card] }, card.externalAccountId) ?? card.externalName },
      {
        onSuccess: (result) => {
          close()
          const run = result.run
          // a remap of a card with nothing queued converts nothing worth a toast
          if (run && run.importedCount + run.matchedCount + run.skippedCount > 0) {
            toast.success(t(`${ns}.mapped_toast`, {
              imported: run.importedCount, matched: run.matchedCount, skipped: run.skippedCount,
            }))
          } else if (isBankProvider(provider) && !current) {
            toast.success(t('imports.simplefin.accounts.mapped_next_toast'))
          }
        },
        onError: (err) => toast.error(apiErrorMessage(err)),
      },
    )
  }

  return (
    <ResponsiveDialog
      open={card !== null}
      onOpenChange={(o) => !o && close()}
      title={t(`${ns}.map_modal.header`, { card: cardName })}
    >
      <div className="flex flex-col gap-3">
        {/* the app's account picker, as on a transaction: searchable, a sheet on a phone */}
        <SelectCard label={t(`${ns}.map_modal.account`)}>
          <EntitySelect
            aria-label={t(`${ns}.map_modal.account`)}
            title={t(`${ns}.map_modal.account`)}
            value={accountId || null}
            onChange={(id) => setPicked(id ?? '')}
            options={pickerAccounts.map((a) => ({ value: a.id, label: a.name, icon: a.icon }))}
            onCreate={online ? createAccount : undefined}
            createValidator={isValidAccountName}
            createSuggestion={suggestedName.slice(0, 64)}
          />
        </SelectCard>
        {/* mounted while empty, so screen readers announce the text when it appears */}
        <p role="status" className="text-sm text-amber-700 empty:hidden dark:text-amber-300">
          {convertWarning ? t(`${ns}.map_modal.currency_warning`, { from: bankCurrency, to: pickedCurrency }) : null}
        </p>
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={close}>{t('common.button.cancel.label')}</Button>
          <Button type="button" disabled={!accountId || accountId === current || link.isPending || !online} onClick={submit}>{t(`${ns}.map_modal.submit`)}</Button>
        </div>
      </div>
    </ResponsiveDialog>
  )
}
