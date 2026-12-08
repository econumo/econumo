import type { TFunction } from 'i18next'
import type { AppActivityItemDto } from '@/api/dto/apps'
import { pluralPick } from '@/lib/plural'
import en from '../../../../../locales/en.json'

type WriteItem = Extract<AppActivityItemDto, { type: 'write' }>
type ReadsItem = Extract<AppActivityItemDto, { type: 'reads' }>
type Group = 'subject' | 'subjects' | 'verb'

const GENERIC: Record<Group, string> = { subject: 'request', subjects: 'request', verb: 'denied' }

// A newer server may send a code this build has no text for; the reference
// catalogue decides what is known, so no raw key or code is ever shown.
function codeText(t: TFunction, group: Group, code: string): string {
  const known = typeof code === 'string' && Object.hasOwn(en.apps.activity[group], code)
  return t(`apps.activity.${group}.${known ? code : GENERIC[group]}`)
}

export function activityEntryText(t: TFunction, item: WriteItem): string {
  return t('apps.activity.entry', { subject: codeText(t, 'subject', item.subject), verb: codeText(t, 'verb', item.verb) })
}

export function activitySummaryText(t: TFunction, item: ReadsItem, lang: string): string {
  const text = t('apps.activity.summary', { subject: codeText(t, 'subjects', item.subject), verb: codeText(t, 'verb', item.verb) })
  return pluralPick(text, item.count, lang)
}

export function activityItemText(t: TFunction, item: AppActivityItemDto, lang: string): string {
  return item.type === 'reads' ? activitySummaryText(t, item, lang) : activityEntryText(t, item)
}
