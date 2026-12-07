import { api, apiUrl, writeConfig, type WriteOptions } from './client'
import type { Id } from './types'
import type {
  CreateRecurringDto,
  PostRecurringPayload,
  PostRecurringResult,
  RecurringDto,
  SkipRecurringPayload,
  UpdateRecurringDto,
} from './dto/recurring'

interface Envelope<T> {
  data: T
}

export async function getRecurringList(): Promise<RecurringDto[]> {
  const response = await api.get<Envelope<{ items: RecurringDto[] }>>(apiUrl('/api/v1/recurring/get-recurring-transaction-list'))
  return response.data.data.items
}

export async function createRecurring(form: CreateRecurringDto, opts?: WriteOptions): Promise<RecurringDto> {
  const response = await api.post<Envelope<{ item: RecurringDto }>>(apiUrl('/api/v1/recurring/create-recurring-transaction'), form, writeConfig(opts))
  return response.data.data.item
}

export async function updateRecurring(form: UpdateRecurringDto, opts?: WriteOptions): Promise<RecurringDto> {
  const response = await api.post<Envelope<{ item: RecurringDto }>>(apiUrl('/api/v1/recurring/update-recurring-transaction'), form, writeConfig(opts))
  return response.data.data.item
}

export async function deleteRecurring(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/recurring/delete-recurring-transaction'), { id })
}

export async function skipRecurring(payload: SkipRecurringPayload, opts?: WriteOptions): Promise<RecurringDto> {
  const body: SkipRecurringPayload = { id: payload.id, expectedNextPaymentAt: payload.expectedNextPaymentAt }
  const response = await api.post<Envelope<{ item: RecurringDto }>>(apiUrl('/api/v1/recurring/skip-recurring-transaction'), body, writeConfig(opts))
  return response.data.data.item
}

export async function completeRecurring(id: Id): Promise<RecurringDto> {
  const response = await api.post<Envelope<{ item: RecurringDto }>>(apiUrl('/api/v1/recurring/complete-recurring-transaction'), { id })
  return response.data.data.item
}

export async function uncompleteRecurring(id: Id): Promise<RecurringDto> {
  const response = await api.post<Envelope<{ item: RecurringDto }>>(apiUrl('/api/v1/recurring/uncomplete-recurring-transaction'), { id })
  return response.data.data.item
}

export async function postRecurring(payload: PostRecurringPayload, opts?: WriteOptions): Promise<PostRecurringResult> {
  const response = await api.post<Envelope<PostRecurringResult>>(apiUrl('/api/v1/recurring/post-recurring-transaction'), payload, writeConfig(opts))
  return response.data.data
}
