import { Fragment } from 'react'

import { METRICS, trackEvent } from '@/lib/metrics'
import { cn } from '@/lib/utils'

import { noteLines, splitNote } from './note'

export function TransactionNote({ text, className }: { text: string; className?: string }) {
  return (
    <div
      data-testid="transaction-note"
      className={cn(
        'max-h-48 space-y-[1lh] overflow-y-auto overscroll-contain whitespace-pre-wrap text-sm [overflow-wrap:anywhere]',
        className,
      )}
    >
      {noteLines(text).map((line, n) => (
        <p key={n}>
          {splitNote(line).map((part, i) =>
            part.url ? (
              <a
                key={i}
                href={part.url}
                target="_blank"
                rel="noopener noreferrer"
                title={part.url}
                onClick={() => trackEvent(METRICS.TRANSACTION_NOTE_LINK_OPEN)}
                className="text-primary underline underline-offset-2"
              >
                {part.text}
              </a>
            ) : (
              <Fragment key={i}>{part.text}</Fragment>
            ),
          )}
        </p>
      ))}
    </div>
  )
}
