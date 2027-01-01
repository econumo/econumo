import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ComponentType } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { useNumberRecipe } from '@/features/numberFormat/useNumberFormat'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { createFolder, getAccountList, getFolderList } from '@/api/account'
import { importTransactionList } from '@/api/transaction'
import { queryKeys } from '@/app/queryKeys'
import { useAccounts, useFolders } from '@/features/accounts/queries'
import { useCurrencies } from '@/features/currencies/queries'
import { mintIdempotencyKey } from '@/api/client'
import type { FolderDto } from '@/api/dto/folder'
import type { CurrentUserDto } from '@/api/dto/user'
import { scheduleAiRefresh } from '@/features/onboarding/finishImport'
import { finalizeImport, useImportFinalize } from '@/features/onboarding/importFinalize'
import { onboardingProgress } from '@/features/onboarding/onboardingProgress'
import { useUserData, userAiImportFilesActive, userCurrencyId } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { useIsPhone } from '@/hooks/useIsPhone'
import { apiErrorMessage } from '@/lib/apiError'
import { getSessionUserId } from '@/lib/storage'
import { isAiEnabled } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { pluralPick } from '@/lib/plural'
import { profileColumns, type ColumnProfile } from './columns'
import { withAccountCurrencies } from './fileCurrency'
import { applyAiGuess, initialAnswers, isEconumoExport, redetectFormats } from './guess'
import { readCsvFile, type ParsedFile } from './parse'
import { readXlsxFile } from './xlsx'
import { prepareStatementUpload, readsAsTable, routeFile, STATEMENT_ACCEPT, TABLE_ACCEPT, statementAnswers, statementKind, statementToParsed, type StatementInfo } from './statement'
import { StatementConsent } from './StatementConsent'
import { useStatementRead } from './useStatementRead'
import { useStatementsOffered } from './useStatementsOffered'
import { buildUpload, countsAsFailed, prepareRows, pruneFixes, withoutEdits, type RowFix, type StepId, type WizardAnswers } from './prepare'
import { countBucket, filledCounts } from './classify'
import { useClassify } from './useClassify'
import { useRowOwner } from './ownerLists'
import { reownEdits } from './rowEdit'
import { newAccountIconSuggester } from '@/features/iconSuggestion/newAccount'
import { ensureAccounts, mergeRetry, runChunks, type ImportResult } from './upload'
import { stepSummary } from './stepSummary'
import { useColumnGuess } from './useColumnGuess'
import { WizardShell, type ShellStep } from './WizardShell'
import {
  claimPicked,
  distinctNames,
  goesToImportAccount,
  hasGuess,
  makesAccount,
  missingAnswer,
  nameKey,
  releaseTakenExtras,
  visibleSteps,
  writableAccounts,
  type LoadedWizardState,
  type StepBodyProps,
} from './wizard'
import { AccountStep } from './steps/AccountStep'
import { AmountStep } from './steps/AmountStep'
import { DateStep } from './steps/DateStep'
import { CategoryStep, PayeeStep } from './steps/DetailStep'
import { DescriptionStep } from './steps/DescriptionStep'
import { ExtrasStep } from './steps/ExtrasStep'
import { FileStep, type FileError } from './steps/FileStep'
import { PreviewStep } from './steps/PreviewStep'
import { notAppsDuringRecovery } from '@/features/apps/connectivity'
import { useAppList, useAppListReady } from '@/features/apps/queries'
import { blankFolderAccepted, defaultAccountFolderId } from '@/features/sidebar/sidebarTree'

/** sends the chunks that failed again and answers the whole import's result so far */
export type RetryFailedChunks = () => Promise<ImportResult>

interface ImportWizardProps {
  open: boolean
  onClose: () => void
  // `retry` is given while some chunks failed to send
  onComplete: (result: ImportResult, retry?: RetryFailedChunks) => void
  // a file dropped before the dialog opened, read as if picked in it
  initialFile?: File
}

interface LoadedFile {
  file: ParsedFile
  fileName: string
  profiles: ColumnProfile[]
  statement?: StatementInfo
}

