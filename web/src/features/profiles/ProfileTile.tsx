import type { ReactNode, Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight, Lock, Plus } from 'lucide-react'
import { UserAvatar } from '@/components/UserAvatar'
import { cn } from '@/lib/utils'
import type { DesktopProfileDto } from '@/api/dto/desktop'

const cardClass = 'overflow-hidden rounded-xl border bg-background transition-[opacity,background-color,border-color]'

// Faded rows stay usable, so they come back to full strength under the pointer or focus.
const fadedClass = 'opacity-50 focus-within:opacity-100 hover:opacity-100'

const tileClass =
  'flex min-h-16 w-full items-center gap-3 px-3 py-2.5 text-left transition-colors hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset focus-visible:outline-none disabled:pointer-events-none disabled:opacity-60'

interface ProfileTileProps {
  profile: DesktopProfileDto
  opening: boolean
  disabled: boolean
  expanded: boolean
  faded: boolean
  onOpen: () => void
  onCollapse: () => void
  buttonRef: Ref<HTMLButtonElement>
  children?: ReactNode
}

export function ProfileTile({ profile, opening, disabled, expanded, faded, onOpen, onCollapse, buttonRef, children }: ProfileTileProps) {
  const { t } = useTranslation()
  const locked = profile.hasPassword === 1
  const label = locked ? t('profiles.tile.open_locked', { name: profile.name }) : t('profiles.tile.open', { name: profile.name })
  const panelId = `profile-panel-${profile.id}`
  return (
    <div
      data-selected={expanded ? 'true' : undefined}
      data-faded={faded ? 'true' : undefined}
      className={cn(cardClass, expanded && 'border-primary bg-primary/10', faded && fadedClass)}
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
        className={cn(tileClass, expanded && 'hover:bg-primary/15')}
      >
        <UserAvatar avatar={profile.avatar} size="md" />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex max-w-full items-center gap-1.5">
            <span className="min-w-0 truncate">{profile.name}</span>
            {locked ? <Lock data-testid="profile-lock" aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" /> : null}
          </span>
          {opening ? <span className="text-xs text-muted-foreground">{t('profiles.tile.opening')}</span> : null}
        </span>
        <ChevronRight aria-hidden="true" className={cn('size-4 shrink-0 text-muted-foreground transition-transform', expanded && 'rotate-90')} />
      </button>
      {expanded ? (
        <div id={panelId} className="px-3 pt-1 pb-3">
          {children}
        </div>
      ) : null}
    </div>
  )
}

interface AddProfileTileProps {
  disabled: boolean
  faded: boolean
  onAdd: () => void
  buttonRef: Ref<HTMLButtonElement>
}

export function AddProfileTile({ disabled, faded, onAdd, buttonRef }: AddProfileTileProps) {
  const { t } = useTranslation()
  return (
    <div data-faded={faded ? 'true' : undefined} className={cn(cardClass, faded && fadedClass)}>
      <button ref={buttonRef} type="button" aria-label={t('profiles.add')} aria-haspopup="dialog" disabled={disabled} onClick={onAdd} className={tileClass}>
        <span aria-hidden="true" className="flex size-10 shrink-0 items-center justify-center rounded-full border border-dashed text-muted-foreground">
          <Plus className="size-5" />
        </span>
        <span className="text-muted-foreground">{t('profiles.add')}</span>
      </button>
    </div>
  )
}
