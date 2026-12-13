import type { TFunction } from 'i18next'
import type { AuditEventItemDto } from '@/api/dto/audit'
import { pluralPick } from '@/lib/plural'
import en from '../../../../locales/en.json'

type WriteItem = Extract<AuditEventItemDto, { type: 'write' }>
type ReadsItem = Extract<AuditEventItemDto, { type: 'reads' }>
type Group = 'subject' | 'subjects' | 'verb'

// A newer server may send a code this build has no text for; the reference
// catalogue decides what is known, so no raw key or code is ever shown. An
// unknown subject reads as a request. An unknown verb must not read as a
// refusal in a security log, so it falls back by the item's type: a summary
// counts reads, any other item changed something.
function codeText(t: TFunction, group: Group, code: string, fallback: string): string {
  const known = typeof code === 'string' && Object.hasOwn(en.audit[group], code)
  return t(`audit.${group}.${known ? code : fallback}`)
}

export function eventEntryText(t: TFunction, item: WriteItem): string {
  return t('audit.entry', { subject: codeText(t, 'subject', item.subject, 'request'), verb: codeText(t, 'verb', item.verb, 'changed') })
}

export function eventSummaryText(t: TFunction, item: ReadsItem, lang: string): string {
  const text = t('audit.summary', { subject: codeText(t, 'subjects', item.subject, 'request'), verb: codeText(t, 'verb', item.verb, 'read') })
  return pluralPick(text, item.count, lang)
}

// Repeats of a write that names nothing within a minute arrive as one entry
// with their number.
function repeatedEntryText(t: TFunction, item: WriteItem, lang: string): string {
  const text = t('audit.summary', { subject: codeText(t, 'subjects', item.subject, 'request'), verb: codeText(t, 'verb', item.verb, 'changed') })
  return pluralPick(text, item.count, lang)
}

export function eventItemText(t: TFunction, item: AuditEventItemDto, lang: string): string {
  if (item.type === 'reads') {
    return eventSummaryText(t, item, lang)
  }
  return item.count > 1 ? repeatedEntryText(t, item, lang) : eventEntryText(t, item)
}
