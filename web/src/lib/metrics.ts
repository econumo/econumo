import { capture, capturePageView, setAnalyticsContext, setAnalyticsGroup } from './analytics'
import { analyticsUserId } from './analyticsId'
import { analyticsAllowed } from './analyticsPreference'
import { authMethods } from './analyticsAuthMethods'
import { profileAttributes } from './analyticsProfile'
import { storedThemePreference } from './theme'
import { getInstanceId, getVersion, isDesktop, isProductAnalyticsBuild, locale } from './config'
import { hasToken } from './storage'
import type { RetiredSession } from './retiredSession'

// Collector event names derive from these via analyticsEventName(), so a
// renamed value is a new event in the dashboards, cut off from its history.
export const METRICS = {
  PAGE_VIEW: 'appPageView',
  USER_LOGIN: 'appUserLogin',
  USER_LOGOUT: 'appUserLogout',
  USER_REGISTRATION: 'appUserRegistration',
  PROFILE_CREATE: 'appProfileCreate',
  PROFILE_OPEN: 'appProfileOpen',
  PASSWORD_SET: 'appPasswordSet',
  PASSWORD_REMOVE: 'appPasswordRemove',
  USER_UPDATE_NAME: 'appUserUpdateName',
  USER_UPDATE_AVATAR: 'appUserUpdateAvatar',
  USER_UPDATE_PASSWORD: 'appUserUpdatePassword',
  USER_CHANGE_EMAIL: 'appUserChangeEmail',
  USER_DELETE_DATA: 'appUserDeleteData',
  USER_DELETE_DATA_SKIP_EXPORT: 'appUserDeleteDataSkipExport',
  USER_DELETE_DATA_CONFIRM_CODE: 'appUserDeleteDataConfirmCode',
  USER_DELETE_DATA_OPEN_SHARING: 'appUserDeleteDataOpenSharing',
  USER_UPDATE_CURRENCY: 'appUserUpdateCurrency',
  USER_UPDATE_ANALYTICS: 'appUserUpdateAnalytics',
  USER_ANALYTICS_SETTINGS_OPEN: 'appUserAnalyticsSettingsOpen',
  USER_UPDATE_AI: 'appUserUpdateAi',
  USER_UPDATE_INACTIVITY_PERIOD: 'appUserUpdateInactivityPeriod',
  NUMBER_FORMAT_CHANGE: 'appNumberFormatChange',
  USER_AI_SUGGESTIONS_UPDATE: 'appUserAiSuggestionsUpdate',
  USER_AI_SETTINGS_OPEN: 'appUserAiSettingsOpen',
  USER_AI_INFO_OPEN: 'appUserAiInfoOpen',
  NOTIFICATION_SETTINGS_UPDATE: 'appNotificationSettingsUpdated',
  NOTIFICATION_CHANNEL_CONNECT: 'appNotificationChannelConnected',
  NOTIFICATION_CHANNEL_DISCONNECT: 'appNotificationChannelDisconnected',
  NOTIFICATION_REMINDER_ON: 'appNotificationReminderOn',
  NOTIFICATION_REMINDER_OFF: 'appNotificationReminderOff',
  NOTIFICATION_REMINDER_HOUR: 'appNotificationReminderHour',
  NOTIFICATION_REMINDER_OPEN: 'appNotificationReminderOpened',
  NOTIFICATION_DISMISS: 'appNotificationDismissed',
  NOTIFICATION_PUSH_PROMPT_DISMISS: 'appNotificationPushPromptDismissed',
  NOTIFICATION_TEST_SENT: 'appNotificationTestSent',
  CURRENCY_CREATE: 'appCurrencyCreate',
  CURRENCY_UPDATE: 'appCurrencyUpdate',
  CURRENCY_DELETE: 'appCurrencyDelete',
  CURRENCY_DISABLE: 'appCurrencyDisable',
  CURRENCY_ENABLE: 'appCurrencyEnable',
  CURRENCY_DISABLE_ALL: 'appCurrencyDisableAll',
  CURRENCY_ENABLE_ALL: 'appCurrencyEnableAll',
  USER_COMPLETE_ONBOARDING: 'appUserCompleteOnboarding',
  ONBOARDING_SKIP: 'appOnboardingSkip',
  ONBOARDING_ACCOUNTS_COMPLETE: 'appOnboardingAccountsComplete',
  ONBOARDING_CATEGORIES_COMPLETE: 'appOnboardingCategoriesComplete',
  ONBOARDING_CATEGORY_REMOVED: 'appOnboardingCategoryRemoved',
  ONBOARDING_PLAN_COMPLETE: 'appOnboardingPlanComplete',
  ONBOARDING_IMPORT_FINISHED: 'appOnboardingImportFinished',
  ONBOARDING_IMPORT_OPEN: 'appOnboardingImportOpen',
  ONBOARDING_STEP_DONE: 'appOnboardingStepDone',
  ONBOARDING_STEP_SKIP: 'appOnboardingStepSkip',
  ICON_SUGGESTION_APPLIED: 'appIconSuggestionApplied',
  ONBOARDING_CONNECT_OPEN: 'appOnboardingConnectOpen',
  ONBOARDING_INSTALL_SHOWN: 'appOnboardingInstallShown',
  ONBOARDING_REMINDER_SHOWN: 'appOnboardingReminderShown',
  ONBOARDING_PUSH_PERMISSION: 'appOnboardingPushPermission',
  DESKTOP_AI_TOKEN_CREATE: 'appDesktopAiTokenCreate',
  DESKTOP_BROWSER_SIGN_IN: 'appDesktopBrowserSignIn',
  DESKTOP_CLOUD: 'appDesktopCloud',
  DESKTOP_LOCAL: 'appDesktopLocal',
  USER_UPDATE_DEFAULT_BUDGET: 'appUserUpdateDefaultBudget',
  USER_UPDATE_LANGUAGE: 'appUserUpdateLanguage',
  USER_REMIND_PASSWORD: 'appUserRemindPassword',
  USER_RESET_PASSWORD: 'appUserResetPassword',
  EMAIL_VERIFICATION_COMPLETED: 'appEmailVerificationCompleted',
  EMAIL_VERIFICATION_RESENT: 'appEmailVerificationResent',
  OAUTH_LOGIN_COMPLETED: 'appOauthLoginCompleted',
  OAUTH_ACCOUNT_CREATED: 'appOauthAccountCreated',
  IDENTITY_LINKED: 'appIdentityLinked',
  IDENTITY_UNLINKED: 'appIdentityUnlinked',
  SESSION_REVOKE: 'appSessionRevoke',
  SESSION_REVOKE_OTHERS: 'appSessionRevokeOthers',
  PERSONAL_TOKEN_CREATE: 'appPersonalTokenCreate',
  PERSONAL_TOKEN_REVOKE: 'appPersonalTokenRevoke',
  CONNECTED_APP_APPROVE: 'appConnectedAppApprove',
  CONNECTED_APP_REVOKE: 'appConnectedAppRevoke',
  APP_INSTALL: 'appAppInstall',
  APP_UNINSTALL: 'appAppUninstall',
  APP_APPROVE: 'appAppApprove',
  APP_OPEN: 'appAppOpen',
  APP_OPEN_OFFLINE: 'appAppOpenOffline',
  APP_RESET: 'appAppReset',
  APP_UPDATE: 'appAppUpdate',
  APP_REORDER: 'appAppReorder',
  APP_SWITCHER_SELECT: 'appAppSwitcherSelect',
  APP_ACTIVITY_VIEW: 'appAppActivityView',
  APP_SETTINGS_VIEW: 'appAppSettingsView',
  APP_MCP_URL_COPY: 'appMcpUrlCopy',
  APP_NOTIFICATION_SEND_CHANGE: 'appAppNotificationSendChanged',
  APP_NOTIFICATION_DOT_CHANGE: 'appAppNotificationDotChanged',
  APP_NOTIFICATION_STATUS_CHANGE: 'appAppNotificationStatusChanged',
  APP_NOTIFICATION_OPEN: 'appAppNotificationOpened',
  APP_NOTIFICATION_DISMISS: 'appAppNotificationDismissed',
  APP_PERMISSIONS_SET: 'appAppPermissionsSet',
  APP_AI_ALLOWED: 'appAppAiAllowed',
  ACCOUNT_CREATE: 'appAccountCreate',
  ACCOUNT_UPDATE: 'appAccountUpdate',
  ACCOUNT_KIND_SET: 'appAccountKindSet',
  ACCOUNT_DELETE: 'appAccountDelete',
  ACCOUNT_DECLINE_ACCESS: 'appAccountDeclineAccess',
  ACCOUNT_ORDER_LIST: 'appAccountOrderList',
  // one key for every way of moving through the account page's timeline,
  // discriminated by the `method` property
  ACCOUNT_HISTORY_JUMP: 'appAccountHistoryJump',
  ACCOUNT_PENDING_SHOW: 'appAccountPendingShow',
  ACCOUNT_FOLDER_EXPAND: 'appAccountFolderExpand',
  ACCOUNT_FOLDER_COLLAPSE: 'appAccountFolderCollapse',
  ACCOUNT_FOLDER_CREATE: 'appAccountFolderCreate',
  ACCOUNT_FOLDER_UPDATE: 'appAccountFolderUpdate',
  ACCOUNT_FOLDER_REPLACE: 'appAccountFolderReplace',
  ACCOUNT_FOLDER_ORDER_LIST: 'appAccountFolderOrderList',
  ACCOUNT_FOLDER_HIDE: 'appAccountFolderHide',
  ACCOUNT_FOLDER_SHOW: 'appAccountFolderShow',
  CATEGORY_CREATE: 'appCategoryCreate',
  CATEGORY_UPDATE: 'appCategoryUpdate',
  CATEGORY_ORDER_LIST: 'appCategoryOrderList',
  CATEGORY_DELETE: 'appCategoryDelete',
  CATEGORY_ARCHIVE: 'appCategoryArchive',
  CATEGORY_UNARCHIVE: 'appCategoryUnarchive',
  PAYEE_CREATE: 'appPayeeCreate',
  PAYEE_UPDATE: 'appPayeeUpdate',
  PAYEE_ORDER_LIST: 'appPayeeOrderList',
  PAYEE_DELETE: 'appPayeeDelete',
  PAYEE_ARCHIVE: 'appPayeeArchive',
  PAYEE_UNARCHIVE: 'appPayeeUnarchive',
  CLASSIFICATION_SEARCH: 'appClassificationSearch',
  // one key for all four kinds, discriminated by the `type` property — same
  // shape as CLASSIFICATION_SEARCH above
  CLASSIFICATION_MERGE: 'appClassificationMerge',
  BUDGET_CREATE: 'appBudgetCreate',
  BUDGET_UPDATE: 'appBudgetUpdate',
  BUDGET_DELETE: 'appBudgetDelete',
  BUDGET_CLONE: 'appBudgetCloned',
  BUDGET_COMPLETE: 'appBudgetCompleted',
  BUDGET_ARCHIVE: 'appBudgetArchived',
  BUDGET_UNARCHIVE: 'appBudgetUnarchived',
  BUDGET_SET_END_DATE: 'appBudgetEndDateSet',
  BUDGET_PERIOD_START_DAY_CHANGE: 'appBudgetPeriodStartDayChange',
  BUDGET_SAVINGS_TOGGLE: 'appBudgetSavingsToggle',
  BUDGET_TAG_GROUP_EXPAND: 'appBudgetTagGroupExpand',
  BUDGET_GRANT_ACCESS: 'appBudgetGrantAccess',
  BUDGET_REVOKE_ACCESS: 'appBudgetRevokeAccess',
  BUDGET_ACCEPT_ACCESS: 'appBudgetAcceptAccess',
  BUDGET_DECLINE_ACCESS: 'appBudgetDeclineAccess',
  BUDGET_FOLDER_CREATE: 'appBudgetFolderCreate',
  BUDGET_FOLDER_DELETE: 'appBudgetFolderDelete',
  BUDGET_FOLDER_UPDATE: 'appBudgetFolderUpdate',
  BUDGET_FOLDER_CHANGE_ORDER: 'appBudgetFolderChangeOrder',
  BUDGET_CHANGE_DATE: 'appBudgetChangeDate',
  BUDGET_UPDATE_ELEMENT_LIMIT: 'appBudgetUpdateElementLimit',
  BUDGET_CHANGE_ORDER_ELEMENT: 'appBudgetChangeOrderElement',
  BUDGET_ELEMENT_CHANGE_CURRENCY: 'appBudgetElementChangeCurrency',
  BUDGET_ENVELOPE_DELETE: 'appBudgetEnvelopeDelete',
  BUDGET_ENVELOPE_UPDATE: 'appBudgetEnvelopeUpdate',
  BUDGET_ENVELOPE_CREATE: 'appBudgetEnvelopeCreate',
  BUDGET_PLAN_OPEN: 'appBudgetPlanOpen',
  BUDGET_PLAN_CHANGE_WINDOW: 'appBudgetPlanChangeWindow',
  BUDGET_PLAN_FILL_RIGHT: 'appBudgetPlanFillRight',
  BUDGET_PLAN_PASTE_CELL: 'appBudgetPlanPasteCell',
  BUDGET_PLAN_RESIZE_NAME_COLUMN: 'appBudgetPlanResizeNameColumn',
  BUDGET_PLAN_TOGGLE_SUMS: 'appBudgetPlanToggleSums',
  BUDGET_PLAN_CLEAR_CELL: 'appBudgetPlanClearCell',
  BUDGET_PLAN_SELECT_CELLS: 'appBudgetPlanSelectCells',
  BUDGET_PLAN_USE_UPCOMING: 'appBudgetPlanUseUpcoming',
  DEBT_UPDATE: 'appDebtUpdate',
  DEBT_DELETE: 'appDebtDelete',
  DEBT_CONVERT: 'appDebtConvert',
  DEBT_MARK_PAID_OFF: 'appDebtMarkPaidOff',
  DEBT_FINISH_SETUP: 'appDebtFinishSetup',
  DEBT_FORECAST_VIEW: 'appDebtForecastView',
  DEBT_RECONCILE: 'appDebtReconcile',
  DEBT_RECONCILIATION_DELETE: 'appDebtReconciliationDelete',
  DEBT_RATE_CHANGE_ADD: 'appDebtRateChangeAdd',
  DEBT_RATE_CHANGE_DELETE: 'appDebtRateChangeDelete',
  DEBT_REOPEN: 'appDebtReopen',
  DEBT_MOVE: 'appDebtMove',
  DEBT_PAST_LIST_OPEN: 'appDebtPastListOpen',
  BUDGET_CREATE_COMMENT: 'appBudgetCreateComment',
  BUDGET_TRANSACTIONS_OPEN: 'appBudgetTransactionsOpen',
  BUDGET_UPDATE_COMMENT: 'appBudgetUpdateComment',
  BUDGET_DELETE_COMMENT: 'appBudgetDeleteComment',
  RECURRING_COMPLETE: 'appRecurringComplete',
  RECURRING_UNCOMPLETE: 'appRecurringUncomplete',
  TAG_CREATE: 'appTagCreate',
  TAG_UPDATE: 'appTagUpdate',
  TAG_ORDER_LIST: 'appTagOrderList',
  TAG_DELETE: 'appTagDelete',
  TAG_ARCHIVE: 'appTagArchive',
  TAG_UNARCHIVE: 'appTagUnarchive',
  LABEL_CREATE: 'appLabelCreate',
  LABEL_UPDATE: 'appLabelUpdate',
  LABEL_ORDER_LIST: 'appLabelOrderList',
  LABEL_DELETE: 'appLabelDelete',
  LABEL_ARCHIVE: 'appLabelArchive',
  LABEL_UNARCHIVE: 'appLabelUnarchive',
  TRANSACTION_CREATE: 'appTransactionCreate',
  TRANSACTION_UPDATE: 'appTransactionUpdate',
  TRANSACTION_DATE_SELECT: 'appTransactionDateSelect',
  TRANSACTION_DRAFT_RESTORE: 'appTransactionDraftRestore',
  TRANSACTION_DELETE: 'appTransactionDelete',
  TRANSACTION_NOTE_LINK_OPEN: 'appTransactionNoteLinkOpen',
  TRANSACTION_MOVE: 'appTransactionMove',
  TRANSACTION_IMPORT: 'appTransactionImport',
  TRANSACTION_IMPORT_FAIL: 'appTransactionImportFail',
  TRANSACTION_IMPORT_OPEN: 'appTransactionImportOpen',
  TRANSACTION_IMPORT_CLOSE: 'appTransactionImportClose',
  TRANSACTION_IMPORT_AI_GUESS: 'appTransactionImportAiGuess',
  TRANSACTION_IMPORT_LOOKS_WRONG: 'appTransactionImportLooksWrong',
  TRANSACTION_IMPORT_CHANGE_ANSWER: 'appTransactionImportChangeAnswer',
  TRANSACTION_IMPORT_STATEMENT_READ: 'appTransactionImportStatementRead',
  TRANSACTION_IMPORT_STATEMENT_DECLINED: 'appTransactionImportStatementDeclined',
  TRANSACTION_IMPORT_XLSX_READ: 'appTransactionImportXlsxRead',
  TRANSACTION_IMPORT_CLASSIFY: 'appTransactionImportClassify',
  TRANSACTION_IMPORT_ROW_EDIT: 'appTransactionImportRowEdit',
  TRANSACTION_EXPORT: 'appTransactionExport',
  WRITE_QUEUED: 'appWriteQueued',
  WRITE_RETRIED: 'appWriteRetried',
  WRITE_DISCARDED: 'appWriteDiscarded',
  CONNECTION_GENERATE_INVITE: 'appConnectionGenerateInvite',
  CONNECTION_ACCEPT_INVITE: 'appConnectionAcceptInvite',
  CONNECTION_DELETE: 'appConnectionDelete',
  CONNECTION_UPDATE_ACCOUNT_ACCESS: 'appConnectionUpdateAccountAccess',
  CONNECTION_REVOKE_ACCOUNT_ACCESS: 'appConnectionRevokeAccountAccess',
  CONNECTION_ACCEPT_ACCOUNT_ACCESS: 'appConnectionAcceptAccountAccess',
  CONNECTION_DECLINE_ACCOUNT_ACCESS: 'appConnectionDeclineAccountAccess',
  SUBSCRIPTION_CTA_CLICK: 'appSubscriptionCtaClick',
  SUBSCRIPTION_BANNER_SHOW: 'appSubscriptionBannerShow',
  SUBSCRIPTION_PORTAL_NEW_TAB: 'appSubscriptionPortalNewTab',
  IMPORT_SOURCE_CONNECT: 'appImportSourceConnect',
  IMPORT_SOURCE_DISCONNECT: 'appImportSourceDisconnect',
  IMPORT_ACCOUNT_LINK: 'appImportAccountLink',
  IMPORT_ACCOUNT_IGNORE: 'appImportAccountIgnore',
  IMPORT_ACCOUNT_MAP: 'appImportAccountMap',
  IMPORT_ACCOUNT_REMAP: 'appImportAccountRemap',
  IMPORT_ACCOUNT_UNMAP: 'appImportAccountUnmap',
  IMPORT_QUEUE_IMPORT: 'appImportQueueImport',
  IMPORT_QUEUE_SKIP: 'appImportQueueSkip',
  IMPORT_REIMPORT: 'appImportReimport',
  IMPORT_SHORTCUT_DOWNLOAD: 'appImportShortcutDownload',
  IMPORT_SHORTCUT_CONFIGURE: 'appImportShortcutConfigure',
  IMPORT_SHORTCUT_TEST: 'appImportShortcutTest',
  IMPORT_SHORTCUT_CHECK: 'appImportShortcutCheck',
  IMPORT_SETUP_STEP: 'appImportSetupStep',
  IMPORT_SETUP_STEP_VIEW: 'appImportSetupStepView',
  IMPORT_SETUP_COMPLETE: 'appImportSetupComplete',
  IMPORT_SETUP_RESTART: 'appImportSetupRestart',
  IMPORT_SETUP_GUIDE_OPEN: 'appImportSetupGuideOpen',
  IMPORT_SETUP_SHORTCUTS_OPEN: 'appImportSetupShortcutsOpen',
  IMPORT_SYNC: 'appImportSync',
  BRIDGE_CONNECT: 'appBridgeConnected',
  BRIDGE_SYNC: 'appBridgeSynced',
  BRIDGE_SIGN_OUT: 'appBridgeSignedOut',
  IMPORT_PENDING_TOGGLE: 'appImportPendingToggle',
  IMPORT_RULE_CREATE: 'appImportRuleCreate',
  IMPORT_RULE_APPLY: 'appImportRuleApply',
  IMPORT_RULE_AI_MATCH_USED: 'appImportRuleAiMatchUsed',
  IMPORT_SUGGESTION_ACCEPT: 'appImportSuggestionAccept',
  IMPORT_SUGGESTION_DISMISS: 'appImportSuggestionDismiss',
  DATA_FULL_RELOAD: 'appDataFullReload',
  INSTALL_APP_OPEN: 'appInstallAppOpen',
  INSTALL_APP_ACCEPT: 'appInstallAppAccept',
  INSTALL_NOTICE_DISMISS: 'appInstallNoticeDismiss',
  INBOX_OPEN: 'appInboxOpen',
  GLOBAL_SEARCH_OPEN: 'appGlobalSearchOpen',
  GLOBAL_SEARCH_SELECT: 'appGlobalSearchSelect',
  SEARCH_CLEAR: 'appSearchClear',
  REPORTS_OPEN: 'appReportsOpen',
  REPORTS_OPEN_REPORT: 'appReportsOpenReport',
  REPORTS_TAB_NEW: 'appReportsTabNew',
  REPORTS_TAB_RENAME: 'appReportsTabRename',
  REPORTS_TAB_CLOSE: 'appReportsTabClose',
  REPORTS_TAB_DUPLICATE: 'appReportsTabDuplicate',
  REPORTS_TAB_MOVE: 'appReportsTabMove',
  REPORTS_SPENDING_SORT: 'appReportsSpendingSort',
  REPORTS_SPENDING_VIEW: 'appReportsSpendingView',
  REPORTS_SPENDING_EXPAND: 'appReportsSpendingExpand',
  REPORTS_SPENDING_MODE: 'appReportsSpendingMode',
  REPORTS_CHANGE_PERIOD: 'appReportsChangePeriod',
  REPORTS_CHANGE_STEP: 'appReportsChangeStep',
  REPORTS_CHANGE_SIDE: 'appReportsChangeSide',
  REPORTS_CHANGE_LABELS: 'appReportsChangeLabels',
  REPORTS_CHANGE_GROUP_BY: 'appReportsChangeGroupBy',
  REPORTS_SELECT_ROW: 'appReportsSelectRow',
  REPORTS_DRILL_DOWN: 'appReportsDrillDown',
  REPORTS_CASHFLOW_VIEW: 'appReportsCashflowView',
  REPORTS_NETWORTH_EXPAND: 'appReportsNetworthExpand',
  REPORTS_NETWORTH_RANGE: 'appReportsNetworthRange',
  REPORTS_SUGGEST: 'appReportsSuggest',
  FEEDBACK_OPEN: 'appFeedbackOpen',
  FEEDBACK_SEND: 'appFeedbackSend',
  WHATS_NEW_OPEN: 'appWhatsNewOpen',
  WHATS_NEW_DISMISS: 'appWhatsNewDismiss',
  APP_LOCK_UNLOCKED: 'appAppLockUnlocked',
  APP_LOCK_FORGOT_SECRET: 'appAppLockForgotSecret',
  APP_LOCK_ATTEMPTS_EXCEEDED: 'appAppLockAttemptsExceeded',
  APP_LOCK_ENABLED: 'appAppLockEnabled',
  APP_LOCK_DISABLED: 'appAppLockDisabled',
  APP_LOCK_SECRET_CHANGED: 'appAppLockSecretChanged',
  APP_LOCK_TIMEOUT_CHANGED: 'appAppLockTimeoutChanged',
} as const
export type Metric = (typeof METRICS)[keyof typeof METRICS]

