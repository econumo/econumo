import { Fragment } from 'react'

import { cn } from '@/lib/utils'

import { splitNote } from './note'

export function TransactionNote({ text, className }: { text: string; className?: string }) {
  return (
    <div
      data-testid="transaction-note"
      className={cn(
        'max-h-48 overflow-y-auto overscroll-contain whitespace-pre-wrap text-sm [overflow-wrap:anywhere]',
        className,
      )}
    >
      {splitNote(text).map((part, i) =>
        part.url ? (
          <a
            key={i}
            href={part.url}
            target="_blank"
            rel="noopener noreferrer"
            title={part.url}
            className="text-primary underline underline-offset-2"
          >
            {part.text}
          </a>
        ) : (
          <Fragment key={i}>{part.text}</Fragment>
        ),
      )}
    </div>
  )
}
