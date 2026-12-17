import { useCallback, useRef, useSyncExternalStore } from 'react'
import { Link, Outlet, useLocation, useSearchParams } from 'react-router'
import { useIsFetching, useIsRestoring, useQueryClient } from '@tanstack/react-query'
import { ChartColumn, RefreshCw, Rocket, Search, Settings, Wallet, WifiOff } from 'lucide-react'
import { useTranslation } from 'react-i18next'
// ?inline forces a data URI: the file sits right at vite's 4KB auto-inline
// cutoff, and a separately shipped sidebar logo can 404 where an inlined one
// still shows.
import logo from '@/assets/econumo.svg?inline'
import darkLogo from '@/assets/econumo-dark.svg?inline'
import { toast } from 'sonner'
import { Toaster } from '@/components/ui/sonner'
import { LoadingDialog } from '@/components/LoadingDialog'
import { UpdateNotice } from '@/components/UpdateNotice'
import { WhatsNewNotice } from '@/features/whatsNew/WhatsNewNotice'
import { TopBanner } from './TopBanner'
import { BillingPortalDialog } from '@/features/access/BillingPortalDialog'
import { InstallPopup } from '@/features/install/InstallPopup'
import { econumoPackage } from '@/lib/package'
import { formatDateTime } from '@/lib/datetime'
import { useAvailableUpdate } from '@/hooks/useAvailableUpdate'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useLogoutEscape } from '@/hooks/useLogoutEscape'
import { useLongPress } from '@/hooks/useLongPress'
import { useOnline } from '@/hooks/useOnline'
import { useScrollMemory } from '@/hooks/useScrollMemory'
import { useWindowScrollGuard } from '@/hooks/useWindowScrollGuard'
import { useSidebarStore, useUiStore } from '@/app/uiStore'
import { RouterPage } from '@/app/router-pages'
import { LogoutEscapeButton } from '@/features/auth/LogoutEscapeButton'
import { InboxButton } from '@/features/inbox/InboxButton'
import { formatInboxCount } from '@/features/inbox/useInbox'
import { useWaitingCount } from '@/features/pendingWrites/hooks'
import { pluralPick } from '@/lib/plural'
import { SidebarAccountTree } from '@/features/accounts/SidebarAccountTree'
import { SidebarApps } from '@/features/apps/SidebarApps'
import { AccountDialog } from '@/features/accounts/AccountDialog'
import { SwitchAccountPrompt } from '@/features/accounts/SwitchAccountPrompt'
import { TransactionDialog } from '@/features/transactions/TransactionDialog'
import { RulePromptDialog } from '@/features/imports/RulePromptDialog'
import { DebtReviewScreen } from '@/features/debts/DebtReviewScreen'
import { DebtDialog } from '@/features/debts/DebtDialog'
import { syncPullSourcesIfDue } from '@/features/imports/sidebarSync'
import { sidebarSyncToast } from '@/features/imports/syncMessage'
import { RecurringDialog } from '@/features/recurring/RecurringDialog'
import { GlobalSearchDialog } from '@/features/search/GlobalSearchDialog'
import { FeedbackDialog } from '@/features/feedback/FeedbackDialog'
import { searchShortcutLabel, useSearchHotkey } from '@/features/search/useSearchHotkey'
import { useAccounts, useFolders } from '@/features/accounts/queries'
import { useTransactions } from '@/features/transactions/queries'
import { useCategories, usePayees, useTags } from '@/features/classifications/queries'
import { useCurrencies, useCurrencyRates } from '@/features/currencies/queries'
import { useUserData, isOnboardingCompleted } from '@/features/user/queries'
import { useCaptureNumberFormat } from '@/features/numberFormat/useCaptureNumberFormat'
import { useBudgets } from '@/features/budgets/queries'
import { useKeepBudgetMonths } from '@/features/budgets/offlineMonths'
import { useBudgetPeriodStore } from '@/features/budgets/budgetStore'
import { useFullReload } from '@/features/transactions/useFullReload'
import { useAddTransactionLink } from '@/features/transactions/useAddTransactionLink'
import { recordPathname } from '@/lib/navigation'
import { usePushHealth } from '@/features/notifications/push/usePushHealth'
import { useDesktopStartEvent } from '@/features/desktop/useDesktopStartEvent'
import { notAppsDuringRecovery } from '@/features/apps/connectivity'

