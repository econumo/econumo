import { useEffect, useRef, useState } from 'react'
import { Check, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'
import { Input } from '@/components/ui/input'
import { CardField, cardFieldControlClass } from '@/components/CardField'
import { LanguageDialog } from '@/components/LanguageDialog'
import { getLocaleOptions, isAiDecisionsEnabled, isAiEnabled, isDesktop, mcpUrl } from '@/lib/config'
import i18n from '@/app/i18n'
import { CurrencyField } from '@/features/currencies/CurrencyField'
import { AvatarPickerDialog } from '@/components/AvatarPickerDialog'
import { UserCard } from '@/components/UserCard'
import { apiFieldErrors } from '@/lib/apiError'
import { useOnline } from '@/hooks/useOnline'
import { METRICS, trackEvent } from '@/lib/metrics'
import { isNotEmpty, isValidName } from '@/lib/validation'
import { RouterPage } from '@/app/router-pages'
import { useCurrencies } from '@/features/currencies/queries'
import { UserOptions } from '@/api/dto/user'
import { useUserData, useUpdateName, useUpdateCurrency, useUpdateAnalytics, useUpdateAi, useUpdateAiSuggestions, userAiOn, userAiSuggestRules, userAiSuggestFill, userAiSuggestIcons, userAiImportFiles, userCurrencyId, userOption } from '@/features/user/queries'
import { RecoveryDialog } from '@/features/auth/RecoveryDialog'
import { usePasswordLoginAvailable } from '@/features/auth/oauthQueries'
import { SettingsShell } from './SettingsShell'
import { AnalyticsDialog } from './AnalyticsDialog'
import { AiDialog } from './AiDialog'
import { ThemeDialog } from './ThemeDialog'
import { themePreference } from '@/lib/theme'
import { useTheme } from 'next-themes'
import { activeConfig } from '@/features/appLock/config'
import { hasDesktopProfiles } from '@/lib/desktopKey'
import { SignOutDialog } from './SignOutDialog'
import { SetPasswordDialog } from './SetPasswordDialog'
import { RemovePasswordDialog } from './RemovePasswordDialog'
import { NumberFormatDialog } from './NumberFormatDialog'
import { useRefreshAppLanguage } from '@/features/apps/queries'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'


export function ProfilePage() {
  const { t } = useTranslation()
  const online = useOnline()
  const navigate = useNavigate()
  const { data: user } = useUserData()
  const updateName = useUpdateName()
  const { theme } = useTheme()

  const { data: currencies } = useCurrencies()
  const updateCurrency = useUpdateCurrency()
  const currentCurrencyId = userCurrencyId(user)
  const updateAnalytics = useUpdateAnalytics()
  const analyticsOn = userOption(user, UserOptions.ANALYTICS) !== '0'
  const updateAi = useUpdateAi()
  const updateAiSuggestions = useUpdateAiSuggestions()
  const money = useMoneyFormat()
  const defaultCurrency = currencies?.find((c) => c.id === currentCurrencyId) ?? null

  const [name, setName] = useState('')
  const [nameError, setNameError] = useState<string | null>(null)
  const [logoutOpen, setLogoutOpen] = useState(false)
  const [languageOpen, setLanguageOpen] = useState(false)
  const refreshAppLanguage = useRefreshAppLanguage()
  const [numberFormatOpen, setNumberFormatOpen] = useState(false)
  const [themeOpen, setThemeOpen] = useState(false)
  const [analyticsOpen, setAnalyticsOpen] = useState(false)
  const [aiOpen, setAiOpen] = useState(false)
  const [avatarOpen, setAvatarOpen] = useState(false)
  const [savedVisible, setSavedVisible] = useState(false)
  const [recoveryOpen, setRecoveryOpen] = useState(false)
  const desktop = isDesktop()
  const savedTimer = useRef<number | null>(null)
  const hasPassword = user?.hasPassword !== false
  const passwordLogin = usePasswordLoginAvailable()
  const connectedAppsAvailable = mcpUrl() !== '' || desktop
  const profiles = hasDesktopProfiles()
  const [setPasswordOpen, setSetPasswordOpen] = useState(false)
  const [removePasswordOpen, setRemovePasswordOpen] = useState(false)
  const setPasswordRow = useRef<HTMLButtonElement>(null)
  const passwordRemoved = useRef(false)

  // Seeded from the saved name, not the user object: a write of another field (the number format
  // capture, say) must not reset what is being typed.
  const savedName = user?.name
  useEffect(() => {
    if (savedName !== undefined) {
      setName(savedName)
    }
  }, [user?.id, savedName])

  useEffect(() => () => {
    if (savedTimer.current !== null) {
      window.clearTimeout(savedTimer.current)
    }
  }, [])

  const flashSaved = () => {
    setSavedVisible(true)
    if (savedTimer.current !== null) {
      window.clearTimeout(savedTimer.current)
    }
    savedTimer.current = window.setTimeout(() => setSavedVisible(false), 2500)
  }

  const saveName = () => {
    if (!user || name === user.name) {
      return
    }
    if (!isNotEmpty(name)) {
      setNameError(t('user.form.name.validation.required_field'))
      return
    }
    if (!isValidName(name)) {
      setNameError(t('user.form.name.validation.invalid_name'))
      return
    }
    setNameError(null)
    updateName.mutate(name, {
      onSuccess: flashSaved,
      onError: (error) => {
        // surface the envelope's field errors (Vue silently swallows these)
        const fieldErrors = apiFieldErrors(error, 'name')
        if (fieldErrors?.length) {
          setNameError(fieldErrors[0])
          return
        }
        setNameError(t('user.form.name.validation.invalid_name'))
      },
    })
  }

  return (
    <SettingsShell title={t('user.page.settings.profile.header')} backTo={RouterPage.SETTINGS}>
      {user ? (
        <div className="px-1 py-3">
          <UserCard user={user} size="lg" onAvatarClick={() => setAvatarOpen(true)} avatarLabel={t('user.avatar_picker.change')}>
            <button type="button" className="self-start text-sm text-econumo-link underline hover:text-econumo-link" onClick={() => setLogoutOpen(true)}>
              {t('settings.page.logout')}
            </button>
          </UserCard>
        </div>
      ) : null}

      <p className="px-1 pb-1 pt-2 text-xs font-medium uppercase text-muted-foreground">
        {t('user.page.settings.profile.groups.personal_details')}
      </p>
      <form
        className="flex max-w-md flex-col gap-4 py-2"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          saveName()
        }}
      >
        <CardField label={t('user.form.name.label')} htmlFor="profile-name" error={nameError}>
          <div className="relative">
            <Input
              id="profile-name"
              className={`${cardFieldControlClass} pr-9`}
              placeholder={t('user.form.name.placeholder')}
              value={name}
              onChange={(e) => {
                setName(e.target.value)
                setSavedVisible(false)
              }}
              disabled={!online}
              onBlur={saveName}
            />
            {/* unobtrusive save confirmation: fades in on success, fades out on its own */}
            <span
              data-testid="name-saved"
              aria-hidden={!savedVisible}
              className={`pointer-events-none absolute inset-y-0 right-3 flex items-center text-income transition-opacity duration-500 ${
                savedVisible ? 'opacity-100' : 'opacity-0'
              }`}
            >
              <Check className="size-4" />
            </span>
          </div>
        </CardField>
      </form>

      <p className="px-1 pb-1 pt-4 text-xs font-medium uppercase text-muted-foreground">
        {t('user.page.settings.profile.groups.preferences')}
      </p>
      {/* the same currency field as the account and budget forms; a pick saves */}
      <div className="w-full max-w-md">
        <CurrencyField
          label={t('user.page.settings.profile.currency.label')}
          value={currentCurrencyId}
          disabled={!online}
          onChange={(id) => {
            const currency = currencies?.find((c) => c.id === id)
            if (currency && id !== currentCurrencyId) {
              updateCurrency.mutate({ currency: currency.code, currencyId: currency.id })
            }
          }}
        />
      </div>
      <button
        type="button"
        className="mt-2 flex w-full max-w-md items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
        onClick={() => setLanguageOpen(true)}
      >
        {t('settings.language.menu_item')}
        <span className="flex items-center gap-2 text-xs text-muted-foreground">
          {getLocaleOptions().find((o) => o.value === i18n.language)?.label ?? ''}
          <ChevronRight className="size-4" />
        </span>
      </button>
      <button
        type="button"
        className="mt-2 flex w-full max-w-md items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover disabled:opacity-50"
        disabled={!online}
        onClick={() => setNumberFormatOpen(true)}
      >
        {t('user.page.settings.profile.number_format.label')}
        <span className="flex items-center gap-2 text-xs text-muted-foreground">
          {money.exact('1234.56', defaultCurrency, { decimals: defaultCurrency?.fractionDigits ?? 2 })}
          <ChevronRight className="size-4" />
        </span>
      </button>
      <button
        type="button"
        className="mt-2 flex w-full max-w-md items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
        onClick={() => setThemeOpen(true)}
      >
        {t('user.page.settings.profile.theme.label')}
        <span className="flex items-center gap-2 text-xs text-muted-foreground">
          {t(`user.page.settings.profile.theme.${themePreference(theme)}`)}
          <ChevronRight className="size-4" />
        </span>
      </button>
      <button
        type="button"
        className="mt-2 flex w-full max-w-md items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
        onClick={() => {
          trackEvent(METRICS.USER_ANALYTICS_SETTINGS_OPEN)
          setAnalyticsOpen(true)
        }}
      >
        {t('user.page.settings.profile.analytics.menu_item')}
        <ChevronRight className="size-4 text-muted-foreground" />
      </button>
      {isAiEnabled() || isAiDecisionsEnabled() ? (
        <button
          type="button"
          className="mt-2 flex w-full max-w-md items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
          onClick={() => {
            trackEvent(METRICS.USER_AI_SETTINGS_OPEN)
            setAiOpen(true)
          }}
        >
          {t('user.page.settings.profile.ai.menu_item')}
          <ChevronRight className="size-4 text-muted-foreground" />
        </button>
      ) : null}
      <Link
        to={RouterPage.SETTINGS_NOTIFICATIONS}
        className="mt-2 flex w-full max-w-md items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
      >
        {t('notifications.settings.menu_item')}
        <ChevronRight className="size-4 text-muted-foreground" />
      </Link>

      <p className="px-1 pb-1 pt-4 text-xs font-medium uppercase text-muted-foreground">
        {t('user.page.settings.profile.groups.security')}
      </p>
      <div className="flex max-w-md flex-col gap-2">
        {desktop ? null : (
          <Link
            to={RouterPage.SETTINGS_CHANGE_EMAIL}
            className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
          >
            {t('user.page.settings.profile.change_email.menu_item')}
            <ChevronRight className="size-4 text-muted-foreground" />
          </Link>
        )}
        {!passwordLogin ? null : profiles ? (
          user ? (
            hasPassword ? (
              <>
                <Link
                  to={RouterPage.SETTINGS_CHANGE_PASSWORD}
                  className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
                >
                  {t('user.page.settings.profile.change_password.menu_item')}
                  <ChevronRight className="size-4 text-muted-foreground" />
                </Link>
                <button
                  type="button"
                  className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-left text-sm hover:bg-econumo-hover disabled:opacity-50"
                  disabled={!online}
                  onClick={() => setRemovePasswordOpen(true)}
                >
                  {t('profiles.remove_password.action')}
                  <ChevronRight className="size-4 text-muted-foreground" />
                </button>
              </>
            ) : (
              <button
                ref={setPasswordRow}
                type="button"
                className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-left text-sm hover:bg-econumo-hover disabled:opacity-50"
                disabled={!online}
                onClick={() => setSetPasswordOpen(true)}
              >
                {t('profiles.set_password.title')}
                <ChevronRight className="size-4 text-muted-foreground" />
              </button>
            )
          ) : null
        ) : hasPassword ? (
          <Link
            to={RouterPage.SETTINGS_CHANGE_PASSWORD}
            className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
          >
            {t('user.page.settings.profile.change_password.menu_item')}
            <ChevronRight className="size-4 text-muted-foreground" />
          </Link>
        ) : desktop ? null : (
          <button
            type="button"
            className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-left text-sm hover:bg-econumo-hover disabled:opacity-50"
            disabled={!online}
            onClick={() => setRecoveryOpen(true)}
          >
            {t('user.page.settings.profile.linked_accounts.set_password.menu_item')}
            <ChevronRight className="size-4 text-muted-foreground" />
          </button>
        )}
        <Link
          to={RouterPage.SETTINGS_LINKED_ACCOUNTS}
          className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
        >
          {t('user.page.settings.profile.linked_accounts.menu_item')}
          <ChevronRight className="size-4 text-muted-foreground" />
        </Link>
        <Link
          to={RouterPage.SETTINGS_SESSIONS}
          className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
        >
          {t('user.page.settings.profile.sessions.menu_item')}
          <ChevronRight className="size-4 text-muted-foreground" />
        </Link>
        {desktop ? null : (
          <Link
            to={RouterPage.SETTINGS_APP_LOCK}
            className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
          >
            {t('appLock.settings.menu_item')}
            <span className="flex items-center gap-2 text-xs text-muted-foreground">
              {activeConfig() ? t('appLock.settings.on') : t('appLock.settings.off')}
              <ChevronRight className="size-4" />
            </span>
          </Link>
        )}
        <Link
          to={RouterPage.SETTINGS_TOKENS}
          className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
        >
          {t('user.page.settings.profile.tokens.menu_item')}
          <ChevronRight className="size-4 text-muted-foreground" />
        </Link>
        {connectedAppsAvailable ? (
          <Link
            to={RouterPage.SETTINGS_CONNECTED_APPS}
            className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
          >
            {t('authserver.apps.menuItem')}
            <ChevronRight className="size-4 text-muted-foreground" />
          </Link>
        ) : null}
        <Link
          to={RouterPage.SETTINGS_ACTIVITY}
          className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm hover:bg-econumo-hover"
        >
          {t('audit.title')}
          <ChevronRight className="size-4 text-muted-foreground" />
        </Link>
      </div>

      <p className="px-1 pb-1 pt-4 text-xs font-medium uppercase text-muted-foreground">
        {t('user.page.settings.profile.groups.danger')}
      </p>
      <div className="flex max-w-md flex-col gap-2">
        <Link
          to={RouterPage.SETTINGS_DELETE_DATA}
          className="flex items-center justify-between gap-2 rounded-lg border border-destructive/30 bg-destructive/5 px-4 py-3.5 text-sm text-destructive hover:bg-destructive/10"
        >
          {t('user.delete_data.menu_item')}
          <ChevronRight className="size-4" />
        </Link>
      </div>


      <LanguageDialog open={languageOpen} onClose={() => setLanguageOpen(false)} onChanged={refreshAppLanguage} />
      <NumberFormatDialog open={numberFormatOpen} onClose={() => setNumberFormatOpen(false)} currency={defaultCurrency} />
      <ThemeDialog open={themeOpen} onClose={() => setThemeOpen(false)} />

      <AnalyticsDialog
        open={analyticsOpen}
        onClose={() => setAnalyticsOpen(false)}
        enabled={analyticsOn}
        onChange={(checked) => updateAnalytics.mutate(checked)}
      />

      <AiDialog
        open={aiOpen}
        onClose={() => setAiOpen(false)}
        enabled={userAiOn(user)}
        onChange={(checked) => updateAi.mutate(checked)}
        suggestRules={userAiSuggestRules(user)}
        suggestFill={userAiSuggestFill(user)}
        suggestIcons={userAiSuggestIcons(user)}
        importFiles={userAiImportFiles(user)}
        onSuggestionsChange={(next) => updateAiSuggestions.mutate(next)}
      />

      <AvatarPickerDialog open={avatarOpen} onClose={() => setAvatarOpen(false)} />

      {recoveryOpen ? (
        <RecoveryDialog open onClose={() => setRecoveryOpen(false)} onSuccess={() => navigate(RouterPage.LOGOUT, { state: { keepPendingWrites: true } })} email={user?.email} />
      ) : null}

      <SignOutDialog open={logoutOpen} onClose={() => setLogoutOpen(false)} />

      {profiles ? (
        <>
          <SetPasswordDialog open={setPasswordOpen} onClose={() => setSetPasswordOpen(false)} />
          <RemovePasswordDialog
            open={removePasswordOpen}
            onClose={() => setRemovePasswordOpen(false)}
            onRemoved={() => {
              passwordRemoved.current = true
              setRemovePasswordOpen(false)
            }}
            onCloseAutoFocus={(e) => {
              // The row that opened the dialog is gone; its replacement takes focus.
              if (passwordRemoved.current) {
                passwordRemoved.current = false
                e.preventDefault()
                setPasswordRow.current?.focus()
              }
            }}
          />
        </>
      ) : null}
    </SettingsShell>
  )
}
