import { useEffect, useRef, useState } from 'react'
import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { CalculatorInput } from '@/components/CalculatorInput'
import { OptionSelect } from '@/components/OptionSelect'
import { CardField, cardFieldControlClass } from '@/components/CardField'
import { CurrencyField } from '@/features/currencies/CurrencyField'
import { useCurrencies } from '@/features/currencies/queries'
import { useApplyIconSuggestion } from '@/features/iconSuggestion/useIconSuggestion'
import { IconPicker } from '@/components/IconPicker'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { formatDateTime } from '@/lib/datetime'
import { canonicalAmountText } from '@/lib/amountText'
import { apiFieldErrors, toastWriteError } from '@/lib/apiError'
import { apiIsPageOrigin, getAccountKinds } from '@/lib/config'
import { cmp } from '@/lib/decimal'
import { cn } from '@/lib/utils'
import { defaultAccountIcon } from '@/lib/icons'
import { editable } from '@/lib/money'
import { currencyLabels } from '@/lib/numberFormat/parseAmountInput'
import { pasteAmount } from '@/lib/numberFormat/pasteAmount'
import type { NumberRecipe } from '@/lib/numberFormat/recipe'
import { useNumberRecipe } from '@/features/numberFormat/useNumberFormat'
import { evaluateFormula, sanitizeInput } from '@/lib/calculator'
import { isNotEmpty, isValidAccountName, isValidDecimalNumber, isValidFormula, isValidNumber } from '@/lib/validation'
import { useUiStore } from '@/app/uiStore'
import { useUserData, userCurrencyId } from '@/features/user/queries'
import { AccessLevelDialog } from '@/features/connections/AccessLevelDialog'
import { ShareAccessDialog } from '@/features/connections/ShareAccessDialog'
import type { ShareEntry } from '@/features/connections/shared'
import { buildShareEntries, hasAccountAdminAccess } from '@/features/connections/shared'
import { useConnections } from '@/features/connections/queries'
import { UserAvatar } from '@/components/UserAvatar'
import { evaluatedAmount } from '../transactions/useTransactionForm'
import { useAccounts, useCreateAccount, useFolders, useGrantAccountAccess, useRevokeAccountAccess, useStoredBalance, useUpdateAccount } from './queries'
import { useAppList, useAppListReady } from '@/features/apps/queries'
import { folderForNewAccount } from '@/features/sidebar/sidebarTree'
import { useFormErrors } from '@/hooks/useFormErrors'
import { useOnline } from '@/hooks/useOnline'
import { OfflineNotice } from '@/components/OfflineNotice'

const MAX_LIMIT_INTEGER_DIGITS = 11

type LimitParse = { text: string; problem?: never } | { text?: never; problem: 'decimals' | 'too_large' | 'invalid' }

/** the typed limit as sent (separators resolved, digits as typed), or why it is no valid limit */
function parseLimit(raw: string, recipe: NumberRecipe): LimitParse {
  const canonical = canonicalAmountText(raw.trim(), recipe)
  if (canonical === null || !/^\d+(\.\d+)?$/.test(canonical)) {
    return { problem: 'invalid' }
  }
  const [integerPart, fraction = ''] = canonical.split('.')
  if (fraction.length > 8) {
    return { problem: 'decimals' }
  }
  // below 10^11, what NUMERIC(19, 8) holds; counted in digits because a double rounds near it
  const integer = integerPart.replace(/^0+(?=\d)/, '')
  return integer.length > MAX_LIMIT_INTEGER_DIGITS ? { problem: 'too_large' } : { text: canonical }
}

function limitText(raw: string, recipe: NumberRecipe): string | null {
  return parseLimit(raw, recipe).text ?? null
}

const FIELD_IDS: Record<keyof FieldErrors, string> = {
  name: 'account-name',
  balance: 'account-balance',
  kind: 'account-kind',
  limit: 'account-limit',
}

// null and "0" differ: 0 is a limit
function limitChanged(stored: string | null, sent: string | null): boolean {
  if (stored === null || sent === null) {
    return stored !== sent
  }
  return cmp(stored, sent) !== 0
}

// strips the trigger's own chrome so the card carries it; the height and the phone's
// larger text are forced because the trigger sets them through data-size variants.
// The 16px line matches the Currency card's value row, so both cards are as tall.
const cardSelectTriggerClass =
  'w-full h-auto! rounded-none border-0 bg-transparent p-0 text-sm! leading-4! shadow-none focus-visible:ring-0 dark:bg-transparent'

