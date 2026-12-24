import { createBrowserRouter, type RouteObject } from 'react-router'
import { RootLayout } from './layouts/RootLayout'
import { RequireAuth } from './RequireAuth'
import { LoginLayout } from './layouts/LoginLayout'
import { ApplicationLayout } from './layouts/ApplicationLayout'
import { NotFoundPage } from '@/pages/NotFoundPage'
import { LoginPage } from '@/features/auth/LoginPage'
import { RegistrationPage } from '@/features/auth/RegistrationPage'
import { LogoutPage } from '@/features/auth/LogoutPage'
import { OAuthCallbackPage } from '@/features/auth/OAuthCallbackPage'
import { ProfileScreen } from '@/features/profiles/ProfileScreen'
import { HomePage } from '@/features/home/HomePage'
import { AccountPage } from '@/features/accounts/AccountPage'
import { SettingsPage } from '@/features/settings/SettingsPage'
import { ProfilePage } from '@/features/settings/ProfilePage'
import { ChangePasswordPage } from '@/features/settings/ChangePasswordPage'
import { ChangeEmailPage } from '@/features/settings/ChangeEmailPage'
import { DeleteDataPage } from '@/features/settings/DeleteDataPage'
import { SessionsPage } from '@/features/settings/SessionsPage'
import { PersonalTokensPage } from '@/features/settings/PersonalTokensPage'
import { AppLockPage } from '@/features/appLock/AppLockPage'
import { NotificationsPage } from '@/features/notifications/NotificationsPage'
import { LinkedAccountsPage } from '@/features/settings/LinkedAccountsPage'
import { AccountsSettingsPage } from '@/features/accounts/AccountsSettingsPage'
import { CategoriesPage } from '@/features/classifications/CategoriesPage'
import { PayeesPage } from '@/features/classifications/PayeesPage'
import { TagsPage } from '@/features/classifications/TagsPage'
import { CurrenciesPage } from '@/features/currencies/CurrenciesPage'
import { BudgetsPage } from '@/features/budgets/BudgetsPage'
import { ConnectionsPage } from '@/features/connections/ConnectionsPage'
import { ServerOnly } from '@/app/ServerOnly'
import { AppsOnly } from '@/app/AppsOnly'
import { RecurringSettingsPage } from '@/features/recurring/RecurringSettingsPage'
import { ImportsDataPage } from '@/features/imports/ImportsDataPage'
import { AppleWalletHistoryPage } from '@/features/imports/AppleWalletHistoryPage'
import { AppleWalletPage } from '@/features/imports/AppleWalletPage'
import { SimpleFINRoute } from '@/features/imports/PullProviderRoute'
import { AddConnectorPage } from '@/features/imports/bridge/AddConnectorPage'
import { InstitutionRoute } from '@/features/imports/bridge/InstitutionPage'
import { InstitutionsPage } from '@/features/imports/bridge/InstitutionsPage'
import { BridgeRoute } from '@/features/imports/PullProviderRoute'
import { InboxPage } from '@/features/inbox/InboxPage'
import { ImportRulesPage } from '@/features/imports/ImportRulesPage'
import { OnboardingPage } from '@/features/onboarding/OnboardingPage'
import { BudgetPage } from '@/features/budgets/BudgetPage'
import { ReportsPage } from '@/features/reports/ReportsPage'
import { ConnectedAppsPage } from '@/features/authserver/ConnectedAppsPage'
import { ConsentPage } from '@/features/authserver/ConsentPage'
import { AppPage } from '@/features/apps/AppPage'
import { AppsSettingsPage } from '@/features/apps/AppsSettingsPage'
import { AuditPage } from '@/features/audit/AuditPage'
import { isSimpleFINImportEnabled } from '@/lib/config'

export function createRouter() {
  return createBrowserRouter(appRoutes())
}

