import type { ComponentType, KeyboardEvent, ReactNode } from 'react'
import { useFitLevel } from '@/hooks/useFitLevel'

/** The answer to the report's question: what it covers, the figure, and one line of context. */
export function ReportHeadline({ label, caption, amount, amountClass = '', aside, context, top, scope, className = '' }: {
  label: string
  caption: ReactNode
  /** the figure: exact, whole and short renderings, the first that fits the width is shown */
  amount: string | readonly string[]
  amountClass?: string
  /** beside the figure: what it is ("saved"), a rate, an average */
  aside?: ReactNode
  context?: ReactNode
  /** above the caption: a selected row and its actions */
  top?: ReactNode
  /** the quiet scope picker, top right; on a phone it takes its own row so the figure keeps the width */
  scope?: ReactNode
  className?: string
}) {
  const levels = typeof amount === 'string' ? [amount] : amount
  // a very large figure (IRR, IDR) on a phone steps down instead of running off the screen
  const [level, fitRef] = useFitLevel(levels.length, 0, levels.join('|'))
  return (
    <div className="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between sm:gap-3">
      {scope ? <div className="flex justify-end sm:order-last">{scope}</div> : null}
      <section aria-label={label} className={`flex min-w-0 flex-col gap-0.5 ${className}`}>
        {top}
        <span className="text-sm text-muted-foreground">{caption}</span>
        <span ref={fitRef} className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1">
          <span className={`text-3xl leading-tight tracking-tight whitespace-nowrap tabular-nums sm:text-4xl ${amountClass}`} title={level > 0 ? levels[0] : undefined}>{levels[level]}</span>
          {aside ? <span className="text-sm text-muted-foreground">{aside}</span> : null}
        </span>
        {context ? <div className="text-sm text-muted-foreground">{context}</div> : null}
      </section>
    </div>
  )
}

/** The report's chart views as underlined tabs; a radio group, so one tab stop and arrows move the choice. */
export function ViewTabs<T extends string>({ label, value, options, onChange }: {
  label: string
  value: T
  options: { value: T; label: string; icon: ComponentType<{ className?: string }> }[]
  onChange: (value: T) => void
}) {
  const index = Math.max(0, options.findIndex((o) => o.value === value))
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const delta = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0
    if (delta === 0) return
    e.preventDefault()
    const next = (index + delta + options.length) % options.length
    onChange(options[next].value)
    e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus()
  }
  return (
    <div role="radiogroup" aria-label={label} onKeyDown={onKeyDown} className="flex gap-3 border-b sm:gap-5">
      {options.map(({ value: v, label: text, icon: Icon }, i) => (
        <button
          type="button"
          key={v}
          role="radio"
          aria-checked={value === v}
          tabIndex={i === index ? 0 : -1}
          onClick={() => v !== value && onChange(v)}
          className={`-mb-px flex min-h-11 items-center gap-1.5 border-b-2 px-0.5 text-sm ${value === v ? 'border-primary text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground'}`}
        >
          <Icon className="size-4 shrink-0" />{text}
        </button>
      ))}
    </div>
  )
}

/** The card holding a report's answer and its chart: headline, filters, views and the chart; the Details table sits below it. */
export function ReportCard({ children, className = '' }: { children: ReactNode; className?: string }) {
  return <div className={`flex min-w-0 scroll-mt-3 flex-col gap-3 rounded-2xl bg-econumo-card p-4 sm:p-5 ${className}`}>{children}</div>
}

/** The heading over a report's table, with an optional control at its right (the table's step). */
export function DetailsHeading({ children, aside }: { children: ReactNode; aside?: ReactNode }) {
  return (
    <div className="mb-3 flex items-center justify-between gap-2">
      <h3 className="text-lg">{children}</h3>
      {aside}
    </div>
  )
}