const UUID_RE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi

// A bridge's route segment is the id of a name the operator chose.
const BRIDGE_ROUTE_RE = /^\/settings\/bridges\/[^/]+/
const INSTITUTION_ROUTE_RE = /^\/settings\/institutions\/[^/]+\/[^/]+/

// Route with UUID segments templated to ":id" and a bridge's segment to
// ":bridge": no instance data may ride along on an analytics event.
export function scrubbedPage(pathname: string): string {
  return pathname.replace(BRIDGE_ROUTE_RE, '/settings/bridges/:bridge').replace(INSTITUTION_ROUTE_RE, '/settings/institutions/:bridge/:service').substring(1).replace(UUID_RE, ':id')
}

// The SDK dedupes page views on this argument, so it stays the raw path (two
// accounts are two views) except where the path itself names a bridge.
export function pageViewPath(pathname: string): string {
  return BRIDGE_ROUTE_RE.test(pathname) || INSTITUTION_ROUTE_RE.test(pathname) ? `/${scrubbedPage(pathname)}` : pathname
}

// Collector names: the app-prefixed camelCase becomes snake_case,
// e.g. appBudgetPlanFillRight -> budget_plan_fill_right.
export function analyticsEventName(metric: string): string {
  return metric
    .replace(/^app/, '')
    .replace(/([A-Z]+)(?=[A-Z][a-z])/g, '$1_')
    .replace(/([a-z0-9])(?=[A-Z])/g, '$1_')
    .toLowerCase()
}

