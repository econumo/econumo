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

export function uninstallQuestion(t: TFunction, name: string, deletesData: boolean): string {
  const question = t('apps.app.uninstallConfirm', { name })
  return deletesData ? `${question} ${t('apps.app.uninstallDeletesData', { name })}` : question
}
