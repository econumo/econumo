# Telegram notifications

Econumo can send low balance warnings (an account that cannot cover an upcoming
payment) to a Telegram chat, in addition to the Inbox. Telegram is optional:
without it the warnings still appear in the Inbox.

An installation uses one external channel, chosen by the operator; users never
pick between channels. It is set by `ECONUMO_NOTIFY_URL`, a URL in
[shoutrrr](https://github.com/nicholas-fedor/shoutrrr) format; Telegram is the
only channel supported so far. The hosted cloud (app.econumo.com) does not
use Telegram: it will use web push, and until then its users get the Inbox only.

## Set up the bot

1. In Telegram, open [@BotFather](https://t.me/BotFather) and send `/newbot`.
   Choose a name and a username; BotFather replies with a token
   (`<digits>:<token>`).
2. Set `ECONUMO_NOTIFY_URL=telegram://<bot-token>@telegram` in your `.env`
   (see `docs/full.env.example`), with the token before the `@`. Do not add
   `?chats=`: each user links their own chat in Settings. Treat the URL as a
   secret. A malformed URL, another scheme or an unknown parameter stops the
   server at boot with an error that never repeats the URL.
3. Restart Econumo.

Requirements:

- The bot must not have a webhook set. Econumo reads messages by polling; if
  Telegram answers that a webhook is active (HTTP 409), linking is unavailable
  until the webhook is removed (`https://api.telegram.org/bot<token>/deleteWebhook`).
- Only private chats are supported (a one-to-one chat with the bot), not groups
  or channels.
- Run one Econumo process per database for the bot: a worker lease (2 minutes)
  ensures only one instance polls and sends.
- Every Econumo environment running at the same time (production, staging, a
  test copy) needs its own bot, with its own token in `ECONUMO_NOTIFY_URL`.
  Telegram delivers a bot's incoming updates to only one poller, so two servers
  on one bot conflict (HTTP 409, linking unavailable) and a `/start` can reach
  the wrong server. Sending from several servers with one bot is fine.
- `ECONUMO_NOTIFY_CHECK_INTERVAL` (default `1h`, from `1m` to `24h`) sets how
  often accounts are re-checked; a new shortage is announced after two checks at
  least 4 minutes apart.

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

Turn on "Low balance" (an account can't cover a payment due in the next 3 days)
and choose the hours notifications are sent between (start 05:00-22:00, end
06:00-23:00, default 09:00-22:00, in your time zone). The Inbox switch only
hides the warnings from the Inbox; Telegram still gets them. Each warning is
sent at most once; posting the recurring payment does not send it again, and a top-up resolves
the warning.

Every user who can add transactions to the account is warned: the owner and each
member of a shared account whose share is not read-only. Each of them gets their
own warning and message, on their own settings and time zone; read-only members
and anyone who hid the account in a hidden folder are not told.
