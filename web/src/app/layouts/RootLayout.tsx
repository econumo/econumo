import { ThemeProvider } from '@/app/ThemeProvider'
import { TrackPageViews } from '@/app/TrackPageViews'
import { DesktopSignInListener } from '@/features/auth/DesktopSignInDialog'

export function RootLayout() {
  return (
    <ThemeProvider>
      <TrackPageViews />
      <DesktopSignInListener />
    </ThemeProvider>
  )
}
