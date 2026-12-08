import { useEffect, useRef, useState } from 'react'
import type { CurrencyDto } from '@/api/dto/currency'
import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { v7 as uuidv7 } from 'uuid'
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
import { apiFieldErrors } from '@/lib/apiError'
import { apiIsPageOrigin, getAccountKinds } from '@/lib/config'
import { cmp } from '@/lib/decimal'
import { cn } from '@/lib/utils'
import { defaultAccountIcon } from '@/lib/icons'
import { moneyFormat } from '@/lib/money'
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
import { useFormErrors } from '@/hooks/useFormErrors'
import { useOnline } from '@/hooks/useOnline'
import { OfflineNotice } from '@/components/OfflineNotice'

const balanceText = (balance: string, currency: CurrencyDto) =>
  moneyFormat(balance, currency, { showCurrency: false, useNativePrecision: false, useThousandSeparator: false })

const MAX_LIMIT_INTEGER_DIGITS = 11

/** the typed limit as sent (separators resolved, digits as typed), null when it is no valid limit */
function limitText(raw: string): string | null {
  const canonical = canonicalAmountText(raw.trim())
  if (canonical === null || !/^\d+(\.\d{1,8})?$/.test(canonical)) {
    return null
  }
  // below 10^11, what NUMERIC(19, 8) holds; counted in digits because a double rounds near it
  const integer = canonical.split('.')[0].replace(/^0+(?=\d)/, '')
  return integer.length > MAX_LIMIT_INTEGER_DIGITS ? null : canonical
}

// null and "0" differ: 0 is a limit
function limitChanged(stored: string | null, sent: string | null): boolean {
  if (stored === null || sent === null) {
    return stored !== sent
  }
  return cmp(stored, sent) !== 0
}

// strips the trigger's own chrome so the card carries it; the height and the phone's
// larger text are forced because the trigger sets them through data-size variants
const cardSelectTriggerClass =
  'w-full h-auto! rounded-none border-0 bg-transparent p-0 text-sm! shadow-none focus-visible:ring-0 dark:bg-transparent'

type FieldErrors = { name?: string; balance?: string; kind?: string; limit?: string }