const STEP_BODIES: Record<Exclude<StepId, 'file'>, ComponentType<StepBodyProps>> = {
  account: AccountStep,
  date: DateStep,
  amount: AmountStep,
  category: CategoryStep,
  description: DescriptionStep,
  payee: PayeeStep,
  extras: ExtrasStep,
  preview: PreviewStep,
}

type Upload = ReturnType<typeof buildUpload>

const OPTIONAL_STEPS: ReadonlySet<StepId> = new Set(['category', 'description', 'payee', 'extras'])

const reportRun = (result: ImportResult) => {
  if (result.imported > 0) trackEvent(METRICS.TRANSACTION_IMPORT, { imported: result.imported, failed: result.failed })
  else trackEvent(METRICS.TRANSACTION_IMPORT_FAIL, { failed: result.failed })
}

const amountColumnsChanged = (a: WizardAnswers['amount'], b: WizardAnswers['amount']) =>
  a.mode !== b.mode || a.column !== b.column || a.inColumn !== b.inColumn || a.outColumn !== b.outColumn

export function ImportWizard({ open, onClose, onComplete, initialFile }: ImportWizardProps) {
  const { t, i18n } = useTranslation()
  const recipe = useNumberRecipe()
  const queryClient = useQueryClient()
  const online = useOnline()
  const userQuery = useUserData()
  const accountsQuery = useAccounts()
  const foldersQuery = useFolders()
  const appList = useAppList(open)
  const apps = appList.data
  const appsKnown = useAppListReady(appList, open)
  const currenciesQuery = useCurrencies()
  const user = userQuery.data
  const currencyList = useMemo(() => currenciesQuery.data ?? [], [currenciesQuery.data])

  const [loaded, setLoaded] = useState<LoadedFile | null>(null)
  const [fileError, setFileError] = useState<FileError | null>(null)
  const [answers, setAnswersState] = useState<WizardAnswers | null>(null)
  const [touched, setTouched] = useState<ReadonlySet<StepId>>(() => new Set())
  // steps whose list of choices was opened with Change; not "touched": opening it answers nothing
  const [choosing, setChoosing] = useState<ReadonlySet<StepId>>(() => new Set())
  // steps the user has seen and left: only these show a check; a guess alone stays a numbered step
  const [visited, setVisited] = useState<ReadonlySet<StepId>>(() => new Set())
  const [fixes, setFixes] = useState<ReadonlyMap<number, RowFix>>(() => new Map())
  const [step, setStep] = useState<StepId>('file')
  // a phone shows the step list first; picking a step opens it over the list
  const [phoneList, setPhoneList] = useState(false)
  const isPhone = useIsPhone()
  const [importing, setImporting] = useState(false)
  const [progress, setProgress] = useState<{ done: number; total: number } | null>(null)
  const [importError, setImportError] = useState<string | null>(null)
  // a read that finishes after a newer pick, a reset or a close must not land
  const readToken = useRef(0)
  // accounts made for this file, so pressing Import again never makes them twice
  const created = useRef(new Map<string, string>())
  // the visible folder made for them when every folder of the user's is hidden, made once too
  const madeFolder = useRef<string | null>(null)
  // The run's keys and the accounts it made belong to the user who started it: under a session
  // signed in meanwhile (another tab) nothing is sent, or a lost answer's retry would write that
  // user's rows into the new user's data. A session whose user is not known yet is let through.
  const runUser = useRef<string | null | undefined>(undefined)
  const sameSession = () => {
    const now = getSessionUserId()
    if (runUser.current === undefined) runUser.current = now
    return runUser.current === null || now === null || now === runUser.current
  }
  const sendChunk: typeof importTransactionList = (...args) =>
    sameSession() ? importTransactionList(...args) : Promise.reject(new Error(t('common.earlier_save.other_user')))
  // what the last import sent and got back: "Try the rest again" re-sends its failed chunks
  const lastRun = useRef<{ upload: Upload; result: ImportResult; uploadId: string } | null>(null)
  const finalizer = useImportFinalize()
  const [retryingSetup, setRetryingSetup] = useState(false)
  const statementsOffered = useStatementsOffered()
  const statement = useStatementRead(statementsOffered, (dto, picked) => {
    const info: StatementInfo = { kind: picked.kind, currency: dto.currency, complete: dto.complete === 1, rows: dto.rows.length }
    const parsed = statementToParsed(dto, {
      date: t('transactions.import_wizard.statement.column_date'),
      description: t('transactions.import_wizard.statement.column_description'),
      amount: t('transactions.import_wizard.statement.column_amount'),
    })
    setLoaded({ file: parsed, fileName: picked.name, profiles: profileColumns(parsed), statement: info })
    trackEvent(METRICS.TRANSACTION_IMPORT_STATEMENT_READ, { kind: info.kind, complete: info.complete })
  })

  const reset = () => {
    readToken.current++
    statement.clear()
    setLoaded(null)
    setFileError(null)
    setAnswersState(null)
    setTouched(new Set())
    setChoosing(new Set())
    setVisited(new Set())
    setFixes(new Map())
    setStep('file')
    setPhoneList(false)
    setImportError(null)
    setProgress(null)
    created.current = new Map()
    madeFolder.current = null
    runUser.current = undefined
  }

  const handleFile = async (picked: File) => {
    reset()
    // picking the file again is how the user tries again after the accounts failed to load
    if (accountsQuery.isError) void accountsQuery.refetch()
    const token = readToken.current
    const route = routeFile(picked)
    // a workbook is read here, AI or not, online or not, and goes on exactly like a CSV
    if (route === 'xlsx') {
      const parsed = await readXlsxFile(picked)
      if (token !== readToken.current) return
      if ('error' in parsed) {
        setFileError(parsed.error)
        return
      }
      setLoaded({ file: parsed, fileName: picked.name, profiles: profileColumns(parsed) })
      trackEvent(METRICS.TRANSACTION_IMPORT_XLSX_READ)
      return
    }
    const kind = route === 'statement' ? statementKind(picked) : null
    const offerStatement = async (readKind: StatementInfo['kind']) => {
      const prepared = await prepareStatementUpload(picked)
      if (token !== readToken.current) return
      if ('error' in prepared) {
        setFileError(prepared.error)
        return
      }
      statement.offer({ file: prepared, name: picked.name, kind: readKind })
    }
    // a PDF or an image never goes through the CSV reader: nothing of it may reach the column guess
    if (kind === 'pdf' || kind === 'image') {
      if (!statementsOffered) setFileError('unreadable')
      else await offerStatement(kind)
      return
    }
    const parsed = await readCsvFile(picked)
    if (token !== readToken.current) return
    // a text file that is not a real table is a statement for the AI, and must not reach the column guess
    // a blank file is empty; a one-record file is not a table either and goes to the AI
    const blank = 'error' in parsed && parsed.error === 'empty' && (await picked.text()).trim() === ''
    if (token !== readToken.current) return
    if (kind === 'text' && statementsOffered && ('error' in parsed ? !blank : !readsAsTable(parsed))) {
      await offerStatement(kind)
      return
    }
    if ('error' in parsed) {
      setFileError(parsed.error)
      return
    }
    setLoaded({ file: parsed, fileName: picked.name, profiles: profileColumns(parsed) })
  }

  useEffect(() => {
    if (open) {
      // a currency added on another device must not read as unknown and make an account in the default
      void queryClient.invalidateQueries({ queryKey: queryKeys.currencies })
      trackEvent(METRICS.TRANSACTION_IMPORT_OPEN, { withFile: initialFile !== undefined })
      reset()
      if (initialFile) void handleFile(initialFile)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, initialFile])

  // the starting answers need to know whether the user has accounts and which currencies
  // exist, so they wait for those reads instead of starting from empty lists
  // a failed account read must not start from no accounts: "a new account" would be offered as
  // the answer and the user's own account made twice
  const ready = !userQuery.isPending && accountsQuery.data !== undefined && !currenciesQuery.isPending
  const accountsFailed = accountsQuery.data === undefined && accountsQuery.isError
  const isExport = loaded !== null && isEconumoExport(loaded.file)
  // once per file: a reconnect after the steps opened asks nothing again
  const asksAi = open && loaded !== null && !loaded.statement && answers === null && !isExport && ready && online && isAiEnabled() && userAiImportFilesActive(user)
  const aiRoles = useColumnGuess(asksAi ? loaded.profiles : null)
  // The AI's roles are the only assignment a bank statement gets, so the File step waits for them
  // (capped) and every step opens with its final answers: none flips under the user.
  useEffect(() => {
    if (!loaded || answers !== null || !ready) return
    if (asksAi && aiRoles === null) return
    const writable = writableAccounts(accountsQuery.data ?? [], user?.id)
    const start = initialAnswers(loaded.file, {
      writableAccountIds: writable.map((a) => a.id),
      userCurrencyId: userCurrencyId(user) ?? '',
      locale: navigator.language,
      currencies: currenciesQuery.data ?? [],
    })
    const base = loaded.statement ? statementAnswers(start, loaded.statement, currenciesQuery.data ?? []) : start
    const guessed = aiRoles ? applyAiGuess(base, aiRoles, loaded.file, navigator.language, new Set()) : base
    if (JSON.stringify(guessed) !== JSON.stringify(base)) trackEvent(METRICS.TRANSACTION_IMPORT_AI_GUESS)
    setAnswersState(releaseTakenExtras(guessed))
    const exported = isEconumoExport(loaded.file)
    setStep(exported ? 'preview' : 'account')
    setPhoneList(!exported)
  }, [loaded, answers, ready, asksAi, aiRoles, accountsQuery.data, currenciesQuery.data, user])

  const setAnswers = useCallback(
    (changed: StepId, patch: Partial<WizardAnswers>) => {
      if (!loaded) return
      setAnswersState((prev) => {
        if (prev === null) return prev
        const next = claimPicked(prev, { ...prev, ...patch })
        // a new column gets its formats detected again, unless the same patch chose them
        const redetected = redetectFormats(next, loaded.file, navigator.language, {
          date: next.date.column !== prev.date.column && next.date.order === prev.date.order,
          amount: amountColumnsChanged(prev.amount, next.amount) && next.amount.sep === prev.amount.sep,
        })
        const released = releaseTakenExtras(redetected)
        // a pick anywhere can take the currency column; every account's currency follows
        const { account } = released
        return account?.kind === 'column' ? { ...released, account: withAccountCurrencies(loaded.file, account, currencyList) } : released
      })
      setTouched((prev) => (prev.has(changed) ? prev : new Set(prev).add(changed)))
    },
    [loaded, currencyList],
  )

  // currencies read again (the dialog opened) resolve each account's code anew
  useEffect(() => {
    if (!loaded) return
    setAnswersState((prev) => {
      if (prev?.account?.kind !== 'column') return prev
      const account = withAccountCurrencies(loaded.file, prev.account, currencyList)
      return JSON.stringify(account.currencies) === JSON.stringify(prev.account.currencies) ? prev : { ...prev, account }
    })
  }, [loaded, currencyList])

  // a typed value or a skip is dropped once a changed answer makes the row read on its own
  useEffect(() => {
    if (loaded && answers) setFixes((prev) => pruneFixes(loaded.file, answers, prev))
  }, [loaded, answers])

  // an edit's existing names belong to the owner they were picked from: an Account answer that
  // gives the row another owner leaves only its new names
  const ownerOfRow = useRowOwner(answers)
  // what the file says under the answers: the steps before Check show it, without the user's row edits
  const fileRows = useMemo(() => (loaded && answers ? prepareRows(loaded.file, answers, withoutEdits(fixes)) : []), [loaded, answers, fixes])
  // asked when Check is open, so nothing of the file goes to the server before the user has seen the
  // options; off Check an answer that still matches stays, so every count agrees with Check
  // a closed wizard asks nothing and stops what it sent (the dialog stays mounted while closed)
  const classify = useClassify(open ? (loaded?.file ?? null) : null, answers, fixes, step !== 'preview')
  const ownersKnown = user !== undefined && accountsQuery.data !== undefined
  useEffect(() => {
    if (!ownersKnown) return
    const byRow = new Map(fileRows.map((row) => [row.fileRow, row]))
    setFixes((prev) =>
      reownEdits(prev, (fileRow) => {
        const row = byRow.get(fileRow)
        return row ? ownerOfRow(row).ownerId : undefined
      }),
    )
  }, [fileRows, ownerOfRow, ownersKnown])
  // what Check shows and the upload sends, from the same classification
  const rows = useMemo(() => (loaded && answers ? prepareRows(loaded.file, answers, fixes, classify.overlay) : []), [loaded, answers, fixes, classify.overlay])
  // once per run, on its first full answer: a fixed row asked later is not a new classification
  const tracked = useRef<string | undefined>(undefined)
  useEffect(() => {
    const data = classify.data
    if (!data || classify.status !== 'done' || tracked.current === classify.runId) return
    tracked.current = classify.runId
    const counts = filledCounts(rows)
    const asked = classify.overlay !== undefined && (classify.overlay.ai.categories || classify.overlay.ai.payees)
    trackEvent(METRICS.TRANSACTION_IMPORT_CLASSIFY, {
      rules: counts.rules > 0 || rows.some((row) => row.reason === 'rule_skipped'),
      ai: asked && data.aiSkipped === '',
      rulesCount: countBucket(counts.rules),
      aiCount: countBucket(counts.ai),
    })
  }, [classify.data, classify.status, classify.runId, classify.overlay, rows])
  const steps = visibleSteps(answers, loaded?.profiles ?? [], step)
  const position = steps.indexOf(step)
  const listed = steps.filter((s): s is Exclude<StepId, 'file'> => s !== 'file')

  const state: LoadedWizardState | null =
    loaded && answers
      ? {
          ...loaded,
          answers,
          touched,
          fixes,
          rows: step === 'preview' ? rows : fileRows,
          isExport,
          classify: classify.offered.rules ? classify : undefined,
        }
      : null

  const leaveStep = () => {
    if (visited.has(step)) return
    setVisited((prev) => new Set(prev).add(step))
  }
  const openStep = (next: StepId) => {
    // on a phone's step list the current step was not on screen, so leaving it is not seeing it;
    // a wide screen never shows that list, whatever phoneList says
    if (next !== step && !(isPhone && phoneList)) leaveStep()
    setStep(next)
    setPhoneList(false)
  }

  const goNext = () => {
    if (step === 'file' && isExport) openStep('preview')
    else if (position < steps.length - 1) openStep(steps[position + 1])
  }

  const dismiss = () => {
    if (importing) return
    readToken.current++
    statement.clear()
    trackEvent(METRICS.TRANSACTION_IMPORT_CLOSE, { step })
    onClose()
  }

  // a required step holds Continue until it has an answer, a new account until it is named (a
  // typed name is saved when the field is left, so pressing Continue right after typing counts it)
  const continueHeld = state !== null && (step === 'account' || step === 'date' || step === 'amount') && missingAnswer(step, state.answers)

  const importCount = rows.filter((row) => row.status === 'ok').length
  const writableNames = useMemo(() => new Set(writableAccounts(accountsQuery.data ?? [], user?.id).map((a) => nameKey(a.name))), [accountsQuery.data, user?.id])
  const newAccount = answers !== null && makesAccount(answers, rows, writableNames)
  // a new account needs the user's folder, if possible one that does not hold only apps: the server refuses a blank one once the user has any
  const canImport =
    state !== null &&
    online &&
    !importing &&
    // the rows must be the ones the current classification gives
    classify.status !== 'loading' &&
    !(newAccount && (foldersQuery.isPending || !appsKnown)) &&
    importCount > 0 &&
    !(['account', 'date', 'amount'] as const).some((s) => missingAnswer(s, state.answers))

  // The server asks the AI for icons for what the import created; show them once they land.
  // While the importing user's onboarding is in progress, every upload that landed rows or created
  // accounts is finalised (its accounts join the budget); a failure there never fails the import
  // itself and is retried from the onboarding step or the file step.
  const finalizeForOnboarding = async (uploadId: string, created: string[], landed: boolean) => {
    const importer = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
    const sameUser = importer !== undefined && (!runUser.current || runUser.current === importer.id)
    if ((landed || created.length > 0) && sameUser && onboardingProgress(importer) !== null) {
      await finalizeImport(queryClient, importer.id, uploadId, created, landed).catch(() => undefined)
    }
  }

  const settle = async (result: ImportResult, uploadId: string) => {
    scheduleAiRefresh(queryClient)
    // a replayed chunk landed in an earlier attempt, so its rows count as landed
    const landed = result.imported > 0 || (result.unconfirmed ?? 0) > 0
    await finalizeForOnboarding(uploadId, result.createdAccountIds ?? [], landed)
    await queryClient.invalidateQueries({ predicate: notAppsDuringRecovery(queryClient) })
  }

  const retryFailed: RetryFailedChunks = async () => {
    const last = lastRun.current
    if (!last || last.result.failedChunks.length === 0) return last?.result ?? { imported: 0, failed: 0, errors: [], failedChunks: [] }
    const chunks = last.result.failedChunks
    const again = await runChunks(last.upload, sendChunk, { chunks })
    reportRun(again)
    const result = mergeRetry(last.result, again, last.upload, chunks)
    lastRun.current = { ...last, result }
    await settle({ ...again, createdAccountIds: result.createdAccountIds }, last.uploadId).catch(() => undefined)
    return result
  }

  const retrySetup = () => {
    setRetryingSetup(true)
    void finalizer
      .retry()
      .catch(() => undefined)
      .finally(() => setRetryingSetup(false))
  }

  const startImport = async () => {
    if (!state || !canImport) return
    if (!sameSession()) {
      setImportError(t('common.earlier_save.other_user'))
      return
    }
    setImporting(true)
    setImportError(null)
    setProgress(null)
    const { answers: current, file } = state
    let accountList = accountsQuery.data ?? []
    if (current.account?.kind === 'column') {
      // a per-row name is matched against the accounts as they are now: one made or renamed
      // elsewhere since the list was read must not be made again. Not under the shared key: a
      // write cancels that request (beginAccountsWrite), and the wait ends with the cached list
      try {
        accountList = await queryClient.fetchQuery({ queryKey: queryKeys.csvImportAccounts, queryFn: getAccountList, staleTime: 0, gcTime: 0 })
      } catch {
        setImportError(t('transactions.import_wizard.preview.accounts_unavailable'))
        setImporting(false)
        return
      }
    }
    const existing = new Set(writableAccounts(accountList, user?.id).map((a) => nameKey(a.name)))
    const importedNames = new Set(rows.flatMap((row) => (goesToImportAccount(row) && row.account ? [nameKey(row.account)] : [])))
    // only accounts the imported rows name: a name found only on left-out rows makes none
    const names =
      current.account?.kind === 'column'
        ? new Map(distinctNames(file, current.account.column).filter((name) => importedNames.has(nameKey(name))).map((name) => [nameKey(name), name]))
        : undefined
    let accountId: string | undefined
    let createdAccountIds: string[] = []
    try {
      const folderOf = (folders: FolderDto[] | undefined) => defaultAccountFolderId(folders, accountsQuery.data, apps)
      let folderId = folderOf(foldersQuery.data)
      // every folder is hidden: an account put in one would be hidden too, and the server would refuse a blank one
      if (folderId === null && !blankFolderAccepted(foldersQuery.data) && makesAccount(current, rows, existing)) {
        // read again first: a folder made by an attempt whose answer was lost is visible by now
        madeFolder.current ??= folderOf(await getFolderList()) ?? (sameSession() ? (await createFolder(t('accounts.folders.default_folder'))).id : null)
        if (madeFolder.current === null) throw new Error(t('common.earlier_save.other_user'))
        folderId = madeFolder.current
      }
      const iconFor = newAccountIconSuggester(queryClient, (id) => currencyList.find((c) => c.id === id)?.code ?? null)
      // every row moved to an existing account: the new account would stay empty
      if (current.account?.kind !== 'new' || rows.some(goesToImportAccount)) {
        const made = await ensureAccounts(current, created.current, existing, names, folderId, iconFor, () => sameSession() || t('common.earlier_save.other_user'), folderOf)
        accountId = made.accountId
        createdAccountIds = made.createdAccountIds
      }
    } catch (error) {
      trackEvent(METRICS.TRANSACTION_IMPORT_FAIL, { failed: importCount })
      setImportError(apiErrorMessage(error))
      // accounts (and the folder the server made for the first) may have landed before the
      // failure; a new file or a reopened dialog forgets `created`, so they must be in the lists,
      // and during onboarding in the budget. An upload id of its own: a finalisation already under
      // way keeps the ids it started with, so a later Import of this file is finalised on its own.
      await finalizeForOnboarding(mintIdempotencyKey(), [...new Set(created.current.values())], false)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.accounts }),
        queryClient.invalidateQueries({ queryKey: queryKeys.folders }),
      ]).catch(() => undefined)
      setImporting(false)
      return
    }
    // from here rows may land, so nothing may leave the dialog open for a second Import
    try {
      const upload = buildUpload(rows, current)
      if (accountId) upload.fields.accountId = accountId
      const skipped = rows.filter(countsAsFailed)
      const uploadId = mintIdempotencyKey()
      const result: ImportResult = {
        ...(await runChunks(upload, sendChunk, { skipped, onProgress: (done, total) => setProgress({ done, total }) })),
        createdAccountIds,
      }
      reportRun(result)
      lastRun.current = { upload, result, uploadId }
      // the result first: a finalisation can resolve the last open step and leave the page
      onClose()
      onComplete(result, result.failedChunks.length > 0 ? retryFailed : undefined)
      await settle(result, uploadId).catch(() => undefined)
    } finally {
      setImporting(false)
    }
  }

  const changeStep = () => {
    if (choosing.has(step)) return
    setChoosing((prev) => new Set(prev).add(step))
    trackEvent(METRICS.TRANSACTION_IMPORT_CHANGE_ANSWER, { step })
  }
  const keepChoices = () => {
    if (choosing.has(step)) return
    setChoosing((prev) => new Set(prev).add(step))
  }
  const closeChoices = () => {
    if (!choosing.has(step)) return
    setChoosing((prev) => {
      const next = new Set(prev)
      next.delete(step)
      return next
    })
  }

  const Body = step === 'file' ? null : STEP_BODIES[step]
  const okCount = importCount
  const leftOut = rows.length - okCount
  const currencies = currenciesQuery.data ?? []
  const allAccounts = accountsQuery.data ?? []
  const shellSteps: ShellStep[] = state
    ? listed.map((id) => {
        // an optional step not yet answered, seen or filled by the AI asks; leaving it is "none"
        const pending = OPTIONAL_STEPS.has(id) && !touched.has(id) && !visited.has(id) && !hasGuess(id, state)
        return {
          id,
          title: t(`transactions.import_wizard.steps.${id}`),
          summary: pending
            ? t('transactions.import_wizard.summary.not_chosen_yet')
            : stepSummary(id, {
                answers: state.answers,
                rows: id === 'preview' ? rows : fileRows,
                ai: classify.overlay?.ai,
                account: (accountId) => {
                  const found = allAccounts.find((a) => a.id === accountId)
                  return found ? { name: found.name, code: found.currency.code, fractionDigits: found.currency.fractionDigits } : null
                },
                currency: (currencyId) => currencies.find((c) => c.id === currencyId) ?? null,
                t,
                language: i18n.language,
                recipe,
              }),
          pending,
          answered: id !== 'preview' && visited.has(id) && !missingAnswer(id, state.answers),
          warning: missingAnswer(id, state.answers),
        }
      })
    : listed.map((id) => ({ id, title: t(`transactions.import_wizard.steps.${id}`), summary: '', answered: false, warning: false }))
  const question = t(step === 'preview' ? 'transactions.import_wizard.preview.title' : `transactions.import_wizard.${step}.title`)
  const at = listed.indexOf(step as Exclude<StepId, 'file'>)

  return (
    <WizardShell
      open={open}
      onClose={dismiss}
      closable={!importing}
      file={loaded ? { name: loaded.fileName, rows: rows.length || loaded.file.rows.length } : null}
      steps={shellSteps}
      current={step}
      onSelect={openStep}
      // the steps have no answers to show until the file is read (and the AI's answer is in)
      locked={importing || (loaded !== null && answers === null)}
      position={
        at < 0
          ? null
          : t('transactions.import_wizard.step_of', { n: at + 1, total: listed.length, title: t(`transactions.import_wizard.steps.${step}`) })
      }
      question={question}
      ready={state ? pluralPick(t('transactions.import_wizard.ready', { skipped: leftOut }), okCount, i18n.language) : null}
      phoneList={phoneList}
      onPhoneBack={() => {
        leaveStep()
        setPhoneList(true)
      }}
      phoneCheck={state ? { label: pluralPick(t('transactions.import_wizard.check_button'), okCount, i18n.language), onClick: () => openStep('preview') } : null}
      status={
        <>
          {importing && progress ? (
            <Progress value={(progress.done / progress.total) * 100} aria-label={t('transactions.import_wizard.preview.importing')} />
          ) : null}
          {importError ? (
            <p role="alert" className="text-sm text-destructive">
              {importError}
            </p>
          ) : accountsFailed && loaded !== null && answers === null ? (
            <p role="alert" className="text-sm text-destructive">
              {t('transactions.import_wizard.preview.accounts_unavailable')}
            </p>
          ) : null}
        </>
      }
      actions={
        <>
          {position > 0 && steps[position - 1] !== 'file' ? (
            <Button type="button" variant="ghost" className="h-10" disabled={importing} onClick={() => openStep(steps[position - 1])}>
              {t('transactions.import_wizard.back')}
            </Button>
          ) : null}
          <div className="ml-auto" />
          {step !== 'preview' ? (
            <Button type="button" className="h-10 px-5" disabled={state === null || continueHeld} onClick={goNext}>
              {t('transactions.import_wizard.continue')}
            </Button>
          ) : (
            // a long count or language wraps to two lines instead of running out of the button
            <Button type="button" className="h-auto min-h-10 px-5 leading-tight whitespace-normal text-balance" disabled={!canImport} onClick={() => void startImport()}>
              {pluralPick(t('transactions.import_wizard.preview.import'), importCount, i18n.language)}
            </Button>
          )}
        </>
      }
    >
      {Body && state ? (
        // answers must not change between the upload and a retry of its failed chunks
        <fieldset disabled={importing} className="contents">
          <Body
            state={state}
            setAnswers={setAnswers}
            setFixes={setFixes}
            goTo={openStep}
            choosing={choosing.has(step)}
            change={changeStep}
            closeChoices={closeChoices}
            keepChoices={keepChoices}
          />
        </fieldset>
      ) : (
        <>
          <FileStep
            fileName={loaded?.fileName ?? (statement.reading ? statement.pending?.name : null) ?? null}
            reading={statement.reading || (loaded !== null && answers === null && !accountsFailed)}
            error={fileError}
            serverError={statement.error}
            aiNotice={online && !isExport && statement.pending === null && !loaded?.statement && isAiEnabled() && userAiImportFilesActive(user)}
            accept={statementsOffered ? STATEMENT_ACCEPT : TABLE_ACCEPT}
            statements={statementsOffered}
            onCancelReading={statement.reading ? reset : undefined}
            onFile={(f) => void handleFile(f)}
            // what the upload whose setup failed brought is in: a file picked before its retry could bring it in twice
            disabled={finalizer.status === 'failed'}
          />
          {finalizer.status === 'failed' ? (
            <div className="flex items-center justify-between gap-4">
              <p role="alert" className="text-sm text-destructive">
                {t(finalizer.rowsLanded ? 'onboarding.import_link.setup_failed' : 'onboarding.import_link.setup_failed_no_rows')}
              </p>
              <Button type="button" variant="outline" disabled={!online || retryingSetup} onClick={retrySetup}>
                {t('onboarding.import_link.retry_setup')}
              </Button>
            </div>
          ) : null}
          <StatementConsent
            open={open && statement.pending !== null && !statement.reading}
            fileName={statement.pending?.name ?? ''}
            eligible={statementsOffered}
            onCancel={() => {
              trackEvent(METRICS.TRANSACTION_IMPORT_STATEMENT_DECLINED)
              reset()
            }}
            onConfirm={() => void statement.confirm()}
          />
        </>
      )}
    </WizardShell>
  )
}
