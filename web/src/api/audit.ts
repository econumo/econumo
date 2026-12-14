import { api, apiUrl } from './client'
import type { Id } from './types'
import type { AuditEventListDto } from './dto/audit'

interface Envelope<T> {
  success: boolean
  message: string
  data: T
}

export async function getAuditEventList(params: { appId?: Id; cursor?: string }): Promise<AuditEventListDto> {
  const response = await api.get<Envelope<AuditEventListDto>>(apiUrl('/api/v1/audit/get-audit-event-list'), {
    params: { appId: params.appId, cursor: params.cursor },
  })
  return response.data.data
}
