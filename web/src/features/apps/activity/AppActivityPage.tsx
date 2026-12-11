import { useState, type JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router'
import type { AppActivityListDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Button } from '@/components/ui/button'
import { InfoBox } from '@/components/InfoBox'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { useOnline } from '@/hooks/useOnline'
import { isAppsEnabled } from '@/lib/config'
import { previousPathname } from '@/lib/navigation'
import { useSessionChangedSinceMount } from '../sessionSnapshot'
import { ActivityList, SourceName } from './ActivityList'
import { useAppActivity } from './queries'

// Client ids are UUIDs, so this can never name an app.
const ALL = 'all'

// The page lives under Profile → Security. Opened from the Apps toolbar or a
// connected app, its back and crumbs return there instead; that origin is the
// in-app trail, so after a reload the crumbs lead to Profile (the phone back
// arrow then goes home, as on every settings page).
export function AppActivityPage(): JSX.Element {
  const { t } = useTranslation()
  const [from] = useState(() => previousPathname())
  const profile = { label: t('user.page.settings.profile.menu_item'), to: RouterPage.SETTINGS_PROFILE }
  const parent =
    from !== null && (from === RouterPage.SETTINGS_APPS || from.startsWith(RouterPage.SETTINGS_APPS + '/')) && isAppsEnabled()
      ? [{ label: t('apps.settings.title'), to: RouterPage.SETTINGS_APPS }]
      : from === RouterPage.SETTINGS_CONNECTED_APPS
        ? [profile, { label: t('authserver.apps.title'), to: RouterPage.SETTINGS_CONNECTED_APPS }]
        : [profile]
  return (
    <SettingsShell
      title={t('apps.activity.pageTitle')}
      backTo={parent[parent.length - 1].to}
      crumbs={[{ label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS }, ...parent]}
    >
      <InfoBox>{t('apps.activity.intro')}</InfoBox>
      <AppActivity />
    </SettingsShell>
  )
}

function AppActivity() {
  const { t } = useTranslation()
  const online = useOnline()
  const sessionChanged = useSessionChangedSinceMount()
  const [params, setParams] = useSearchParams()
  // The server reads an id in any letter case; the options carry the canonical one.
  const appId = params.get('app')?.toLowerCase() || undefined
  const query = useAppActivity({ appId })
  // Every filter has its own query, so its options are missing until it loads;
  // the last ones known keep the select readable meanwhile.
  const [apps, setApps] = useState<AppActivityListDto['apps'] | undefined>(undefined)
  const latest = query.data?.pages[0]?.apps
  if (latest !== undefined && latest !== apps) {
    setApps(latest)
  }

  // Another account's entries and app names never stay on screen.
  if (sessionChanged) {
    return (
      <div className="flex flex-col items-center justify-center gap-3 p-6 text-center">
        <p className="text-sm text-muted-foreground">{t('apps.frame.sessionChanged')}</p>
        <Button variant="outline" onClick={() => window.location.reload()}>{t('apps.frame.reload')}</Button>
      </div>
    )
  }

  // Until the first options arrive a filtered select has nothing true to show:
  // "All apps" would be wrong and the app's name is not known yet.
  const pending = appId !== undefined && apps === undefined && query.isLoading
  const known = apps ?? []
  // An app id that is not among the options (unknown, foreign, malformed) shows
  // the empty placeholder: it is never echoed, and "All apps" still clears it.
  const value = appId === undefined ? ALL : known.some((app) => app.id === appId) ? appId : ''

  const onChange = (next: string) => {
    setParams(next === ALL ? {} : { app: next }, { replace: true })
  }

  return (
    <div className="flex flex-col gap-3 py-2 pb-4">
      {online ? (
        <div className="flex flex-col gap-1">
          <label htmlFor="app-activity-filter" className="px-1 text-xs text-muted-foreground">{t('apps.activity.filter')}</label>
          <Select value={value} onValueChange={onChange} disabled={pending}>
            <SelectTrigger id="app-activity-filter" className="w-full max-w-xs bg-econumo-card">
              <SelectValue placeholder={pending ? '' : t('apps.activity.allApps')} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={ALL}>{t('apps.activity.allApps')}</SelectItem>
              {known.map((app) => (
                <SelectItem key={app.id} value={app.id}>
                  <SourceName name={app.name} source={app.source} />
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      ) : null}
      <ActivityList query={query} />
    </div>
  )
}