type FieldErrors = { name?: string; balance?: string; kind?: string; limit?: string }

export function AccountDialog() {
  const { t } = useTranslation()
  const online = useOnline()
  const recipe = useNumberRecipe()
  const params = useUiStore((s) => s.accountModal)
  const close = useUiStore((s) => s.closeAccountModal)
  const { data: user } = useUserData()
  const createAccount = useCreateAccount()
  const updateAccount = useUpdateAccount()
  const { data: accounts } = useAccounts()
  const { data: folders } = useFolders()
  const { data: connections = [] } = useConnections({ enabled: !!params?.account })
  const grantAccountAccess = useGrantAccountAccess()
  const revokeAccountAccess = useRevokeAccountAccess()

  const account = params?.account
  // the list's balance includes waiting changes; a correction is judged against what the server stores
  const storedBalance = useStoredBalance(account?.id)
  const isNew = !account
  // the dialog is always mounted: the list is asked for only while a new account's form is open
  const appList = useAppList(Boolean(params) && isNew)
  const apps = appList.data
  // a caller with no folder in mind (the budget page) gets the default, which skips an apps-only folder
  const folderKnown = useAppListReady(appList, Boolean(params) && isNew && !params?.folderId)
  const [name, setName] = useState('')
  const [balance, setBalance] = useState('')
  const balanceTouched = useRef(false)
  const [currencyId, setCurrencyId] = useState<string | null>(null)
  const [icon, setIcon] = useState(defaultAccountIcon)
  // a picked icon is the user's: no suggestion replaces it
  const [iconPicked, setIconPicked] = useState(false)
  const [kind, setKind] = useState('none')
  const [limit, setLimit] = useState('')
  const { data: currencies } = useCurrencies()
  const selectedCurrency = currencies?.find((c) => c.id === currencyId)
  const currencyCode = selectedCurrency?.code
  const { errors, setErrors, clear: clearError, reset: resetErrors } = useFormErrors<FieldErrors>()
  const [shareOpen, setShareOpen] = useState(false)
  const [kindOpen, setKindOpen] = useState(false)
  // a press that dismissed the open picker must not reopen it on its click
  const kindWasOpen = useRef(false)
  // set by a rejected submit: focus goes to the first invalid field once its error is rendered
  const focusInvalid = useRef(false)
  const [levelEntry, setLevelEntry] = useState<ShareEntry | null>(null)
  // an existing account's icon never changes on its own
  useApplyIconSuggestion(
    { kind: 'account', name, currency: currencyCode, enabled: Boolean(params) && isNew && !iconPicked },
    icon,
    setIcon,
    'dialog',
  )

  // The seed below leaves the user's default currency to the effect after it, which only fills an
  // empty one: a later user write (the number format capture, say) must not re-seed the form.
  const defaultCurrencyId = userCurrencyId(user)

  useEffect(() => {
    if (!params) {
      return
    }
    if (params.account) {
      setName(params.account.name)
      setBalance(editable(storedBalance ?? params.account.balance))
      setCurrencyId(params.account.currency.id)
      setIcon(params.account.icon || defaultAccountIcon)
      setKind(params.account.kind ?? 'none')
      setLimit(params.account.negativeLimit ?? '')
    } else {
      setName(params.name ?? '')
      setBalance('')
      setCurrencyId(params.currencyId ?? null)
      setIcon(defaultAccountIcon)
      setKind('none')
      setLimit('')
    }
    balanceTouched.current = false
    setIconPicked(false)
    setShareOpen(false)
    setKindOpen(false)
    setLevelEntry(null)
    resetErrors()
    // re-seed whenever the dialog opens with new params
  }, [params])

  useEffect(() => {
    if (params && !params.account && defaultCurrencyId) {
      setCurrencyId((current) => current ?? defaultCurrencyId)
    }
  }, [params, defaultCurrencyId])

  useEffect(() => {
    if (!focusInvalid.current) {
      return
    }
    focusInvalid.current = false
    const first = (Object.keys(FIELD_IDS) as (keyof FieldErrors)[]).find((key) => errors[key])
    if (first) {
      document.getElementById(FIELD_IDS[first])?.focus()
    }
  }, [errors])

  // A waiting change confirmed while this is open moves the stored balance; saving
  // the old one would have the server write a correction undoing that change.
  useEffect(() => {
    if (params?.account && storedBalance !== undefined && !balanceTouched.current) {
      setBalance(editable(storedBalance))
    }
  }, [params, storedBalance])

  if (!params) {
    return null
  }

  // an older backend drops the fields it does not know, so the dialog offers them only to one that sends them
  const kindsSupported = account
    ? account.kind !== undefined
    : (accounts ?? []).some((a) => a.kind !== undefined) || ((accounts ?? []).length === 0 && apiIsPageOrigin())
  const storedKind = account?.kind ?? 'none'
  const storedLimit = account?.negativeLimit ?? null
  const kindOptions = getAccountKinds().map((k) => ({ ...k, label: t(`accounts.kind.${k.key}`) }))
  // a kind the server no longer offers keeps its rule, so it stays selectable as it is
  if (!kindOptions.some((k) => k.key === storedKind)) {
    kindOptions.push({ key: storedKind, limit: storedLimit !== null, label: storedKind })
  }
  const takesLimit = kindsSupported && (kindOptions.find((k) => k.key === kind)?.limit ?? false)
  const limitBlank = limit.trim() === ''
  // kinds without a limit field explain their rule under Type
  const kindHint = kindsSupported && !takesLimit && (kind === 'none' || kind === 'savings') ? t('accounts.form.kind.hint_savings') : undefined
  // a limit as the account came with it is the server's own value, so it is neither checked nor
  // sent: SQLite may read 99999999999.99999999 back as 100000000000, which the check would refuse.
  // Between two kinds that both take a limit the server carries the stored one over.
  const storedTakesLimit = kindOptions.find((k) => k.key === storedKind)?.limit ?? false
  const limitUntouched =
    !isNew && limit === (storedLimit ?? '') && (kind === storedKind || (storedTakesLimit && takesLimit))
  const limitErrors = {
    invalid: t('accounts.form.limit.invalid'),
    decimals: t('accounts.form.limit.invalid_decimals'),
    too_large: t('accounts.form.limit.invalid_too_large'),
  }

  const validate = (): boolean => {
    const next: FieldErrors = {}
    if (!isNotEmpty(name)) {
      next.name = t('common.validation.required_field')
    } else if (!isValidAccountName(name)) {
      next.name = t('accounts.form.name.validation.invalid_name')
    }
    if (!isNotEmpty(balance)) {
      // a new account's empty balance is the placeholder's 0
      if (!isNew) {
        next.balance = t('common.validation.required_field')
      }
    } else if (!isValidFormula(balance)) {
      next.balance = t('common.validation.invalid_formula')
    } else {
      const evaluated = evaluateFormula(sanitizeInput(balance) + '=')
      if (!isValidNumber(evaluated)) {
        next.balance = t('common.validation.invalid_number')
      } else if (!isValidDecimalNumber(evaluated)) {
        next.balance = t('common.validation.invalid_decimal_number')
      }
    }
    if (takesLimit && !limitBlank && !limitUntouched) {
      const { problem } = parseLimit(limit, recipe)
      if (problem) {
        next.limit = limitErrors[problem]
      }
    }
    setErrors(next)
    const valid = Object.keys(next).length === 0
    focusInvalid.current = !valid
    return valid
  }

  const submit = async () => {
    if (!online || !folderKnown || !validate() || !currencyId) {
      return
    }
    const balanceAmount = isNotEmpty(balance) ? evaluatedAmount(balance) : '0'
    const kindFields: { kind?: string; negativeLimit?: string | null } = {}
    if (kindsSupported) {
      const sentLimit = takesLimit && !limitBlank ? limitText(limit, recipe) : null
      if (kind !== storedKind) {
        kindFields.kind = kind
      }
      if (!limitUntouched && limitChanged(storedLimit, sentLimit)) {
        kindFields.negativeLimit = sentLimit
      }
    }
    try {
      if (isNew) {
        const created = await createAccount.mutateAsync({
          name,
          currencyId,
          balance: balanceAmount,
          icon,
          folderId: params.folderId ?? folderForNewAccount(folders, accounts, apps),
          ...kindFields,
        })
        params.onCreated?.(created.item)
      } else {
        await updateAccount.mutateAsync({
          id: account.id,
          name,
          balance: balanceAmount,
          icon,
          currencyId,
          updatedAt: formatDateTime(new Date()),
          ...kindFields,
        })
      }
      close()
    } catch (err) {
      const kindError = apiFieldErrors(err, 'kind')?.[0]
      const limitError = apiFieldErrors(err, 'negativeLimit')?.[0]
      if (kindError || limitError) {
        focusInvalid.current = true
        setErrors((prev) => ({ ...prev, kind: kindError, limit: limitError }))
      } else {
        // a refusal with no field on this form (a currency the account's owner
        // cannot use, a lost access) must not leave the dialog silently open
        toastWriteError(err)
      }
    }
  }

  const pending = createAccount.isPending || updateAccount.isPending

  // grant/revoke updates the accounts cache optimistically; read the live copy, not the open-time snapshot
  const liveAccount = account ? accounts?.find((a) => a.id === account.id) ?? account : undefined
  const canShare = !isNew && !!user && !!liveAccount && hasAccountAdminAccess(liveAccount, user.id)

  return (
    <ResponsiveDialog
      open
      caps
      fullScreen
      noFieldFocus={!isNew}
      scrollBody
      onOpenChange={(o) => !o && close()}
      title={isNew ? t('accounts.modal.create_form.header') : t('accounts.modal.update_form.header')}
      footer={
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={close}>
            {t('common.button.cancel.label')}
          </Button>
          <Button type="submit" form="account-dialog-form" disabled={pending || !online || !folderKnown}>
            {isNew ? t('common.button.add.label') : t('common.button.update.label')}
          </Button>
        </div>
      }
    >
      <form
        id="account-dialog-form"
        // min-h-full: on the full-screen mobile page the last (icon) block grows
        // into the leftover height; desktop's auto-height dialog ignores it
        className="flex min-h-full flex-col gap-4"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <OfflineNotice />
        <CardField label={t('accounts.form.name.label')} htmlFor="account-name" error={errors.name} errorId="account-name-error">
          <Input
            id="account-name"
            aria-invalid={errors.name ? true : undefined}
            aria-describedby={errors.name ? 'account-name-error' : undefined}
            className={cardFieldControlClass}
            maxLength={64}
            placeholder={t('accounts.form.name.placeholder')}
            value={name}
            onChange={(e) => {
              clearError('name')
              setName(e.target.value)
            }}
          />
        </CardField>

        <CardField label={t('accounts.form.balance.label')} htmlFor="account-balance" error={errors.balance} errorId="account-balance-error">
          <CalculatorInput
            id="account-balance"
            aria-invalid={errors.balance ? true : undefined}
            aria-describedby={errors.balance ? 'account-balance-error' : undefined}
            className={cardFieldControlClass}
            placeholder={isNew ? '0' : t('accounts.form.balance.placeholder')}
            value={balance}
            labels={currencyLabels(selectedCurrency)}
            onChange={(v) => {
              clearError('balance')
              balanceTouched.current = true
              setBalance(v)
            }}
          />
        </CardField>

        <CurrencyField
          label={t('accounts.form.currency.label')}
          value={currencyId}
          onChange={setCurrencyId}
        />

        {kindsSupported ? (
          <div className="flex flex-col gap-1">
            {/* the whole card opens the picker, like the Currency card; the trigger stays the one tab stop */}
            <div
              className="cursor-pointer"
              onPointerDownCapture={() => {
                kindWasOpen.current = kindOpen
              }}
              onClick={(e) => {
                // a click on a picker row bubbles here through the React portal: only the card's own DOM counts
                const target = e.target as HTMLElement
                if (kindWasOpen.current || !e.currentTarget.contains(target) || target.closest('button')) {
                  return
                }
                setKindOpen(true)
              }}
            >
              <CardField label={t('accounts.form.kind.label')} htmlFor="account-kind" error={errors.kind} errorId="account-kind-error">
                <OptionSelect
                  id="account-kind"
                  aria-label={t('accounts.form.kind.label')}
                  aria-invalid={errors.kind ? true : undefined}
                  aria-describedby={[errors.kind ? 'account-kind-error' : '', kindHint ? 'account-kind-hint' : ''].filter(Boolean).join(' ') || undefined}
                  title={t('accounts.form.kind.label')}
                  className={cardSelectTriggerClass}
                  open={kindOpen}
                  onOpenChange={setKindOpen}
                  value={kind}
                  onValueChange={(next) => {
                    clearError('kind')
                    clearError('limit')
                    setKind(next)
                  }}
                  options={kindOptions.map((k) => ({ value: k.key, label: k.label }))}
                />
              </CardField>
            </div>
            {kindHint ? (
              <p id="account-kind-hint" className="px-1 text-xs text-muted-foreground">
                {kindHint}
              </p>
            ) : null}
          </div>
        ) : null}

        {takesLimit ? (
          <CardField
            label={kind === 'credit_card' ? t('accounts.form.limit.credit_limit') : t('accounts.form.limit.overdraft')}
            htmlFor="account-limit"
            error={errors.limit}
            errorId="account-limit-error"
          >
            <div className="flex items-center gap-2">
              <Input
                id="account-limit"
                className={cn(cardFieldControlClass, 'min-w-0 flex-1')}
                inputMode="decimal"
                autoComplete="off"
                placeholder={t('accounts.form.limit.placeholder')}
                aria-describedby={[errors.limit ? 'account-limit-error' : '', currencyCode ? 'account-limit-currency' : ''].filter(Boolean).join(' ') || undefined}
                aria-invalid={errors.limit ? true : undefined}
                value={limit}
                onChange={(e) => {
                  clearError('limit')
                  setLimit(e.target.value)
                }}
                onPaste={(e) =>
                  pasteAmount(e, recipe, { labels: currencyLabels(selectedCurrency) }, (next) => {
                    clearError('limit')
                    setLimit(next)
                  })
                }
              />
              {currencyCode ? (
                <span id="account-limit-currency" className="shrink-0 text-sm text-muted-foreground">
                  {currencyCode}
                </span>
              ) : null}
            </div>
          </CardField>
        ) : null}

        {canShare && liveAccount ? (
          <button
            type="button"
            className="flex w-full items-center justify-between gap-3 rounded-lg bg-econumo-card px-4 py-2.5 text-left hover:bg-econumo-hover disabled:opacity-50"
            title={t('settings.accounts.list_actions.access')}
            disabled={!online}
            onClick={() => setShareOpen(true)}
          >
            <span className="flex min-w-0 flex-col gap-0.5">
              <span className="text-[11px] text-muted-foreground">{t('settings.accounts.list_actions.access')}</span>
              {liveAccount.sharedAccess.length > 0 ? (
                <span className="flex items-center -space-x-2 pt-0.5">
                  <UserAvatar avatar={liveAccount.owner.avatar} size="sm" className="size-7" />
                  {liveAccount.sharedAccess.map((entry) => (
                    <UserAvatar key={entry.user.id} avatar={entry.user.avatar} size="sm" className="size-7" />
                  ))}
                </span>
              ) : null}
            </span>
            <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
          </button>
        ) : null}

        <div className="flex min-h-0 flex-1 flex-col gap-2">
          <Label>{t('accounts.modal.form.icon.label')}</Label>
          <IconPicker
            fill
            value={icon}
            onChange={(picked) => {
              setIcon(picked)
              setIconPicked(true)
            }}
            aria-label={t('accounts.modal.form.icon.label')} />
        </div>
      </form>


      {canShare && liveAccount && user ? (
        <>
          <ShareAccessDialog
            open={shareOpen && levelEntry === null}
            title={liveAccount.name}
            kind="accounts"
            entries={buildShareEntries(connections, liveAccount.sharedAccess, user.id, liveAccount.owner.id)}
            onPick={(entry) => {
              if (entry.role !== 'owner') {
                setLevelEntry(entry)
              }
            }}
            onClose={() => setShareOpen(false)}
          />
          <AccessLevelDialog
            open={levelEntry !== null}
            kind="accounts"
            user={levelEntry?.user ?? null}
            role={levelEntry?.role ?? null}
            onSelect={(role) => {
              if (levelEntry) {
                grantAccountAccess.mutate({ accountId: liveAccount.id, userId: levelEntry.user.id, role })
              }
              setLevelEntry(null)
            }}
            onRevoke={() => {
              if (levelEntry) {
                revokeAccountAccess.mutate({ accountId: liveAccount.id, userId: levelEntry.user.id })
              }
              setLevelEntry(null)
            }}
            onClose={() => setLevelEntry(null)}
          />
        </>
      ) : null}
    </ResponsiveDialog>
  )
}
