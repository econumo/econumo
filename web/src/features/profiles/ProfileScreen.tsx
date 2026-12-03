import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Navigate, useSearchParams } from 'react-router'
import { isAxiosError } from 'axios'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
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
  const [adding, setAdding] = useState(false)
  const [expandedId, setExpandedId] = useState<string | null>(null)
  const [openingId, setOpeningId] = useState<string | null>(null)
  const [openError, setOpenError] = useState<string | null>(null)
  const [blockedUntil, setBlockedUntil] = useState<Record<string, number>>({})
  const tileRefs = useRef(new Map<string, HTMLButtonElement>())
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
  const choosing = list.isSuccess && profiles.length > 0
  // A reread list may have dropped the user or its password.
  const expanded = profiles.find((profile) => profile.id === expandedId && profile.hasPassword === 1)

  useEffect(() => {
    if (choosing) {
      chooseHeading.current?.focus()
    }
  }, [choosing])

  // A sign-in in flight keeps its row open, where a refusal is shown.
  const collapse = (id: string) => {
    if (openingId !== null) {
      return
    }
    setExpandedId(null)
    tileRefs.current.get(id)?.focus()
  }

  const open = async (profile: DesktopProfileDto) => {
    setOpenError(null)
    if (profile.hasPassword === 1) {
      setExpandedId(expanded?.id === profile.id ? null : profile.id)
      return
    }
    setExpandedId(null)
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
        <ul className="flex flex-col gap-2">
          {profiles.map((profile) => (
            <li key={profile.id}>
              <ProfileTile
                profile={profile}
                opening={openingId === profile.id}
                disabled={openingId !== null}
                expanded={expanded?.id === profile.id}
                faded={expanded !== undefined && expanded.id !== profile.id}
                onOpen={() => void open(profile)}
                onCollapse={() => collapse(profile.id)}
                buttonRef={tileRef(profile.id)}
              >
                <ProfilePasswordForm
                  key={profile.id}
                  profile={profile}
                  blockedUntil={blockedUntil[profile.id] ?? null}
                  onBlocked={(until) => setBlockedUntil((current) => ({ ...current, [profile.id]: until }))}
                  onOpening={(opening) => setOpeningId(opening ? profile.id : null)}
                />
              </ProfileTile>
            </li>
          ))}
          <li>
            <AddProfileTile disabled={openingId !== null} faded={expanded !== undefined} onAdd={() => { setExpandedId(null); setAdding(true) }} buttonRef={tileRef(ADD_TILE)} />
          </li>
        </ul>
        {openingId !== null ? (
          <p role="status" className="sr-only">
            {t('profiles.password.pending')}
          </p>
        ) : null}
        <ResponsiveDialog
          open={adding}
          onOpenChange={(o) => !o && setAdding(false)}
          title={t('profiles.create.add_title')}
          onCloseAutoFocus={(e) => {
            e.preventDefault()
            tileRefs.current.get(ADD_TILE)?.focus()
          }}
        >
          {adding ? <CreateProfileForm onCancel={() => setAdding(false)} /> : null}
        </ResponsiveDialog>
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
