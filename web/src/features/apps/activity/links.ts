import { RouterPage } from '@/app/router-pages'

export function appActivityHref(appId: string): string {
  return `${RouterPage.SETTINGS_APPS_ACTIVITY}?app=${encodeURIComponent(appId)}`
}
