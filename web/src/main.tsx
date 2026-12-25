import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { RouterProvider } from 'react-router'
import { PersistQueryClientProvider } from '@tanstack/react-query-persist-client'
import '@/app/i18n'
import './index.css'
import { BridgeCallbackPage } from '@/features/imports/bridge/BridgeCallbackPage'
import { createRouter } from '@/app/routes'
import { createPersistOptions, refreshRestoredQueries } from '@/lib/queryPersist'
import { queryClient } from '@/app/queryClient'
import { attemptedWritesResolved, holdRestoredReads, startPendingWrites } from '@/features/pendingWrites/sender'
import { setRouter } from '@/app/routerRef'
import { registerServiceWorker } from '@/lib/serviceWorker'
import { listenForInstallPrompt } from '@/features/install/installPrompt'
import { initAppLock } from '@/features/appLock/lockStore'
import { eraseAtStart, installAppsSessionListener } from '@/features/apps/session'
import { installAuditSessionListener } from '@/features/audit/session'
import { resumeDeletionCleanup } from '@/api/client'
import { captureDesktopKey } from '@/lib/desktopKey'
import { removeLegacyStores } from '@/lib/legacyStorage'

if (window.econumoBridgeCallback) {
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <BridgeCallbackPage address={window.econumoBridgeCallback} />
    </StrictMode>,
  )
} else {
  startApp()
}

function startApp() {
  captureDesktopKey()
  removeLegacyStores()
  registerServiceWorker()
  listenForInstallPrompt()

  installAppsSessionListener(queryClient)
  installAuditSessionListener(queryClient)
  // A deletion's local clean-up cut short on an earlier visit is finished first:
  // the persisted cache restored below, the offline sender and a new sign-in
  // must not see the deleted account's data. It never rejects; neither does the
  // saved app data's erase, which holds the start for at most 1.5 s.
  void resumeDeletionCleanup().then(eraseAtStart).then(() => {
    initAppLock()
    const router = createRouter()
    setRouter(router)
    createRoot(document.getElementById('root')!).render(
      <StrictMode>
        <PersistQueryClientProvider
          client={queryClient}
          persistOptions={createPersistOptions()}
          onSuccess={async () => {
            startPendingWrites(queryClient)
            const resolved = attemptedWritesResolved()
            // the provider keeps the observers from mounting until this settles
            await holdRestoredReads(queryClient)
            void resolved.then(() => refreshRestoredQueries(queryClient))
          }}
          onError={() => { startPendingWrites(queryClient) }}
        >
          <RouterProvider router={router} />
        </PersistQueryClientProvider>
      </StrictMode>,
    )
  })
}
