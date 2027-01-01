import axios from 'axios'
import { backendHost } from '@/lib/config'
import { api, apiUrl, writeConfig, type WriteOptions } from './client'
import type { Id } from './types'
import type {
  ImportRuleMatchField,
  AcceptImportSuggestionDto,
  BankSearchDto,
  CallBridgeRequestDto,
  CallBridgeResultDto,
  BridgeConnectionDto,
  SetImportCredentialKeyDto,
  EBridgeProvider,
  StartBridgeConnectionDto,
  ApplyImportRuleDto,
  ClassifyRowsRequestDto,
  ClassifyRowsResultDto,
  ImportSuggestionDto,
  ExternalAccountDto,
  ImportBridgeDto,
  ImportCredentialKeyDto,
  ImportPendingTransactionDto,
  ImportProvider,
  ImportQueueDto,
  ImportQueuedEventPayload,
  ImportQueuedEventResultDto,
  ImportRuleDto,
  ImportRuleScopeDto,
  ImportRuleSpecDto,
  ImportRunDetailDto,
  ImportRunDto,
  ImportSourceDto,
  ImportSourceHistoryDto,
  IngestEventDto,
  PreviewImportRuleDto,
  PullProvider,
  SyncImportSourceResultDto,
  TransactionImportLinkDto,
  UpdateImportAccountDto,
} from './dto/imports'

interface Envelope<T> {
  data: T
}

export async function getImportSourceList(): Promise<ImportSourceDto[]> {
  const response = await api.get<Envelope<{ items: ImportSourceDto[] }>>(apiUrl('/api/v1/import/get-source-list'))
  return response.data.data.items
}

export async function createImportSource(provider: ImportProvider, name: string, credentialCiphertext?: string): Promise<ImportSourceDto> {
  const body: Record<string, string> = { provider, name }
  if (credentialCiphertext) {
    body.credentialCiphertext = credentialCiphertext
  }
  const response = await api.post<Envelope<{ item: ImportSourceDto }>>(apiUrl('/api/v1/import/create-source'), body)
  return response.data.data.item
}

// An older server reads a body without provider as SimpleFIN, so SimpleFIN's body stays { setupToken }.
export async function claimSetupToken(setupToken: string, provider: PullProvider): Promise<string> {
  const body = provider === 'simplefin' ? { setupToken } : { setupToken, provider }
  const response = await api.post<Envelope<{ accessUrl: string }>>(apiUrl('/api/v1/import/claim-setup-token'), body)
  return response.data.data.accessUrl
}

// apiBase is the address the list is cached under; when the app has moved to another server
// since, the request would carry that server's session to this one, so nothing is sent.
// A server older than bridges has no such route: its 404 means no bridges.
export async function getBridgeList(apiBase: string, opts?: { signal?: AbortSignal }): Promise<ImportBridgeDto[]> {
  if (backendHost() !== apiBase) {
    throw new axios.CanceledError('the app no longer talks to this server')
  }
  try {
    const response = await api.get<Envelope<{ items: ImportBridgeDto[] }>>(`${apiBase}/api/v1/import/get-bridge-list`, { signal: opts?.signal })
    return response.data.data.items
  } catch (err) {
    if (axios.isAxiosError(err) && err.response?.status === 404) {
      return []
    }
    throw err
  }
}

// A server older than pending rows has no such route: its 404 means no rows.
export async function getPendingTransactionList(opts?: { signal?: AbortSignal }): Promise<ImportPendingTransactionDto[]> {
  try {
    const response = await api.get<Envelope<{ items: ImportPendingTransactionDto[] }>>(apiUrl('/api/v1/import/get-pending-transaction-list'), { signal: opts?.signal })
    return response.data.data.items
  } catch (err) {
    if (axios.isAxiosError(err) && err.response?.status === 404) {
      return []
    }
    throw err
  }
}

