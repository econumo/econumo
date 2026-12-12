import { backendHost } from './config'

// On the web BILLING_URL describes the instance serving the page. When the SPA
// is pointed at a custom backend on another origin, that instance's billing
// has nothing to do with the selected backend's users (same rule as mcpUrl()).
export function servesSelectedBackend(): boolean {
  try {
    return new URL(backendHost()).origin === window.location.origin
  } catch {
    return false
  }
}
