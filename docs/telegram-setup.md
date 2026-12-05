# Telegram notifications

Econumo can send low balance warnings (an account that cannot cover an upcoming
payment) to a Telegram chat, in addition to the Inbox. Telegram is optional:
without it the warnings still appear in the Inbox.

An installation uses one external channel, chosen by the operator; users never
pick between channels. Telegram is that channel when
`ECONUMO_TELEGRAM_BOT_TOKEN` is set. The hosted cloud (app.econumo.com) does not
use Telegram: it will use web push, and until then its users get the Inbox only.

## Set up the bot

1. In Telegram, open [@BotFather](https://t.me/BotFather) and send `/newbot`.
   Choose a name and a username; BotFather replies with a token
   (`<digits>:<token>`).
2. Set `ECONUMO_TELEGRAM_BOT_TOKEN` to that token in your `.env` (see
   `docs/full.env.example`). Treat it as a secret.
3. Restart Econumo.

Requirements:

- The bot must not have a webhook set. Econumo reads messages by polling; if
  Telegram answers that a webhook is active (HTTP 409), linking is unavailable
  until the webhook is removed (`https://api.telegram.org/bot<token>/deleteWebhook`).
- Only private chats are supported (a one-to-one chat with the bot), not groups
  or channels.
- Run one Econumo process per database for the bot: a worker lease (2 minutes)
  ensures only one instance polls and sends.

## Connect your account

1. Open Settings, Profile, Notifications.
2. In the Telegram row choose Connect Telegram, then Open Telegram and press
   Start in the bot's chat.
3. The bot sends a 6-digit code. Enter it in Settings; the row shows Connected.

Cancel stops a pairing in progress. A pairing that expired or was replaced shows
a notice, and five wrong codes drop it; start again with Connect Telegram. Only a
signed-in session can link Telegram (a personal access token cannot). Disconnect
removes the link. Resetting the password, `user:change-password` and
`user:deactivate` disconnect Telegram too.

The Telegram row is shown when the server can connect now, or when a link is
stored (a stored link can always be disconnected).

## What you get

Turn on "Warn when an account can't cover a payment" and choose how many days
to look ahead (1-14, default 3) and the hour to send from (05:00-21:00, default
09:00; the window ends at 22:00 in your time zone). Each warning is sent at most
once; posting the recurring payment does not send it again, and a top-up resolves
the warning.

Every user who can add transactions to the account is warned: the owner and each
member of a shared account whose share is not read-only. Each of them gets their
own warning and message, on their own settings and time zone; read-only members
and anyone who hid the account in a hidden folder are not told.
