import type { TFunction } from 'i18next'

// A coded run error is rendered from the catalogue in the user's language; its stored message
// is only an English fallback. An uncoded one is text the bridge sent or a per-account failure.
export function runErrorMessage(t: TFunction, error: { message: string; code?: string }, sourceName: string): string {
  return error.code ? t(`errors.${error.code}`, { name: sourceName, defaultValue: error.message }) : error.message
}
