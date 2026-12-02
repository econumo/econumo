import { api, apiUrl } from './client'
import { desktopKey } from '@/lib/desktopKey'
import type { DesktopProfileDto, DesktopProfileListDto, DesktopSessionDto } from './dto/desktop'

interface Envelope<T> {
  data: T
}

function keyed() {
  return { headers: { 'X-Econumo-Desktop-Key': desktopKey() ?? '' } }
}

export async function getProfileList(): Promise<DesktopProfileDto[]> {
  const response = await api.get<Envelope<DesktopProfileListDto>>(apiUrl('/api/v1/desktop/get-profile-list'), keyed())
  return response.data.data.items
}

export async function openProfile(input: { id: string; password?: string }): Promise<DesktopSessionDto> {
  const response = await api.post<DesktopSessionDto>(apiUrl('/api/v1/desktop/open-profile'), input, keyed())
  return response.data
}

export async function createProfile(input: { name: string; email: string; password?: string }): Promise<DesktopSessionDto> {
  const response = await api.post<DesktopSessionDto>(apiUrl('/api/v1/desktop/create-profile'), input, keyed())
  return response.data
}

export async function setPassword(input: { password: string }): Promise<void> {
  await api.post(apiUrl('/api/v1/desktop/set-password'), input, keyed())
}

export async function removePassword(input: { password: string }): Promise<void> {
  await api.post(apiUrl('/api/v1/desktop/remove-password'), input, keyed())
}
