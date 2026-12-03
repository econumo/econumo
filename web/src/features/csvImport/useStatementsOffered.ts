import { useUserData, userAiImportFilesActive } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { isAiEnabled, isAiStatementsEnabled } from '@/lib/config'

// An unknown user (the read still pending, or failed) is not eligible: the file must never
// leave the browser for someone who may have switched "Import files" off.
export function useStatementsOffered(): boolean {
  const online = useOnline()
  const { data: user } = useUserData()
  return online && isAiEnabled() && isAiStatementsEnabled() && user !== undefined && userAiImportFilesActive(user)
}