// There is no persisted profile to hang a default attribute on (see
// lib/analytics.ts) — per-event accuracy comes from stamping the state at
// capture time from this module-level value, refreshed wherever user data
// lands (login, get-user-data).
let currentAccessState: string | null = null

export function setAnalyticsAccessState(state: string | null): void {
  currentAccessState = state
}

function currentHostname(): string {
  return window.location.hostname
}

export function isCloudHost(hostname: string = currentHostname()): boolean {
  return hostname === 'econumo.com' || hostname.endsWith('.econumo.com')
}

// The real hostname never appears in an event PAYLOAD — self-hosted deployments
// are identified by the server-derived instance digest instead. The browser's
// request itself still discloses the origin via the mandatory Origin header
// (and Referer, absent an explicit no-referrer policy); see analytics.ts.
export function analyticsHost(hostname: string = currentHostname()): string {
  if (isCloudHost(hostname)) {
    return hostname
  }
  return `selfhosted_${getInstanceId() || 'unknown'}`
}

export function deploymentKind(hostname: string = currentHostname()): 'cloud' | 'self-hosted' {
  return isCloudHost(hostname) ? 'cloud' : 'self-hosted'
}

// The billing portal reports into this same collector project, as the same
// user and group, so a purchase lands in the user's own funnel. It is handed
// them in its link's URL fragment — which no server ever receives — as one
// base64url-encoded JSON value: {u: $user_id, g: $group_id, n: $group_name},
// the group only when this instance has one. Nothing ("") when analytics is
// off for this user or this build, or there is no user: the portal then
// reports nothing.
//
// Takes the raw id from the caller's user data rather than reading the
// analytics wrapper's identity, which is only set once get-user-data has
// answered — on a warm reload the persisted cache can put a billing button
// on screen, and a click through, before that.
export function billingAnalyticsFragment(userId: string | undefined, analyticsOption: string | null): string {
  // Both opt-out records: the user's own option (authoritative, from the same
  // user data) and the device mirror, so either one alone keeps it off.
  if (!isProductAnalyticsBuild() || !userId || analyticsOption === '0' || !analyticsAllowed()) {
    return ''
  }
  const payload: Record<string, string> = { u: analyticsUserId(userId) }
  const instanceId = getInstanceId()
  if (instanceId) {
    payload.g = instanceId
    payload.n = analyticsHost()
  }
  // Every value is ASCII (hex digests, a hostname), so btoa is safe here.
  const encoded = btoa(JSON.stringify(payload)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  return `a=${encoded}`
}

// `asSession`: a session already retired by a sign-out, whose own last event this is.
export function trackEvent(metric: Metric, eventData: Record<string, unknown> = {}, opts?: { asSession?: RetiredSession | null }) {
  if (!metric) {
    return
  }
  if (!isProductAnalyticsBuild() || !analyticsAllowed()) {
    return
  }
  // Nothing outside an authenticated session (login/register page views, the
  // pre-login auth events): the collector project is identified-only, and a
  // visitor who never signs in would otherwise show up as a one-day person
  // who can never return, dragging retention down for no product signal.
  if (!(opts?.asSession ? !!opts.asSession.token : hasToken())) {
    return
  }
  const instanceId = getInstanceId()
  if (instanceId) {
    setAnalyticsGroup(instanceId, analyticsHost())
  }
  // Session-wide attributes: recomputed on every call rather than fixed at
  // module load, since the profile counts change as the query cache fills in
  // behind the boot loader.
  //
  // Everything here describes the SESSION, not the action — where the user is
  // signed in, how they signed in, what their data looks like. Only $path
  // describes the event itself. The system keys go on views and product
  // events alike. $host is the synthetic host, so a self-hosted deployment's
  // real hostname never appears. The SDK detects $os, $browser and $device.
  setAnalyticsContext({
    $app_version: getVersion(),
    $platform: 'web',
    app_mode: isDesktop() ? 'desktop' : 'server',
    $host: analyticsHost(),
    $app_locale: locale(),
    deployment: deploymentKind(),
    // The chosen appearance, not the resolved one: "system" stays "system".
    theme: storedThemePreference(),
    // Omitted while unknown, so neither reads as a measured "none".
    ...(currentAccessState ? { access_state: currentAccessState } : {}),
    ...(authMethods() ?? {}),
    ...profileAttributes(),
  })
  const pathname = window.location.pathname
  // Every UUID templated to :id: no instance data may ride along.
  const $path = `/${scrubbedPage(pathname)}`
  if (metric === METRICS.PAGE_VIEW) {
    // A real view, not a product event, so it lands in the views dashboards.
    // No $referrer: a self-hosted instance's own domain would be stored as a
    // referral source, since it never matches the synthetic $host.
    capturePageView(pageViewPath(pathname), { $path, $referrer: null })
    return
  }
  capture(analyticsEventName(metric), { ...eventData, $path })
}
