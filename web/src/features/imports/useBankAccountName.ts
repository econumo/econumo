import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import type { ExternalAccountDto, ImportCardDto, ImportSourceDto } from '@/api/dto/imports'

type Named = Pick<ImportCardDto, 'externalAccountId' | 'externalName'>

// The server names an account that was never mapped by its id. The bank's own name for it is
// known only to a device that has synced, under whichever sign-in that was.
export function useBankAccountName() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  return (source: (Pick<ImportSourceDto, 'id'> & { cards: Named[] }) | null | undefined, id: string): string => {
    const saved = source?.cards.find((c) => c.externalAccountId === id)?.externalName
    if (saved && saved !== id) {
      return saved
    }
    const lists = source ? queryClient.getQueriesData<ExternalAccountDto[]>({ queryKey: ['importExternalAccounts', source.id] }) : []
    const listed = lists.flatMap(([, accounts]) => accounts ?? []).findLast((a) => a.externalAccountId === id && a.externalName)
    return listed?.externalName ?? `${t('imports.simplefin.accounts.unnamed')} ${id.slice(-4)}`
  }
}
