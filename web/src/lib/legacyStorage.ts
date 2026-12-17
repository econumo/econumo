// The Vue app kept every store under "store/" in localStorage. Nothing reads
// them now, and its copy of the transactions alone can fill the few MB a
// browser gives the site, leaving no room for the query cache.
const LEGACY_PREFIX = 'store/'

export function removeLegacyStores(): void {
  try {
    for (const key of Object.keys(localStorage)) {
      if (key.startsWith(LEGACY_PREFIX)) {
        localStorage.removeItem(key)
      }
    }
  } catch {
    // storage that cannot be read holds nothing to remove
  }
}
