import type { ReactNode, Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight, Lock, Plus } from 'lucide-react'
import { UserAvatar } from '@/components/UserAvatar'
import type { DesktopProfileDto } from '@/api/dto/desktop'

const tileClass =
  'flex min-h-16 w-full items-center gap-3 rounded-xl border bg-background px-3 py-2.5 text-left transition-colors hover:bg-accent focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none disabled:pointer-events-none disabled:opacity-60'

interface TileButtonProps {
  label: string
  disabled: boolean
  onClick: () => void
  buttonRef: Ref<HTMLButtonElement>
  children: ReactNode
}

function TileButton({ label, disabled, onClick, buttonRef, children }: TileButtonProps) {
  return (
    <button ref={buttonRef} type="button" aria-label={label} disabled={disabled} onClick={onClick} className={tileClass}>
      {children}
    </button>
  )
}

interface ProfileTileProps {
  profile: DesktopProfileDto
  opening: boolean
  disabled: boolean
  onOpen: () => void
  buttonRef: Ref<HTMLButtonElement>
}

export function ProfileTile({ profile, opening, disabled, onOpen, buttonRef }: ProfileTileProps) {
  const { t } = useTranslation()
  const locked = profile.hasPassword === 1
  const label = locked ? t('profiles.tile.open_locked', { name: profile.name }) : t('profiles.tile.open', { name: profile.name })
  return (
    <TileButton label={label} disabled={disabled} onClick={onOpen} buttonRef={buttonRef}>
      <UserAvatar avatar={profile.avatar} size="md" />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex max-w-full items-center gap-1.5">
          <span className="min-w-0 truncate">{profile.name}</span>
          {locked ? <Lock data-testid="profile-lock" aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" /> : null}
        </span>
        {opening ? <span className="text-xs text-muted-foreground">{t('profiles.tile.opening')}</span> : null}
      </span>
      <ChevronRight aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
    </TileButton>
  )
}

interface AddProfileTileProps {
  disabled: boolean
  onAdd: () => void
  buttonRef: Ref<HTMLButtonElement>
}

export function AddProfileTile({ disabled, onAdd, buttonRef }: AddProfileTileProps) {
  const { t } = useTranslation()
  return (
    <TileButton label={t('profiles.add')} disabled={disabled} onClick={onAdd} buttonRef={buttonRef}>
      <span aria-hidden="true" className="flex size-10 shrink-0 items-center justify-center rounded-full border border-dashed text-muted-foreground">
        <Plus className="size-5" />
      </span>
      <span className="text-muted-foreground">{t('profiles.add')}</span>
    </TileButton>
  )
}
