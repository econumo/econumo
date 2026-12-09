import type { AccountCredit } from './accountCredit'

const AMBER_FROM = 0.9

function fillTone(credit: AccountCredit, selected: boolean) {
  if (selected) return 'bg-white'
  if (credit.over) return 'bg-destructive'
  if (credit.ratio >= AMBER_FROM) return 'bg-amber-500'
  return 'bg-muted-foreground/60'
}

export function CreditStrip({ credit, selected }: { credit: AccountCredit; selected: boolean }) {
  return (
    <span aria-hidden className={`absolute inset-x-0 bottom-0 h-1 ${selected ? 'bg-white/25' : 'bg-muted-foreground/15'}`}>
      <span
        data-testid="credit-strip-fill"
        className={`block h-full ${fillTone(credit, selected)}`}
        style={{ width: `${credit.ratio * 100}%` }}
      />
    </span>
  )
}
