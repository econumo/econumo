import { Navigate, Outlet } from 'react-router'
import { isAppsEnabled } from '@/lib/config'
import { RouterPage } from '@/app/router-pages'

// With ECONUMO_APPS off apps do not exist for the user, so their pages go home.
export function AppsOnly() {
  return isAppsEnabled() ? <Outlet /> : <Navigate to={RouterPage.HOME} replace />
}
