import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Navigate, useSearchParams } from 'react-router'
import { isAxiosError } from 'axios'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { AuthFrame } from '@/app/layouts/AuthFrame'
import { RouterPage } from '@/app/router-pages'
import { takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import { hasDesktopProfiles } from '@/lib/desktopKey'
import { getToken } from '@/lib/storage'
import type { DesktopProfileDto } from '@/api/dto/desktop'
import { CreateProfileForm } from './CreateProfileForm'
import { ProfilePasswordForm } from './ProfilePasswordForm'
import { AddProfileTile, ProfileTile } from './ProfileTile'
import { useOpenProfile, useProfileList } from './queries'

const ADD_TILE = 'add'

type View = { kind: 'choose' } | { kind: 'create' } | { kind: 'password'; profile: DesktopProfileDto }

export function ProfileScreen() {
  if (!hasDesktopProfiles()) {
    return <Navigate to={RouterPage.LOGIN} replace />
  }
  return <ProfileScreenContent />
}

function ProfileScreenContent() {
  const { t } = useTranslation()
  const [searchParams] = useSearchParams()
  const sessionExpired = searchParams.get('reason') === 'expired'
  const list = useProfileList()
  const openProfile = useOpenProfile()
  const [view, setView] = useState<View>({ kind: 'choose' })
  const [openingId, setOpeningId] = useState<string | null>(null)
  const [openError, setOpenError] = useState<string | null>(null)
  const [blockedUntil, setBlockedUntil] = useState<Record<string, number>>({})
  const tileRefs = useRef(new Map<string, HTMLButtonElement>())
  const returnFocusTo = useRef<string | null>(null)
  const chooseHeading = useRef<HTMLHeadingElement>(null)

  // StrictMode runs the effect twice, and the second take would find the entry consumed.
  const signedInRedirect = useRef(false)
  useEffect(() => {
    if (getToken() && !signedInRedirect.current) {
      signedInRedirect.current = true
      window.location.assign(takePostLoginRedirect())
    }
  }, [])

  const profiles = list.data ?? []
  const choosing = list.isSuccess && profiles.length > 0 && view.kind === 'choose'

  useEffect(() => {
    if (!choosing) {
      return
    }
    const target = returnFocusTo.current
    returnFocusTo.current = null
    const tile = target === null ? undefined : tileRefs.current.get(target)
    if (tile) {
      tile.focus()
    } else {
      chooseHeading.current?.focus()
    }
  }, [choosing])

  const backToTiles = (from: string) => {
    returnFocusTo.current = from
    setView({ kind: 'choose' })
  }

  const open = async (profile: DesktopProfileDto) => {
    setOpenError(null)
    if (profile.hasPassword === 1) {
      setView({ kind: 'password', profile })
      return
    }
    setOpeningId(profile.id)
    try {
      await openProfile.mutateAsync({ id: profile.id })
      window.location.assign(takePostLoginRedirect())
    } catch (err) {
      setOpeningId(null)
      setOpenError(t('profiles.open_failed', { name: profile.name }))
      // A one-click profile that refuses has gained a password or gone since
      // the list was read; reading it again shows that instead of retrying,
      // which would spend one of its password attempts.
      if (isAxiosError(err) && err.response?.status === 401) {
        void list.refetch()
      }
    }
  }

  const tileRef = (id: string) => (node: HTMLButtonElement | null) => {
    if (node) {
      tileRefs.current.set(id, node)
    } else {
      tileRefs.current.delete(id)
    }
  }

  let content
  if (list.isPending) {
    content = (
      <p role="status" className="text-center text-sm text-muted-foreground">
        {t('profiles.loading')}
      </p>
    )
  } else if (list.isError) {
    content = (
      <div className="flex flex-col gap-4">
        <Alert variant="destructive">
          <AlertDescription>{t('profiles.load_failed')}</AlertDescription>
        </Alert>
        <Button type="button" variant="secondary" className="h-11 w-full" autoFocus onClick={() => void list.refetch()} disabled={list.isFetching}>
          {t('profiles.retry')}
        </Button>
      </div>
    )
  } else if (profiles.length === 0) {
    content = <CreateProfileForm />
  } else if (view.kind === 'create') {
    content = <CreateProfileForm onBack={() => backToTiles(ADD_TILE)} />
  } else if (view.kind === 'password') {
    const { profile } = view
    content = (
      <ProfilePasswordForm
        key={profile.id}
        profile={profile}
        blockedUntil={blockedUntil[profile.id] ?? null}
        onBlocked={(until) => setBlockedUntil((current) => ({ ...current, [profile.id]: until }))}
        onBack={() => backToTiles(profile.id)}
      />
    )
  } else {
    content = (
      <div className="flex flex-col gap-4">
        <h1 ref={chooseHeading} tabIndex={-1} className="text-center text-xl font-normal outline-none">
          {t('profiles.choose_title')}
        </h1>
        {openError ? (
          <Alert variant="destructive">
            <AlertDescription>{openError}</AlertDescription>
          </Alert>
        ) : null}
        <ul className="grid grid-cols-1 gap-3 min-[360px]:grid-cols-2 sm:grid-cols-3">
          {profiles.map((profile) => (
            <li key={profile.id}>
              <ProfileTile
                profile={profile}
                opening={openingId === profile.id}
                disabled={openingId !== null}
                onOpen={() => void open(profile)}
                buttonRef={tileRef(profile.id)}
              />
            </li>
          ))}
          <li>
            <AddProfileTile disabled={openingId !== null} onAdd={() => setView({ kind: 'create' })} buttonRef={tileRef(ADD_TILE)} />
          </li>
        </ul>
        {openingId !== null ? (
          <p role="status" className="sr-only">
            {t('profiles.password.pending')}
          </p>
        ) : null}
      </div>
    )
  }

  return (
    <AuthFrame>
      <div className="flex w-full flex-col gap-4">
        {sessionExpired ? (
          <Alert variant="destructive">
            <AlertDescription>{t('auth.page.sign_in.session_expired')}</AlertDescription>
          </Alert>
        ) : null}
        {content}
      </div>
    </AuthFrame>
  )
}
