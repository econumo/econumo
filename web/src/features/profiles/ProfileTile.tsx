import type { ReactNode, Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { Lock, Plus } from 'lucide-react'
import { UserAvatar } from '@/components/UserAvatar'
import type { DesktopProfileDto } from '@/api/dto/desktop'

const tileClass =
  'flex min-h-28 w-full flex-col items-center justify-center gap-2 rounded-xl border bg-background p-3 text-center transition-colors hover:bg-accent focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none disabled:pointer-events-none disabled:opacity-60 max-[359px]:min-h-0 max-[359px]:flex-row max-[359px]:justify-start'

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
      <UserAvatar avatar={profile.avatar} size="card" />
      <span className="flex min-w-0 flex-col items-center gap-0.5 max-[359px]:items-start">
        <span className="flex max-w-full items-center gap-1 break-words">
          <span className="min-w-0 break-words">{profile.name}</span>
          {locked ? <Lock data-testid="profile-lock" aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" /> : null}
        </span>
        {opening ? <span className="text-xs text-muted-foreground">{t('profiles.tile.opening')}</span> : null}
      </span>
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
      <span aria-hidden="true" className="flex size-12 items-center justify-center rounded-xl border border-dashed text-muted-foreground">
        <Plus className="size-5" />
      </span>
      <span className="text-muted-foreground">{t('profiles.add')}</span>
    </TileButton>
  )
}
