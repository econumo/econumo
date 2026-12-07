import { Navigate, NavLink, Outlet, useLocation } from 'react-router'
import { useTranslation } from 'react-i18next'
import { isRegistrationAllowed } from '@/lib/config'
import { hasDesktopProfiles } from '@/lib/desktopKey'
import { RouterPage } from '@/app/router-pages'
import { AuthFrame } from './AuthFrame'

export function LoginLayout() {
  const { t } = useTranslation()
  const location = useLocation()
  if (hasDesktopProfiles()) {
    return <Navigate to={{ pathname: RouterPage.PROFILES, search: location.search }} replace />
  }
  const registerEnabled = isRegistrationAllowed()
  // segmented control: the inactive tab sits on the gray track, so it reads as
  // "the other option" instead of blending into the form below
  const tabClass = ({ isActive }: { isActive: boolean }) =>
    `flex-1 rounded-md py-2 text-center text-sm font-medium ${isActive ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'}`
  return (
    <AuthFrame>
      <div className="mb-6 flex rounded-lg bg-econumo-card p-1">
        <NavLink to={RouterPage.LOGIN} className={tabClass}>
          {t('auth.page.sign_in.header')}
        </NavLink>
        {registerEnabled ? (
          <NavLink to={RouterPage.REGISTER} className={tabClass}>
            {t('auth.page.sign_up.header')}
          </NavLink>
        ) : (
          <span className="flex-1 rounded-md py-2 text-center text-sm font-medium text-muted-foreground/50">
            {t('auth.page.sign_up.header')}
          </span>
        )}
      </div>
      <Outlet />
    </AuthFrame>
  )
}
