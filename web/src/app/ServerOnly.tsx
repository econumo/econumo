import { Navigate, Outlet } from 'react-router'
import { isDesktop } from '@/lib/config'
import { RouterPage } from '@/app/router-pages'

// Pages with no use in the desktop app, where every profile is already connected.
export function ServerOnly() {
  return isDesktop() ? <Navigate to={RouterPage.HOME} replace /> : <Outlet />
}
