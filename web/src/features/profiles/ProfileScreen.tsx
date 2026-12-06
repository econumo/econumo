import { useEffect, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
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
import { AddProfileDialog, CreateProfileForm } from './CreateProfileForm'
import { ProfilePasswordForm } from './ProfilePasswordForm'
import { AddProfileButton, ProfileTile } from './ProfileTile'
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
  const reason = searchParams.get('reason')
  const sessionExpired = reason === 'expired'
  // deletion-scheduled is where the interceptor's clean-up after a lost response lands
  const dataDeleted = reason === 'data-deleted' || reason === 'deletion-scheduled'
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

  // The cache is cleared on sign-in; the list stays as the user last saw it
  // until the page leaves.
  const lastList = useRef<DesktopProfileDto[] | undefined>(undefined)
  if (list.data) {
    lastList.current = list.data
  }
  const profiles = list.data ?? lastList.current ?? []
  const listReady = list.isSuccess || lastList.current !== undefined
  const choosing = listReady && profiles.length > 0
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

  // Up and Down step between the row buttons (Add user last), only while one of
  // them has focus: in the password field the keys keep their usual meaning.
  const moveBetweenRows = (e: KeyboardEvent) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') {
      return
    }
    const order = [...profiles.map((profile) => profile.id), ADD_TILE]
      .map((id) => tileRefs.current.get(id))
      .filter((node): node is HTMLButtonElement => node !== undefined)
    const at = order.indexOf(e.target as HTMLButtonElement)
    if (at < 0) {
      return
    }
    e.preventDefault()
    const step = e.key === 'ArrowDown' ? 1 : -1
    for (let i = at + step; i >= 0 && i < order.length; i += step) {
      if (!order[i].disabled) {
        order[i].focus()
        return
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
  if (list.isPending && !listReady) {
    content = (
      <p role="status" className="grid min-h-28 place-items-center text-sm text-muted-foreground">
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
        <div className="flex flex-col gap-2" onKeyDown={moveBetweenRows}>
          <ul className="flex flex-col gap-1">
            {profiles.map((profile) => (
              <li key={profile.id}>
                <ProfileTile
                  profile={profile}
                  opening={openingId === profile.id}
                  disabled={openingId !== null}
                  expanded={expanded?.id === profile.id}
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
          </ul>
          <div className="border-t border-border pt-2">
            <AddProfileButton disabled={openingId !== null} onAdd={() => { setExpandedId(null); setAdding(true) }} buttonRef={tileRef(ADD_TILE)} />
          </div>
        </div>
        {openingId !== null ? (
          <p role="status" className="sr-only">
            {t('profiles.password.pending')}
          </p>
        ) : null}
        <AddProfileDialog
          open={adding}
          onClose={() => setAdding(false)}
          onCloseAutoFocus={(e) => {
            e.preventDefault()
            tileRefs.current.get(ADD_TILE)?.focus()
          }}
        />
      </div>
    )
  }

  return (
    <AuthFrame variant="picker">
      <div className="flex w-full flex-col gap-4">
        {sessionExpired ? (
          <Alert variant="destructive">
            <AlertDescription>{t('auth.page.sign_in.session_expired')}</AlertDescription>
          </Alert>
        ) : null}
        {dataDeleted ? (
          <Alert>
            <AlertDescription>{t('profiles.notice.data_deleted')}</AlertDescription>
          </Alert>
        ) : null}
        {content}
      </div>
    </AuthFrame>
  )
}
