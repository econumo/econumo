import type { ComponentType } from 'react'
import { useTranslation } from 'react-i18next'
import { Switch } from '@/components/ui/switch'
import { useOnline } from '@/hooks/useOnline'
import type { NotificationChannelDto, UpdateNotificationSettingsDto } from '@/api/dto/notification'
import { isInboxChannel } from './queries'
import { PushRow } from './PushRow'
import { TelegramRow } from './TelegramRow'

const rowClass = 'flex items-center justify-between gap-4 rounded-lg bg-econumo-card px-4 py-3.5'

interface ChannelRowProps {
  channel: NotificationChannelDto
  save: (change: Partial<UpdateNotificationSettingsDto>) => void
}

function InboxRow({ channel, save }: ChannelRowProps) {
  const { t } = useTranslation()
  const online = useOnline()
  if (!isInboxChannel(channel)) return null
  return (
    <div className={rowClass}>
      <label htmlFor="notify-inbox" className="text-sm">
        {t('notifications.settings.inbox')}
      </label>
      <Switch
        id="notify-inbox"
        checked={channel.enabled}
        disabled={!online || !channel.toggleable}
        onCheckedChange={(inbox) => save({ inbox })}
      />
    </div>
  )
}

// The server says which channels exist; a provider this build has no row for is skipped.
const channelRows: Record<string, ComponentType<ChannelRowProps>> = {
  inbox: InboxRow,
  telegram: TelegramRow,
  webpush: PushRow,
}

export function ChannelsSection({ channels, save }: { channels: NotificationChannelDto[]; save: ChannelRowProps['save'] }) {
  return channels.map((channel) => {
    const Row = Object.hasOwn(channelRows, channel.provider) ? channelRows[channel.provider] : undefined
    return Row ? <Row key={channel.provider} channel={channel} save={save} /> : null
  })
}
