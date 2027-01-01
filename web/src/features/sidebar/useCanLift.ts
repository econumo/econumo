import { isUsableNow, useAppList } from '@/features/apps/queries'
import { useUserData } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import type { RowMove } from './sidebarDrop'
import type { SidebarRow } from './sidebarTree'

/**
 * Which rows the user may move at all (`isMovable`): online, no account of a read-only user, and an
 * app only from a list the server sent now (`appsLive`), never one known from a saved record alone.
 * `canLift` is the same while no other move is `pending`.
 */
export function useCanLift(pending: RowMove | null): {
  canLift: (row: SidebarRow) => boolean
  isMovable: (row: SidebarRow) => boolean
  appsLive: boolean
} {
  const online = useOnline()
  const appList = useAppList()
  const { data: user } = useUserData()
  const appsLive = isUsableNow(appList, online)
  const isListed = (id: string) => appList.data?.some((app) => app.id === id && app.isInstalled) ?? false
  const isMovable = (row: SidebarRow) =>
    online && (row.kind === 'app' ? appsLive && isListed(row.id) : user?.accessLevel !== 'readonly')
  const canLift = (row: SidebarRow) => !pending && isMovable(row)
  return { canLift, isMovable, appsLive }
}
