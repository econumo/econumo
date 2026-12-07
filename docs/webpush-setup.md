# Web push notifications

Econumo can send low balance warnings (an account that cannot cover an upcoming
payment) to a user's browsers and installed apps as web push, in addition to the
Inbox. Push is optional: without it the warnings still appear in the Inbox.

## Requirements

- `ECONUMO_URL` must be an `https://` origin with no path, query or credentials
  (for example `https://money.example.com`). Browsers refuse push on plain http,
  and the server uses this origin to identify itself to the push services.
- A VAPID key for the installation (below).

## Set up

1. Generate the key once: `econumo notify:webpush-key` (in the image:
   `docker exec <container> /app/econumo notify:webpush-key`). It prints the
   private key as 32 bytes of unpadded base64url.
2. Set `ECONUMO_NOTIFY_WEBPUSH_KEY=<key>` in your `.env` (see
   `docs/full.env.example`). Treat it as a secret. A malformed key, or an
   `ECONUMO_URL` that is not an https origin, stops the server at boot with an
   error that never repeats the value.
3. Restart Econumo. Each user then enables push per device in Settings.

## Keep the key

Use one key per installation and keep it permanently, in the persistent env
file or secret store, never regenerated on deploy. Rotating it makes every
device re-enrol on its next start.

## Rollout (test, beta, production)

1. Generate one key per environment with `econumo notify:webpush-key`, and store
   `ECONUMO_NOTIFY_WEBPUSH_KEY` in that environment's persistent env file or secret store
   (never regenerated on deploy).
2. BEFORE the deploy that carries web push, on every edge/production installation replace
   `ECONUMO_NOTIFY_URL=telegram://<token>@telegram` with `ECONUMO_NOTIFY_TELEGRAM_TOKEN=<token>`.
   A leftover non-empty `ECONUMO_NOTIFY_URL` fails boot.
3. After the deploy, `get-settings` (`GET /api/v1/notification/get-settings`) on each
   environment lists `webpush` with `available: true`.

## Behaviour

- Push is per device and chosen per user; Telegram and push can both be on. Each device gets
  at most one copy of a warning.
- The push shows the full warning, whatever the App lock.
- Signing out removes this device. A password change elsewhere shows the device as
  "Signed out" until the user signs in again; a password reclaim deletes the user's devices.
- Devices inactive for more than 90 days are deleted.
- Design: `docs/superpowers/specs/2026-12-06-web-push-notifications-design.md`.

## Notes

- The desktop app never offers web push; the key is ignored there.
- Push can run next to Telegram (`docs/telegram-setup.md`).
- `ECONUMO_NOTIFY_URL` was replaced by `ECONUMO_NOTIFY_TELEGRAM_TOKEN`; a leftover
  non-empty `ECONUMO_NOTIFY_URL` fails boot.