// No key yet comes back as 200 with an empty wrappedDataKey — the ordinary
// "connect for the first time" state; every failure is a real error.
export async function getImportCredentialKey(): Promise<ImportCredentialKeyDto | null> {
  const response = await api.get<Envelope<ImportCredentialKeyDto>>(apiUrl('/api/v1/import/get-credential-key'))
  return response.data.data.wrappedDataKey ? response.data.data : null
}

export async function setImportCredentialKey(key: SetImportCredentialKeyDto): Promise<ImportCredentialKeyDto> {
  const response = await api.post<Envelope<ImportCredentialKeyDto>>(apiUrl('/api/v1/import/set-credential-key'), key)
  return response.data.data
}

export async function listExternalAccounts(sourceId: Id, accessUrl: string): Promise<ExternalAccountDto[]> {
  const response = await api.post<Envelope<{ items: ExternalAccountDto[] }>>(apiUrl('/api/v1/import/list-external-accounts'), { sourceId, accessUrl })
  return response.data.data.items
}

// The provider may take its time over a big file: the server allows itself 100 s.
export async function classifyRows(req: ClassifyRowsRequestDto, opts?: { signal?: AbortSignal }): Promise<ClassifyRowsResultDto> {
  const response = await api.post<Envelope<ClassifyRowsResultDto>>(apiUrl('/api/v1/import/classify-rows'), req, { timeout: 110000, signal: opts?.signal })
  return response.data.data
}

export async function syncImportSource(sourceId: Id, accessUrl: string, startDate: string, endDate?: string): Promise<SyncImportSourceResultDto> {
  const body: Record<string, string> = { sourceId, accessUrl, startDate }
  if (endDate) {
    body.endDate = endDate
  }
  const response = await api.post<Envelope<SyncImportSourceResultDto>>(apiUrl('/api/v1/import/sync-source'), body)
  return response.data.data
}

export async function getImportRunList(sourceId?: Id): Promise<ImportRunDto[]> {
  const response = await api.get<Envelope<{ items: ImportRunDto[] }>>(
    apiUrl('/api/v1/import/get-run-list'),
    { params: sourceId ? { sourceId } : {} },
  )
  return response.data.data.items
}

export async function getImportRun(id: Id): Promise<ImportRunDetailDto> {
  const response = await api.get<Envelope<ImportRunDetailDto>>(apiUrl('/api/v1/import/get-run'), { params: { id } })
  return response.data.data
}

export async function getImportSourceHistory(sourceId: Id, offset: number): Promise<ImportSourceHistoryDto> {
  const response = await api.get<Envelope<ImportSourceHistoryDto>>(apiUrl('/api/v1/import/get-source-history'), { params: { sourceId, offset } })
  return response.data.data
}

export async function deleteImportSource(id: Id): Promise<ImportSourceDto[]> {
  const response = await api.post<Envelope<{ items: ImportSourceDto[] }>>(apiUrl('/api/v1/import/delete-source'), { id })
  return response.data.data.items
}

export async function updateSourcePending(id: Id, enabled: boolean): Promise<ImportSourceDto> {
  const response = await api.post<Envelope<{ item: ImportSourceDto }>>(apiUrl('/api/v1/import/update-source-pending'), { id, enabled })
  return response.data.data.item
}

export async function updateSourceSyncInterval(id: Id, hours: number): Promise<ImportSourceDto> {
  const response = await api.post<Envelope<{ item: ImportSourceDto }>>(apiUrl('/api/v1/import/update-source-sync-interval'), { id, hours })
  return response.data.data.item
}

export async function linkImportAccount(sourceId: Id, externalAccountId: string, accountId: Id, externalName?: string): Promise<UpdateImportAccountDto> {
  const body: Record<string, string> = { sourceId, externalAccountId, accountId }
  if (externalName) {
    body.externalName = externalName
  }
  const response = await api.post<Envelope<UpdateImportAccountDto>>(apiUrl('/api/v1/import/link-account'), body)
  return response.data.data
}

