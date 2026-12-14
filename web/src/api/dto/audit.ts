import type { Id } from '../types'

// Who a row is attributed to: an OAuth client (an app or an MCP client) or a
// personal API token.
export type AuditEventSource = 'app' | 'token'

export type AuditEventItemDto =
  | { type: 'write'; clientId: Id; appName: string; source: AuditEventSource; subject: string; verb: string; day: string; at: string; outcome: 'ok' | 'refused' | 'failed'; count: number; counts: null; link: { type: 'account'; id: Id } | null }
  | { type: 'reads'; clientId: Id; appName: string; source: AuditEventSource; subject: string; verb: string; day: string; at: string; outcome: null; count: number; counts: { ok: number; refused: number; failed: number }; link: null }

export interface AuditEventListDto {
  items: AuditEventItemDto[]
  apps: { id: Id; name: string; source: AuditEventSource }[]
  timezone: string
  nextCursor: string | null
}
