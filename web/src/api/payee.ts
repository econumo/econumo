import { api, apiUrl, writeConfig, type WriteOptions } from './client'
import type { Id } from './types'
import type { PayeeDto } from './dto/payee'

interface Envelope<T> {
  data: T
}

export async function getPayeeList(): Promise<PayeeDto[]> {
  const response = await api.get<Envelope<{ items: PayeeDto[] }>>(apiUrl('/api/v1/payee/get-payee-list'))
  return response.data.data.items
}

export async function createPayee(form: { name: string; accountId?: Id }, opts?: WriteOptions): Promise<PayeeDto> {
  const response = await api.post<Envelope<{ item: PayeeDto }>>(apiUrl('/api/v1/payee/create-payee'), form, writeConfig(opts))
  return response.data.data.item
}

export async function updatePayee(form: { id: Id; name: string }): Promise<void> {
  await api.post(apiUrl('/api/v1/payee/update-payee'), form)
}

export async function archivePayee(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/payee/archive-payee'), { id })
}

export async function unarchivePayee(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/payee/unarchive-payee'), { id })
}

export async function deletePayee(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/payee/delete-payee'), { id })
}

export async function movePayee(id: Id, afterId: Id | null): Promise<PayeeDto[]> {
  const response = await api.post<Envelope<{ items: PayeeDto[] }>>(apiUrl('/api/v1/payee/move-payee'), { id, afterId })
  return response.data.data.items
}

export async function sortPayeeList(ids: Id[]): Promise<PayeeDto[]> {
  const response = await api.post<Envelope<{ items: PayeeDto[] }>>(apiUrl('/api/v1/payee/sort-payee-list'), { ids })
  return response.data.data.items
}

/** Absorbs sourceId into targetId and deletes sourceId. Cannot be undone. */
export async function mergePayee(sourceId: Id, targetId: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/payee/merge-payee'), { sourceId, targetId })
}
