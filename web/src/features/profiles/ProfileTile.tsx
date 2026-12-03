import type { ReactNode, Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight, Loader2, Lock, Plus } from 'lucide-react'
import { UserAvatar } from '@/components/UserAvatar'
import { cn } from '@/lib/utils'
import type { DesktopProfileDto } from '@/api/dto/desktop'

const focusRing = 'focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset focus-visible:outline-none'

interface ProfileTileProps {
  profile: DesktopProfileDto
  opening: boolean
  disabled: boolean
  expanded: boolean
  onOpen: () => void
  onCollapse: () => void
  buttonRef: Ref<HTMLButtonElement>
  children?: ReactNode
}

export function ProfileTile({ profile, opening, disabled, expanded, onOpen, onCollapse, buttonRef, children }: ProfileTileProps) {
  const { t } = useTranslation()
  const locked = profile.hasPassword === 1
  const label = locked ? t('profiles.tile.open_locked', { name: profile.name }) : t('profiles.tile.open', { name: profile.name })
  const panelId = `profile-panel-${profile.id}`
  // The row being signed in is disabled against a second click but stays at full contrast.
  const dimmed = disabled && !opening
  return (
    <div
      data-selected={expanded ? 'true' : undefined}
      className={cn(
        'overflow-hidden rounded-xl border transition-colors',
        expanded ? 'border-primary/40 bg-primary/10' : 'border-transparent',
      )}
      onKeyDown={(e) => {
        if (expanded && e.key === 'Escape') {
          e.preventDefault()
          onCollapse()
        }
      }}
    >
      <button
        ref={buttonRef}
        type="button"
        aria-label={label}
        aria-expanded={locked ? expanded : undefined}
        aria-controls={locked && expanded ? panelId : undefined}
        disabled={disabled}
        onClick={onOpen}
        className={cn(
          'flex min-h-16 w-full items-center gap-3 px-3 py-2 text-left transition-colors disabled:pointer-events-none',
          focusRing,
          expanded ? 'bg-transparent hover:bg-transparent' : 'hover:bg-accent',
          dimmed && 'opacity-60',
        )}
      >
        <UserAvatar avatar={profile.avatar} size="card" className="rounded-full" />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex max-w-full items-center gap-1.5">
            <span className="min-w-0 truncate text-base font-normal">{profile.name}</span>
            {locked ? <Lock data-testid="profile-lock" aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" /> : null}
          </span>
          {opening && !locked ? <span className="text-xs text-muted-foreground">{t('profiles.tile.opening')}</span> : null}
        </span>
        {opening && !locked ? (
          <Loader2 data-testid="profile-opening" aria-hidden="true" className="size-4 shrink-0 animate-spin text-muted-foreground" />
        ) : (
          <ChevronRight
            aria-hidden="true"
            className={cn('size-4 shrink-0 text-muted-foreground motion-safe:transition-transform motion-safe:duration-150', expanded && 'rotate-90')}
          />
        )}
      </button>
      {expanded ? (
        <div
          id={panelId}
          className="px-3 pt-1 pb-3 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-top-1 motion-safe:duration-150"
        >
          {children}
        </div>
      ) : null}
    </div>
  )
}

interface AddProfileButtonProps {
  disabled: boolean
  onAdd: () => void
  buttonRef: Ref<HTMLButtonElement>
}

export function AddProfileButton({ disabled, onAdd, buttonRef }: AddProfileButtonProps) {
  const { t } = useTranslation()
  return (
    <button
      ref={buttonRef}
      type="button"
      aria-label={t('profiles.add')}
      aria-haspopup="dialog"
      disabled={disabled}
      onClick={onAdd}
      className={cn(
        'flex min-h-11 w-full items-center gap-3 rounded-lg px-3 text-left text-sm text-muted-foreground transition-colors hover:bg-accent hover:text-foreground disabled:pointer-events-none disabled:opacity-60',
        focusRing,
      )}
    >
      <span aria-hidden="true" className="flex w-12 shrink-0 justify-center">
        <Plus className="size-5" />
      </span>
      {t('profiles.add')}
    </button>
  )
}
