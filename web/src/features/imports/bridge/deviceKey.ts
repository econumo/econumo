import type { QueryClient } from '@tanstack/react-query'
import axios from 'axios'
import * as importsApi from '@/api/imports'
import type { ImportCredentialKeyDto } from '@/api/dto/imports'
import { queryKeys } from '@/app/queryKeys'
import { createKeyPair, loadStoredKey } from '@/lib/importCrypto'

/** The user's key as this device can use it, or what to ask the user for: `ask` null means that
 *  no passphrase was chosen yet. */
export type DeviceKey = { key: ImportCredentialKeyDto } | { ask: ImportCredentialKeyDto | null; stale: boolean }

export const isRefusal = (err: unknown): boolean => axios.isAxiosError(err) && err.response?.status === 400

// Always asks the server: another device may have set a passphrase since.
export async function readDeviceKey(queryClient: QueryClient): Promise<DeviceKey> {
  for (let again = false; ; again = true) {
    const key = await queryClient.fetchQuery({ queryKey: queryKeys.importCredentialKey, queryFn: importsApi.getImportCredentialKey, staleTime: 0 })
    const local = await loadStoredKey()
    if (!key || local?.tag !== key.wrappedDataKey) {
      return { ask: key, stale: local !== null }
    }
    if (key.publicKey) {
      return { key }
    }
    try {
      const { wrappedDataKey, kdf, revision } = key
      const paired = await importsApi.setImportCredentialKey({ wrappedDataKey, kdf, ...(await createKeyPair(wrappedDataKey)), replaces: revision })
      queryClient.setQueryData(queryKeys.importCredentialKey, paired)
      return { key: paired }
    } catch (err) {
      // another device may have added its pair first
      if (again || !isRefusal(err)) {
        throw err
      }
    }
  }
}
