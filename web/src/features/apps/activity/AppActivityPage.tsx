import { useState, type JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router'
import type { AppActivityListDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { useOnline } from '@/hooks/useOnline'
import { appsAvailable } from '@/lib/config'
import { ActivityList } from './ActivityList'
import { useAppActivity } from './queries'

// Client ids are UUIDs, so this can never name an app.
const ALL = 'all'

export function AppActivityPage(): JSX.Element {
  const { t } = useTranslation()
  return (
    <SettingsShell
      title={t('apps.activity.pageTitle')}
      backTo={RouterPage.SETTINGS_APPS}
      crumbs={[
        { label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS },
        { label: t('apps.settings.title'), to: RouterPage.SETTINGS_APPS },
      ]}
    >
      {appsAvailable() ? <AppActivity /> : <p className="px-1 py-2 text-sm text-muted-foreground">{t('apps.page.unavailable')}</p>}
    </SettingsShell>
  )
}

function AppActivity() {
  const { t } = useTranslation()
  const online = useOnline()
  const [params, setParams] = useSearchParams()
  const appId = params.get('app') || undefined
  const query = useAppActivity({ appId, surface: 'page' })
  // Every filter has its own query, so its options are missing until it loads;
  // the last ones known keep the select readable meanwhile.
  const [apps, setApps] = useState<AppActivityListDto['apps']>([])
  const latest = query.data?.pages[0]?.apps
  if (latest !== undefined && latest !== apps) {
    setApps(latest)
  }

  // An app id that is not among the options (unknown, foreign, malformed) shows
  // the empty placeholder: it is never echoed, and "All apps" still clears it.
  const value = appId === undefined ? ALL : apps.some((app) => app.id === appId) ? appId : ''

  const onChange = (next: string) => {
    setParams(next === ALL ? {} : { app: next }, { replace: true })
  }

  return (
    <div className="flex flex-col gap-3 pb-4">
      {online ? (
        <div className="flex flex-col gap-1">
          <label htmlFor="app-activity-filter" className="px-1 text-xs text-muted-foreground">{t('apps.activity.filter')}</label>
          <Select value={value} onValueChange={onChange}>
            <SelectTrigger id="app-activity-filter" className="w-full max-w-xs bg-econumo-card">
              <SelectValue placeholder={t('apps.activity.allApps')} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={ALL}>{t('apps.activity.allApps')}</SelectItem>
              {apps.map((app) => (
                <SelectItem key={app.id} value={app.id}>
                  <span className="truncate">{app.name}</span>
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