export function appRoutes(): RouteObject[] {
  return [
    {
      element: <RootLayout />,
      children: [
        {
          element: <LoginLayout />,
          children: [
            { path: '/login', element: <LoginPage /> },
            { path: '/register', element: <RegistrationPage /> },
          ],
        },
        { path: '/profiles', element: <ProfileScreen /> },
        { path: '/logout', element: <LogoutPage /> },
        { path: '/oauth/callback', element: <OAuthCallbackPage /> },
        {
          element: <RequireAuth />,
          children: [
            { path: '/oauth/authorize', element: <ConsentPage /> },
            {
              element: <ApplicationLayout />,
              children: [
                { path: '/', element: <HomePage /> },
                { path: '/account/:id', element: <AccountPage /> },
                { path: '/budget', element: <BudgetPage key="budget" mode="budget" /> },
                { path: '/plan', element: <BudgetPage key="plan" mode="plan" /> },
                { path: '/reports', element: <ReportsPage /> },
                { element: <AppsOnly />, children: [{ path: '/apps/:appId', element: <AppPage /> }] },
                { path: '/onboarding', element: <OnboardingPage /> },
                { path: '/settings', element: <SettingsPage /> },
                { path: '/settings/profile', element: <ProfilePage /> },
                { path: '/settings/profile/change-password', element: <ChangePasswordPage /> },
                { path: '/settings/profile/change-email', element: <ChangeEmailPage /> },
                { path: '/settings/profile/sessions', element: <SessionsPage /> },
                { path: '/settings/profile/tokens', element: <PersonalTokensPage /> },
                { path: '/settings/profile/app-lock', element: <AppLockPage /> },
                { path: '/settings/profile/notifications', element: <NotificationsPage /> },
                { path: '/settings/profile/connected-apps', element: <ConnectedAppsPage /> },
                { path: '/settings/profile/activity', element: <AuditPage /> },
                { path: '/settings/profile/linked-accounts', element: <LinkedAccountsPage /> },
                { path: '/settings/profile/delete-data', element: <DeleteDataPage /> },
                {
                  element: <AppsOnly />,
                  children: [
                    { path: '/settings/apps', element: <AppsSettingsPage /> },
                    { path: '/settings/apps/:appId', element: <AppsSettingsPage /> },
                  ],
                },
                { path: '/settings/accounts', element: <AccountsSettingsPage /> },
                { path: '/settings/categories', element: <CategoriesPage /> },
                { path: '/settings/payees', element: <PayeesPage /> },
                { path: '/settings/tags', element: <TagsPage /> },
                { path: '/settings/currencies', element: <CurrenciesPage /> },
                { element: <ServerOnly />, children: [{ path: '/settings/connections', element: <ConnectionsPage /> }] },
                { path: '/settings/budgets', element: <BudgetsPage /> },
                { path: '/settings/recurring', element: <RecurringSettingsPage /> },
                { path: '/settings/data', element: <ImportsDataPage /> },
                { path: '/inbox', element: <InboxPage /> },
                { path: '/settings/apple-wallet', element: <AppleWalletPage /> },
                { path: '/settings/apple-wallet/history', element: <AppleWalletHistoryPage /> },
                { path: '/settings/import-rules', element: <ImportRulesPage /> },
                ...(isSimpleFINImportEnabled()
                  ? [
                      { path: '/settings/simplefin', element: <SimpleFINRoute screen="page" /> },
                      { path: '/settings/simplefin/history', element: <SimpleFINRoute screen="history" /> },
                      { path: '/settings/simplefin/history/:id', element: <SimpleFINRoute screen="run" /> },
                    ]
                  : []),
                { path: '/settings/institutions', element: <InstitutionsPage /> },
                { path: '/settings/institutions/add', element: <AddConnectorPage /> },
                { path: '/settings/institutions/:bridge/:service', element: <InstitutionRoute screen="page" /> },
                { path: '/settings/institutions/:bridge/:service/history', element: <InstitutionRoute screen="history" /> },
                { path: '/settings/institutions/:bridge/:service/history/:id', element: <InstitutionRoute screen="run" /> },
                { path: '/settings/bridges/:bridge', element: <BridgeRoute screen="page" /> },
                { path: '/settings/bridges/:bridge/history', element: <BridgeRoute screen="history" /> },
                { path: '/settings/bridges/:bridge/history/:id', element: <BridgeRoute screen="run" /> },
              ],
            },
          ],
        },
        { path: '*', element: <NotFoundPage /> },
      ],
    },
  ]
}
