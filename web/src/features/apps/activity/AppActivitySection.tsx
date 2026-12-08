import type { JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { appsAvailable } from '@/lib/config'
import { ActivityList } from './ActivityList'
import { appActivityHref } from './links'
import { useAppActivity } from './queries'

export function AppActivitySection({ appId }: { appId: string }): JSX.Element | null {
  const { t } = useTranslation()
  const query = useAppActivity({ appId, surface: 'settings' })
  if (!appsAvailable()) {
    return null
  }
  return (
    <section aria-labelledby="app-activity-title" className="flex shrink-0 flex-col gap-3 rounded-lg bg-econumo-card p-4 lg:max-w-xl">
      <div className="flex flex-col gap-1">
        <h2 id="app-activity-title" className="text-base">{t('apps.activity.title')}</h2>
        <p className="text-sm text-muted-foreground">{t('apps.activity.description')}</p>
      </div>
      <ActivityList query={query} limit={5} heading="h3" compact />
      <Link to={appActivityHref(appId)} className="self-start text-sm text-econumo-link hover:underline">
        {t('apps.activity.seeAll')}
      </Link>
    </section>
  )
}
