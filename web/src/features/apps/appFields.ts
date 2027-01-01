import type { TFunction } from 'i18next'
import type { AppDto, AppPermission } from '@/api/dto/apps'

// A list restored from a snapshot an earlier build wrote lacks these fields:
// what such a list grants is unknown, so nothing.
export function appPermissions(app: AppDto): AppPermission[] {
  return (app as Partial<AppDto>).permissions ?? []
}

export function appGranted(app: AppDto): AppPermission[] {
  return (app as Partial<AppDto>).granted ?? []
}

// "" when a restored list predates the field.
export function appApproval(app: AppDto): string {
  return app.approval ?? ''
}

export function appOffline(app: AppDto): boolean {
  return (app as Partial<AppDto>).offline === true
}

// Literal keys, so the catalogue guard sees each one.
export function permissionText(t: TFunction, permission: AppPermission): { title: string; hint: string } {
  switch (permission) {
    case 'read':
      return { title: t('apps.permission.read'), hint: t('apps.permission.readHint') }
    case 'users':
      return { title: t('apps.permission.users'), hint: t('apps.permission.usersHint') }
    case 'write':
      return { title: t('apps.permission.write'), hint: t('apps.permission.writeHint') }
    case 'import':
      return { title: t('apps.permission.import'), hint: t('apps.permission.importHint') }
    case 'notifications':
      return { title: t('apps.permission.notifications'), hint: t('apps.permission.notificationsHint') }
    case 'ai':
      return { title: t('apps.permission.ai'), hint: t('apps.permission.aiHint') }
  }
}

export function uninstallQuestion(t: TFunction, name: string, deletesData: boolean): string {
  const question = t('apps.app.uninstallConfirm', { name })
  return deletesData ? `${question} ${t('apps.app.uninstallDeletesData', { name })}` : question
}

// Our own apps, by the only address each is published at.
const ECONUMO_APP_IDS: ReadonlyMap<string, string> = new Map([
  ['https://checklists.econumo.com', 'checklists'],
  ['https://share.econumo.com', 'share'],
])

// The app as analytics may name it. isGlobal does not tell our apps apart (a self-hosted
// operator's own apps are global too), and nobody else's app name or address may be sent.
export function analyticsAppId(origin: string): string {
  return ECONUMO_APP_IDS.get(origin) ?? 'custom'
}
