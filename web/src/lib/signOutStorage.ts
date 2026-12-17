// What a sign-out leaves in localStorage. Everything else (per-user caches,
// drafts, UI state, leftovers of older builds) goes, so the next person on this
// browser finds nothing of the last one.
const KEPT_KEYS = new Set([
  'rememberedEmail',
  // which server this app talks to, and the desktop shell's launch key
  'backendHost',
  'selfHosted',
  'econumo.desktopKey',
  // device preferences, not the account's
  'locale',
  'econumo.theme',
  'analyticsOptOut',
  'econumo.install-notice-dismissed',
  'econumo.install-popup-shown',
  'econumo.dismissed-update-version',
  'econumo.desktop-cloud-start-sent',
  'econumo.desktop-local-start-sent',
  'subscriptionBannerDismissedDay',
  // the keyboard height measured on this screen
  'econumo.keyboardVisible',
  // the import key's delete must still finish on the next read
  'econumo.import-key-forget-pending',
])

const KEPT_PREFIXES = [
  // the sign-out page reads and removes this device's push state after the clear
  'econumo.push.',
  // a deletion's clean-up still owed to the next start
  'econumo.deletion',
  // app lock: clearConfig decides what stays (a password reset keeps it)
  'econumo.appLock',
  // owed app code resets name an origin, never a user
  'econumo-app-reset',
  'saleBannerDismissedDay:',
  // tells a tab still showing onboarding not to write a finished draft back
  'econumo-onboarded:',
  // Apple Wallet setup progress per source, which the server does not keep
  'appleWalletSetup',
  // the bank-sync cooldown per source: a sign-in again must not hit the bank sooner
  'econumo.pullSyncAt.',
  // import finalizations still owed to the server
  'econumo-import-finalize:',
  // the analytics SDK's visitor and queue: the logout event is still queued
  'econumo_',
  'twillingate_',
]

function kept(key: string): boolean {
  return KEPT_KEYS.has(key) || KEPT_PREFIXES.some((prefix) => key.startsWith(prefix))
}

export function clearSignedOutStorage(): void {
  try {
    for (const key of Object.keys(localStorage)) {
      if (!kept(key)) {
        localStorage.removeItem(key)
      }
    }
  } catch {
    // storage unavailable: nothing was stored either
  }
}
