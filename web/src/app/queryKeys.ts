export const queryKeys = {
  accounts: ['accounts'] as const,
  folders: ['folders'] as const,
  transactions: ['transactions'] as const,
  categories: ['categories'] as const,
  payees: ['payees'] as const,
  tags: ['tags'] as const,
  labels: ['labels'] as const,
  currencies: ['currencies'] as const,
  currencyRates: ['currencyRates'] as const,
  user: ['user'] as const,
  desktopProfiles: ['desktopProfiles'] as const,
  connections: ['connections'] as const,
  billingAccess: ['billingAccess'] as const,
  budget: ['budget'] as const,
  budgetPlan: ['budgetPlan'] as const,
  reportFlow: ['reportFlow'] as const,
  reportNetWorth: ['reportNetWorth'] as const,
  budgets: ['budgets'] as const,
  budgetTransactions: ['budgetTransactions'] as const,
  budgetComments: ['budgetComments'] as const,
  recurring: ['recurring'] as const,
  debts: ['debts'] as const,
  debt: (id: string) => ['debts', id] as const,
  debtForecast: (id: string) => ['debts', id, 'forecast'] as const,
  sessions: ['sessions'] as const,
  personalTokens: ['personalTokens'] as const,
  updateInfo: ['updateInfo'] as const,
  importSources: ['importSources'] as const,
  importRules: ['importRules'] as const,
  importQueue: ['importQueue'] as const,
  importPending: ['importPending'] as const,
  importSuggestions: ['importSuggestions'] as const,
  transactionImports: (transactionId: string) => ['transactionImports', transactionId] as const,
  importRuns: (sourceId: string) => ['importRuns', sourceId] as const,
  importRun: (id: string) => ['importRun', id] as const,
  importSourceHistory: (sourceId: string) => ['importSourceHistory', sourceId] as const,
  importCredentialKey: ['importCredentialKey'] as const,
  // binding: what the access URL was decrypted from, so a list asked with an older credential
  // lands under a key nobody reads
  bridgeServices: ['bridgeServices'] as const,
  bankSearch: (query: string, remote: boolean) => ['bankSearch', query, remote] as const,
  importExternalAccounts: (sourceId: string, binding: string) => ['importExternalAccounts', sourceId, binding] as const,
  importLocalKey: ['importLocalKey'] as const,
  importBridges: (apiBase: string) => ['importBridges', apiBase] as const,
  notificationSettings: ['notificationSettings'] as const,
  notifications: ['notifications'] as const,
  apps: ['apps'] as const,
  appNotifications: ['appNotifications'] as const,
  // queryPersist never stores this root.
  auditEventsAll: ['auditEvents'] as const,
  auditEvents: (appId: string | null) => ['auditEvents', appId] as const,
}

export const TEN_MINUTES = 10 * 60_000
export const ONE_DAY = 24 * 3_600_000

/** every debt's future payments: a plan change in a debt's budget moves them */
export const isDebtForecastKey = (key: readonly unknown[]): boolean => key[0] === queryKeys.debts[0] && key[2] === 'forecast'