function useIsFullyLoaded() {
  const queries = [
    useAccounts(),
    useFolders(),
    useTransactions(),
    useCategories(),
    usePayees(),
    useTags(),
    useCurrencies(),
    useCurrencyRates(),
    useUserData(),
    useBudgets(),
  ]
  return queries.every((q) => q.data !== undefined)
}

// A background refresh that isn't succeeding — mid-retry after failures, or
// settled in error with stale data on screen — must be visible: the sync icon
// becomes an amber warning until the next successful fetch clears it.
function useSyncFailing(): boolean {
  const cache = useQueryClient().getQueryCache()
  return useSyncExternalStore(
    useCallback((onChange: () => void) => cache.subscribe(onChange), [cache]),
    () => cache.getAll().some((q) => q.state.status === 'error' || q.state.fetchFailureCount > 0),
  )
}

// lastSyncAt = the oldest fetch among the core lists (Vue takes the min of the
// *LoadedAt stamps); shown in the sync button's tooltip.
function useLastSyncAt(): string {
  const stamps = [useAccounts(), useFolders(), useCategories(), usePayees(), useTags(), useTransactions(), useCurrencies()]
    .map((q) => q.dataUpdatedAt)
    .filter((ts) => ts > 0)
  return stamps.length ? formatDateTime(new Date(Math.min(...stamps))) : '-'
}