export async function ignoreImportAccount(sourceId: Id, externalAccountId: string, externalName?: string): Promise<UpdateImportAccountDto> {
  const body: Record<string, string> = { sourceId, externalAccountId }
  if (externalName) {
    body.externalName = externalName
  }
  const response = await api.post<Envelope<UpdateImportAccountDto>>(apiUrl('/api/v1/import/ignore-account'), body)
  return response.data.data
}

export async function unlinkImportAccount(sourceId: Id, externalAccountId: string): Promise<UpdateImportAccountDto> {
  const response = await api.post<Envelope<UpdateImportAccountDto>>(apiUrl('/api/v1/import/unlink-account'), { sourceId, externalAccountId })
  return response.data.data
}

export async function getImportQueue(): Promise<ImportQueueDto> {
  const response = await api.get<Envelope<ImportQueueDto>>(apiUrl('/api/v1/import/get-queued-event-list'))
  return response.data.data
}

export async function importQueuedEvent(payload: ImportQueuedEventPayload, opts?: WriteOptions): Promise<ImportQueuedEventResultDto> {
  const response = await api.post<Envelope<ImportQueuedEventResultDto>>(apiUrl('/api/v1/import/import-queued-event'), payload, writeConfig(opts))
  return response.data.data
}

export async function skipQueuedEvent(linkId: Id): Promise<ImportQueueDto> {
  const response = await api.post<Envelope<ImportQueueDto>>(apiUrl('/api/v1/import/skip-queued-event'), { linkId })
  return response.data.data
}

export async function unskipQueuedEvent(linkId: Id): Promise<ImportQueueDto> {
  const response = await api.post<Envelope<ImportQueueDto>>(apiUrl('/api/v1/import/unskip-queued-event'), { linkId })
  return response.data.data
}

export async function retryImportEvent(eventId: Id): Promise<IngestEventDto> {
  const response = await api.post<Envelope<IngestEventDto>>(apiUrl('/api/v1/import/retry-event'), { eventId })
  return response.data.data
}

// Runs a deleted transaction's stored event through the import again: the
// sync never brings a deleted transaction back on its own.
export async function reimportLink(linkId: Id): Promise<IngestEventDto> {
  const response = await api.post<Envelope<IngestEventDto>>(apiUrl('/api/v1/import/reimport-link'), { linkId })
  return response.data.data
}

export async function discardImportEvent(eventId: Id): Promise<ImportQueueDto> {
  const response = await api.post<Envelope<ImportQueueDto>>(apiUrl('/api/v1/import/discard-event'), { eventId })
  return response.data.data
}

export async function getTransactionImportList(transactionId: Id): Promise<TransactionImportLinkDto[]> {
  const response = await api.get<Envelope<{ items: TransactionImportLinkDto[] }>>(
    apiUrl('/api/v1/import/get-transaction-import-list'),
    { params: { transactionId } },
  )
  return response.data.data.items
}

export async function getImportRuleList(): Promise<ImportRuleDto[]> {
  const response = await api.get<Envelope<{ items: ImportRuleDto[] }>>(apiUrl('/api/v1/import/get-rule-list'))
  return response.data.data.items
}

// The id is REQUIRED and client-minted (it is the create's idempotency key):
// the server rejects a blank one. Typed as part of the body — an untyped
// Record let a missing required field type-check.
export async function createImportRule(spec: ImportRuleSpecDto, id: Id): Promise<ImportRuleDto> {
  const body: ImportRuleSpecDto & { id: Id } = { ...spec, id }
  const response = await api.post<Envelope<ImportRuleDto>>(apiUrl('/api/v1/import/create-rule'), body)
  return response.data.data
}

export async function updateImportRule(id: Id, spec: ImportRuleSpecDto): Promise<ImportRuleDto> {
  const response = await api.post<Envelope<ImportRuleDto>>(apiUrl('/api/v1/import/update-rule'), { id, ...spec })
  return response.data.data
}

