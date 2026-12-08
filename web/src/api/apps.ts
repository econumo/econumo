import { api, apiUrl } from './client'
import type { Id } from './types'
import type {
  AppActivityListDto,
  AppDto,
  AppPreviewDto,
  ApproveAppDto,
  InstallAppDto,
  IssueAppCodeDto,
  IssueAppCodeResultDto,
  SetAppNotificationsDto,
} from './dto/apps'

interface Envelope<T> {
  success: boolean
  message: string
  data: T
}

export async function getAppList(): Promise<AppDto[]> {
  const response = await api.get<Envelope<AppDto[]>>(apiUrl('/api/v1/authserver/get-app-list'))
  return response.data.data
}

export async function previewApp(url: string): Promise<AppPreviewDto> {
  const response = await api.post<Envelope<AppPreviewDto>>(apiUrl('/api/v1/authserver/preview-app'), { url })
  return response.data.data
}

export async function installApp(req: InstallAppDto): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/authserver/install-app'), req)
  return response.data.data
}

export async function updateApp(id: Id): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/authserver/update-app'), { id })
  return response.data.data
}

export async function uninstallApp(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/authserver/uninstall-app'), { id })
}

export async function approveApp(req: ApproveAppDto): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/authserver/approve-app'), req)
  return response.data.data
}

export async function setAppNotifications(body: SetAppNotificationsDto): Promise<AppDto> {
  const response = await api.post<Envelope<AppDto>>(apiUrl('/api/v1/authserver/set-app-notifications'), body)
  return response.data.data
}

export async function setAppOrder(ids: Id[]): Promise<void> {
  await api.post(apiUrl('/api/v1/authserver/set-app-order'), { ids })
}

export async function issueAppCode(req: IssueAppCodeDto): Promise<IssueAppCodeResultDto> {
  const response = await api.post<Envelope<IssueAppCodeResultDto>>(apiUrl('/api/v1/authserver/issue-app-code'), req)
  return response.data.data
}

export async function getAppActivityList(params: { appId?: Id; cursor?: string }): Promise<AppActivityListDto> {
  const response = await api.get<Envelope<AppActivityListDto>>(apiUrl('/api/v1/authserver/get-app-activity-list'), {
    params: { appId: params.appId, cursor: params.cursor },
  })
  return response.data.data
}
