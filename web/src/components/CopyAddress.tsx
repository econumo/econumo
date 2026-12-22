import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { copyText } from '@/lib/clipboard'

interface CopyAddressProps {
  address: string
  copyLabel: string
  copiedLabel: string
  // Called once the address is on the clipboard.
  onCopied?: () => void
}

export function CopyAddress({ address, copyLabel, copiedLabel, onCopied }: CopyAddressProps) {
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    const done = await copyText(address)
    setCopied(done)
    if (done) {
      onCopied?.()
    }
  }
  // The button goes under the address rather than squeeze it into a narrow column.
  return (
    <div className="flex flex-wrap items-center justify-end gap-2 rounded-lg bg-econumo-card px-3 py-2">
      <code className="min-w-0 grow basis-52 break-all text-xs">{address}</code>
      <Button type="button" size="sm" variant="secondary" onClick={() => void copy()}>
        {copied ? <Check className="size-4" /> : <Copy className="size-4" />}
        {copied ? copiedLabel : copyLabel}
      </Button>
    </div>
  )
}