export async function deleteImportRule(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/import/delete-rule'), { id })
}

export async function previewImportRule(spec: ImportRuleSpecDto, scope: ImportRuleScopeDto): Promise<PreviewImportRuleDto> {
  const response = await api.post<Envelope<PreviewImportRuleDto>>(apiUrl('/api/v1/import/preview-rule'), { ...spec, ...scope })
  return response.data.data
}

export async function applyImportRule(ruleId: Id, scope: ImportRuleScopeDto, includeEdited: boolean): Promise<ApplyImportRuleDto> {
  const response = await api.post<Envelope<ApplyImportRuleDto>>(apiUrl('/api/v1/import/apply-rule'), { ruleId, ...scope, includeEdited })
  return response.data.data
}

export async function getImportSuggestionList(): Promise<ImportSuggestionDto[]> {
  const response = await api.get<Envelope<{ items: ImportSuggestionDto[] }>>(apiUrl('/api/v1/import/get-suggestion-list'))
  return response.data.data.items
}

export async function acceptImportSuggestion(id: Id, ruleId: Id): Promise<AcceptImportSuggestionDto> {
  const response = await api.post<Envelope<AcceptImportSuggestionDto>>(apiUrl('/api/v1/import/accept-suggestion'), { id, ruleId })
  return response.data.data
}

export async function dismissImportSuggestion(id: Id): Promise<ImportSuggestionDto[]> {
  const response = await api.post<Envelope<{ items: ImportSuggestionDto[] }>>(apiUrl('/api/v1/import/dismiss-suggestion'), { id })
  return response.data.data.items
}

export interface SuggestedMatchTextDto {
  matchField: ImportRuleMatchField | ''
  matchText: string
}

export async function suggestImportMatchText(linkId: Id): Promise<SuggestedMatchTextDto> {
  const response = await api.post<Envelope<SuggestedMatchTextDto>>(apiUrl('/api/v1/import/suggest-match-text'), { linkId })
  return response.data.data
}

export async function searchBankList(query: string, opts: { remote?: boolean; country?: string; signal?: AbortSignal } = {}): Promise<BankSearchDto> {
  const params: Record<string, string> = { query }
  if (opts.remote) {
    params.remote = '1'
  }
  if (opts.country) {
    params.country = opts.country
  }
  const response = await api.get<Envelope<BankSearchDto>>(apiUrl('/api/v1/import/search-bank-list'), { params, signal: opts.signal })
  return response.data.data
}

/** Without a source this makes a new one: a user may have several logins at one service. */
export async function startBridgeConnection(provider: EBridgeProvider, sourceId?: Id): Promise<StartBridgeConnectionDto> {
  const response = await api.post<Envelope<StartBridgeConnectionDto>>(apiUrl('/api/v1/import/start-bridge-connection'), { provider, sourceId })
  return response.data.data
}

export async function getBridgeConnection(sourceId: Id): Promise<BridgeConnectionDto> {
  const response = await api.get<Envelope<BridgeConnectionDto>>(apiUrl('/api/v1/import/get-bridge-connection'), { params: { sourceId } })
  return response.data.data
}

// A bridge has 35 s to answer; an import of a long history adds to that.
export async function callBridge(body: CallBridgeRequestDto): Promise<CallBridgeResultDto> {
  const response = await api.post<Envelope<CallBridgeResultDto>>(apiUrl('/api/v1/import/call-bridge'), body, { timeout: 180_000 })
  return response.data.data
}

export async function cancelBridgeSession(body: { sourceId: Id; connectionId: string; session: string }): Promise<void> {
  await api.post(apiUrl('/api/v1/import/cancel-bridge-session'), body, { timeout: 15_000 })
}

export async function signOutBridge(sourceId: Id): Promise<ImportSourceDto> {
  const response = await api.post<Envelope<{ item: ImportSourceDto }>>(apiUrl('/api/v1/import/sign-out-bridge'), { sourceId })
  return response.data.data.item
}
