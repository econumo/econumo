import type { TFunction } from 'i18next'
import type { AppActivityItemDto } from '@/api/dto/apps'
import { pluralPick } from '@/lib/plural'
import en from '../../../../../locales/en.json'

type WriteItem = Extract<AppActivityItemDto, { type: 'write' }>
type ReadsItem = Extract<AppActivityItemDto, { type: 'reads' }>
type Group = 'subject' | 'subjects' | 'verb'

// A newer server may send a code this build has no text for; the reference
// catalogue decides what is known, so no raw key or code is ever shown. An
// unknown subject reads as a request. An unknown verb must not read as a
// refusal in a security log, so it falls back by the item's type: a summary
// counts reads, any other item changed something.
function codeText(t: TFunction, group: Group, code: string, fallback: string): string {
  const known = typeof code === 'string' && Object.hasOwn(en.apps.activity[group], code)
  return t(`apps.activity.${group}.${known ? code : fallback}`)
}

export function activityEntryText(t: TFunction, item: WriteItem): string {
  return t('apps.activity.entry', { subject: codeText(t, 'subject', item.subject, 'request'), verb: codeText(t, 'verb', item.verb, 'changed') })
}

export function activitySummaryText(t: TFunction, item: ReadsItem, lang: string): string {
  const text = t('apps.activity.summary', { subject: codeText(t, 'subjects', item.subject, 'request'), verb: codeText(t, 'verb', item.verb, 'read') })
  return pluralPick(text, item.count, lang)
}

export function activityItemText(t: TFunction, item: AppActivityItemDto, lang: string): string {
  return item.type === 'reads' ? activitySummaryText(t, item, lang) : activityEntryText(t, item)
}
