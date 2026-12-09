import { api, apiUrl, writeConfig, type WriteOptions } from './client'
import type { Id } from './types'
import type { ColumnType } from '@/features/csvImport/columns'
import type { Role } from '@/features/csvImport/prepare'
import type { AccountTransactionListDto, CreateTransactionDto, MoveTransactionDto, MoveTransactionResultDto, TransactionBodyDto, TransactionDto, TransactionItemDto } from './dto/transaction'

interface Envelope<T> {
  data: T
}

export async function getTransactionList(accountId?: Id): Promise<TransactionDto[]> {
  const response = await api.get<Envelope<{ items: TransactionDto[] }>>(apiUrl('/api/v1/transaction/get-transaction-list'), {
    params: accountId ? { accountId } : undefined,
  })
  return response.data.data.items
}

export async function getAccountTransactionList(accountIds?: Id[], signal?: AbortSignal): Promise<AccountTransactionListDto> {
  const response = await api.get<Envelope<AccountTransactionListDto>>(apiUrl('/api/v1/transaction/get-account-transaction-list'), {
    params: accountIds ? { accountIds: accountIds.join(',') } : undefined,
    signal,
  })
  return response.data.data
}

// The server mints the id; what the form holds is local to this device.
export async function createTransaction({ id: _id, ...body }: CreateTransactionDto, opts?: WriteOptions): Promise<TransactionItemDto> {
  const response = await api.post<Envelope<TransactionItemDto>>(apiUrl('/api/v1/transaction/create-transaction'), body, writeConfig(opts))
  return response.data.data
}

// Field by field, so the form's local id cannot ride along in a spread.
export function transactionBody(form: CreateTransactionDto): TransactionBodyDto {
  return {
    type: form.type,
    accountId: form.accountId,
    accountRecipientId: form.accountRecipientId,
    amount: form.amount,
    amountRecipient: form.amountRecipient,
    categoryId: form.categoryId,
    description: form.description,
    payeeId: form.payeeId,
    tagId: form.tagId,
    labelIds: form.labelIds,
    date: form.date,
  }
}

export async function updateTransaction(form: CreateTransactionDto, opts?: WriteOptions): Promise<TransactionItemDto> {
  const response = await api.post<Envelope<TransactionItemDto>>(apiUrl('/api/v1/transaction/update-transaction'), form, writeConfig(opts))
  return response.data.data
}

export async function moveTransaction(req: MoveTransactionDto): Promise<MoveTransactionResultDto> {
  const response = await api.post<Envelope<MoveTransactionResultDto>>(apiUrl('/api/v1/transaction/move-transaction'), req)
  return response.data.data
}

export async function deleteTransaction(id: Id, opts?: WriteOptions): Promise<TransactionItemDto> {
  const response = await api.post<Envelope<TransactionItemDto>>(apiUrl('/api/v1/transaction/delete-transaction'), { id }, writeConfig(opts))
  return response.data.data
}

export interface ImportResultDto {
  imported: number
  skipped: number
  /** message -> 1-based file row numbers (0 = top-level error) */
  errors: Record<string, number[]>
}

// multipart: file + mapping JSON (column names) + optional fixed-value fields
export async function importTransactionList(
  file: File,
  mapping: Record<string, string | null>,
  fields: Record<string, string>,
  opts?: WriteOptions,
): Promise<ImportResultDto> {
  const form = new FormData()
  form.append('file', file)
  form.append('mapping', JSON.stringify(mapping))
  for (const [key, value] of Object.entries(fields)) {
    form.append(key, value)
  }
  // no explicit Content-Type: the browser adds multipart/form-data WITH the boundary
  const response = await api.post<Envelope<ImportResultDto>>(apiUrl('/api/v1/transaction/import-transaction-list'), form, writeConfig(opts))
  return response.data.data
}

export interface ReadStatementDto {
  rows: [string, string, string][]
  currency: string | null
  complete: 0 | 1
}

export async function readStatement(file: File, opts?: { signal?: AbortSignal }): Promise<ReadStatementDto> {
  const form = new FormData()
  form.append('file', file)
  const response = await api.post<Envelope<ReadStatementDto>>(apiUrl('/api/v1/transaction/read-statement'), form, {
    timeout: 180000,
    signal: opts?.signal,
  })
  return response.data.data
}

// The import columns the server's AI provider assigns to roles, by header name; {} when there
// is no provider, the user's AI option is off, or the request fails. Never an error.
export async function suggestImportColumns(
  columns: { name: string; type: ColumnType; negatives: boolean }[],
  signal?: AbortSignal,
): Promise<Partial<Record<Role, string>>> {
  try {
    const response = await api.get<Envelope<{ roles: Partial<Record<Role, string>> }>>(apiUrl('/api/v1/transaction/suggest-import-columns'), {
      params: { columns: JSON.stringify(columns) },
      signal,
    })
    return response.data.data.roles ?? {}
  } catch {
    return {}
  }
}

// raw CSV, not the JSON envelope; a single comma-joined accountId param
export async function exportTransactionList(accountIds: Id[], opts?: { timeout?: number }): Promise<Blob> {
  const response = await api.get<Blob>(apiUrl('/api/v1/transaction/export-transaction-list'), {
    params: { accountId: accountIds.join(',') },
    responseType: 'blob',
    timeout: opts?.timeout,
  })
  return response.data
}
