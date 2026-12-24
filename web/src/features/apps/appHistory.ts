import { useRef } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { RouterPage } from '@/app/router-pages'

interface AppEntryState {
  // Pushed by the app's own route: the entry below it is this app's page too.
  appRoutePushed?: boolean
  // The start page under another path the app gave it. Without this mark an app
  // that renames its start page would be sent back to it by every Back.
  appStartPage?: boolean
}

interface AppHistory {
  // The history state of the entry a route report is written into.
  entryState(replace: boolean): AppEntryState
  // One step up inside the app; false on its start page, where Back leaves it.
  stepBack(): boolean
}

// `path` is the address's `p`, null for the app's start page `startPage`.
export function useAppHistory(appId: string, path: string | null, startPage: string): AppHistory {
  const navigate = useNavigate()
  const location = useLocation()
  // Kept here too: an app may report several routes before the address renders the first.
  const entry = useRef<AppEntryState>({})
  entry.current = (location.state as AppEntryState | null) ?? {}
  const onStartPage = path === null || path === startPage

  return {
    entryState: (replace) => {
      const { appRoutePushed = false, appStartPage = false } = entry.current
      if (!replace || appRoutePushed) {
        entry.current = { appRoutePushed: true }
      } else {
        entry.current = { appStartPage: appStartPage || onStartPage }
      }
      return entry.current
    },
    stepBack: () => {
      if (onStartPage || entry.current.appStartPage === true) {
        return false
      }
      if (entry.current.appRoutePushed === true) {
        void navigate(-1)
      } else {
        // Opened by a link: nothing of the app lies below this entry.
        void navigate(RouterPage.APP(appId), { replace: true })
      }
      return true
    },
  }
}
