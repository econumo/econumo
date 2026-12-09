import type { AccountCredit } from './accountCredit'

const AMBER_FROM = 0.9

function fillTone(credit: AccountCredit) {
  if (credit.over) return 'bg-destructive'
  if (credit.ratio >= AMBER_FROM) return 'bg-amber-500'
  return 'bg-muted-foreground/60'
}

export function CreditStrip({ credit }: { credit: AccountCredit }) {
  return (
    <span aria-hidden className="absolute inset-x-0 bottom-0 h-1 bg-muted-foreground/15">
      <span
        data-testid="credit-strip-fill"
        className={`block h-full ${fillTone(credit)}`}
        style={{ width: `${credit.ratio * 100}%` }}
      />
    </span>
  )
}
