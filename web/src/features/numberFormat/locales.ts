export const CURATED_LOCALES: readonly string[] = [
  'en-US', 'en-GB', 'en-CA', 'en-AU', 'en-NZ', 'en-IE', 'en-IN', 'en-ZA', 'en-SG', 'en-PH', 'en-NG', 'en-KE',
  'fr-FR', 'fr-CA', 'fr-BE', 'fr-CH', 'fr-LU',
  'de-DE', 'de-AT', 'de-CH', 'de-LU',
  'it-IT', 'it-CH',
  'nl-NL', 'nl-BE',
  'es-ES', 'es-MX', 'es-AR', 'es-CO', 'es-CL', 'es-PE', 'es-US',
  'pt-PT', 'pt-BR',
  'ru-RU', 'uk-UA', 'be-BY', 'kk-KZ', 'ru-KZ',
  'pl-PL', 'cs-CZ', 'sk-SK', 'hu-HU', 'ro-RO', 'bg-BG', 'hr-HR', 'sr-RS', 'sl-SI',
  'sv-SE', 'nb-NO', 'da-DK', 'fi-FI', 'is-IS',
  'et-EE', 'lv-LV', 'lt-LT',
  'el-GR', 'tr-TR', 'he-IL', 'ar-AE', 'ar-SA', 'ar-EG',
  'ka-GE', 'hy-AM', 'az-AZ', 'uz-UZ',
  'hi-IN', 'bn-BD', 'th-TH', 'vi-VN', 'id-ID', 'ms-MY', 'fil-PH',
  'zh-CN', 'zh-TW', 'zh-HK', 'ja-JP', 'ko-KR',
]

export interface LocaleEntry {
  tag: string
  label: string
  /** the region and language names on their own, for the search */
  names: string[]
}

function regionOf(tag: string): string {
  return tag.split('-').at(-1) ?? ''
}

function displayName(names: Intl.DisplayNames, code: string): string {
  try {
    return names.of(code) ?? code
  } catch {
    return code
  }
}

// The region alone names an entry; the language joins it only where two entries share a region
// (Switzerland), so most rows stay short.
export function localeEntries(uiLang: string, currentTag: string | null): LocaleEntry[] {
  const tags = currentTag && !CURATED_LOCALES.includes(currentTag) ? [...CURATED_LOCALES, currentTag] : [...CURATED_LOCALES]
  const regions = new Intl.DisplayNames([uiLang], { type: 'region' })
  const languages = new Intl.DisplayNames([uiLang], { type: 'language' })
  const perRegion = new Map<string, number>()
  for (const tag of tags) perRegion.set(regionOf(tag), (perRegion.get(regionOf(tag)) ?? 0) + 1)
  const entries = tags.map((tag) => {
    const region = displayName(regions, regionOf(tag))
    const language = displayName(languages, tag.split('-').slice(0, -1).join('-'))
    const label = (perRegion.get(regionOf(tag)) ?? 0) > 1 ? `${region} (${language})` : region
    return { tag, label, names: [label, region, language, tag] }
  })
  const collator = new Intl.Collator(uiLang)
  return entries.sort((a, b) => collator.compare(a.label, b.label))
}
