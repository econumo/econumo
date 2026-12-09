import type { TFunction } from 'i18next'

// A coded run error is rendered from the catalogue in the user's language; its stored message
// is only an English fallback. An uncoded one is text the bridge sent or a per-account failure.
export function runErrorMessage(t: TFunction, error: { message: string; code?: string }, sourceName: string): string {
  return error.code ? t(`errors.${error.code}`, { name: sourceName, defaultValue: error.message }) : error.message
}

// A past failed run in the history or on its own page: the live wording ("try again", "reconnect")
// would read as advice about now, under a later run that may have worked.
export function pastRunErrorMessage(t: TFunction, error: { message: string; code?: string }, sourceName: string): string {
  switch (error.code) {
    case 'import.provider_unavailable':
      return t('imports.runs.failed_unreachable', { name: sourceName })
    case 'import.access_url_invalid':
      return t('imports.runs.failed_rejected', { name: sourceName })
    default:
      return runErrorMessage(t, error, sourceName)
  }
}
