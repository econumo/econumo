import { useLocation, useNavigate } from 'react-router'

interface AppSettingsState {
  appSettingsPushed?: boolean
}

// The history state of an entry that opens the popup in place: its close
// steps back over that entry, so Back does not reopen it.
export const APP_SETTINGS_PUSHED: AppSettingsState = { appSettingsPushed: true }

// Closes a popup opened by its own history entry with a step back; one opened
// by a link from elsewhere (a deep link) goes to `fallback` instead.
export function useCloseAppSettings(fallback: () => void, mayStepBack = true): () => void {
  const navigate = useNavigate()
  const location = useLocation()
  const pushed = (location.state as AppSettingsState | null)?.appSettingsPushed === true
  return () => (pushed && mayStepBack ? void navigate(-1) : fallback())
}
