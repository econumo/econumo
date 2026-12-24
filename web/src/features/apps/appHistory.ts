import { useRef } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { RouterPage } from '@/app/router-pages'

interface AppEntryState {
  // Pushed by the app's own route: the entry below it is this app's page too.
  appRoutePushed?: boolean
  // Another path the app gave its start page, carried to the entries above it.
  // Without it an app that renames its start page would be sent back by every Back.
  appStartPath?: string
  // Opened by a redirect of the page below: stepping back there would only return here.
  appRedirected?: boolean
}

interface AppHistory {
  // The history state of the entry a route report is written into.
  entryState(path: string, replace: boolean): AppEntryState
  // One step up inside the app; false where Back leaves it: on its start page or above a redirect.
  stepBack(): boolean
}

// A page that redirects with a push answers Back by opening the page just left again. The shell
// cannot see a tap inside the frame, so only a prompt answer counts as that redirect.
const REDIRECT_MS = 500

// `path` is the address's `p`, null for the app's start page `startPage`.
export function useAppHistory(appId: string, path: string | null, startPage: string): AppHistory {
  const navigate = useNavigate()
  const location = useLocation()
  // Kept here too: an app may report several routes before the address renders the first.
  const entry = useRef<{ path: string | null; state: AppEntryState }>({ path, state: {} })
  entry.current = { path, state: (location.state as AppEntryState | null) ?? {} }
  const lastBack = useRef<{ from: string; at: number } | null>(null)

  const onStartPage = () => {
    const { path: at, state } = entry.current
    return at === null || at === startPage || at === state.appStartPath
  }

  return {
    entryState: (next, replace) => {
      const { appRoutePushed = false, appStartPath } = entry.current.state
      const back = lastBack.current
      const redirected = replace
        ? entry.current.state.appRedirected === true
        : back?.from === next && performance.now() - back.at < REDIRECT_MS
      const startPath = onStartPage() && replace ? next : appStartPath
      const state: AppEntryState = {
        ...(!replace || appRoutePushed ? { appRoutePushed: true } : {}),
        ...(startPath !== undefined ? { appStartPath: startPath } : {}),
        ...(redirected ? { appRedirected: true } : {}),
      }
      entry.current = { path: next, state }
      return state
    },
    stepBack: () => {
      const { path: from, state } = entry.current
      if (from === null || onStartPage() || state.appRedirected === true) {
        return false
      }
      lastBack.current = { from, at: performance.now() }
      if (state.appRoutePushed === true) {
        void navigate(-1)
      } else {
        // Opened by a link: nothing of the app lies below this entry.
        void navigate(RouterPage.APP(appId), { replace: true })
      }
      return true
    },
  }
}
