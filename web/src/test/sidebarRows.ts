import type { AccountDto } from '@/api/dto/account'
import type { AppDto } from '@/api/dto/apps'
import type { FolderDto } from '@/api/dto/folder'

export const usd = { id: 'usd', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 }

export const accountRow = (over: Partial<AccountDto>): AccountDto => ({
  id: 'a', owner: { id: 'u1', avatar: '', name: 'Ada' }, folderId: 'f1', name: 'Acc', position: 0, currency: usd,
  balance: '0', type: 1, icon: 'wallet', sharedAccess: [], ...over,
})

export const appRow = (over: Partial<AppDto>): AppDto => ({
  id: 'p', name: 'Notes', description: '', logo: '', icon: 'note', origin: 'https://notes.example.test', page: '/', website: '',
  permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: true, isInstalled: true, isApproved: true,
  approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true },
  hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1', folderId: 'f1', sortKey: 'a5', ...over,
})

export const folderRow = (over: Partial<FolderDto>): FolderDto => ({ id: 'f1', name: 'General', position: 0, isVisible: 1, ...over })
