import type { ExternalAccountDto, ImportCardDto, ImportSourceDto } from '@/api/dto/imports'

// Bridge accounts merged over the server's mapping rows: an account the
// bridge reports that no row exists for yet shows up unmapped. The server
// knows no bank name for an account that was never mapped and names it by
// its id, so the bank's name wins there.
export function mergeCards(source: ImportSourceDto | null, external: ExternalAccountDto[] | undefined): ImportCardDto[] {
  if (!source) {
    return []
  }
  const byId = new Map(source.cards.map((c) => [c.externalAccountId, c]))
  const merged = (external ?? []).map((a) => {
    const card = byId.get(a.externalAccountId)
    if (card) {
      // a mapping saved before the first sync stores no currency; the bank's is the one to show
      return {
        ...card,
        externalName: card.externalName === card.externalAccountId && a.externalName ? a.externalName : card.externalName,
        externalCurrency: card.externalCurrency || a.externalCurrency,
      }
    }
    return {
      externalAccountId: a.externalAccountId, externalName: a.externalName, externalCurrency: a.externalCurrency,
      state: a.state, accountId: a.accountId, queuedCount: 0, tapCount: 0, lastSeenAt: '',
    }
  })
  const seen = new Set(merged.map((c) => c.externalAccountId))
  return [...merged, ...source.cards.filter((c) => !seen.has(c.externalAccountId))]
}
