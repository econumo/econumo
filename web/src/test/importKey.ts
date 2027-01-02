import type { ImportCredentialKeyDto } from '@/api/dto/imports'
import { prepareKey } from '@/lib/importCrypto'

export const PASSPHRASE = 'correct horse battery'

let prepared: ReturnType<typeof prepareKey> | undefined

/** The user's key as the server has it. `unlocked`: this device holds it too. Deriving it is
 *  slow, so a file's tests share one. */
export async function importKey(unlocked = true): Promise<ImportCredentialKeyDto> {
  prepared ??= prepareKey(PASSPHRASE)
  const { wrapped, commit } = await prepared
  if (unlocked) {
    await commit()
  }
  return { publicKey: '', privateKeyCiphertext: '', ...wrapped, revision: 1, updatedAt: '2026-12-01 00:00:00' }
}