export function AccountDialog() {
  const { t } = useTranslation()
  const online = useOnline()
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
  const currencyCode = currencies?.find((c) => c.id === currencyId)?.code
  const { errors, setErrors, clear: clearError, reset: resetErrors } = useFormErrors<FieldErrors>()
  const [shareOpen, setShareOpen] = useState(false)
  const [levelEntry, setLevelEntry] = useState<ShareEntry | null>(null)
  // an existing account's icon never changes on its own
  useApplyIconSuggestion(
    { kind: 'account', name, currency: currencyCode, enabled: Boolean(params) && isNew && !iconPicked },
    icon,
    setIcon,
    'dialog',
  )

  useEffect(() => {
    if (!params) {
      return
    }
    if (params.account) {
      setName(params.account.name)
      setBalance(balanceText(storedBalance ?? params.account.balance, params.account.currency))
      setCurrencyId(params.account.currency.id)
      setIcon(params.account.icon || defaultAccountIcon)
      setKind(params.account.kind ?? 'none')
      setLimit(params.account.negativeLimit ?? '')
    } else {
      setName('')
      setBalance('')
      setCurrencyId(userCurrencyId(user))
      setIcon(defaultAccountIcon)
      setKind('none')
      setLimit('')
    }
    balanceTouched.current = false
    setIconPicked(false)
    setShareOpen(false)
    setLevelEntry(null)
    resetErrors()
    // re-seed whenever the dialog opens with new params
  }, [params, user])

  // A waiting change confirmed while this is open moves the stored balance; saving
  // the old one would have the server write a correction undoing that change.
  useEffect(() => {
    if (params?.account && storedBalance !== undefined && !balanceTouched.current) {
      setBalance(balanceText(storedBalance, params.account.currency))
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
  // kinds with a limit field explain their rule under it
  const kindHints: Record<string, string> = {
    none: t('accounts.form.kind.hint_none'),
    savings: t('accounts.form.kind.hint_savings'),
  }
  const kindHint = kindsSupported && !takesLimit ? kindHints[kind] : undefined
  let limitHint = t('accounts.form.limit.overdraft_hint')
  if (kind === 'credit_card') {
    limitHint = limitBlank ? t('accounts.form.limit.credit_hint') : t('accounts.form.limit.credit_hint_set')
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
    if (takesLimit && !limitBlank && limitText(limit) === null) {
      next.limit = t('accounts.form.limit.invalid')
    }
    setErrors(next)
    return Object.keys(next).length === 0
  }

  const submit = async () => {
    if (!online || !validate() || !currencyId) {
      return
    }
    const balanceAmount = isNotEmpty(balance) ? evaluatedAmount(balance) : '0'
    const kindFields: { kind?: string; negativeLimit?: string | null } = {}
    if (kindsSupported) {
      const sentLimit = takesLimit && !limitBlank ? limitText(limit) : null
      if (kind !== storedKind) {
        kindFields.kind = kind
      }
      if (limitChanged(storedLimit, sentLimit)) {
        kindFields.negativeLimit = sentLimit
      }
    }
    try {
      if (isNew) {
        const created = await createAccount.mutateAsync({
          id: uuidv7(),
          name,
          currencyId,
          balance: balanceAmount,
          icon,
          // the server only invents a folder for a user who has none, so a caller with no
          // folder in mind (the budget page) lands the account in the first one
          folderId: params.folderId ?? folders?.[0]?.id ?? null,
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
        setErrors((prev) => ({ ...prev, kind: kindError, limit: limitError }))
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
      onOpenChange={(o) => !o && close()}
      title={isNew ? t('accounts.modal.create_form.header') : t('accounts.modal.update_form.header')}
      footer={
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={close}>
            {t('common.button.cancel.label')}
          </Button>
          <Button type="submit" form="account-dialog-form" disabled={pending || !online}>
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
        <CardField label={t('accounts.form.name.label')} htmlFor="account-name" error={errors.name}>
          <Input
            id="account-name"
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

        <CardField label={t('accounts.form.balance.label')} htmlFor="account-balance" error={errors.balance}>
          <CalculatorInput
            id="account-balance"
            className={cardFieldControlClass}
            placeholder={isNew ? '0' : t('accounts.form.balance.placeholder')}
            value={balance}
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
            <CardField label={t('accounts.form.kind.label')} htmlFor="account-kind" error={errors.kind}>
              <OptionSelect
                id="account-kind"
                aria-label={t('accounts.form.kind.label')}
                title={t('accounts.form.kind.label')}
                className={cardSelectTriggerClass}
                value={kind}
                onValueChange={(next) => {
                  clearError('kind')
                  clearError('limit')
                  setKind(next)
                }}
                options={kindOptions.map((k) => ({ value: k.key, label: k.label }))}
              />
            </CardField>
            {kindHint ? <p className="px-1 text-xs text-muted-foreground">{kindHint}</p> : null}
          </div>
        ) : null}

        {takesLimit ? (
          <div className="flex flex-col gap-1">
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
                  aria-describedby={errors.limit ? 'account-limit-error' : 'account-limit-hint'}
                  aria-invalid={errors.limit ? true : undefined}
                  value={limit}
                  onChange={(e) => {
                    clearError('limit')
                    setLimit(e.target.value)
                  }}
                />
                {currencyCode ? <span className="shrink-0 text-sm text-muted-foreground">{currencyCode}</span> : null}
              </div>
            </CardField>
            {errors.limit ? null : (
              <p id="account-limit-hint" className="px-1 text-xs text-muted-foreground">
                {limitHint}
              </p>
            )}
          </div>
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
