import { useState } from 'react'
import { copyText } from '@/lib/clipboard'

// copied stays false when the browser refused; onCopied runs only on success.
export function useCopy(text: string, onCopied?: () => void): { copied: boolean; copy: () => Promise<void> } {
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    const done = await copyText(text)
    setCopied(done)
    if (done) {
      onCopied?.()
    }
  }
  return { copied, copy }
}
