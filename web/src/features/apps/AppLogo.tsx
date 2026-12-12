import { useState } from 'react'
import type { AppDto } from '@/api/dto/apps'
import { EntityIcon } from '@/components/EntityIcon'
import { cn } from '@/lib/utils'
import { APP_FALLBACK_ICON, isSafeLogo } from './protocol'

export function AppLogo({ app, className, iconClassName }: { app: Pick<AppDto, 'logo' | 'icon'>; className?: string; iconClassName?: string }) {
  const [brokenLogo, setBrokenLogo] = useState<string | null>(null)
  const showLogo = isSafeLogo(app.logo) && brokenLogo !== app.logo
  return (
    <span className={cn('flex shrink-0 items-center justify-center overflow-hidden', className ?? 'size-8')}>
      {showLogo ? (
        <img
          src={app.logo}
          alt=""
          draggable={false}
          className="size-full object-contain"
          onError={() => setBrokenLogo(app.logo)}
        />
      ) : (
        <EntityIcon name={app.icon || APP_FALLBACK_ICON} className={iconClassName} />
      )}
    </span>
  )
}