export function ApplicationLayout() {
  const { t, i18n } = useTranslation()
  const location = useLocation()
  usePushHealth()
  useAddTransactionLink()
  useDesktopStartEvent()
  const [searchParams] = useSearchParams()
  // Recorded during render (idempotent per pathname) so children mounting in
  // this same pass can already read their origin via previousPathname().
  recordPathname(location.pathname)
  useWindowScrollGuard(location.pathname)
  const queryClient = useQueryClient()
  const isCompact = useIsCompact()
  const isFullyLoaded = useIsFullyLoaded()
  const { data: user } = useUserData()
  const update = useAvailableUpdate()
  const openSearch = useUiStore((s) => s.openSearch)
  const searchLabel = t('search.open')
  const searchTooltip = t('search.open_tooltip', { shortcut: searchShortcutLabel() })
  useSearchHotkey()
  useKeepBudgetMonths()
  useCaptureNumberFormat()
  // the main menu returns to the budget view last opened on this device
  const budgetLink = useBudgetPeriodStore((s) => s.lastMode) === 'plan' ? RouterPage.PLAN : RouterPage.BUDGET

  // The blocking loader belongs to the FIRST boot only; once data has been on
  // screen, refetches and cache churn must never re-cover the app (Vue parity).
  // While the persisted cache is being restored the data is transiently
  // undefined — that must not flash the loader either.
  const isRestoring = useIsRestoring()
  const hasLoadedOnce = useRef(false)
  if (isFullyLoaded) {
    hasLoadedOnce.current = true
  }
  const showBootLoader = !isFullyLoaded && !hasLoadedOnce.current && !isRestoring

  const showLogoutEscape = useLogoutEscape(showBootLoader)

  // a user still loading counts as not onboarded, so the install prompts never flash before getting started
  const onboarded = isOnboardingCompleted(user)
  const onboardingPending = user !== undefined && !onboarded
  // On a phone `/` is the nav list, except while getting started takes its
  // place; its menu button opens the list at `/?menu=1` without finishing.
  const homeIsOnboarding = onboardingPending && searchParams.get('menu') !== '1'
  const showSidebar = !isCompact || (location.pathname === '/' && !homeIsOnboarding)
  const showWorkspace = !isCompact || location.pathname !== '/' || homeIsOnboarding
  const isFetching = useIsFetching() > 0
  const lastSyncAt = useLastSyncAt()
  const online = useOnline()
  const syncFailing = useSyncFailing()
  const waiting = useWaitingCount()
  const waitingText = waiting > 0 ? `\n${pluralPick(t('settings.sync.waiting'), waiting, i18n.language)}` : ''
  const syncTitle = `${t(syncFailing ? 'settings.sync.failing' : 'settings.sync.menu_item')} — ${lastSyncAt}${waitingText}\n${t('settings.sync.hold_hint')}`
  const waitingBadge = waiting > 0 ? (
    <span
      data-testid="sync-waiting"
      className="absolute -top-0.5 -right-0.5 min-w-4 rounded-full bg-primary px-1 text-center text-[10px] leading-4 text-primary-foreground"
    >
      {formatInboxCount(waiting)}
    </span>
  ) : null
  const offlineIcon = {
    role: 'img',
    'aria-label': t('settings.sync.offline'),
    title: `${t('settings.sync.offline')} — ${lastSyncAt}${waitingText}`,
  }
  const fullReload = useFullReload()
  const syncPress = useLongPress({
    onClick: () => {
      void queryClient.invalidateQueries({ predicate: notAppsDuringRecovery(queryClient) })
      void syncPullSourcesIfDue(queryClient).then((totals) => {
        const msg = totals && sidebarSyncToast(t, totals)
        if (msg) {
          toast[msg.tone](msg.text)
        }
      })
    },
    onLongPress: () => void fullReload('sync_button'),
  })
  // constant geometry (-m/p cancel out) so the amber circle appears without
  // nudging the icon
  const syncClass = `-m-1.5 rounded-full p-1.5 ${
    syncFailing ? 'bg-amber-500/15 text-amber-700 dark:text-amber-300 hover:text-amber-800 dark:hover:text-amber-200' : 'text-muted-foreground hover:text-foreground'
  }`
  // the full footer's tap area is already fixed at size-11, so no -m/p offset is needed
  const syncClassFull = `grid ${isCompact ? 'size-11' : 'size-9'} place-items-center rounded-full ${
    syncFailing ? 'bg-amber-500/15 text-amber-700 dark:text-amber-300 hover:text-amber-800 dark:hover:text-amber-200' : 'text-muted-foreground hover:text-foreground'
  }`
  const { collapsed, toggleCollapsed } = useSidebarStore()
  // compact unmounts the whole sidebar on navigation — going back must land
  // on the same spot in the account list
  const sidebarScrollRef = useScrollMemory('sidebar-accounts')
  // Icon-rail mode is desktop-only; compact keeps the full-width home sidebar.
  const rail = collapsed && !isCompact
  const appName = t('common.econumo.label')

  const topRow = user ? (
    rail ? (
      <Link to={RouterPage.HOME} className="mt-3 flex justify-center px-2 py-3" aria-label={appName}>
        <img src="/icons/apple-touch-icon-120x120.png" width={32} height={32} alt="" className="rounded-lg" />
      </Link>
    ) : (
      <div className={`flex items-center gap-1 py-3 ${isCompact ? 'px-4' : 'mt-3 px-3'}`} data-testid="sidebar-top-row">
        <Link
          to={RouterPage.HOME}
          aria-label={appName}
          className="flex min-w-0 flex-1 items-center gap-1.5 rounded-lg px-2 py-1 hover:bg-accent"
        >
          <img src={logo} width={165} height={17} alt="" className="dark:hidden" />
          <img src={darkLogo} width={165} height={17} alt="" className="hidden dark:block" />
          <span className="self-start text-[10px] text-muted-foreground">{econumoPackage().label}</span>
        </Link>
        <button
          type="button"
          aria-label={searchLabel}
          title={searchTooltip}
          onClick={openSearch}
          className="grid size-9 shrink-0 place-items-center rounded-lg text-muted-foreground hover:bg-accent hover:text-foreground"
        >
          <Search className="size-5" />
        </button>
        <InboxButton variant="row" />
      </div>
    )
  ) : null

  return (
    // Fixed-height shell: the sidebar and the workspace scroll independently
    // (the window itself never scrolls), matching the Vue layout.
    // The PWA viewport is edge-to-edge (viewport-fit=cover), so the shell keeps
    // itself clear of the status bar / rounded corners; the bottom inset is
    // handled per bottom bar so their backgrounds still reach the screen edge.
    // dvh, never svh: the document does not scroll, so no browser chrome ever
    // retracts and the two are the same number everywhere — except that iOS
    // caches svh PER WINDOW, and a standalone PWA returning from Apple's
    // cross-site POST callback gets one 130px short for the window's whole
    // lifetime (a reload and a rotation both keep it; only a relaunch clears
    // it). dvh tracked the real viewport in both states.
    // `relative` here and on both scrollers: an absolute descendant with no
    // positioned ancestor (an sr-only text far down the account list) escapes
    // overflow-hidden, and iOS WebKit lets it stretch the document, which then
    // scrolls below the footer.
    <div
      className={`relative flex h-dvh flex-col overflow-hidden pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pl-[env(safe-area-inset-left)] ${showWorkspace ? '' : 'bg-sidebar'}`}
      data-surface={showWorkspace ? undefined : 'sidebar'}
    >
      <TopBanner installHidden={!onboarded} />
      <BillingPortalDialog />
      {onboarded ? <InstallPopup /> : null}
      <div className="flex min-h-0 flex-1 overflow-hidden">
        {showSidebar ? (
          <aside className={`flex w-full flex-col bg-sidebar ${rail ? 'lg:w-16' : 'lg:w-80'}`} data-testid="sidebar">
            {/* On desktop the top row stays pinned above the scrolling tree;
                on compact it scrolls away with the account list (Vue parity). */}
            {user && !isCompact ? topRow : null}

            {isFullyLoaded || hasLoadedOnce.current ? (
              <div ref={sidebarScrollRef} className="relative flex-1 overflow-y-auto scrollbar-none">
                {user && isCompact ? topRow : null}
                {rail ? (
                  <div className="flex flex-col items-center gap-1 py-1">
                    <button
                      type="button"
                      aria-label={searchLabel}
                      title={searchTooltip}
                      onClick={openSearch}
                      className="grid size-10 place-items-center rounded-lg text-muted-foreground hover:bg-accent"
                    >
                      <Search className="size-5" />
                    </button>
                    <InboxButton variant="rail" />
                    {!isOnboardingCompleted(user) ? (
                      <Link
                        to={RouterPage.ONBOARDING}
                        title={t('common.nav.onboarding')}
                        className="grid size-10 place-items-center rounded-lg text-muted-foreground hover:bg-accent"
                      >
                        <Rocket className="size-5" />
                      </Link>
                    ) : null}
                    <Link
                      to={budgetLink}
                      title={t('common.nav.budget')}
                      className="grid size-10 place-items-center rounded-lg text-muted-foreground hover:bg-accent"
                    >
                      <Wallet className="size-5" />
                    </Link>
                  </div>
                ) : (
                  // compact matches the folder headers below (size and left edge)
                  <div className={`flex flex-col py-1 ${isCompact ? 'px-4' : 'px-3'}`}>
                    {!isOnboardingCompleted(user) ? (
                      <Link to={RouterPage.ONBOARDING} className={`rounded-md px-2 py-2 hover:bg-accent ${isCompact ? 'text-lg' : 'text-[15px]'}`}>
                        {t('common.nav.onboarding')}
                      </Link>
                    ) : null}
                    <Link to={budgetLink} className={`rounded-md px-2 py-2 hover:bg-accent ${isCompact ? 'text-lg' : 'text-[15px]'}`}>
                      {t('common.nav.budget')}
                    </Link>
                  </div>
                )}
                <SidebarAccountTree collapsed={rail} />
                <SidebarApps collapsed={rail} />
              </div>
            ) : (
              <div className="flex-1" />
            )}

            {!rail ? <WhatsNewNotice /> : null}
            {!rail ? <UpdateNotice /> : null}

            {rail ? (
              <footer className="flex flex-col items-center gap-4 border-t px-2 pt-3 pb-[max(env(safe-area-inset-bottom),0.75rem)]">
                <Link
                  to={RouterPage.SETTINGS}
                  title={t('settings.page.menu_item')}
                  className="relative text-muted-foreground hover:text-foreground"
                >
                  <Settings className="size-5" />
                  {update ? (
                    <span className="absolute -top-0.5 -right-0.5 size-2 rounded-full bg-primary" data-testid="update-dot" />
                  ) : null}
                </Link>
                <Link to={RouterPage.REPORTS} title={t('common.nav.reports')} className="text-muted-foreground hover:text-foreground">
                  <ChartColumn className="size-5" />
                </Link>
                {online ? (
                  <button
                    type="button"
                    aria-label="sync"
                    title={syncTitle}
                    className={`relative ${syncClass} select-none [-webkit-touch-callout:none]`}
                    {...syncPress}
                  >
                    <RefreshCw className={`size-5 ${isFetching ? 'animate-spin' : ''}`} />
                    {waitingBadge}
                  </button>
                ) : (
                  <span {...offlineIcon} className="relative -m-1.5 p-1.5 text-muted-foreground">
                    <WifiOff className="size-5" />
                    {waitingBadge}
                  </span>
                )}
              </footer>
            ) : (
              <footer className={`flex items-center justify-between border-t ${isCompact ? 'px-3' : 'px-2'} pt-1 pb-[max(env(safe-area-inset-bottom),0.25rem)]`}>
                <Link
                  to={RouterPage.SETTINGS}
                  className={`flex items-center gap-1.5 rounded-lg px-3 text-muted-foreground hover:bg-accent hover:text-foreground ${isCompact ? 'h-11' : 'h-9 text-sm'}`}
                >
                  <Settings className="size-5" />
                  {t('settings.page.menu_item')}
                  {update ? <span className="size-1.5 rounded-full bg-primary" data-testid="update-dot" /> : null}
                </Link>
                <div className="flex items-center gap-1">
                  <Link
                    to={RouterPage.REPORTS}
                    title={t('common.nav.reports')}
                    aria-label={t('common.nav.reports')}
                    className={`grid ${isCompact ? 'size-11' : 'size-9'} place-items-center rounded-full text-muted-foreground hover:text-foreground`}
                  >
                    <ChartColumn className={isCompact ? 'size-6' : 'size-5'} />
                  </Link>
                  {online ? (
                    <button
                      type="button"
                      aria-label="sync"
                      title={syncTitle}
                      className={`relative ${syncClassFull} select-none [-webkit-touch-callout:none]`}
                      {...syncPress}
                    >
                      <RefreshCw className={`${isCompact ? 'size-6' : 'size-5'} ${isFetching ? 'animate-spin' : ''}`} />
                      {waitingBadge}
                    </button>
                  ) : (
                    <span {...offlineIcon} className={`relative grid ${isCompact ? 'size-11' : 'size-9'} place-items-center text-muted-foreground`}>
                      <WifiOff className={isCompact ? 'size-6' : 'size-5'} />
                      {waitingBadge}
                    </span>
                  )}
                </div>
              </footer>
            )}
          </aside>
        ) : null}

        {/* The sidebar/workspace divider doubles as the collapse toggle (desktop only). */}
        {showSidebar && !isCompact ? (
          <button
            type="button"
            aria-label="toggle sidebar"
            title={t(collapsed ? 'common.nav.expand_menu' : 'common.nav.collapse_menu')}
            className="w-1.5 shrink-0 cursor-col-resize border-l bg-transparent p-0 hover:bg-accent"
            onClick={toggleCollapsed}
          />
        ) : null}

        {showWorkspace ? (
          <main className="relative min-w-0 flex-1 overflow-y-auto" data-testid="workspace">
            <Outlet />
          </main>
        ) : null}
      </div>

      <AccountDialog />
      <TransactionDialog />
      <GlobalSearchDialog />
      <FeedbackDialog />
      <RulePromptDialog />
      <RecurringDialog />
      <DebtDialog />
      <DebtReviewScreen />
      <SwitchAccountPrompt />
      <LoadingDialog open={showBootLoader} label={t('common.app.modal.loading.data_loading')} />
      {showLogoutEscape ? <LogoutEscapeButton /> : null}
      <Toaster />
    </div>
  )
}

