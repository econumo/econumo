import { Navigate, Outlet } from 'react-router'
import { isAppActivityEnabled, isAppsEnabled } from '@/lib/config'
import { RouterPage } from '@/app/router-pages'

// With ECONUMO_APPS off apps do not exist for the user, so their pages go home.
export function AppsOnly() {
  return isAppsEnabled() ? <Outlet /> : <Navigate to={RouterPage.HOME} replace />
}

// The activity log also records MCP clients, so its page stays while the OAuth
// server is on, whatever ECONUMO_APPS says.
export function AppActivityOnly() {
  return isAppActivityEnabled() ? <Outlet /> : <Navigate to={RouterPage.HOME} replace />
}
