// These are FALLBACK values only. They matter in exactly one context with no
// Go server in front of it: `pnpm dev` without a backend running (vite.config.ts proxies
// /econumo-config.js to the Go server and falls back to this file when that
// proxy has nothing to talk to). A server-served instance NEVER reads this
// file — internal/web/router builds the whole document in Go and
// internal/web/spa writes it verbatim — so editing a value here has NO effect
// on a running instance; change the matching ECONUMO_* environment variable
// instead (see the "Web UI config" bullet in CLAUDE.md).
window.econumoConfig = {
  LILTAG_CONFIG_URL: '/liltag-config.json',
  LILTAG_CACHE_TTL: 0,
  ALLOW_REGISTRATION: true,
  PASSWORD_LOGIN: true,
  INSTANCE_ID: '',
  BILLING_URL: '',
  USER_DELETION_DAYS: 0,
  RATES_PROVIDER: '',
  MCP_URL: '',
  APPS: false,
  APPS_USER_INSTALL: false,
  APPS_ALLOW_HTTP: false,
  AI_ENABLED: false,
  AI_DECISIONS_ENABLED: false,
  AI_STATEMENTS_ENABLED: false,
  IMPORT_SIMPLEFIN: false,
  IMPORT_APPLE_WALLET: true,
  APP_MODE: 'server',
  DESKTOP_MCP_URL: '',
  DESKTOP_EXECUTABLE: '',
  FEEDBACK: true,
  PRODUCT_ANALYTICS: false,
  ALLOW_CUSTOM_API: true,
  VERSION: null,
  VERSION_LABEL: null,
  VERSION_REF: '',
  IMPORT_MATCHER: { matchDays: 3, tipDays: 5, tipTolerancePct: 20, tokenMinLength: 3 },
  ACCOUNT_KINDS: [
    { key: 'none', limit: false },
    { key: 'checking', limit: true },
    { key: 'savings', limit: false },
    { key: 'credit_card', limit: true },
  ],
};
