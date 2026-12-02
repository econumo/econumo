import type { UserLoginItemDto } from './user'

export interface DesktopProfileDto {
  id: string
  name: string
  avatar: string
  hasPassword: 0 | 1
}

export interface DesktopProfileListDto {
  items: DesktopProfileDto[]
}

// open-profile and create-profile answer with login's bare {token, user} body.
export type DesktopSessionDto = UserLoginItemDto
