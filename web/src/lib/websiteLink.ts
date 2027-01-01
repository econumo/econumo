import i18n from '@/app/i18n'
import { isDesktop, websiteDocsPath, websiteHomePath, websiteReleasePath } from './config'
import { deploymentKind } from './metrics'

// Links to the project website carry UTM tags so the site can tell where a visit came from.
// The source is a category only: a self-hosted server's address never leaves the page.
export function websiteLink(url: string, campaign: string): string {
  let parsed: URL
  try {
    parsed = new URL(url)
  } catch {
    return url
  }
  if (parsed.hostname !== 'econumo.com') {
    return url
  }
  if (parsed.pathname === '/') {
    parsed.pathname = websiteHomePath(i18n.language)
  } else {
    parsed.pathname = websiteDocsPath(websiteReleasePath(parsed.pathname, i18n.language), i18n.language)
  }
  const source = isDesktop() ? 'econumo-desktop' : deploymentKind() === 'cloud' ? 'econumo-cloud' : 'econumo-selfhosted'
  parsed.searchParams.set('utm_source', source)
  parsed.searchParams.set('utm_medium', 'app')
  parsed.searchParams.set('utm_campaign', campaign)
  return parsed.toString()
}
