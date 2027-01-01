import { api, apiUrl, MOVE_TIMEOUT_MS } from './client'
import type { Id } from './types'
import type {
  AppDto,
  AppPreviewDto,
  AppRemovalDto,
  ApproveAppDto,
  InstallAppDto,
  IssueAppCodeDto,
  IssueAppCodeResultDto,
  SetAppNotificationsDto,
  SetAppPermissionsDto,
} from './dto/apps'

interface Envelope<T> {
  success: boolean
  message: string
  data: T
}

export async function getAppList(opts: { timeout: number; signal: AbortSignal }): Promise<AppDto[]> {
  const response = await api.get<Envelope<AppDto[]>>(apiUrl('/api/v1/apps/get-app-list'), { timeout: opts.timeout, signal: opts.signal })
  return response.data.data
}

export async function previewApp(url: string): Promise<AppPreviewDto> {
  const response = await api.post<Envelope<AppPreviewDto>>(apiUrl('/api/v1/apps/preview-app'), { url })
  return response.data.data
}

export async function installApp(req: InstallAppDto): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/apps/install-app'), req)
  return response.data.data
}

export async function updateApp(id: Id): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/apps/update-app'), { id })
  return response.data.data
}

export async function uninstallApp(id: Id): Promise<AppRemovalDto> {
  const response = await api.post<Envelope<AppRemovalDto>>(apiUrl('/api/v1/apps/uninstall-app'), { id })
  return response.data.data
}

export async function approveApp(req: ApproveAppDto): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/apps/approve-app'), req)
  return response.data.data
}

export async function setAppNotifications(body: SetAppNotificationsDto): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/apps/set-app-notifications'), body)
  return response.data.data
}

export async function setAppPermissions(body: SetAppPermissionsDto): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/apps/set-app-permissions'), body)
  return response.data.data
}

export async function moveApp(id: Id, afterId: Id | null, folderId: Id): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/apps/move-app'), { id, afterId, folderId }, { timeout: MOVE_TIMEOUT_MS })
  return response.data.data
}

export async function setAppOrder(ids: Id[]): Promise<void> {
  await api.post(apiUrl('/api/v1/apps/set-app-order'), { ids })
}

export async function issueAppCode(req: IssueAppCodeDto): Promise<IssueAppCodeResultDto> {
  const response = await api.post<Envelope<IssueAppCodeResultDto>>(apiUrl('/api/v1/apps/issue-app-code'), req)
  return response.data.data
}
