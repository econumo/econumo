import { useEffect, useRef, useState } from 'react'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { readStatement, type ReadStatementDto } from '@/api/transaction'
import { apiErrorMessage } from '@/lib/apiError'
import type { StatementInfo } from './statement'

export interface PendingStatement {
  /** what is sent: the picked file, or its JPEG re-encoding */
  file: File
  /** the picked file's own name, shown to the user */
  name: string
  kind: StatementInfo['kind']
}

export interface StatementRead {
  /** the file waiting for consent, or being read */
  pending: PendingStatement | null
  reading: boolean
  /** an already translated reason the last read failed */
  error: string | null
  offer: (pending: PendingStatement) => void
  confirm: () => Promise<void>
  /** forgets the file and any read in flight: its answer, however late, lands nowhere */
  clear: () => void
}

export function useStatementRead(eligible: boolean, onRead: (dto: ReadStatementDto, picked: PendingStatement) => void): StatementRead {
  const { t } = useTranslation()
  const [pending, setPending] = useState<PendingStatement | null>(null)
  const [reading, setReading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const token = useRef(0)
  const request = useRef<AbortController | null>(null)
  const onReadRef = useRef(onRead)
  onReadRef.current = onRead

  const clear = () => {
    token.current++
    request.current?.abort()
    request.current = null
    setPending(null)
    setReading(false)
    setError(null)
  }

  const offer = (next: PendingStatement) => {
    clear()
    setPending(next)
  }

  // an unmounted wizard takes no answer, and the request it no longer shows stops
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => () => clear(), [])

  const confirm = async () => {
    // eligibility may have gone while the dialog was open: the file stays in the browser;
    // `request` is set before the first await, so a second tap in the same moment sends nothing
    if (!pending || request.current !== null || !eligible) return
    const picked = pending
    const mine = ++token.current
    const controller = new AbortController()
    request.current = controller
    setReading(true)
    setError(null)
    try {
      const dto = await readStatement(picked.file, { signal: controller.signal })
      if (mine !== token.current) return
      setPending(null)
      setReading(false)
      onReadRef.current(dto, picked)
    } catch (err) {
      if (mine !== token.current) return
      setPending(null)
      setReading(false)
      // a replayed key answers "operation is locked", which says nothing to the user: the read
      // left nothing behind, so choosing the file again is the way out
      setError(isAxiosError(err) && err.response?.status === 409 ? t('errors.transaction.statement_unreadable') : apiErrorMessage(err))
    } finally {
      if (request.current === controller) request.current = null
    }
  }

  return { pending, reading, error, offer, confirm, clear }
}
