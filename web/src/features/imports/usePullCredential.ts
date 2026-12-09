import { useEffect, useState } from 'react'
import type { ImportSourceDto } from '@/api/dto/imports'
import { decryptCredential } from '@/lib/importCrypto'

// A non-secret tag of what a decrypted access URL was made from: both halves are server-stored
// values already in the query cache, neither is the access URL.
export function credentialBinding(source: Pick<ImportSourceDto, 'credentialCiphertext'>, keyTag: string): string {
  return `${source.credentialCiphertext} ${keyTag}`
}

interface Decrypted {
  sourceId: string
  binding: string
  accessUrl: string | null
}

// An access URL exists only as the decryption of the source's stored ciphertext under this
// device's key. The outcome is kept with the (source, ciphertext, key) it was computed for and
// read only while those are still current, so a change drops the URL in the same render and a
// late decrypt for an older triple is never shown.
export function usePullCredential(source: ImportSourceDto | null, keyTag: string | null): {
  accessUrl: string | null
  binding: string | null
  undecryptable: boolean
} {
  const sourceId = source?.id ?? ''
  const ciphertext = source?.credentialCiphertext ?? ''
  const binding = sourceId && ciphertext && keyTag ? credentialBinding({ credentialCiphertext: ciphertext }, keyTag) : null
  const [decrypted, setDecrypted] = useState<Decrypted | null>(null)

  useEffect(() => {
    if (binding === null) {
      return
    }
    let current = true
    decryptCredential(ciphertext).then(
      (accessUrl) => { if (current) setDecrypted({ sourceId, binding, accessUrl }) },
      () => { if (current) setDecrypted({ sourceId, binding, accessUrl: null }) },
    )
    return () => { current = false }
  }, [sourceId, ciphertext, binding])

  const result = binding !== null && decrypted?.sourceId === sourceId && decrypted.binding === binding ? decrypted : null
  return {
    accessUrl: result?.accessUrl ?? null,
    binding: result?.accessUrl ? binding : null,
    undecryptable: result !== null && result.accessUrl === null,
  }
}
