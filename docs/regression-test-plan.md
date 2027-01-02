# Econumo — Manual Regression Test Plan

This is the canonical manual regression checklist for the Econumo app. Run it
before every release (or any risky change) against a build of the release
candidate. Automated suites (`make test`, apiparity/enginecompare goldens)
already pin the API contract — this plan focuses on what they cannot see:
real-browser UI behavior, responsive layouts, multi-user sharing flows, and
end-to-end journeys.

> **Maintenance rule:** whenever user-observable behavior changes (a new
> feature, a changed flow, a removed control), update the affected checklist
> items in the same PR. See "Maintaining this plan" at the bottom.

---

## 1. Environment setup

1. Build the release candidate: `cd web && pnpm build`, then
   `go build -o ./econumo ./cmd/econumo` (the SPA embeds into the binary).
2. Run against a **fresh, empty** SQLite database so onboarding and
   registration are exercised:

   ```bash
   rm -f /tmp/econumo-regression.sqlite
   DATABASE_URL="sqlite:///tmp/econumo-regression.sqlite" \
   PORT=8181 \
   ECONUMO_ALLOW_REGISTRATION=true \
   ECONUMO_EMAIL_VERIFICATION=false \
   ECONUMO_ADMIN_PORT= ECONUMO_ADMIN_TOKEN= ECONUMO_BILLING_URL= ECONUMO_DATA_SALT= \
   ./econumo serve
   ```

   The binary loads the repo `.env` for any variable not set in the shell, so
   the explicit empty overrides above are required — otherwise a developer
   `.env` can silently enable the admin listener (port collision at boot),
   email verification, or a data salt. `rm -f` guarantees the DB is fresh on
   repeat runs.

3. Open `http://localhost:8181` — the embedded SPA and API share one origin.
4. Test data conventions used below — create these three users (via the
   registration UI, which doubles as the registration test):
   - **User A** ("Alice") — primary user, owns most data.
   - **User B** ("Bob") — sharing partner: connected to A, gets shared
     accounts/budgets in various roles.
   - **User C** ("Carol") — isolation control: never connected; used to verify
     that A/B's data never leaks to an unrelated user.
5. Optionally verify CLI user creation too:
   `./econumo user:create "Carol" carol@example.test secret123`.
6. Amounts quoted in this plan are written in the **English (United States)**
   number format (Settings → Profile → Number format): `$1,234.56`, a minus
   as `−$5.00`. With another format the same amounts follow it
   (`1.234,56 €`, `1 234,56 ₽`).

### Viewport matrix

Every suite below gets a full pass on **Desktop**; the items marked 📱 get an
extra pass on Mobile and Tablet. When time is short, prioritize: dialogs
(drawer vs centered dialog), row action menus (bottom sheet vs dropdown),
navigation (single-pane vs sidebar).

| Viewport | Size | What changes |
|---|---|---|
| Desktop | 1280×800+ | Sidebar + workspace side by side; dropdown menus; centered dialogs; collapse rail |
| Tablet | 768×1024 | Compact shell (single pane, `<1024px`): sidebar only on `/`, page headers with back buttons, bottom-sheet row actions; dialogs still centered (`≥640px`) |
| Mobile | 375×812 | Same compact shell **plus** bottom-sheet drawers instead of dialogs (`<640px`), FAB on account page, safe-area insets |

---

## 2. Authentication & registration

- [ ] 📱 Register a new user: name/email/password/confirm; inline validation
      (short password, mismatched confirm, bad email); redirected to login.
      Must work in a fresh browser profile with the custom-server section
      collapsed (regression guard: the hidden `host` field once blocked every
      submit on self-hosted instances).
- [ ] Register with an email that already exists → the failure dialog states
      the server's reason ("User already exists", localized), no account
      created.
- [ ] Login with correct credentials → lands on `/` (onboarding for a fresh
      user, Day 0 step 1); wrong password → error dialog, no session created.
- [ ] "Remember email" checkbox pre-fills the email on next visit.
- [ ] Forgot password: send code → email arrives (console transport prints its
      plain-text part, code included, to server stdout in dev; through Resend or
      SMTP it arrives as HTML with the logo, heading, code box and Open Econumo
      button; in Apple Mail the logo is about 144px wide, the size of the
      newsletter's, and its "e" lines up with the heading) → enter code + new password → old password rejected, new one
      works; all other sessions of the user are revoked.
- [ ] Recovery with a wrong/expired code → clear error, password unchanged.
- [ ] 📱 Forgot password, the step with the code, in Spanish, German and French (phone, 320px
      included, tablet and desktop): a long label («Restablecer la contraseña») wraps inside its
      button, and Cancel has the same height. The same holds for the two buttons of every dialog.
- [ ] Registering `JÖRG@…` stores and shows `jörg@…`. Signing in and Forgot password work from any
      case, the code goes to the stored `jörg@…` and the reset succeeds, and registering `JÖRG@…`
      again is refused as already existing. Changing an email to `NEW@…` stores `new@…`.
- [ ] Forgot password for a look-alike of a real address (`admin@gmaİl.…` when `admin@gmail.…`
      exists) sends no email at all, and that address cannot sign in with the real password.
- [ ] Upgrading rewrites stored addresses to lowercase (`Alice@…` shows as `alice@…` and still signs
      in). An instance holding both `JÖRG@…` and `jörg@…` boots, logs one WARN with the user id of the
      account left as `JÖRG@…`, and each spelling still signs in to its own account. After
      `user:change-email` moves that one, it behaves like any other account. A still-salted instance
      keeps its encrypted emails intact until `data:remove-salt`, which stores them lowercase.
- [ ] With `MAILER_DSN=smtp://user:pass@host:587?from=…` (STARTTLS) and with
      `smtps://…:465` (implicit TLS) pointed at a real relay, the reset code
      email arrives with the right From/Reply-To and a readable non-English
      subject and body (switch the UI language first); a relay that offers no
      STARTTLS is refused (server log WARN/ERROR) unless `?insecure=true` is set.
- [ ] Logout (Settings → Profile → Log out, with confirm) → back at login; the
      session disappears from the Sessions list (check from another session).
- [ ] Logout clears this browser's storage 📱: with "Remember email" on, a non-default
      language and theme, open a few pages (Plan, Reports, an account), then log out. In
      the devtools localStorage only the remembered email, the server address keys,
      `locale`, `econumo.theme`, `analyticsOptOut`, dismissed-notice keys,
      `econumo.push.*`, `econumo.appLock*` (password-reset sign-outs only) and a few
      device keys listed in `web/src/lib/signOutStorage.ts` remain: no `token`, no `store/…` keys, no
      settings or drafts; an `econumo.query-cache` the login page wrote again holds no
      account, budget or user data. The login form still shows the email, in the same
      language and theme. With "Remember email" off, the email is gone too.
- [ ] Logout with the server unreachable: in devtools block `logout-user` (request blocking), then
      Log out: the login page appears within 10 s. While the request is pending, localStorage
      holds no `token` and no `econumo-app-stop:` key; after it, no `econumo-app-repair:` key
      either.
- [ ] Another tab signing in as another user leaves none of the first user's data: sign in as
      user A in tab 1 and open Accounts and Plan; in tab 2 (same browser) log out and sign in
      as user B, then in tab 1 open the app launcher or switch pages for a few seconds. In
      devtools, `econumo.query-cache` holds no account, budget or user data of A (only B's,
      or none). Reload tab 2 offline: it shows only B's accounts, never A's.
- [ ] Expired/invalid token: clear the token (or revoke the session elsewhere)
      → next API call redirects to `/login?reason=expired` with the
      session-expired notice.
- [ ] Password login lands in the app and STAYS there: sign in, confirm the
      dashboard loads and a reload keeps you signed in (the token survives).
      A 401 from the background `get-identity-list` probe must never bounce a
      just-signed-in user back to `/login`. Same check after an OAuth
      "Continue with..." sign-in.
- [ ] With `ECONUMO_ALLOW_REGISTRATION=false`: Sign-up tab is disabled on the
      login screen, opening `/register` directly redirects to the login page,
      and registering via API returns an error.
- [ ] With `ECONUMO_EMAIL_VERIFICATION=true` (separate boot): fresh
      registration → first login is blocked, code email is sent, verification
      dialog accepts the code, resend has a cooldown, then login proceeds.
- [ ] A verification code is single-use and only the newest one works: wait out
      the cooldown and resend, then the FIRST emailed code is refused with "The
      confirmation code is not valid." while the second one confirms; after the
      confirmation, submitting that same code again is refused the same way and
      login still proceeds.
- [ ] Language badge/selector on the login page switches the auth UI language
      and persists; signing in then stores that language (the browser's when
      none was picked) as the account's language, replacing the stored one.
- [ ] 📱 A link's language: in a browser set to English with nothing picked, `/register?lang=de&utm_source=x`
      shows the German form with no flash of English, and the address becomes `/register?utm_source=x`;
      `/login?lang=de` and `/?lang=de` (signed out) do the same. German stays on the way to sign-in and
      back, after a reload, through a provider sign-in, in the app after signing in and after logging out.
      An unknown code (`?lang=xx`) changes nothing but is dropped from the address too. After picking
      English in the app, or while signed in, a `?lang=de` link does not change the language.
- [ ] The language list shows "Português (Brasil)"; picking it gives Brazilian texts in the app, the
      calendars and the emails ("Senha", "Salvar", "Configurações"). A pt-PT browser gets the same.
- [ ] 📱 With Google/Apple/SSO configured: "Continue with…" buttons appear on
      both `/login` and `/register`, on desktop and mobile; sign-in through
      each provider completes and lands the user in the app.
- [ ] 📱 iOS home-screen PWA, Sign in with Apple: the app shell fills the whole
      screen afterwards — no white band below the sidebar footer. Apple is the
      only provider that returns by cross-site POST, which leaves iOS holding a
      stale (too short) `svh` for that window; the full-screen shells are sized
      in `dvh` so the band cannot appear. It used to survive a reload and a
      rotation, so relaunch the PWA between attempts when retesting.
- [ ] Apple key is loaded from a FILE: with
      `ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE` pointing at the unmodified `.p8`,
      the server boots and Apple sign-in completes — under systemd as well as
      Docker. A path that does not exist, or an empty file, fails at boot with
      a message naming the variable; the removed inline
      `ECONUMO_OAUTH_APPLE_PRIVATE_KEY` also fails at boot and points to the
      file variable.
- [ ] Apple token revocation: with `ECONUMO_OAUTH_APPLE_TOKEN_KEY` set, sign in
      with Apple, then delete the account (`user:mark-deleted` +
      `user:delete`, or the inactivity cleanup): Econumo disappears from the
      Apple ID's "Sign in with Apple" apps list (appleid.apple.com, or
      Settings > Apple ID on an iPhone) and the server log has no
      `oauth apple revoke failed` line. Unlinking Apple in Settings leaves
      Econumo on that list. Without the key the server
      boots with one `apple token revocation off` warning; a malformed key
      fails at boot naming the variable, without printing the value.
- [ ] First sign-in through a provider (no matching Econumo account, email
      verified) creates a new account and lands on onboarding.
- [ ] Sign-in through a provider whose verified email matches an existing
      account that HAS a password is refused with "An account with this email
      address already exists. Sign in with your password (or reset it), then
      link this provider from Settings." — no session, no linked identity, and
      the account is otherwise untouched (its password, sessions and personal
      access tokens all keep working). Signing in with the password and
      linking from Settings then works.
- [ ] Sign-in through a provider whose verified email matches an existing
      PASSWORDLESS account (one created through another provider) auto-links
      with no confirmation dialog, signs into that account, shows the new
      provider under Settings → Profile → Sign-in methods, and delivers the
      owner's notice email (console transport prints it to server stdout in
      dev) naming the provider, addressed to the account email and CC'd to
      every OTHER address the account's providers reported (the account email
      itself is never duplicated into the Cc).
- [ ] Starting a provider sign-in in one browser and opening the returned
      Econumo callback URL in a DIFFERENT browser (or a private window) fails
      with "The sign-in attempt expired or was already used." — only the
      browser that started the flow can complete it.
- [ ] Sign-in with a provider that reports an unverified email is rejected
      with "The sign-in provider has not verified this email address."; no
      account created or linked (this includes a Google account whose
      sign-in address Google reports as unverified).
- [ ] With `ECONUMO_ALLOW_REGISTRATION=false` (separate boot) and no matching
      account: sign-in via a provider shows "Registration is disabled on this
      server. Sign in with an existing account first."
- [ ] Cancelling at the provider (deny consent / close the flow) returns to
      Econumo showing "Sign-in was cancelled."
- [ ] Password reset is a full reclaim: on an account with an open session, a
      personal access token and two linked providers (one whose provider email
      matches the account's, one whose does not), completing "Forgot password"
      signs the session out, makes the token stop authenticating, removes the
      provider with the different email from Settings → Profile → Linked
      accounts, and keeps the matching one. A provider sign-in started just
      before the reset can no longer be completed afterwards (the returning
      browser lands on the login page with an error instead of a session), and
      a pending email change is cancelled. A provider sign-in that was already
      mid-flight when the reset landed cannot be completed either — finishing
      it returns the sign-in error rather than a session. An email change that
      was pending (code sent but not yet confirmed) can no longer be confirmed
      after the reset, even if the confirmation was already in flight — it
      reports "The confirmation code is not valid." and the account keeps its
      own address. The recovery dialog says so before the reset is submitted.
      CLI `user:change-password <email> <new>` performs the same reclaim
      (sessions, tokens, foreign identity, pending grants).
- [ ] A reset code is single-use and only the newest one works: request
      "Forgot password" twice and the FIRST emailed code is refused with
      "Reset password error" (the second one still works); after a reset
      completes, submitting that same code again is refused the same way and
      the password stays the one the completed reset set.
- [ ] A provider-created (passwordless) account using Settings → Profile →
      "Set a password" keeps its linked provider through that flow — it is the
      same reset endpoint, and the provider vouches for the account's address.
- [ ] Linking from Settings completes only in the browser that started it:
      start the link in one browser, then open the returned Econumo callback
      URL in a DIFFERENT browser signed in as another user — that user's
      Sign-in methods page shows an error and gains NO identity, and the
      provider account stays unlinked everywhere.
- [ ] A FAILED link from Settings (e.g. linking a provider account already
      linked to another Econumo user) returns to Settings → Profile → Linked
      accounts with the error banner there ("This external account is already
      linked to another Econumo account."), not to the login page; the banner
      does not survive a reload.
- [ ] RP-initiated logout (custom OIDC slot with an end-session endpoint):
      logging out redirects through the provider and back to `/login`.
- [ ] Logging out of a Google/Apple session ends
      the Econumo session and lands on `/login` with no interstitial notice —
      those providers publish no end-session endpoint, so there is no IdP
      redirect and nothing to confirm.
- [ ] Web: with a custom backend selected (different origin than the page),
      no provider buttons are shown.
- [ ] Web: with a custom backend selected (different origin than the page),
      Settings → Profile → Sign-in methods shows the linked list but offers no
      Link buttons.
- [ ] `ECONUMO_PASSWORD_LOGIN=false` with NO provider configured: the server
      refuses to start, naming `ECONUMO_PASSWORD_LOGIN`. A malformed value
      (e.g. `nope`) also fails at boot.
- [ ] 📱 `ECONUMO_PASSWORD_LOGIN=false` with a provider configured: `/login`
      shows only the provider buttons — no email/password fields, no "Sign
      in" or "Forgot password" buttons, no "or continue with" divider. With
      `ECONUMO_ALLOW_REGISTRATION=true` the Sign-up tab also shows only the
      provider buttons (plus the privacy note), and a first sign-in through the
      provider creates the account; with it `false` the Sign-up tab stays
      disabled.
- [ ] `ECONUMO_PASSWORD_LOGIN=false`: calling `login-user`, `register-user`,
      `remind-password`, `reset-password` or `update-password` directly returns
      400 "Password sign-in is disabled" (localized); existing sessions and
      personal access tokens keep working.
- [ ] `ECONUMO_PASSWORD_LOGIN=false`: Settings → Profile shows neither "Change
      password" nor "Set a password"; on Sign-in methods an account with one
      linked provider cannot unlink it ("This is your only sign-in method, so
      it cannot be unlinked."), even if it has a password.
- [ ] `ECONUMO_PASSWORD_LOGIN=false`: a provider sign-in whose email matches an
      account WITH a password is still refused, now with "An account with this
      email address already exists and can't be linked automatically. Contact
      your administrator." An account that linked the provider while passwords
      were on signs in through it normally.
- [ ] Web, `ECONUMO_PASSWORD_LOGIN=false` with a custom backend selected on a
      different origin: the password form is shown again (the provider buttons
      are not), since the serving instance's setting says nothing about that
      backend.
- [ ] A deleted account that had full access with no end date: registering
      again with the same email and confirming the address gives full access
      with no end date again; a second new account on that address later does
      not.

## 3. Onboarding (fresh user)

- [ ] 📱 A fresh user lands on Getting started at `/` (on a phone too, instead
      of the nav list). Desktop shows a horizontal stepper (Categories, Accounts,
      Budget & plan, plus Apps when an official app is offered, Notifications on a phone only and
      Connect when it has something to offer; there is no Import and no Add-to-home-screen step): done steps are filled
      with ✓, skipped ones dashed, the selected one outlined. A phone shows
      "Getting started · N of M" over a segmented bar.
- [ ] The stepper shows no focus outline after page load or a click; Tab
      onto a step shows a focus ring.
- [ ] Clicking an open or skipped step (or its bar segment on a phone) opens
      it; Save and continue or Skip on a step moves to the next open step after it, and
      the stepper shows the new state. A done step is read-only: it keeps its
      ✓, shows no hover, cannot be opened (clicking or tapping it changes
      nothing) and is still announced as done.
- [ ] On Budget & plan, "Add categories" / "Add an account" open the
      Categories / Accounts step while it is open or skipped, and the
      Categories / Accounts settings page once that step is done.
- [ ] A freshly registered user's answers are saved: after
      Save and continue on Categories and Accounts, a reload keeps those steps checked
      and opens Budget & plan; finishing it completes onboarding.
- [ ] A reload on Categories, Accounts or Budget & plan before Save and continue
      brings back exactly what was typed or arranged: on Categories the order
      after a drag, renamed, removed (all of them included) and added rows,
      text left in "Add your own", icon picks and Archive / Restore on existing
      categories; on Accounts typed rows (a blank one included), raw balance
      text, a removed Cash row staying removed, currency and icon picks,
      balances typed into existing accounts and Archive / Restore; on Budget &
      plan the typed amounts, cleared and zeroed ones included. Save and
      continue after the reload creates every row once (also after a save that
      failed, then a reload and a retry). Completing onboarding or signing out
      clears what was kept; another user signing in on the same browser starts
      from the defaults.
- [ ] 📱 A screen reader announces the page heading "Getting started" and each
      step with its state ("Categories, done", "Accounts, skipped"); each phone
      bar segment is a comfortable (24px tall) tap target.
- [ ] Answering the last open step completes onboarding and lands on the
      Plan (`/plan`); the sidebar onboarding link disappears; `/` now renders
      the budget (and on a phone the nav list again).
- [ ] "Complete setup" (top right) skips every open step, completes
      onboarding and lands on the Plan (`/plan`).
- [ ] A user whose every visible step is already done or skipped (answered
      on another device) is completed on arrival and lands on `/plan`; if
      that request fails, the error shows with a Finish button that retries.
- [ ] 📱 On a phone, finishing onboarding (any of the ways above that lands
      on the Plan) lands on the account list (`/`) instead, with or without
      a budget; the Connect step's settings links still open their page.
- [ ] 📱 The Plan/Budget "no budget yet" screen on a phone has a back button
      (top left) that opens the account list.
- [ ] 📱 On a phone, the menu button at the top left of Getting started opens
      the navigation list (Settings, accounts, logout reachable) without
      completing onboarding; its "Getting started" link returns to the page.
- [ ] With both import providers off, Getting started still opens at once
      (no wait on the failing import-source request).
- [ ] 📱 While onboarding is incomplete neither the "Econumo works best as an
      app" banner nor the one-time install popup appears in the app; both
      appear once onboarding is completed, except that a phone which skipped
      the Notifications step (in the browser or in the installed app) never gets the install popup
      (the banner still appears).
- [ ] The main button on Categories, Accounts and Plan reads "Save and continue"
      (translated), whether or not anything changed.
- [ ] Every step's skip button reads "Skip" (Plan and Notifications included, translated).
- [ ] 📱 The step's buttons stay visible at the bottom while a long list
      scrolls (Categories with every default row, a long Plan): the bar sits
      on the page background with a thin top border only while rows run
      under it, the last row is never hidden behind it, on an iPhone it clears
      the home indicator, focusing a balance or plan input near the bottom
      (with the keyboard open) scrolls it into view above the bar, and on a
      desktop dragging a category to the bottom of the list still works.
- [ ] Skip on Categories or Accounts creates nothing; Save and continue on Categories
      creates every category still listed (in the listed order), Save and continue on Accounts only the new
      accounts (and sets the main currency and visible currencies). Each Save and continue
      sends one request (Network tab: `onboarding/save-categories` /
      `save-accounts`); a user who already has categories or accounts can
      Continue without adding any. The budget is created by whichever of the
      two steps comes second with an account present (over every own account),
      and not at all while the user has no account.
- [ ] Categories: one card per type, a trash button on the right of each new
      row ("Remove {name}" for a screen reader), an "Add your own" row at the
      end. On a fresh account every default is listed; the trash button drops
      a row from the list, and a removed name typed again under "Add your own"
      comes back as a normal row. Save and continue is disabled only when no category
      would be left at all (every row archived or removed and nothing new).
      Categories the user already has (after an import) are listed with their
      name read-only (no trash button, no checkbox), a tappable icon ("Change
      icon") that opens the icon picker, and an Archive button
      ("Archive {name}"; icon only on a phone, "Archive" next to it from a
      tablet width up); archived ones (also the user's earlier archived
      categories) read muted, "Archived" next to the name from a tablet width,
      with a "Restore" button. Then no defaults are offered; defaults named
      like any category the user has, archived ones included, are not offered
      either. Typing the name of an archived category under "Add your own"
      (or renaming a new row to it) restores that category instead of adding
      a duplicate. Save and continue sends `archive`/`restore` in `save-categories` only for
      the rows flipped against the server (flipping a row twice sends
      nothing); after it the archived ones are gone from the category pickers
      and restored ones are back. An icon picked for an existing category goes
      out as `icons` (only when it differs from the server's) and shows on the
      Categories settings page after Save and continue and a reload; an
      archived row's icon is not tappable, and archiving a row drops its pick.
      The defaults are, for
      expenses, Groceries, Housing, Utilities, Transport, Eating out, Health,
      Shopping, Entertainment, Kids, Pets, Subscriptions and, for income,
      Salary, Bonus, Other income (translated in every UI language).
- [ ] 📱 In dark mode the Getting started page scrolls with a thin, dark
      scrollbar (no bright default one), and the list has no scroll box of
      its own.
- [ ] Categories on a desktop width: each row has a drag handle, and dragging
      (or focusing the handle, Space, arrow keys, Space) reorders rows within
      Expenses or Income, existing read-only categories included; a row never
      moves to the other card. After Save and continue the Categories settings page
      lists them in that order; a reload before Save and continue keeps the order.
      On a phone or tablet width there are no handles.
- [ ] Accounts: one card of compact rows (icon, name, balance, currency chip,
      and on a new row an ✕ that removes it), with no label under the name and
      no savings switch or details expander (a cash-like name picks the cash
      icon; a savings-like name picks nothing special, and no icon makes the
      account a savings account); tapping a new row's icon opens the icon picker, the chosen icon is kept when the name changes and is
      used for the created account; "Add account" adds a row. Accounts the user
      already has are listed first with their name locked and their icon,
      balance and currency editable (tapping the icon opens the icon picker;
      the pick goes out as `icons` in `save-accounts` and shows on Accounts
      after Save and continue, also when the same account's currency or
      balance changed; an archived account's icon is not tappable), each with
      an Archive button (an archive box; "Archive" next to
      it from a tablet width up); an archived one (also an account already in
      a hidden folder) reads muted with "Archived" instead of its balance and
      a Restore button. Save and continue sends `hide`/`unhide` in `save-accounts`
      for the flipped rows only: an archived account then sits in the hidden
      "Archive" folder (translated) and is gone from the budget (unless it has
      history in an earlier month, then it stays a member); a shown one moves
      back to a visible folder and into the budget. New and shown accounts go to the first
      visible folder that does not hold only apps, e.g. with a folder "Tools" that holds
      one app above "Bank" to "Bank"; with no such folder (only "Tools" left, or every other folder hidden) a hidden "General" is
      shown again and takes them, and without one a new "General" is made ("General 2" when the
      folder of that name holds only apps). Save and continue is disabled while
      every account is archived and no new row has a name. A user with no accounts starts with one row named "Cash" (cash
      icon, blank balance saved as 0, the default currency) that
      can be renamed or removed like any row; a user who already has accounts,
      or resumes a draft with rows, gets no Cash row. Each row's currency chip
      changes that row only: with several rows, picking a currency on the
      first one leaves the other rows and the "· Main" chip unchanged. Under the Currencies
      label a hint reads "Select the currencies you use most often. You can
      add more later in Settings." above the currency chips. No note about missing exchange rates appears.
- [ ] 📱 Accounts after a CSV import (accounts arrive in the currency picked
      in the import wizard): an existing, shown account's currency chip is tappable and
      opens the currency list, and its balance is an input prefilled with the
      current balance (to the currency's decimals, in the UI language's
      number format); its name stays read-only and an archived one shows
      "Archived" with no chip or input. Changing any row's currency, the first
      included, moves only that row: other accounts, new rows and the main
      currency stay as they were (a currency no longer used by any account
      stays in the chips; "+ Add account" starts a row in the main currency).
      Save and continue sends the changed existing accounts as
      `currencies` and edited balances as `balances` in `save-accounts`:
      afterwards they show the new currency on Accounts, an untouched balance
      unchanged with no correction, an edited one at the typed amount with one
      "Balance adjustment" transaction dated today; an unreadable balance shows
      the error and blocks Save and continue. The budget the import created (nothing
      planned, not shared) switches to the main currency; a budget that has a
      plan, or is shared with someone (also a pending invite), keeps its
      currency.
- [ ] 📱 Accounts layout: on a phone and on a desktop the balance inputs,
      currency chips and the trailing Archive / ✕ buttons line up in columns
      across existing and new rows. Existing rows' toggle reads "Archive"
      (an archive-box icon; the word from a tablet width up) and "Restore" on
      an archived row; there is no hint line under the list.
- [ ] 📱 Currencies block: under the hint one wrapping row of chips, the main
      currency first (filled, star, "· Main"), then the other selected
      currencies (outlined), then "+ Add currency", and under them "Tap a
      currency to make it main or remove it." Tapping the main chip opens the
      full searchable currency list: the pick becomes main and is added to the
      chips, the old main stays. Tapping another chip opens a menu with "Make
      main" and "Remove"; Remove is missing for a currency a listed account
      uses. "+ Add currency" adds a chip and leaves the main currency alone.
      Both lists also offer currencies hidden in Settings → Currencies (but
      no deleted one); a hidden one picked here is visible again after Save
      and continue.
- [ ] 📱 On a fresh database with no `OPEN_EXCHANGE_RATES_TOKEN` (and in the
      desktop app), "+ Add currency" lists the world's currencies (EUR, GBP,
      JPY and the rest, about 170), not only USD; none has to be created by
      hand first.
- [ ] 📱 Plan step: every category row shows its currency code next to the
      amount (the budget's, or the element's own currency).
- [ ] Default names follow the UI language: switching the language on
      Categories or Accounts (or reloading in another language mid-flow)
      re-labels the default categories and the Cash row that were not
      renamed, and Save and continue creates them in that language; a renamed row
      keeps the typed name; categories and accounts that already exist keep
      their stored names.
- [ ] Accounts skipped, then opened again after Budget & plan: a new account
      joins the budget at once: without AI as an everyday account, whatever
      its name or icon; with AI (`ECONUMO_AI_DSN` set with a `decision_model`) it turns into a savings
      account a few seconds later when the AI judges it one (e.g. "Emergency
      fund"; reload the budget to see it); the user's other accounts keep
      their budget membership and savings flags.
- [ ] 📱 Categories and Accounts render usably on a phone, tablet and desktop
      width (each account row stays on one line; no horizontal scroll;
      Save and continue and Skip reachable).
- [ ] 📱 "Import a file" link: on a desktop or tablet, Categories and Accounts each show a text link
      "Import a file" (under the intro text on a narrow window, beside the heading on a wide one, 44 px
      tap target; "Save and continue" stays primary); on a phone (iPhone, Android phone) neither step
      shows it (Settings → Data still imports there); there is no Import step. It opens the "Import transactions" wizard (§5, CSV import)
      over the step, and closing it returns to the same typed rows and scroll position. On a
      desktop, dropping a .csv or .xlsx on the wizard's area works as in Settings; another kind of
      file (an old .xls too) opens nothing and shows "Only CSV and Excel (.xlsx) files can be
      imported here." A successful import sends one `onboarding/finish-import` carrying
      `accountIds` (it creates the budget when the user has none), the step the link sits on stays
      open and the imported categories and accounts show in the step's review rows; the Network
      tab shows no `update-onboarding` carrying `import`.
- [ ] Import a file, budget membership: the FIRST finish-import, when the user has no budget yet,
      builds the budget over every visible account the user owns (accounts made earlier in Settings
      or by Apple Wallet included). Once a budget exists, only the accounts an upload created join it
      (finish-import `accountIds`): accounts the user already had stay out, and an account the import
      found by name is not added. Importing again later from Accounts (or Categories) adds that
      upload's new accounts to the same budget; the budget and the AI savings review are made
      once. An upload that created an account but landed no rows (every chunk failed, result dialog
      closed) is still finalised, so its account joins the budget; if that setup fails the line reads
      "Setting up your import didn't finish." (not "Transactions imported. Setup is incomplete."). A per-row
      import whose second new account fails to be created (server error on the second
      `create-account`) still finalises the first one: the Network tab shows a `finish-import` carrying
      that account's id, and it joins the budget. If that setup fails too and Import is pressed again
      once the server is back, the successful import's setup also clears the earlier failure (no
      "Setting up your import didn't finish." remains). With a read-only shared budget the import still finishes, its accounts stay outside the budget
      and no "Retry setup" appears.
- [ ] Import a file, finalising: while `finish-import` runs, the link is disabled and reads
      "Setting up your import…". If it fails (server stopped), "Transactions imported. Setup is
      incomplete." with "Retry setup" right beside it, and under them "If you complete setup now, the
      accounts from this file won't be added to your budget.", shows on every step (Categories, Accounts,
      Budget & plan, Notifications and Connect too, also after a reload): on Categories and Accounts as a
      full-width, left-aligned row under the heading and intro (the intro stays right under the heading);
      on the later steps below the step's content, just above its buttons, never above the heading. On a
      phone Retry setup has a 44 px tap area. A new upload is blocked until Retry setup succeeds, and
      retrying never uploads rows twice. Auto-completion waits for it, while the explicit "Complete
      setup" proceeds; if that Complete setup is refused, only its own Finish retry proceeds, and a step
      answered afterwards waits for the setup again. With onboarding open in two tabs, a setup
      failing (or still running) in one shows the same line in the other without a reload, and the
      other tab does not auto-complete meanwhile; once the first tab's retry lands, the line leaves
      both tabs. Close the first tab while its setup is still running: within about 30 seconds the
      other tab offers Retry setup, and retrying finishes the setup once.
- [ ] 📱 Import a file from Accounts with a typed, unsaved account of the same name (trimmed, case-insensitive
      match), e.g. type "Everyday card" with balance 100, then import a file into a new account named
      "everyday card": no duplicate account, one row, the typed balance wins with the note
      "Imported balance: {amount}". A typed currency different from the import's asks "Which currency is
      right?" with two chips labelled "EUR · you entered" and "USD · from file" (the codes in question) and
      "The amount stays {amount}." (no conversion of amounts); meanwhile the row's currency button reads
      "Choose currency", not either code (a screen reader reads "Choose currency for {name}", then
      "{code}, currency for {name}"), and Save and continue stays disabled until one is picked; the row
      then shows the chosen code and the balance field does not move. Emptying the balance makes the line
      read the imported balance that will be kept; an unreadable balance hides it. On a phone each chip is
      its own 44 px button; an untouched default currency or empty balance never overrides the imported one, nor
      does a balance typed and then cleared again (also after a failed Save and continue). An imported account
      that lands in a hidden folder takes over no row: the typed row stays a new account with its edits. A legacy
      imported balance of "0" against a typed balance asks "Which balance is right?".
- [ ] 📱 Import a file with a bank statement and NO accounts (e.g.
      `Buchungstag;Betrag;Verwendungszweck` with `03.11.2026;-12,50;REWE`,
      `05.11.2026;2.500,00;Gehalt`), from Accounts: the wizard opens on Account with "A new
      account" chosen (there is no "An account I already have"), the name EMPTY
      (placeholder "e.g. Everyday card"; the Account step shows its attention
      mark, the sidebar says "Name the new account" and Continue/Import are
      blocked until a name is typed) and the currency the user's currency;
      naming it and picking EUR, then importing, creates ONE account with
      that name in EUR (in a "General" folder) holding exactly the file's rows,
      2,487.50 here. Nothing is
      created before Import is pressed: closing the wizard earlier leaves no
      account. Choosing "Each row says which account" and a column, then
      taking that column for Category, and coming back to Account shows "A
      new account" chosen WITH its name and currency fields (attention mark
      until named).
- [ ] Import a file, some rows not sent (stop the server while the second of
      two 500-row chunks uploads, then start it): the result dialog shows
      "Import completed with errors" with the imported and failed counts and
      "Try the rest again"; pressing it (server up) sends only the failed
      chunk, the counts update, and the account holds every row once. While it
      runs the dialog cannot be closed (no ✕; Escape, an outside click or a
      swipe-down do nothing). Rows the
      wizard skipped are listed with their reason and row number, never
      re-sent. With every other step already done or skipped, the result dialog still shows and
      Getting started completes (landing on the Plan) only after it is closed and finalisation has succeeded.
- [ ] While onboarding is in progress, a CSV import from Settings → Data also
      finalises through `finish-import` (the budget appears and,
      with AI, icons arrive); it shows "Retry setup" on failure like the link does.
- [ ] With AI (`ECONUMO_AI_DSN` set with a `decision_model`), after an import the imported categories
      and accounts get matching icons later without a reload (the review
      screens refetch about 10 s, 30 s and 90 s after the import, also when
      onboarding was completed meanwhile; without AI there are no such
      refetches), the
      budget the import created flags the accounts the AI judges savings, and
      an icon the user changed meanwhile is kept. Without AI the icons stay
      as imported. The accounts the CSV wizard makes itself (A new account,
      or one per name in an account column) are created with the icon the AI
      suggests for their name and currency, already on the first refetch;
      without AI, offline, or with the AI option off they are created on the
      empty ring, and a failing or slow suggestion still creates the account
      (on the ring) and the import goes ahead.
- [ ] With AI (needs `decision_model`), importing categories that would fit
      the same icon (e.g. Groceries and Supermarket, Cafe and Coffee) gives
      each a different icon, and none takes an icon another category of the
      user already shows; one with no other fitting icon keeps the empty ring.
      Accounts may share an icon (Visa, Mastercard and Amex can all show the
      credit card).
- [ ] With AI, on the Categories step with several typed rows, each name is
      asked about once: picking or applying an icon on one row does not make
      the other rows ask again (server log: one `suggest-icon` with outcome
      `suggested`/`none` per name, later ones `cached` or none at all), and a
      row with no suggestion keeps the empty ring.
- [ ] With AI (needs `decision_model`; a chat-only DSN gives no icons), typing a category name on the Categories step (a new row, or
      a renamed default) changes the row's icon to a matching one about a
      second after typing pauses; the same for a new or renamed account row on
      Accounts. An untouched default category (Groceries, ...) and the
      untouched Cash row keep theirs; once the user picks an icon, typing
      never changes it again. After Save and continue no icon of these rows
      changes any more. Without AI, or with the Profile's "Use AI features"
      or "Suggest icons" switch off, no icon changes while typing (and no inline-created
      category gets one).
- [ ] With AI (needs `decision_model`), the New category and New account dialogs pick a matching icon
      as the name is typed, until the user picks one; editing an existing
      category or account never changes its icon. Typing fast or a slow
      provider shows no error.
- [ ] With AI (needs `decision_model`), typing a category name (New category
      dialog, onboarding's Categories step) never suggests an icon another
      non-archived category of the user already shows (e.g. with Groceries on
      the shopping cart, typing "Supermarket" gets a different icon or keeps
      the empty ring); the icon of an already archived category, or that of a category of
      another owner seen through a shared account, may be suggested. On the
      Categories step a category restored there counts as live (its icon is
      not suggested); one archived on that step still counts until the step is
      saved. Two rows
      typed on the Categories step (e.g. "Mortgage" and "Rent") end on
      different icons and then stop changing; a row renamed away from its
      suggestion whose old icon another row shows by now gets the empty ring.
      The New envelope dialog suggests
      an icon as the name is typed (once the budget's plan has loaded) and avoids the icons of the budget's other
      envelopes, income envelopes included, though it may take one a category
      uses; typing an account name may suggest an icon another account already
      shows.
- [ ] With AI, a category created inline from the transaction dialog's
      category picker ("Create Mortgage") saves at once with the empty-ring placeholder
      and, within about 15 s, shows a matching icon in the picker and the
      category list without a reload (the server picks it; the app makes no
      `suggest-icon` or `apply-suggested-icon` request for it); if its icon was changed in the
      meantime (here or on another device), that icon stays, and a rename
      made meanwhile is kept. Without AI, or with "Suggest icons" off, it keeps the placeholder.
- [ ] With AI (needs `decision_model`) and "Suggest icons" on, the server
      gives a category, account or envelope created on the empty ring an icon
      a few seconds after the create, whichever client made it: the New
      category / New account / New envelope dialog saved before its preview
      arrived (the list shows the icon about 15 s later without a reload), an
      MCP `create_category` without an icon, `create_account` without an
      icon, `create_envelope` with `radio_button_unchecked`, and rows left on
      the ring on onboarding's Categories and Accounts steps (one AI request
      per step), and a category a CSV import creates for a partner whose
      shared account it imports into (asked under the partner's settings). A category never gets an icon another live category of its
      owner shows, an envelope none another live envelope of the same budget
      shows (another budget's may), an account may share one. An icon picked
      before the answer arrives (here or on another device) stays, and an
      item created with a chosen icon is never asked about. With "Suggest
      icons" or "Use AI features" off, read-only access, or no decision model,
      new items keep the ring and no AI request is made (server log:
      `new item icons` lines only on failure, with ids and `err_type`).
- [ ] With AI, a name that got a suggested icon and is then renamed to
      something with no match (e.g. "Rent" -> "Xyz") goes back to the
      empty-ring placeholder instead of keeping the old suggestion.
- [ ] 📱 A readonly (lapsed trial) user gets no AI on a server with AI: the New category and
      New account dialogs keep the empty-ring placeholder while a name is typed, and Settings > Profile
      still shows their AI switch as they left it. After access is restored (`user:set-access`),
      icons are suggested again and any Suggested rules they had come back in the Inbox.
- [ ] 📱 A new category, envelope or account starts with the empty-ring
      placeholder icon, never a house, star or card: the New category, New
      envelope and New account dialogs, a new row on onboarding's Categories
      and Accounts steps, a category created inline from a picker, a category
      created through the API or MCP without an icon, an account created
      through MCP without an icon, and the categories and
      accounts a CSV import creates. With AI the ring then changes to a
      suggested icon (the CSV wizard's own new accounts are created with it
      straight away); items still on an old default (star, local_offer,
      category, wallet) keep it and are not repainted.
- [ ] 📱 The icon picker (New category, New envelope, New account, edit
      dialogs) offers 256 icons, the empty ring last. It lists the new money
      and everyday icons (e.g. atm, contactless, request_quote, show_chart,
      send_money, storefront, medication, dentistry, liquor, work,
      car_crash, plumbing, cleaning_services, content_cut, stroller, gavel,
      card_giftcard, camping) and no longer lists change_history,
      fingerprint, assistant_navigation, functions, not_listed_location,
      my_location, near_me, navigation, time_to_leave, mode_edit,
      sports_kabaddi, nor the 37 removed in the rebalance (e.g.
      sports_volleyball, kayaking, surfing, snowmobile, mood, android, mouse,
      print, layers, tag, alarm, castle, factory, mic, soup_kitchen); an
      account or category that already uses one of them still shows it, and
      tags keep their tag icon.
- [ ] Onboarding never creates debts, with or without AI: after an import or
      after planning a loan category (e.g. "Mortgage") on Budget & plan, the
      budget shows no debt line and the Debts list stays empty.
- [ ] With AI, a CSV import from Settings → Data AFTER onboarding (onboarding
      completed) that creates a new account and new categories: about 30-110 s
      later they get matching icons without a reload (a file large enough to be
      sent in several requests still sends ONE categories and ONE accounts
      request, about 15 s after its last request); categories and accounts
      that existed before the import keep their icons, and so does an icon the
      user changed meanwhile. An import that creates nothing new sends no AI
      request. With the Profile's "Use AI features" switch off (or without AI on
      the server) the icons stay as imported and no refetches run; with only
      "Suggest icons" off the icons stay as imported too.
- [ ] Steps per device: the Notifications step is listed on a phone only (never on desktop, even
      while a hand-off is pending); there is no Install step on any device. On
      an iPhone or Mac, or when a bridge offers a bank (https or localhost), or with an MCP address (https
      `ECONUMO_URL`), the last step is "Connect your accounts"; with none of the three it is left
      out. It shows a card per option: Apple Wallet (iPhone/Mac only) with a
      line of text and a "Set up Apple Wallet" link; "Your bank" with the names of up to three banks or services this
      server offers ("…" when there are more) and "Find your bank", which opens Settings → Automatic import; AI assistants with the MCP address and a Copy button
      (no link). The page's top-right "Complete setup" is hidden on this step; the step's own
      "Complete setup" marks Connect done, skips every other open step, completes onboarding and
      opens the Plan. Having any import source ticks Connect. A user who answered the former
      Apple Wallet step sees Connect with that answer. When Categories and Accounts are both done,
      a "Set up Apple Wallet" or "Find your bank" link first skips every other open step and completes onboarding, then opens
      that settings page (not `/plan`); otherwise it only opens the page. If completing fails,
      the error shows, nothing navigates, and Finish then
      opens that settings page. Offline, both links (and the step's "Complete setup") are
      disabled.
- [ ] 📱 Apps step (needs `ECONUMO_APPS=true` and an official app registered with `app:register ...
      --app-url` that the new user does not have yet): it comes right after Budget & plan, titled "Add apps", and lists
      each official app the user has not installed (logo, name, description) with Install. Install
      (one `apps/install-app` with the app's `id`) turns the row's button into "✓ Installed" in place,
      the app's launcher appears in the sidebar in the group "Apps" after the account folders, and
      the step stays even when no app is left to install. Continue marks the step done, Skip skips it, both move on to the next step. Offline,
      Install, Skip and Continue are disabled; a read-only account installs the same way. The step is absent with apps
      off (also after it was answered), with no official app, when every official app is already
      installed (by the user or by `app:install`) or may not open on this server, and when the app
      list fails to load; Getting started still opens at once then, and a list that loads later
      does not add the step during that visit.
- [ ] 📱 Notifications step, iPhone Safari (a normal tab, not yet installed): one stepper segment for
      both screens. Screen 1: heading "Install Econumo", "Install the app so Econumo can remind you in the
      evening to record the day's spending. You'll choose whether to turn the reminder on next.", the Share → Add to Home Screen steps inline (with "If you see “Open as Web App”, keep it
      on."), then one closing line "Once installed, open Econumo from your Home Screen to continue. If
      asked, sign in with the same account." (no separate "Already installed?" line). Install instructions
      appear only after the hand-off is recorded (`set-notifications-step` `handoff`); if that write fails,
      Retry and Skip are offered. Tapping "Done" does not mark the step done. On every Notifications
      screen of a phone the Skip / primary buttons sit at the bottom of the screen, however short the
      text (on long screens they stay pinned while the text scrolls).
- [ ] 📱 Notifications step, iPhone installed app: open the Home Screen icon (sign in if asked); Getting started
      resumes on the Notifications step even if earlier steps are open. Screen 2: "Get a daily reminder", "On days
      with no new transactions, we'll remind you after {time} here and anywhere else you get Econumo
      notifications." and "This phone will get your other Econumo notifications too, such as low-balance
      warnings." Tapping "Turn on daily reminder" shows the system permission prompt right on the tap;
      after Allow, one `onboarding/turn-on-reminder` saves the reminder (the Settings notification sheet shows
      Daily reminder on, this device's Push on) and the step is done. If the save fails, only the save is
      retried ("Couldn't save your choice. Try again."). "Skip" sends `set-notifications-step` `skipped`;
      a skipped Notifications step is then locked in the stepper like a done one (tapping it opens
      nothing, the installed app does not resume on it) and the reminder is turned on from Settings.
- [ ] 📱 Notifications step, Android Chrome: while the browser's install prompt is available the primary
      button is "Install app" (accepting it does not mark the step done); without it (Firefox, a dismissed
      one-shot prompt) the menu steps show instead. After the install (`appinstalled`) the step reads
      "Installed. Open Econumo from your home screen." and the installed app resumes on screen 2.
- [ ] 📱 Notifications step, permission outcomes: Block on the system prompt shows "Notifications are
      blocked on this phone", primary "Continue" (finishes the step with nothing turned on) and
      "How to allow notifications" (a 44 px tap area on a phone; the iOS or Android Settings steps, then
      "Then come back to Econumo to finish setting up this phone."). After allowing notifications in the
      system Settings and coming back to the app, the step offers its action again ("Turn on daily
      reminder", or "Notify this phone" when the reminder is already on) without a reload; only tapping it
      asks for permission. "Continue" stays available while blocked. A prompt dismissed without
      choosing offers "Try again" (not the blocked screen). A failed capability check or enrolment shows
      "Try again" and "Continue", and onboarding never waits indefinitely on it. In the installed app,
      a failed `notification/get-settings` read (server error) shows the same "Try again" and "Continue"
      (never a pulsing placeholder for the reminder time); Try again with the server back shows the
      step with its time.
- [ ] 📱 Notifications step, already on: with push already on for this phone and the reminder off, the same
      screen turns the reminder on with one tap and no permission prompt; with the reminder already on
      (set on another device) but no push on this phone the screen says "Your daily reminder is already on.
      Add this phone to receive it here." and the button reads "Notify this phone"; with both
      already on and no hand-off pending the step is not listed at all and nothing is written; with both on
      and a pending hand-off, the installed app's step shows "Continue", whose tap sends
      `set-notifications-step` `done` (the reminder setting untouched). A user with no writable account sees
      "Reminders start when you add an account you can record transactions in."
- [ ] Notifications step on a desktop (hand-off pending from a phone, or marker only): the step is never
      listed; the page shows the heading "Finish on your phone" (normal weight), "Open Econumo from your
      phone's Home Screen to continue, or complete setup here." and a "Complete setup" button right there,
      and does not auto-complete. That button, the top-right "Complete setup" and the Connect step's
      "Complete setup" send
      `skipHandoff`, which clears the marker and completes onboarding. The marker alone never completes
      onboarding on any device.
- [ ] A stale desktop tab (onboarding looked finishable, but a phone recorded a hand-off meanwhile) whose
      completion the server refuses refetches the user and shows only the waiting state "Finish on your
      phone" (no error), finishes on its own once the phone answers the step,
      and Complete setup works from the refreshed state. `set-notifications-step`,
      `turn-on-reminder` and `finish-import` sent after onboarding was completed change nothing.
- [ ] An existing user who owns accounts (upgraded instance) is not sent to
      onboarding.
- [ ] 📱 Reloading mid-flow (or retrying after a failed request) resumes at the
      same step with the same rows and creates nothing twice. With the network
      cut (DevTools offline) Save and continue shows an error and stays on the step;
      back online, Save and continue again creates each row once; a step whose request
      landed but whose answer was lost shows done after the user reloads, and Save and continue
      on it moves on with the saved rows (no duplicates, no error).
- [ ] An invalid balance in a row with no name does not block Save and continue; Skip is
      disabled while a save is running.
- [ ] Balances follow the UI language: in English "2,500" saves 2500 and
      "2.50" saves 2.50; in German "2.500" saves 2500 and "2,50" saves 2.50;
      a mark that is not the language's own followed by exactly three digits
      (e.g. "2.500" in Russian) shows the "Enter a number" error.
- [ ] An account or category name shorter than 3 or longer than 64 characters
      shows the server's length message under the row once the field is left,
      and Save and continue stays disabled until it is fixed (or, for a new row,
      removed). In Chinese every default category saves without an error.
- [ ] 📱 Opening "Budget & plan" writes nothing: it plans the budget the
      Categories/Accounts steps created (over every own account; without AI
      none of them is savings, even one named "Savings" with the piggy-bank
      icon; with AI the Accounts step moves on without waiting for the AI, and
      a few seconds later the accounts it judges savings (e.g. "Tagesgeld" for
      a German user) become savings members, never accounts the user does not
      own; an AI failure or timeout leaves them all everyday), or the
      default/first budget the user already has (its savings flags are left
      alone). With no budget (Accounts skipped and no account) it says a budget
      needs an account and "Add an account" opens the Accounts step; Skip stays
      available.
- [ ] "Plan this month" lists an "Income · {month}" card (the user's own
      income categories, e.g. Salary right after Day 0) and an "Expenses ·
      {month}" card (own expense categories, not archived ones nor those inside
      an envelope), one amount per row, prefilled with this month's existing
      plan exactly as stored; a row with no plan is blank, not 0. With history
      (e.g. after an import) a blank row is then prefilled with the suggestion from the last
      three complete months (`onboarding/get-plan-suggestions`: only a
      category with transactions in at least 2 of those 3 months, the total
      divided by 3, rounded to the currency's digits, in the budget currency;
      counted over every account the user owns, so archiving the imported
      account on the Accounts step, or one deleted earlier, still leaves the
      suggestions, while a partner's shared account adds nothing);
      a stored plan is never replaced, and an amount typed (or a row cleared)
      before the suggestions arrive is kept. A prefilled amount is saved by
      "Save and continue" like a typed one; an archived category is never listed. The
      step reads "Enter rough planned amounts — you can adjust them later." and
      shows no "Planned X of Y" total.
- [ ] "Save and continue" on Plan writes only changed rows for this month in one request
      (`onboarding/save-plan`): a typed 0 is saved as a zero plan, a blank row
      is never written (clearing an existing plan here leaves it); the step is
      then marked done and the next open step opens. An unreadable or negative amount shows an inline error and
      disables "Save and continue"; "Skip" skips the step and writes nothing.
- [ ] Reusing a budget whose months start on another day (e.g. the 15th) plans
      that budget's current period: its month name heads the cards and the
      saved plan shows in that period on the budget page.
- [ ] A budget with no income or expense categories shows a hint and an "Add
      categories" button that opens the Categories step; "Save and continue" is
      disabled.
- [ ] 📱 The budget page never shows get-ready cards (an empty budget shows the
      normal table or the create-budget prompt), and the Inbox has no "Next
      steps" section, for a user still getting started or not.

## 4. Accounts & folders

- [ ] 📱 Create account from Settings → Accounts (and from the
      sidebar's "Add account", offered while no account shows there): name,
      starting balance (calculator input accepts a formula, e.g. `100+23.5`),
      currency, icon. Balance shows correctly in the sidebar and account page.
- [ ] 📱 First-account prompt: with no account, "Add account" shows at the top of the sidebar, also
      above an installed app. Hide every folder that holds an account: the prompt shows too (with
      the apps of visible folders under it); show one of them again and it goes.
- [ ] 📱 A new user with one installed app, no account and no folder: an account added from the prompt
      or from the empty Budget page lands in a new folder "General", above the group "Apps".
- [ ] 📱 A user with an own folder "Tools" first, holding only an app, and a folder "Bank" after it: an
      account added from the empty Budget page lands in "Bank"; with "Tools" the only folder, there.
- [ ] 📱 New account dialog: the balance field is empty with a grey `0`
      placeholder; typing `123` gives `123` (no leading `0`); leaving it empty
      creates the account with a 0 balance and no correction transaction.
- [ ] Starting balance creates a "correction"-style initial transaction dated
      now; account page shows it.
- [ ] Edit account: rename, change icon; balance edit creates a correction to
      match the new balance.
- [ ] 📱 Opening an existing account's settings on a phone focuses no field: the
      keyboard stays down until a field is tapped. A new account still opens with
      the cursor in Name.
- [ ] 📱 Account dialog (new and edit): a Type select after Currency offers Not set,
      Checking, Savings, Credit card (a new account starts on Not set); the Type card is
      as tall as the Currency card, on a desktop and on a phone, and a tap or click
      anywhere on it (label, padding) opens the picker. With a screen reader the phone's
      Type button reads "Type, Not set" (the label and the choice). Checking shows an
      optional "Overdraft limit" field and Credit card an optional "Credit limit" field,
      each carrying the account's currency code and no note under it.
      Not set and Savings show no limit field but the hint "You're warned when upcoming
      payments would leave the balance below 0." under Type.
      Saving a card with `2,000` stores 2000 (shown again on reopening); switching it to
      Savings removes the limit; a limit of `0` is kept as 0 and differs from an empty one.
- [ ] 📱 Account dialog: a limit with more than 8 decimals shows "Use at most 8 decimal
      places.", one of 100000000000 or more shows "Enter an amount below
      100,000,000,000.", and `-5`, `1-5` or `abc` show "Enter a number of zero or more,
      like 2000." under the field; nothing is saved and focus moves
      to the first field with an error. Offline the Update button is disabled and Enter
      saves nothing, also after the connection returns.
- [ ] Account dialog: a card whose stored limit reads back as 100000000000 (SQLite
      rounding 99999999999.99999999) can be renamed without a limit error, and the
      save leaves the limit as it was. On a desktop window 640px high the dialog fits
      the screen: its body scrolls and the Add/Update buttons stay visible.
- [ ] 📱 Phone home tiles: every account tile is the same fixed height. Under the name
      the balance reads in the regular text colour, a step larger than the name. The footer
      shows the account icon and, beside it, a credit card's limit like the account header,
      without the currency symbol: "limit 1K" (limit $1,000.00; a limit the short form
      would round reads in whole units, "limit 12,750"); over the limit "50.00 over limit"
      in a darker grey, with the amount positive; a checking account below 0
      "overdraft 500". With that text the type is not shown (the wording says it); without
      it the footer shows the type (Checking, Savings, Credit card; nothing for Not set).
      On a shared account the owner and members sit as small avatars at the bottom right
      (screen reader: "Shared account"). A 4px strip along the bottom edge fills with the
      share of the limit used: grey below 90%, amber from 90%, red over the limit. A card
      without a limit shows no limit and no strip. A checking account with an overdraft
      shows the overdraft and the strip only while its balance is below 0. A very long
      balance steps down to whole units, then to short amounts ("−$1.8M"), instead of
      being cut off; the footer text steps down on its own, so a shared account's avatars
      never shrink the balance, and only on the narrowest phone, beside several avatars,
      is the footer text cut with "…" (the full text on hover). A card exactly at its limit whose stored balance carries float noise
      (-1000.00000001) counts as 100% used, not over: an amber, not red, strip. No tile shows a warning icon.
- [ ] Desktop sidebar: a card with a limit names it as the phone tile does, without a
      currency symbol: "−$300.00 · limit 1K" (no "left" amount), with the part after the
      dot in a lighter grey than the balance; a checking account below 0 reads
      "−$200.00 · overdraft 500"; over the limit "−$1,050.00 · 50.00 over limit" in a
      slightly darker grey. On a narrow sidebar the part after the dot wraps under the
      balance as a whole and no amount is cut. No strip or extra icon is shown. On
      the selected (magenta) row both parts stay legible in white. The row's hover tooltip
      includes the text after the dot. Like the phone tile, a row without a limit line shows
      the type there instead ("$7.60 · Checking" for checking in the black, "· Savings", "·
      Credit card" for a card without a limit), never the type and the limit together; an
      account of type Not set shows only the balance.
- [ ] 📱 Account header: the name is a small uppercase line with a shared account's
      avatars beside it; the balance under it is the large number ("−$300.00"), in the
      regular text colour. Only an account with a limit or overdraft gets a muted line under
      the balance, joining the type and the limit with a dot, with no currency symbol:
      "Credit card · limit 13K", "Checking · overdraft 500" (also while the
      checking account is in the black). The limit is shortened only when nothing is
      lost (13,000 → "13K", 12,500 → "12.5K", in the app's language: "13 тыс."); otherwise
      it shows whole units ("limit 12,750") or, with cents, every decimal ("limit 2,500.50"). Past the limit the line reads "Credit card · 50.00
      over limit" (checking: "Checking · 100.00 over limit"). Savings, Not set and a card
      without a limit show no line, not even the type. On a narrow phone the line wraps
      between words. No bar is drawn in the header. A very
      long balance (−1,234,567,890.12345678) keeps every digit and steps down in size to
      fit; only on the narrowest phone is it cut with "…" (the full amount on hover), and
      it never runs under the settings button.
- [ ] 📱 Account page rows show the signed amount without the currency symbol
      ("−1,469.27", "+453.13"), for a currency written before the number (English
      (Canada)) and after it (Deutsch) alike; the header names the currency once. Global
      search, Inbox, recurring settings and report transaction lists keep the symbol on
      every row.
- [ ] 📱 Settings → Accounts: the second line of a row is the balance, then the limit
      whenever one is set, worded short like the home tiles: "−$300.00 · limit 1K" for a
      card (no "Credit card"), still "limit 1K" for a card past its limit (never "over
      limit"), "$50.00 · overdraft 500" for checking with an overdraft whether or not it is
      in use, "limit 0" for a card with a limit of 0; only the type for an account without
      a limit (card, checking, savings), and only the balance for Not set. The line never
      wraps: on a 320px phone a long limit or type is cut with an ellipsis, the balance never.
- [ ] 📱 Dark mode: the tile (left line, footer, strip colours), the sidebar line and the
      account header text are all legible, and the amber and red strips stand out from
      the tile background.
- [ ] 📱 No account surface (tile, sidebar, header, Settings list) shows a warning icon for
      an account near or over its limit; the state is told by words, and on tiles by the
      strip colour in addition.
- [ ] Create a second currency account (e.g. EUR): EUR is in the account
      dialog's currency list on a fresh database too (no OER token needed).
- [ ] Digital currency (self-hosted, OER token set): `currency:add ETH Ethereum 8`
      and `currency:add DOGE Dogecoin 8`, then `currency:update-rates` — both
      get a rate, show in the currency picker, and can be picked as the
      display currency in Settings → Profile.
- [ ] Folders: create, rename, collapse/expand, hide/show (hidden folder
      disappears from sidebar but its accounts stay reachable via settings and
      keep their transactions),
      delete — deleting a folder MOVES its accounts and apps into the first
      other visible folder (nothing is lost; with every other folder hidden, into
      the first of those); the first folder offers Delete only while it holds no
      account, the only folder never; reorder folders.
- [ ] 📱 Settings → Accounts lists accounts and installed apps mixed, in the sidebar's order. Move an
      account and an app by the grip, within a folder and into another one, with the mouse and by
      touch (the grip lifts at once, no long press): the row moves live, and the sidebar shows the
      new order at once and after a reload. A click on an app row opens that app's settings popup
      over this page (the address gets `?app=<id>`); the X, Escape and Back close it and leave
      you on Settings → Accounts, and Back once more leaves that page.
- [ ] Settings → Accounts by keyboard: Tab to a grip, Space lifts the row without moving it, each
      Up/Down moves it one place, across folder borders and past a folded folder, Space drops
      it there and the grip keeps the focus, Escape puts it back. The order persists after a reload.
- [ ] Settings → Accounts by keyboard with a screen reader: Space says "Lifted: Checklists, folder
      Everyday, position 2 of 5", each Up/Down the same without "Lifted:" and with the new folder and
      position, Space "Dropped: …" with the place the row landed at, Escape "Move cancelled: …" with
      the place it is back at. A row in the "Apps" group says "Apps" without the word "folder". No
      raw id is read out for an account or an app, and the texts are in the app's language.
- [ ] 📱 Settings → Accounts with more rows than fit on the screen: only the list scrolls. There is no
      second scrollbar, and the page header does not scroll away.
- [ ] 📱 Offline, the row grips in Settings → Accounts are greyed out and a press and hold in the
      sidebar lifts nothing (a tap still opens the row). While the previous move is being saved
      nothing lifts either, but the grips are not greyed out. A read-only account can move apps
      but not accounts, in both places.
- [ ] 📱 Sidebar, press and hold: hold an account or an app about half a second, by touch on a phone
      (tiles) and with the mouse on a desktop (rows). The row dims, a copy follows the pointer and a
      line, drawn above the copy, marks where it lands (between rows; left or right of a tile). A
      quick tap or click still opens it, a swipe still scrolls, holding near the top or bottom edge
      scrolls the list, and the click that ends the drag opens nothing. Dropped where it was, it
      sends no request.
- [ ] 📱 Sidebar, between folders: drop an app between two accounts of another folder, and an account
      into a folder that holds only apps: both stay there after a reload and on another device. Dropped
      on a folder's header, folded or not, the header lights up and the row goes to the folder's end.
      Over the empty space after a folder's last tile a line after that tile shows as well as the lit
      header; holding the last tile itself there shows neither. A folder's total counts accounts
      only, and one holding only apps shows no total.
- [ ] 📱 The group "Apps", in the sidebar and in Settings → Accounts: drag an app out of it into a
      folder, and back onto it (anywhere on the group; in the sidebar also while folded): the sidebar
      lights the group's header and shows no line, and after the drop the app stands at its old place in
      the group. An account held over the group, or an app moved within it, changes nothing and
      sends no request. Once its last app is in a folder the group is gone. In Settings → Accounts the
      arrow keys reach it as the last section, and one Up leaves it again.
- [ ] 📱 Settings → Accounts with small folders (1–3 accounts each and one
      empty folder): drag an account a row within its folder, then on into the
      neighbouring folder and hold it on the boundary — the row settles
      without the "Unexpected Application Error" (React #185) screen; dropping
      into the empty folder works; order persists after reload.
- [ ] Delete an account with transactions → confirm dialog; account disappears;
      its balance is zeroed by an automatic "Balance adjustment (account
      deleted)" correction; a budget that included it keeps the history
      (spent/budgeted-before figures unchanged).
- [ ] Account page 📱: transaction list groups by day, "today" anchor,
      future-dated (not-posted recurring) entries render above with markers;
      search filters the list; virtualized scroll stays smooth with 100+ rows
      (seed them via CSV import — a generated 100+-row file doubles as the
      import-at-scale test).
- [ ] Account page 📱: each day header shows the day's totals right after the date,
      in a lighter grey and without a currency symbol: spending ("−32.40"), then
      income ("+2,850.00"), a side with nothing left out. Dimmed
      rows (not posted, future) and transfers are not counted, so a day with only
      those shows no total. Hovering a figure names it ("Income", "Spent"). With
      search text the totals cover the matching rows; a row added, edited, deleted
      or dragged to another day updates them at once. On a 320 px phone amounts in the
      billions go to a second line under the day, never cut or off screen.
- [ ] Account page 📱: dragging the coins on the header divider scrolls the
      list through history; a date bubble follows the coins while dragging
      (below them on desktop, above them on a phone) and disappears on release.
      Releasing with the pointer still on the coins does not open the month
      picker, and hovering the coins shows nothing. A click/tap on the coins
      without dragging (or Enter when focused) opens the month picker.
- [ ] Not-posted recurring entries due today or overdue lead the "today" group,
      above today's real transactions, however far in the past they were due —
      so opening the account puts them first on screen. They stay dimmed with
      the red "not posted" note; templates due in the FUTURE keep their own day
      group above the fold. With no transactions today at all, the pinned rows
      still open a "today" group of their own.
- [ ] Mobile: FAB adds a transaction; row tap opens the preview bottom sheet.
- [ ] 📱 Preview headline on a 320 px phone: an amount in the billions (e.g.
      +1 500 000 000,00 IDR) and its Make recurring button, or the recurring
      glyph of a posted transaction, stay inside the sheet's side padding. The
      amount first gets smaller; if it still does not fit, the button moves
      under it. At 360 px and on desktop an ordinary amount looks as before.
- [ ] Account page, desktop: hovering a transaction row shows a grip left of
      its icon, level with the icon's middle (no grip without hover, none on not-posted recurring rows,
      none while the search box has text, none on an account shared with you
      as guest). Dragging the grip (or the space just around it) moves the row
      within its day; dragging the icon or anywhere else in the row with the
      mouse moves nothing; the new order
      survives a reload and shows the same on another device and for a
      partner sharing the account. The preview dialog still shows the time
      originally entered.
- [ ] Account page 📱: press and hold a row for about half a second to lift it,
      then drag; a quick tap still opens the preview, a quick swipe still
      scrolls, and a long press shows no text-selection or callout menu (iOS
      home-screen app). Dragging near the top/bottom edge scrolls the list.
- [ ] Account page on an iPad in landscape (desktop layout): no grip shows; a
      long press on a row lifts it, a tap opens the preview, a swipe scrolls.
- [ ] Account page in a narrow desktop browser window (phone layout): press and
      hold a row with the mouse for about half a second, then drag; a plain
      click still opens the preview.
- [ ] CSV import whose Category, Payee or Tags & labels step uses a column as
      Category, Payee or Tag, naming a new one in different letter cases ("Snacks" on one row,
      "snacks" on a later one), creates it once, as first spelled; for a
      category the wizard's "Categories in your file" list has one "Snacks"
      row reading "New category".
- [ ] Account page 📱: dropping a row into another day's group moves it to that
      day (time of day kept, edit dialog shows the new date) at the drop
      position; while the row hovers another day, that day's header is
      highlighted. Account balances and budgets follow the new date.
- [ ] A transfer reordered on one account keeps its place on the other
      account's list; moved to another day, it lands at the top of that day on
      the other account.
- [ ] A transfer whose other account you cannot edit can be reordered within
      its day, but dropping it on another day snaps it back with "This
      transaction can't be moved to another day."
- [ ] Dropping a row under a transaction that another device meanwhile moved to
      another day or deleted snaps back with "This day changed meanwhile.
      Refresh and try again."; the list refreshes and the drag then works. A row
      merely added to that day elsewhere does not block the drop. Likewise a
      row another device moved to a different day (before this page synced) is
      not dragged back: the drop snaps back with the same message.
- [ ] Upgrading an instance with existing transactions keeps every account's
      list in exactly the same order as before the upgrade (boot log: "placed
      the transactions of N account(s)").
- [ ] New transactions (typed in, CSV import, Apple Wallet, recurring post) land
      at the top of their day; a CSV import shows a day's rows in file order.
      Budget drill-down lists show a day's transactions in the same order as
      the account page.

## 5. Transactions

- [ ] 📱 Create expense / income / transfer from the account page (its Add
      transaction button; on a phone its add button at the bottom) and through the
      reminder link `/?add=transaction` (opens an empty form with no default
      account; there is no global add button): date picker, amount (formula),
      category & payee selects with **create-on-type** inline creation, tags &
      labels chips, description.
- [ ] 📱 Add transaction, unsaved work: enter an amount or description, then Cancel
      or reload the page, and reopen Add transaction within 2 minutes: the form opens
      empty with a one-line suggestion naming the amount and account. Restore brings
      every field back; Cancel or Escape while it is still showing drops it and it is
      not offered again (a reload keeps it); typing into the empty form replaces it.
      Not offered after 2 minutes, after the transaction
      was added, after logout, when only the type, account or date were changed,
      or on Edit, posting a recurring payment or adding a queued import.
- [ ] 📱 On an account page, add an expense/income after picking a different
      account: a bottom "Switch to <account>" bar appears and opens that
      account. Adding to the open account shows no bar. A transfer shows the
      bar for its "To" account, also when it touches neither side of the open
      account (users usually act on the account that received the money); a
      transfer into the open account shows none.
- [ ] 📱 In Add/Edit transaction, click the calendar's month or year header to
      jump directly to a past or future month/year, then select a day. Browsing
      months/years leaves the transaction date unchanged until a day is selected;
      reopening the picker shows that selected month, and saving keeps the date.
- [ ] 📱 On phones, the date opens in a bottom sheet with large day, month/year
      and arrow targets. At 320px wide nothing overflows; Cancel, Escape or
      dismissing the sheet preserves the date and form edits. Picking a day
      returns to the transaction form with focus on the date button.
- [ ] 📱 Category / payee / tag pickers find an item when a letter is skipped
      ("grcries" → Groceries); a prefix match is listed before a match later
      in the name; typing a new name that only resembles an existing one still
      offers "Add «name»".
- [ ] 📱 Account / From / To pickers (transaction and recurring dialogs) find
      an account by name with a skipped letter ("eurstsh" → Euro Stash), and
      typing digits of a balance (e.g. "2000") matches no account. The same
      skip-tolerant, closest-first search works in the currency picker (by
      name, code or symbol), the envelope category picker, the budget accounts
      field and the Merge dialog.
- [ ] Cross-currency transfer (USD account → EUR account) asks for both
      amounts; both accounts' balances update by their respective amounts.
- [ ] Same-currency transfer: single amount; swap from/to button works.
- [ ] With only one account you can add transactions to (accounts in hidden
      folders and read-only shared ones don't count), the Transfer type is
      greyed out and cannot be selected, in Add and in Edit; editing an existing
      transfer keeps it, even after switching to another type and back.
- [ ] 📱 Account pickers in Add/Edit transaction and recurring transaction (From
      and To included) leave out accounts in hidden folders until the search has
      3 or more characters; then they appear with an eye-off icon and "Hidden
      folder" (a shorter name is found by typing all of it). Editing one on a
      hidden-folder account still shows its name, with the eye-off icon in the
      field. A new form never defaults to a hidden-folder account, unless it was
      opened from that account's page; read-only accounts can't be picked.
- [ ] 📱 Settings → Recurring lists templates on hidden-folder accounts under their
      account, marked "Hidden folder", and they can be edited and deleted; a due
      payment on such an account does not appear in the Inbox or its badge.
- [ ] 📱 Transfer with no "To" account: Add/Update shows "Required field" under
      the To select and sends nothing; the API rejects the same body with a
      400 on `accountRecipientId` (create AND update).
- [ ] A legacy transfer row whose recipient is NULL (renders "[Hidden
      account]") still offers Delete from the row menu and the preview
      dialog, and deleting it restores the source balance.
- [ ] Desktop account page: a transfer whose other account the user cannot
      see (on a shared account, an account not shared with them; reads "Transfer from [Hidden account]") has no row
      menu, and its amount sits in the same column as the amounts of the rows
      that have one.
- [ ] A transfer between a shared account the user can add transactions to
      and an account shared with them read-only: the row has no menu, and in
      the preview dialog Edit, Delete and Make recurring are disabled. With
      "Manage transactions" on both accounts all three work.
- [ ] API: `delete-transaction` and `update-transaction` (to an expense too)
      on a transfer whose recipient account the caller cannot write to answer
      400 "This transaction is not available for this operation." and leave the
      transfer and both balances unchanged; so does `create-recurring-transaction`
      with it as `sourceTransactionId`.
- [ ] Edit a transaction (amount, category, date, account) → balances and
      budget figures update everywhere (sidebar, account header, budget table).
- [ ] Delete from row menu and from preview dialog → confirm → balance updates.
- [ ] A slow refresh does not undo a save 📱: hold the answer of `get-account-list` (a proxy or a
      local override; the "Slow 3G" throttle slows the save too), start a refresh from the sidebar sync
      button, add an expense of 5 to an account with a balance of 100, then let the held answer
      through. The account reads 95 and stays at 95, and `get-account-list` is requested once more;
      the browser's Network panel shows the held request as cancelled. Repeating the refresh while
      one is held cancels the held one too, so at most one is pending. Renaming or deleting an account during such a refresh stays as well.
- [ ] Preview dialog: read-only cards; when the caller lacks write access
      (a view-only share, see sharing suite) Edit, Delete and Make recurring
      are shown disabled (greyed, not hidden) and do nothing; with write access
      "make recurring" pre-fills the recurring dialog.
- [ ] 📱 Long multi-line note with links (over 255 characters, e.g. several
      pasted shop links on separate lines): saves on SQLite and PostgreSQL
      alike (no Internal Server Error, nothing in the Inbox's "Not saved"),
      and the same for a recurring payment's note. The account list shows at most two lines of it; the
      preview's Notes card shows each line as its own paragraph with a blank
      line between them (typed blank lines add no more), scrolls inside the card
      when taller than about 10 lines, and shows each link shortened
      (`amazon.ca/dp/B09HV6VS38`) as a tappable link opening the full
      address in a new tab.
- [ ] 📱 Notes cap (Add/Edit transaction and recurring payment): the Notes
      field grows to about 8 lines, then scrolls inside its card; typing or
      pasting stops at 2000 characters (a paste is cut there; an emoji counts
      as one), and a "1800 / 2000" style counter shows from 1800 characters.
      A new or changed note over 2000 characters sent by another client (API,
      MCP) is refused with "This value is too long." on description; a CSV
      import keeps the first 2000 characters of a longer note. A note already
      longer than 2000 (saved before the cap on SQLite) stays: editing other
      fields of that transaction or recurring payment saves, Apple Wallet /
      SimpleFIN updates of it still apply, and posting such a recurring payment
      keeps the first 2000 characters.
- [ ] Future-dated transaction shows above the "today" separator and does not
      count toward "balance as of end of today" — including one dated exactly
      00:00 tomorrow (SQLite AND PostgreSQL).
- [ ] An account holding one income of `123456789.01` shows exactly that balance
      in the sidebar and on the account page, with no extra decimals (SQLite AND
      PostgreSQL).
- [ ] Transaction list rows carry `isImported` (0/1) in the API response; an
      imported row shows the import glyph (tooltip "Imported"), hand-entered
      rows do not; the preview dialog of an imported row lists "Imported from"
      (source · card · merchant amount currency · posted time).
- [ ] **CSV import wizard** 📱 (Settings → Data → Import & export files → Import
      CSV, or Getting started's "Import a file" link): titled "Import transactions".
      On a desktop it is one wide dialog in two panes: on the left the title,
      the file (name and "N rows"; before a file "No file yet"), the
      steps Account, Date, Amount, Category, Description, Payee, Tags &
      labels, Check and import as a vertical list, and at the bottom "N
      transactions ready · M left out"; on the right "Step 2 of 8 · Date" ("of
      7" when Tags & labels is skipped), the step's question as a
      heading with ✕ at the dialog's top-right corner, its answers, and Back / Continue (Import on the last step;
      no Back on Account). Your file accepts a .csv picked or dropped; a file
      over 10 MB says "This file is larger than 10 MB", an empty one "This file
      is empty", a non-spreadsheet one "This file couldn't be read as a
      spreadsheet (CSV or Excel)", and each stays on Your file (the file step
      keeps "CSV" because banks name their export that way). No step body, question or step-list
      summary uses the words "column", "header", "mapping", "field" or "CSV",
      in any of the 11 languages. Answer first: a step with an answer (one an
      Econumo export or the AI gave, or one the user picked: Account's
      per-row option, Date, Amount, Category, Description, Payee, Tags &
      labels) opens on the
      answer as a settings-style row (a rounded box): the answer in plain words
      about the money — Date "Nov 3, 2026 · Nov 5, 2026 · Nov 7, 2026 …",
      Amount "−€12.50 · +€2,500.00 · −€4.99 …" (income green), Category
      "Strata · Interest · Car Insurance …", Description "REWE Markt Berlin ·
      Gehalt November · Spotify …", Payee "WealthSimple · ICBC · IFS Premium
      …", the per-row account
      "Your file names the account for each transaction", Tags & labels "We’ll
      also bring along:" with "Tag: … (from “tag”)" lines — with the
      file's own name in small grey text under it ("from “Buchungstag”") and a
      quiet "Change" on the right. Under the per-row account's row, a second
      answer row for the currency, then a small grey heading "Accounts in your
      file" over one line per account (no form fields): "WS Cash · 572
      transactions" on the left and "New account · CAD" with a quiet "Change
      currency" on the right, or "Your existing account · EUR" (the status
      drops under the name on a phone). The footer's primary button reads Continue on
      every step (Import on Check); over an answer it accepts it and
      goes to the next step (never an empty footer, also on Account). It is
      disabled on Account with no option answered and on Date or Amount with
      no part picked, and on Account with a new account still unnamed, until
      answered (pressing it right after typing a name goes on). A step with a complete answer opens on it, not its list:
      Amount the AI read opens on "−5.50 · +100.00 …" from “amount”. Open questions (date order, decimal separator, "How does
      your file write spending?", Labels' separator) and the grey
      skipped-rows notes stay visible under the answer. Change answers
      nothing. Change puts the choices IN PLACE of the answer row (the answer is not
      shown twice), with the question
      ("Which of these is the account?") and the short list; picking one
      (also the one already chosen) closes the list and shows the answer
      again. Money in and money out take two picks: the list stays open
      after the first and folds back to the answer after the second. Tags & labels
      take more than one pick: its list stays open, with a quiet "Done" that
      goes back to the answer. An opened list stays open when the step is left and opened
      again. A step with nothing to show (no answer, or values that read as
      nothing) opens on its choices with NO row selected ("none of these"
      included); picking one that reads shows the answer row. The choices are ONE rounded list with thin lines between rows (no
      grid of cards), on Account's per-row option, Date, Amount ("Which of
      these is money in?" / "…money out?" one under the other), Category,
      Description and Payee: each row is a radio led by its first values, written as
      dates or amounts where they read as such ("Nov 3, 2026 · Nov 5, 2026",
      "−12.50 · 2,500.00"; a date whose day and month could swap stays as in
      the file), the file's own name under them in small grey text ("from
      “Buchungstag”"; none for a blank header or a file without a header
      row); the whole row is tappable, the chosen one is tinted and listed
      first, a "none of these" answer is the list's last row. Only what could
      answer is listed: Account — short text that repeats on many rows (not
      currency codes such as CAD/EUR, not ids, not long free text); Date —
      dates; Amount — money; Category — short text that repeats (not
      currency codes, not ids), the fewest different names first;
      Description — text, the longest first; Payee and Tags & labels — text. Change lists every non-empty part of the file at once: the
      plausible ones first, then a small muted "Other parts of your file"
      divider and the rest, each one another step uses with a small grey tag
      ("used for payee", "used for description"); picking one claims it from
      that step. There is no "Show all". When the list truly has one entry
      and no None, a muted line says so ("This is the only part of your
      file that looks like a date."). When nothing fits, a muted line says
      so ("Nothing in your file looks like a date, so here is everything.")
      and every part is listed with no divider. On
      an Econumo export, Change on the Account step lists "WS Cash · …
      from “account_name”" first, then account_currency, transaction_id,
      category, description and payee under "Other parts of your file". No table, no dropdowns of bare
      header names. Change fires `appTransactionImportChangeAnswer` with the
      step.
- [ ] 📱 Step list: once a file is read every step can be opened in any order
      by clicking it. Each step shows its answer in plain words under its name
      ("New: Girokonto · EUR", "From WS Cash and 2 more accounts", "Oct 2,
      2026", "−12.50 · +2,500.00", "Strata · Interest", "REWE Markt Berlin",
      "WealthSimple · ICBC", "With tag", "12 to import · 1 left out";
      "None" for a Category or Payee left out; never a header name). An
      optional step (Category, Description, Payee, Tags & labels) nothing has
      answered yet reads "Not chosen yet" in grey italics until it is answered
      or left (then "None" / "No description"). A
      step turns into a green check only once the user has been on it and left
      it (Continue there, or another step picked while it was open); an
      answer the AI or an export gave alone keeps the neutral numbered circle with its answer in grey
      under the name, and the steps an Econumo export skips stay numbered
      (Import is not held back by unseen steps); the open step is highlighted with its number
      in magenta. A step whose required answer is missing (Account, Date,
      Amount) shows a yellow warning mark instead, and Import stays disabled
      until those are answered. Category and Payee are optional and never
      carry a warning or hold Import back. Category and Payee are optional and never
      carry a warning or hold Import back. Rows that will be skipped never put a mark on
      a step: the step says so in grey with an info icon. Tags & labels appears
      only when some column is left unused by the steps above it (Category
      and Payee included). On a 390 px phone the list is the
      first screen, with "Tap a step to answer it or change its answer." and a "Check N transactions" button; tapping a step
      opens it full screen with ← (back to the list), the question and Back /
      Continue at the bottom. Before a file is read the phone shows Your file
      with ✕.
- [ ] Bank statement without AI (`Buchungstag;Betrag;Verwendungszweck`,
      decimal comma, `dd.mm.yyyy` dates with a day above 12): the wizard
      assigns NO part of the file by itself: Account (no account selected,
      also for a user with exactly one), Date and Amount carry the warning
      mark and open on their lists with nothing selected; Category,
      Description and Payee read "Not chosen yet". Dates and money are
      listed first on their steps. Once Buchungstag, Betrag and
      Verwendungszweck are picked, no date or decimal question is asked, and
      Check shows `−12.50` for `-12,50` and `+2,500.00` for `2.500,00`, dated
      as in the file. The same with any other header language. With AI on,
      the same file opens with Date, Amount and Description already answered
      (see AI on vs off).
- [ ] Ambiguous dates (every date like `03/04/2026`, no day above 12): Date
      asks "Is 03/04/2026 April 3 or March 4?" (day and month in the UI
      language, no article in English) with a value from the file, and both
      readings as full dates ("April 3, 2026" / "March 4, 2026") as two
      side-by-side choices, preselected by the browser's language for slash
      or dash dates (English US: month first; Russian, German: day first);
      dotted dates (`03.11.2026`) are preselected day first in every browser
      language, English US included ("Nov 3, 2026"); switching the answer moves every date
      on Check and in the ✓ answer above it. Unreadable dates are counted in grey ("1 row has
      no readable date and will be skipped"); unreadable amounts likewise on
      Amount, rows with no account name on Account's per-row option.
- [ ] Dates with month names (`26 Nov 2026`, `26-Nov-2026`, `Nov 26, 2026`,
      `26 ноября 2026`, `26 novembre 2026`, `2026年11月26日`, optional time): the
      column is read as dates, Date asks no day/month question, and no row
      is left out as "no readable date"; `31 Feb 2026` or an unknown month
      word still is.
- [ ] Decimal separator: a column whose values never settle it (only
      `-1,500` or `1.500` style values) asks "How much is -1,500?" with its two
      readings (−1.5 and −1500, in the user's number format with no thousands groups) as choices; the choice moves every amount on
      Check. A file with `250,00` or `2.500,00` asks nothing.
- [ ] Flip signs: a file that writes spending as positive (`12.50` for a
      purchase): Amount asks "How does your file write spending?" with
      "With a minus" (default) and "Without a minus", each illustrated with the
      file's own first negative and first positive value (a decimal-comma file
      reads `−12,50` correctly); "Will import as:" shows the two values after the
      choice, spending with a minus, income green with a plus, and updates as
      you switch. A file with no negative amounts shows only the positive
      example and the hint to pick Without a minus. Choosing "Without a minus"
      makes that row −12.50 on Check and income positive; the ✓ answer shows the first three signed amounts as
      they will be added (income green). In the choices, "One amount, minus
      for spending" / "Money in and money out" switch how the file shows
      money. With "Money in and money out" there is no switch: money in
      imports as + and money out as −, whatever sign the file uses. The
      choices show two lists, "Which of these is money in?" and "Which of
      these is money out?", each with its own choice and "None of these is
      money in/out"; the one chosen on one side carries "used for money out" /
      "used for money in" on the other.
- [ ] Description: choosing an answer picks it; "The file has no
      description" is the last option and leaves descriptions empty.
- [ ] Category and Payee 📱 (an Econumo export, or a file with Category and
      Payee columns from another app): an export comes preselected; in another
      file only the AI may answer them, otherwise the user picks;
      Category ("How are the payments sorted?") opens on "Strata · Interest ·
      Car Insurance …" from “category”, Payee ("Who was paid, or who paid
      you?") on "WealthSimple · ICBC · IFS Premium …" from “payee”, each with
      Continue. Change shows "Which of these is the category?" / "Which
      of these says who was paid?", the likely parts, then the rest under "Other parts of your file", and "The
      file has no category" / "The file has no payee";
      picking None answers "Categories are left out. You can sort
      transactions into categories later." (Payees likewise) and the step
      list reads "None". One part of the file has one role, on every
      step: picking a part another step uses (listed under "Other parts of your
      file", tagged) takes it from there, the last pick wins; picking the amount as the category leaves
      Amount with a warning mark and Import disabled until it is answered
      again, picking the date as the description marks Date, and picking
      the description as the date leaves Description at "Not chosen yet". The AI never gives a category or payee a
      part Account, Date, Amount or Description reads. A bank statement with
      neither (the German `Buchungstag;Betrag;Verwendungszweck` file, once
      Description reads Verwendungszweck) answers calmly: "Your file has no categories. You can sort transactions into
      categories later." and "Your file doesn’t say who was paid. You can add
      payees later.", with Continue, no warning mark, and Import enabled.
      On Description, a part Payee uses is listed under "Other parts of your
      file" with "used for payee"; one that ends up on Description anyway (e.g. by the
      AI guess) is never also uploaded as a category or payee. Under a chosen
      column, Category lists "Categories in your file" and Payee "Payees in
      your file": one row per name (letter case and spaces ignored), "Name ·
      N transactions" on the left, "New category" / "Your existing category"
      (archived ones count as existing; "New payee" / "Your existing payee")
      on the right, counted from the rows that will be imported only (a name
      found only on a skipped row is not listed). A name used by both income
      and expense rows that exists for only one kind says which kind is new
      ("New category · income"); one new for both kinds reads "New category
      · income and expense". The 8 most used come first, then a quiet
      "and N more" shows the rest in place. Description shows no such list.
      The imported rows carry exactly those values.
- [ ] Tags & labels (a file with Tags and Labels columns from another app):
      columns an export or the AI named come preselected and the step opens on "We’ll also
      bring along:" with one line per detail ("Labels: Mexico2025 ·
      #oregon2410 (from “labels”)"). Change shows one row per detail (Tag,
      Labels), each with a one-line hint and a dropdown of the
      text the earlier steps left free (ids and currency codes after a divider; never the category or payee column), written "first values
      — from “Header”", or "Don’t bring it", and "Done" under them. Giving
      one to the other detail takes it from the first. Labels asks
      how several tags are separated (";" by default, ",", "|", Tab, New
      line, or something else). Under them, "Tags in your file" and
      "Labels in your file" (the latter split by the chosen
      separator, and updating when it changes) list each name as Category
      does: "New tag"/"New label" or "Your existing tag"/"Your existing label", from the rows that will be
      imported only, 8 then "and N more". Tags and labels share
      one name space: a tag named like an existing (or earlier in the
      file) label reads "Left out: already a label", a
      label named like a tag "Left out: already a
      tag", and the row imports without it. The imported rows carry exactly
      those values.
- [ ] 📱 Check and import: four tiles, Transactions, Accounts, Categories and
      Payees (Accounts counts the accounts the rows land in; the other three
      count the distinct names of the rows that will be imported, as in the "in
      your file" lists; under each name tile "N new", "all existing" or a dash
      when the file has none), then "first date to last date" in the UI language's
      date format ("Nov 3, 2026" in English, "03.11.2026" in German, never
      ISO) and, when rows will be skipped, "N will be skipped (reason: count)".
      Below, the transactions as they will be added, in file order: day and
      month, description, "payee · category · tag · labels" (the
      account's name first for a per-row account; a name the import leaves
      out, e.g. "Left out (shared account)", is not shown), and the signed amount with the account's currency
      (income green with +). A long file shows its first 100 rows plus every
      row that will be left out, then "Show N more rows". Hovering a row shows
      the file's original line. A row is one button: clicking or tapping it (or Enter on it)
      opens the row editor (below); the steps open from the step list only;
      "Something looks wrong?" opens Date (Account for an Econumo export). The
      Import button reads "Import N transactions" (the same N as the tile) and
      stays inside its button on a 390 px phone, wrapping to two lines when the
      language or count makes it long (Russian "Импортировать 3 операции").
- [ ] 📱 Problem rows on Check: rows that will be left out sit in the list
      where they are in the file, on a pale yellow background with a "Left
      out" badge, "Row 9: Kartengebühr", the reason in grey ("No readable
      date", "No readable amount", "More than 50 labels" with no
      field and no Skip) and the file's original line. A row with no
      readable date has a date field, one with no readable amount an amount
      field (read with the file's decimal separator; unreadable input says
      "Can't read this amount"). Filling it turns the row into a transaction
      in the list, adds it to the tiles and the Import count, and imports it
      with the typed value; "Skip this row" leaves it out ("Skipped by you",
      undone by "Don't skip"). Changing a step so that the row reads on its
      own drops the typed value.
- [ ] A file with an unclosed quote (`Date,Amount\n2026-01-02,"-5`) says "This
      file couldn't be read as a spreadsheet (CSV or Excel)" and stays on Your file.
- [ ] Lost responses (block the response, not the request, with the browser's
      dev tools): "Try the rest again" after a chunk's response was lost imports
      none of its rows twice; the result dialog counts that chunk's rows as
      "sent, but the answer was lost: check the account" (neither imported nor
      failed, title "Import completed with errors"); pressing Import
      again after a lost create-account response uses the account already made
      instead of creating a second one, unless the new account's name or
      currency was edited in between (then that account is made as asked). For a user with no folders and "Each
      row says which account" naming two new accounts, a lost response to the
      first create still lets the second land in the "General" folder the
      first made.
- [ ] Account step: "An account I already have" (the default when the user
      can write to an account; no account in it is selected, not even the only
      one, and Account carries the warning mark until one is picked) lists only accounts the user owns
      or holds an accepted admin/user share of (not a guest share, not a
      pending invitation), and rows imported into a shared one land there.
      With a user (not admin) share (also when "Each row says which account"
      names the shared account), the Category, Payee and Tags & labels lists read
      "Left out (shared account)" for each name the owner doesn't have yet,
      and the rows import
      with the owner's existing ones and without the new ones (nothing is
      added to the owner's lists, nor to the importer's); with an admin share
      they are created in the owner's lists as for the owner, and the owner
      can edit and save the imported rows;
      "A new account" asks a name and a currency (the user's currency, always
      changeable; never read from a part of the file, also when every row
      names `EUR`); "Each row says which
      account" asks "Which of these is the account?", then answers "Your file
      names the account for each transaction". When any name is new, a second
      answer row says where new accounts' currency comes from: outside an
      Econumo export no part of the file is taken for it until the user
      points at one; picking a part with codes reads "Your file says each
      account's currency", "from “account_currency”"; its Change asks "Which
      of these is the currency?" (only parts holding codes, the account's own
      not among them; the rest of the file follows under "Other parts of your file"; with no code column, nothing but the next line) plus "My file has
      no currency". With none, or after picking that, the row reads "New
      accounts will be in [USD ▾]" (a small currency picker, the user's
      currency first) with "Your file doesn't say which currency" under it.
      The part of the file the currency reads is not offered to Extra
      details, and Category, Payee and Description offer it only under Show
      all, tagged "used for currency"; picking it there takes it from the
      currency (last pick wins) and new accounts move to the picked
      currency. Under that, one
      line per name under "Accounts in your file", with how many
      transactions it gets (only rows that will be imported: a name found
      only on left-out rows is not listed); a name matching a writable account (any letter
      case) reads "Your existing account · EUR" with no currency choice;
      every other reads "New account · CAD" (the one code its own rows name when the app knows it,
      else the currency picked above) and a quiet "Change currency" opens a
      small picker for that account only, which wins over the file and the
      picker above and survives picking the account or currency again. A
      code the app has no currency for reads "New account · USD" with the note
      "The file says AUD, which isn't set up here. You can add it in
      Settings." under it
      Import creates the new accounts
      (in the user's first visible folder that does not hold only apps, never
      a hidden one: with every visible folder holding only apps it takes the
      first of them, and with every folder hidden Import first makes a visible
      "All accounts" folder; or "General" for a user with no folder) and
      puts each row in its account; a name found only on rows that will be
      left out (no readable date or amount, or skipped) gets no account.
      Names are matched against the accounts read again when Import is
      pressed, so an account made on another device meanwhile is used, not
      made twice; a name the user only holds as a guest share gets the user's
      own account of that name, or one new account for all its rows. When
      the accounts can't be read, Your file says "Your accounts couldn't be
      loaded, so it isn't clear which accounts are new. Check your
      connection and try again." and the steps stay locked (choosing the file
      again tries again); when they can't be read again at Import, Import
      stops with the same message. During onboarding, rows answered as
      already imported (a lost answer replayed) count as imported, so the import is finalised like
      imported ones. A currency added
      on another device is known as soon as the dialog opens. Import waits
      for the folders only when it makes an account. Pressing Import again after an error
      never creates an account twice, also after choosing the file again or
      closing and reopening the dialog: an account the failed Import made is
      then listed as "Your existing account · …".
- [ ] Econumo export: export transactions (§ CSV export) and import that file,
      with the UI in English and in another language: the wizard skips
      straight to Check, with "Accounts in your file" listing each account (on
      the Account step: "Your file names the account for each transaction"
      with "WS Cash · N transactions", and the step list reads "From WS Cash
      and N more accounts"; transaction_id never shows among the choices); the currency row reads "Your file says each
      account's currency" from “account_currency”, and a new account reads
      "New account · CAD" (CAD stays CAD when the instance has CAD, also for
      a user whose currency is USD; otherwise "New account · USD" with "The
      file says CAD, which isn't set up here. You can add it in Settings."). Every column is used by itself, the tags column
      included, and the imported rows keep their account, category, payee,
      tag and labels, also on a transaction with more than 10
      labels (the limit is 50, as when entering a transaction). The
      step list still opens any step.
- [ ] 📱 While importing (a large file shows the progress bar): the dialog
      cannot be closed (no ✕; Escape, an outside click or a swipe-down do nothing), Back,
      the step list and every answer are disabled, and Import cannot be
      pressed twice. Afterwards the result dialog shows "Import complete" (or
      "Import completed with errors" with the failed rows by reason and row
      number); when a request failed, "Try the rest again" re-sends only the
      failed part and never duplicates rows that landed. Offline, Import
      stays disabled.
- [ ] AI on vs off: with AI (`ECONUMO_AI_DSN` set, the Profile's "Use AI
      features" on) a file with unusual headers (e.g. `Wertstellung;Umsatz;
      Info`) shows "Reading your file…" on Your file (the step list locked)
      until the AI answers (8 seconds at most), then opens Account with every
      role the AI was sure of already answered, and the rest unanswered; the
      model answers each role as a header plus "sure", and an unsure role, a
      header the file lacks or a type that cannot hold it is dropped; the request
      (`GET transaction/suggest-import-columns`) carries only the header
      names, a type per column (`date`/`number`/`text`/`empty`), whether a
      number column has negatives and the language, never a cell value, and
      the server log shows `outcome=suggested`. Without AI (`outcome=no_ai`)
      or with the "Use AI features" or "Analyze import files" switch off (`outcome=opted_out`), and when the AI fails or
      times out, no request is waited for (or the wait ends) and every step
      starts unanswered, with no message. An Econumo export sends no such
      request, and neither does a file whose first row is a transaction (no
      header row): a header cell that is a date or a number, a bank reference
      (IBAN), one of its own column's values (`Groceries` over a column of
      categories), or a blank header over a date or money column means no
      request. A first row whose date and amount cells are both unreadable
      words (`unknown,Amount,Coffee` over dated rows) cannot be told from a
      header and is sent. A suggested column whose type
      cannot hold the role (a text column as Amount, an empty column) is
      ignored.
- [ ] A file whose first line is only delimiters (`;;`) still reads its real
      header from the next line. A file with no header row whose first row has
      a date over a date column or an amount over an amount column
      (`2026-01-02,-5,Coffee` then `2026-01-03,-6,Tea`)
      keeps that row as a transaction: Check lists and imports both, and the
      steps show its columns by their values with no name beside them; a
      header with a blank name over a date column (`,Memo`), a header that is
      also one of its column's values (`Cleared` over Cleared/Uncleared) and a
      header repeated further down stay the header. An import the server refuses as a whole
      (e.g. the chosen account was unshared meanwhile) shows "Import failed"
      with every row counted as failed, never "Import complete".
- [ ] 📱 Excel file (Settings → Data → Import and Getting started's Import a file link, AI off and
      on): Your file reads "A CSV or Excel (.xlsx) file, up to 10 MB" and the
      picker offers .xlsx files. A bank's .xlsx export (a date column formatted
      as a date, e.g. `dd.mm.yyyy` or the default short date, amounts with
      cents, a description) lands on the Account step like the same CSV: the
      steps list the dates as dates (`2026-01-02`, never a number like
      `46024`; a date-and-time column keeps its time, `2026-01-02 14:30`), a
      time-only column as text (`14:30`), and Check shows every
      amount as the sheet shows it (a computed `59.97` never as
      `59.970000000000006`, no lost cents); with a second sheet only the first sheet's
      rows come in. With AI on only the column guess is asked (no "Read this
      statement with AI?"). A sheet with no header row keeps its first row as
      a transaction, as for a CSV; empty rows and empty columns on the right
      are left out. An old .xls, a password-protected .xlsx or a renamed
      non-workbook says "This file couldn't be read as a spreadsheet (CSV or
      Excel)"; a workbook under 10 MB that expands past the import's limits
      says "This spreadsheet is too large to import. Try a sheet with fewer
      rows or columns." (not "larger than 10 MB"). A chart sheet before the
      data sheet is skipped. With the wizard already open, going offline (dev tools →
      Network → Offline) an .xlsx still reads and reaches Check.
- [ ] Non-UTF-8 file: a cp1251 statement (`Дата;Сумма;Описание`, saved in
      Windows-1251) shows readable Cyrillic headers and descriptions on every
      step and imports them readable, with the UI and the browser in English
      as well as in Russian; a Windows-1252 file with accents (`Müller`,
      `Café`) reads correctly with a Russian browser too. A UTF-8 file with a
      BOM reads the same as without. A semicolon file whose memo cells are
      quoted over several lines with commas inside still splits on `;`.
- [ ] **Edit a row on Check** 📱: tapping a row opens "Edit row" (on a phone the same
      full-screen sheet as the transaction dialog) prefilled with exactly what Check shows:
      Expense/Income only (no Transfer), "Keep this row’s account (Name)" as the account plus every
      account you can write to, the date, the amount as shown (`5.50`), the description, the
      category, payee, tag and labels (tag and labels for income too). Names the import creates
      are offered with a "New" mark, and typing a new one adds it, only where you may add to that
      account owner's lists (not on a shared account with the user role). Cancel changes nothing
      and leaves the wizard on Check. Save shows the edited values on the row with an "Edited" mark
      (no AI/rule mark on the fields you changed; a rule's tag you left keeps its mark); a new day
      moves the row in the list, the Import count is unchanged, and nothing is sent to the server
      (no request in DevTools → Network until Import; the edited description never goes to
      classify-rows). Saving without a change marks nothing. The editor has no "Undo edit" button
      (removed 2026-12-07); setting the values back by hand clears the "Edited" mark. The steps before Check (their examples and the
      step list's answers) keep showing what the file says. After Import the transaction has the
      edited values; the other rows are unchanged and keep the file's order. Escape in the editor
      leaves the wizard on Check.
- [ ] **Edit a row: account and type** 📱: moving a row to another account shows that account's
      name on the row and its currency on the amount, counts it in the Accounts tile, clears the
      category, payee, tag and labels when the account belongs to someone else (pick new ones from
      that owner's lists) and keeps them on another account of the same owner; picking the row's own
      account by name is no move (no "Edited"); choosing "Keep this row’s account" again lets the
      fields left empty at the move fill in from the rules and AI again, and after Import only that
      row is in the other account; with "A new
      account" and every row moved, no new account is made. Switching Expense/Income flips the sign
      on Check and clears the category; an edited category is dropped from the row (on Check and on
      import) once "Flip the signs" turns the row to the other type. An edit made on a row that first
      needed a typed date stays after going to another step and changing an answer, and "Skip this
      row" then "Don't skip" on an edited row that became left out keeps the edit. Changing the
      Account answer to another owner's account carries the category, payee, tag and labels the edit
      picked over by name (found or made in the new owner's lists; left out where you may not add). A field set back to the row's own value no longer counts as
      edited. A new label typed as `work; trip` becomes the two labels work and trip.
- [ ] Check lists the transactions newest first, rows of one day in file order
      (also for a PDF statement whose sections come out of date order), and the
      left-out rows after them in file order; the imported transactions are the
      same whatever the display order.
- [ ] Import with a broken row (bad date/amount) → Check counts it as skipped
      with the reason, the good rows import, and the result dialog lists the
      skipped rows by reason and original row number: the line the row starts
      on in the file, also with blank lines or a multi-line quoted cell above
      it.
- [ ] Category type guard: a category only goes on a transaction of its own
      type. CSV: an income row (positive amount) whose category cell names an
      expense category ("Food") gets a new income category "Food" (a second
      "Food" under Income), never the expense one. API/MCP: `create-transaction` with an expense type
      and an income category (or the reverse) returns 400 with
      `errors.categoryId` = "The category type must match the transaction
      type."; so does an update that switches the type but keeps the old
      category, and so does creating/editing a recurring template that way. An
      older transaction already stored with a mismatched category still saves
      when only its notes/amount/date change.
- [ ] **Rules on a file import** 📱 (AI off, or "Auto-categorize" off): with an
      import rule for every source (Settings → Data → Import rules) "description
      contains COFFEE → category Food, payee Cafe, label Work", a CSV into one
      account (new or existing) shows on Check "Filled in automatically: N by your
      rules"; the matching rows show Food, Cafe and Work, each with a small list
      mark whose tooltip reads "Set by your rule". A rule scoped to one Apple Wallet
      card or SimpleFIN source does nothing here. The Category and Payee steps show
      no AI options. After Import the transactions have that Food, Cafe and Work
      (the rule's own entities, also when another category is named "Food").
- [ ] **Skip rule on a file import** 📱: a skip rule matching some rows (e.g. an
      Econumo export's transfers re-imported into one account) lists them on Check
      as left out with "Skipped by your rule" and "Import anyway"; the Import count
      leaves them out and they are not imported. "Import anyway" on one brings that
      row into the list and the count, and it is imported; "Skip again" on that
      row puts it back under the rule ("Skip again" opens no editor, and an edit made to the row
      comes back with it on the next "Import anyway"); a row brought back shows the category and
      payee the rules or the AI gave it, unless the edit set them. Leaving Check for another step keeps the
      step list's "N transactions ready · M left out" equal to Check's. The result dialog does
      not count rule-skipped rows as failed.
- [ ] **AI on a file import** 📱 (server with `ECONUMO_AI_DSN`, "Auto-categorize"
      on, online, file into one account, no category column): in the Category
      step's list "The file has no category" is replaced by "Leave empty" (default)
      and "Match my categories with AI"; choosing Match reveals "Create new
      categories when none fits" (on). With a server that has a decision model the
      Payee step offers "Match my payees with AI" (on) and "Create new payees for
      well-known merchants" (on); without one it offers no payee AI option and a
      payee column is read as payee names. Nothing is sent before Check opens; Check shows
      a tinted banner at the top, "Finding categories and payees with AI…" ("…with
      your rules…" when only rules run), with Import disabled; each row's empty
      payee and category and the Categories and Payees tiles show grey placeholders
      (still, not pulsing, with "Reduce motion" on) instead of blanks or "0". Then
      rows show the AI's categories/payees with no mark (only rule-filled values carry the rule mark), the
      banner reads "Done · N by your rules · M by AI" for about 3 seconds and becomes
      the summary line "Filled in automatically: …". A file over 500 rows shows
      "(1 of 2)", then "(2 of 2)" after the banner text, with a thin progress bar. Leaving Check and opening it again
      without changes (also while it is still filling in) sends nothing again. Fixing
      a left-out row on Check (typing its missing amount) sends only that row
      (network tab: one row, the same `runId`); the other rows keep their answers
      on screen while it is filled in, and Import waits for it. Retry starts a new
      `runId`. Leaving Check (or going offline) while a file over 500 rows is filling
      in sends no further part until Check is open (and online) again; closing the
      wizard stops the request in flight (network tab: cancelled). A long file
      never reads "AI is paused" before the 20 classifications are used up. A failed
      request after another row was fixed meanwhile shows the
      failure with Retry (Import not held). Changing the description column on Check
      asks every row again and the notices (too many merchants) are counted once.
      In a file over 500 rows, a merchant in the second part is not asked
      about again when the first part answered it, and a new category coined for the
      first part is reused (same spelling) in the second. With "Create new categories" on, a missing
      category comes as a new name in the style of the existing list and is created
      on import with a catalogue icon when "Suggest icons" is on (placeholder icon
      when off); with "Create new payees" on, a well-known merchant (Starbucks)
      gets a new payee, an unknown one stays empty.
- [ ] **Icons for what a file import creates** 📱 (server with `ECONUMO_AI_DSN`
      and a decision model): with "Suggest icons" on, a file import into a NEW
      account (the wizard's "Create account", also a per-row account column naming
      accounts that do not exist yet) creates the account with a catalogue icon, not
      the empty ring, and categories made from AI-proposed names ("Create new
      categories" on) or from a category column get catalogue icons within about
      15 s without a reload; categories and accounts that existed before keep
      their icons. With "Suggest icons" off both stay on the placeholder.
- [ ] **Payee column with AI matching** 📱: a file with a payee column and "Match
      my payees with AI" on reads "The column's text is matched to your payees"
      and hides "Payees in your file", and the step list's Payee line reads
      "Matched with AI" (not the column's text); on Check a row the AI matched shows the
      user's payee, a row nothing matched has no payee (the bank's raw text is
      never created as a payee). Unticking Match brings back the column's values
      as payee names; then a row one of your import rules gives a payee shows the
      rule's payee (list mark "Set by your rule") instead of the cell, and is imported
      with it. A file with a category column: a row with an empty category cell
      that a rule categorizes shows and imports the rule's category; a non-empty
      cell always wins over the rule. An Econumo export re-imported into one
      account with the AI on starts with "Match my payees with AI" off: its payee
      names are imported as they are.
- [ ] **AI failure and limits on a file import** 📱: with the AI provider
      unreachable, Check shows "AI couldn't categorize this time. Your rules were
      applied." with Retry; rule results still show and Import works. With the
      classify request itself failing (server stopped mid-wizard), Check shows
      "Couldn't categorize automatically." with Retry, and Import still works.
      After 20 classifications in a short time, Check says "AI is paused for a
      while after many requests. Your rules were applied." A file with more than
      300 different merchants says "N rows weren't categorized by AI: the file has
      too many different merchants." With the account owner's AI or
      "Auto-categorize" switched off on the server side while the wizard offered
      the AI, Check says "AI isn’t used for this account. Your rules were applied."
      and the step list never reads "Matched with AI"; with a payee column chosen it
      adds "…and the payee column is imported as payee names", and the column's
      names show on Check and are imported, and the Payee and Category steps show no
      AI options. A fixed row answered "off" after the file's AI answers keeps those
      answers and the payee column's mode.
- [ ] **AI options off** 📱: offline, with AI off in Settings, with
      "Auto-categorize" off, for a read-only user, or for a file whose accounts
      come from a column, or with neither a description nor a payee column chosen
      (a payee column alone offers category matching only while "Match my payees
      with AI" is on),
      the Category and Payee steps show no AI options and the step list reads
      "None" (never "Matched with AI"; also offline before Check has an answer).
      Going offline on Check keeps its answer and
      disables Retry; for accounts from a column Check sends no
      `classify-rows` request (network tab).
- [ ] **Shared account file import** 📱: importing into an account another user
      owns applies the OWNER's rules and matches the owner's categories/payees; a
      member with a user grant sees no "Create new…" options and nothing new is
      created; an admin of the account sees them. With the owner's AI or
      "Auto-categorize" off, only rules apply.
- [ ] Upgrade with mismatched data (an income transaction on an expense
      category, an expense on an income category, the same on a recurring
      template): after the first boot, those rows have no category and their
      notes end with an English line (whatever the user's language), e.g. "Category
      “Food” removed: an expense category can't classify income." (a long
      note is shortened with "…" so the line fits). Matching rows and
      transfers are unchanged; an open app shows the change after a sync
      without "Clear cache and reload"; a restart changes nothing more.
- [ ] **CSV export**: multi-select accounts, select-all/deselect-all; exported
      file contains the expected rows/columns and respects the account choice.

## 5a. Imports — Apple Wallet

Preconditions: §5a–5c need `ECONUMO_IMPORT_SIMPLEFIN` unset or `true` (the default). §5d
needs two bridges in `ECONUMO_IMPORT_BRIDGES` and is run once with SimpleFIN on and, for the
items marked so, once with `ECONUMO_IMPORT_SIMPLEFIN=false`.

- [ ] Econumo opened over plain http from another machine (e.g. `http://192.168.1.10:8181`):
      `/settings/simplefin` shows only "SimpleFIN needs Econumo opened over https (or on
      localhost)…", no connect form. Over https or on localhost the form shows as usual. 📱
- [ ] The built-in SimpleFIN is offered to nobody: without a connection Settings → Automatic import has no
      "SimpleFIN (legacy)" row, a search for it included.
      With a SimpleFIN connection it is under "Connected" and works as before. To connect one for these items open
      `/settings/simplefin`; with `ECONUMO_IMPORT_SIMPLEFIN=false` and no bridge, Automatic import offers Apple Wallet alone, with no
      search field, Import rules are available, `/settings/simplefin` shows the
      not-found page (configured bridges still show, see §5d). Apple Wallet
      has no switch: a leftover `ECONUMO_IMPORT_APPLE_WALLET=false` in the
      environment changes nothing, and `econumo-config.js` carries
      `"IMPORT_APPLE_WALLET": true` (false only in desktop mode).

- [ ] Settings → Data group 📱 lists, in order: "Automatic import" (Apple Wallet, every bridge and a connected SimpleFIN are
      on its page, see §5e), "Import & export files" (only the CSV
      import/export rows; "Import file" opens the import wizard, with AI on or off) and "Import rules", followed by "Clear cache and reload"
      as the group's last row on the Settings page itself (not inside Import & export files).
- [ ] Before connecting 📱: the Apple Wallet page (Settings › Automatic import › Apple Wallet; back returns
      to Automatic import) explains the feature, lists
      what is needed (an iPhone with Apple Pay, the Shortcuts app, about 5
      minutes), lists the known limitations (tap to pay only, no website Apple
      Pay, transactions made with no signal may not be added), explains how
      payments reach Econumo, says which payment fields
      Econumo receives and offers "Set up Apple Wallet". Neither this page nor
      the setup checklist has video previews or an embedded player; videos
      are available on the website through the "Setup instructions" link.
- [ ] "Set up Apple Wallet" creates the source (idempotent: a second click or a
      second device does not create a second source). Until the first tap there
      is no "Import history" row or card section. The setup guide appears
      directly, without a status card, open as a stepper: Install the Shortcut, Connect the Shortcut, Create the automation, Make the first payment,
      Switch the automation to Run Immediately. "Disconnect Apple Wallet" (confirmation)
      removes the source, its cards, its queue and the hand ticks;
      already-imported transactions stay.
- [ ] Stepper 📱: only the current step is open (numbered, purple ring); done
      steps show a purple check and later ones are greyed; when a step
      completes the next one opens by itself. Any step's title toggles its
      instructions. Hand ticks ("Done") survive a reload and
      are per source and per device (a reconnect starts over). There are no
      per-step undo buttons. Configure again clears the entire checklist and
      its temporary setup link, opens step 1, and survives reloads. Old payments
      and check-ins do not complete the new setup: a fresh payment is required
      for step 4, and step 5 remains disabled until it arrives. Card mappings
      and transactions remain intact; a failed refresh leaves progress unchanged. Ticks
      from the older guides carry over (both install steps → step 1, the
      run-once step → step 2).
- [ ] Step 1 (button label in the shortcut's exact lower-case name,
      `econumo`): `WALLET_SHORTCUT_ICLOUD_URL` is a constant, so on every
      device (desktop included) the button opens the iCloud link in a new tab;
      on an iPhone Shortcuts shows "Add Shortcut" and the home-screen
      app stays where it was (no relaunch). The "or download" link beside it opens
      the served `/shortcuts/econumo.shortcut` as a fallback 📱. The v1
      files (`econumo-wallet-v1.shortcut`, `econumo-setup-v1.shortcut`) are
      no longer served (not found), while an already installed v1 automation
      still imports.
- [ ] Step 2 text is one line: "Tap Connect the Shortcut, then tap Always
      Allow on every prompt." 📱
- [ ] Step 2, iOS only 📱: one tap on "Connect the Shortcut" mints an ingest PAT
      (visible under Profile → Tokens with scope `ingest`) and opens the
      Shortcuts app with it right away — the app window stays on the page.
      If iOS does not switch (it may refuse an app hand-off that follows the
      server round trip), the step shows "Link Econumo", which does the same
      on a second tap. The shortcut saves the configuration
      (`econumo.json` in iCloud Drive › Shortcuts), asks for the server
      host and iCloud Drive (Always Allow), and shows "Econumo configured
      for …"; back in Econumo the step completes by itself within a few
      seconds (at once when switching back to the app), with its
      `account is required` check-in removed from the Failed imports section.
      "Done" completes the step by hand and matches the size and filled style
      of step 1’s Done button. The setup guide’s "Setup instructions" link
      opens `https://econumo.com/docs/user-guide/apple-wallet/` (with the app in
      German `https://econumo.com/de/docs/user-guide/apple-wallet/`, and so on; with
      the `utm_campaign=wallet-guide` tags) in a new tab
      throughout setup and after setup is complete.
- [ ] Step 2 once done, iOS 📱: the step still offers "Connect the Shortcut"
      (outline style) with the note "Connecting again replaces the token the
      Shortcut uses now…"; tapping it revokes the old ingest token, mints a new
      one and shows "Link Econumo" (note hidden); payments stop importing
      until the Shortcut has run with the new token, then resume. The step
      stays done throughout.
- [ ] Step 2, iOS only 📱: "Connect the Shortcut" with an `ingest` PAT minted
      meanwhile from another device (page rendered before it existed) revokes
      that token first and mints a fresh one — Profile → Tokens shows exactly
      one live `ingest` PAT afterwards; `full` PATs are untouched.
- [ ] Desktop: an "Open this page on your iPhone…" hint sits above the steps,
      including after setup is complete. "Setup instructions" sits directly
      below the hint text. "Connect the Shortcut", the download, the instructions link,
      the waiting line and the hand ticks still work; running the configured
      shortcut by hand on the phone completes step 2 here too.
- [ ] Step 3 shows a numbered checklist that holds on iOS 26 and iOS 27:
      open Automation (iOS 27: Library → Automation) and tap New Automation
      or +, choose Wallet ("When I tap a Wallet Card or Pass"), select the cards and categories, keep confirmation on (Run After
      Confirmation / Confirm Before Run), choose econumo (iOS 27: Run Shortcut →
      econumo with Transaction as input). Below it, "Step-by-step guide with
      screenshots: iOS 26 · iOS 27" opens the article at `#ios-26` / `#ios-27`
      in a new window; on an iPhone "Open Shortcuts" opens the Shortcuts app 📱.
      Desktop shows the two links but no "Open Shortcuts" button.
- [ ] Step 5 text says to turn the confirmation off (Run Immediately on iOS 26,
      Confirm Before Run off on iOS 27), with the same "Open Shortcuts"
      button 📱 and guide links, here to `#on-ios-26` / `#on-ios-27`.
- [ ] On a 320 px-wide phone, in German and Russian too, the checklist, the
      buttons and the guide-link row of steps 2, 3 and 5 wrap without
      horizontal scrolling 📱.
- [ ] Step 4 text says the iPhone
      can stay locked, to tap Run when the automation asks and Always Allow on
      every prompt (on device: only Wallet access is asked — host and iCloud
      Drive were granted in step 2), and waits for the first payment the same
      way step 2 waits. Step 4 has no manual completion or undo button; old
      saved manual payment ticks are ignored. Failed events and mapped cards
      with no received payments leave it waiting. A payment made with the phone locked imports once Run
      and Always Allow are answered.
- [ ] The first non-failed payment from Apple Pay completes steps 1–4 by itself
      (imported, queued, or skipped all count),
      regardless of hand ticks, and completes the setup: step 5 (Switch the
      automation to Run Immediately) is optional, labelled "Optional", stays a
      hand tick and stays open; the "Setup guide" title now folds the guide
      away, and a folded guide stays folded after a reload (Configure again
      or a reconnect unfolds it) 📱. Its Done button is disabled until
      step 4 completes; premature saved step-5 ticks are cleared. The button
      becomes enabled as soon as the first non-failed payment arrives.
- [ ] Apple Wallet page layout once a tap has arrived 📱: a standalone
      "Import history" link, then "Needs mapping" (unmapped cards outlined in
      purple with a purple card tile, "N to review · <when>", Map and Ignore
      buttons), then "Cards" (mapped cards with the account's icon tile,
      "<card> → <account>", "N taps · <when>", Remap and Unmap buttons;
      ignored cards greyed with an eye-off tile, "Ignored · …" and a Map
      button), the same-name footnote, the same setup card used before the
      first payment (desktop hint with "Setup instructions" below its text,
      "Configure again" aligned with the title at the top right), and "Disconnect Apple Wallet"
      centered at the bottom. The card always has a "Setup guide" heading.
      When expanded, a divider separates the header from the full-width hint;
      the hint icon and text align with the checklist markers and titles.
      While setup is incomplete, the checklist stays
      open. Once all five steps are complete, the card starts collapsed as
      "Setup guide" on the next visit. Expanding it shows the same hint, link,
      reset action and checklist; it can be collapsed again. Completing the
      checklist during the current visit keeps it open. "Configure again"
      opens the reset checklist. There is no extra "Setup" heading.
- [ ] Apple Wallet shows no "Connected / Last tap" status block or "Inbox" row 📱.
      `/settings/apple-wallet/inbox` is the not-found page, and
      Apple Wallet rows to review / failed / skipped appear in the main Inbox
      with every other source's.
- [ ] Apple Wallet setup analytics 📱 (with usage statistics enabled):
      `import_source_connect` with `provider: apple-wallet` starts the funnel.
      Entering each active setup step sends `import_setup_step_view` with
      `step`, `step_number` (1–5), and `completed_count`. Completing a step
      sends `import_setup_step` with the same fields, `done: true` and
      `method: manual` or `automatic`. Steps are `install`, `configure`,
      `automate`, `payment`, `immediate`, in that order. Shortcut check-in and
      the first non-failed payment count without clicking Done; failed payments
      and attempts to finish step 5 before step 4 do not. A first payment can
      confirm steps 1–4 at once. The first payment (step 4) sends
      `import_setup_complete`; step 5 is optional and does not resend it.
      Rerenders/polling do not duplicate milestones. Reopening the guide reports
      the current step without replaying old completions. "Configure again"
      sends `import_setup_restart` only after a successful reset and starts
      tracking fresh progress. A guide link in steps 3/5 sends
      `import_setup_guide_open` with `step` (`automate`/`immediate`) and
      `ios` (`26`/`27`); "Open Shortcuts" sends `import_setup_shortcuts_open`
      with `step`. No source/card IDs, card names, merchant,
      amount, currency or credentials appear in these events. Analytics opt-out
      suppresses all of them through the usual analytics gate.
- [ ] Ingest with an `ingest`-scoped PAT: `POST /api/v1/import/ingest-apple-wallet-event`
      → `status: queued` for an unmapped card; the card appears in the list as
      a "Needs mapping" row reading "1 to review · now", count and time update per event; a
      `full` PAT / session token is accepted too; an `ingest` PAT on any other route
      is 401.
- [ ] Same payload twice → `duplicate`, no second row; a body without `account`
      or with a bad currency → `status: failed`, row in the Inbox's Failed
      imports section with the error text and the raw payload; Retry re-parses
      (toast with the outcome), Discard removes it.
- [ ] Map card → account (the picker lists my accounts plus accounts shared
      with me as admin or user; guest-only shares are absent): the queue replays — toast "N imported, N matched, N skipped";
      imported transactions appear on the account with the glyph; a tap a rule gave a payee
      has no description (the payee names the merchant, the import details keep the bank's
      text), an unclassified tap keeps the merchant text as its description; a same-amount
      hand-entered transaction within ±3 days is adopted (no duplicate) and shows
      the provenance card.
- [ ] A card mapped to an account shared with me (two users, A shares "Joint"
      with B as user): B's taps onto Joint are classified by A's import rules
      with A's categories, payees, tags and labels, and A's skip rules skip
      them; B's own rules (classify or skip) never apply there, and with no
      matching rule of A's the tap imports unclassified. Mapping a card with
      queued taps onto Joint replays them through A's rules too. B's Import
      rules page lists only B's rules; editing an imported transaction on
      Joint (changing its category) offers no "Create an import rule" prompt.
      A creating a rule from the prompt and choosing "Apply to all imports"
      also updates B's matching taps on Joint; B applying a rule leaves rows
      on Joint untouched. When the owner revokes the share, new taps queue in
      the Inbox with "No access to the account" until the card is remapped.
- [ ] A new card whose first taps were all in a foreign currency (USD taps →
      CAD account) maps without error; its queued taps import converted at the
      day's rate (a tap with no stored rate stays queued), and the provenance
      line keeps the original "… USD" amount. With a custom EUR (typed rate)
      next to the global EUR, a USD tap onto an account in the global EUR
      converts at the global EUR's rate, not the custom one's. An ignored
      card's Map maps it; a mapped card's "Unmap" (confirmation) returns the
      card to "Needs mapping" and new taps queue again.
- [ ] Remap 📱: a mapped card's "Remap" opens the picker preselected on its
      current account with Map disabled until another account is picked; after
      Map the row shows the new account, the next tap lands there, already
      imported transactions stay on the old account, and no toast appears
      when nothing was queued. A card whose account was deleted (taps queued
      as "Account deleted") imports those queued taps on remap.
- [ ] Inbox button 📱: the sidebar top row shows the logo + version label
      (linking Home) on the left and a Search button and an Inbox button on
      the right — no avatar or user name in the sidebar; the Inbox button is
      visible with nothing pending (no badge) and shows the pending count
      (99+ above 99); in the collapsed desktop rail the order is the Econumo
      mark (linking Home), Search, Inbox, onboarding (when incomplete),
      Budget.
- [ ] Inbox count 📱: the badge equals due recurring templates + pending invites +
      sources whose last sync failed/partially failed + failed imports + queued
      imports + suggested rules; skipped rows are not
      counted.
- [ ] Inbox page 📱: sections appear in order Scheduled transactions (the Due section: due recurring payments), To review, Suggested rules, Sync problems, Failed imports, Skipped (collapsed), Sharing; empty sections are hidden; with
      nothing pending it reads "All caught up". On desktop the heading has no
      breadcrumb above it (the Inbox is not part of Settings).
- [ ] Inbox clears itself 📱: accepting/declining an invite, importing/skipping
      every queued row, and a successful re-sync each remove the item and lower
      the badge without a reload.
- [ ] Inbox Due section (titled "Scheduled transactions") 📱: every recurring template whose next payment is today
      or earlier, on an account I own or that is shared with me with write
      access (whoever created it), is listed oldest first; each row names its
      account and schedule and reads "Today" or "Overdue · <date>" (red).
      Templates due tomorrow or later, and ones on a read-only shared account,
      are not listed.
- [ ] Inbox Due actions 📱: tapping a row opens the recurring preview; Post
      creates the transaction dated today, Skip moves the schedule on — either
      removes the row and lowers the badge without a reload; tapping the schedule
      row opens the edit form.
- [ ] Inbox Due on a joint account: with A and B both having write access to a
      shared account, a due template there shows in both Inboxes; after A posts
      it, it is gone from B's Inbox after B reloads.
- [ ] Import data fails to load 📱: the Inbox shows an error with Retry, keeps
      any rows it already had, and never reads "All caught up".
- [ ] Sync problem 📱: a SimpleFIN or bridge sync that fails shows "<source> sync failed",
      the time and the error in the Inbox; tapping it opens that source's own settings
      page (SimpleFIN's, or the bridge's `/settings/bridges/<id>`); a per-account failure
      names the account.
- [ ] Remap is not a sync problem 📱: mapping an Apple Wallet card in a
      currency with no stored rate leaves its taps under To review and adds
      nothing to Sync problems or the badge beyond those rows.
- [ ] No banners for attention items 📱: only the subscription banner and the
      server-version notice ever appear above the app; pending imports never
      show a top banner.
- [ ] Inbox's To review section 📱: rows grouped by card, unmapped cards carry
      "Map to account" and "Ignore"; Map to account opens the account picker
      in place (no navigation) and mapping moves the card's queued rows out of
      the Inbox; tapping a row opens
      the add-transaction dialog prefilled (account, amount, merchant as
      description, posted date); saving posts `import-queued-event` — the row
      leaves the Inbox and the transaction is created with the glyph; Skip moves
      a row to the Inbox's collapsed Skipped section, Restore brings it back.
      Row amounts use the currency's symbol and the user's number format when
      Econumo knows the currency code ("−£8.00", "+$100.00", never "−GBP 8");
      a code Econumo does not know is shown as the code itself.
- [ ] Inbox's Suggested rules section 📱 (server with `ECONUMO_AI_DSN`, after new
      imported transactions): under the section title a muted hint reads "AI-suggested rules for
      automatically imported transactions. Tap one to review and save it."; each row shows the
      match text, "→ <category> · <payee>" (whichever is set) and "<n> transactions" (no amount or date).
      Dismiss removes the row and lowers the badge without a reload, and is disabled
      offline. Tapping a row opens "Create an import rule" reading "Suggested for <n>
      transactions" with the payee/description match, category and payee prefilled and
      editable, and a live count. Cancel leaves the suggestion. Save creates the rule and
      fills the empty fields of the suggestion's transactions: with no other import
      matching it closes with "Updated <n> transactions"; otherwise it asks "Also apply
      to all your imports?". Save is disabled offline and when neither a category nor a
      payee is set. The category picker lists only categories of the suggestion's kind
      (expense or income).
- [ ] Suggested rule with a new payee 📱 (server with AI, an Apple Pay tap at a well-known chain
      such as Starbucks that has no payee of that name yet, with "Auto-categorize" off so the
      tap stays unfilled): the Suggested rules row reads
      "→ <category> · Starbucks (new)" and the editor's payee field shows "Starbucks (new)". Dismiss
      creates no payee (Settings → Payees unchanged). On another such suggestion, Save creates the
      payee "Starbucks" (listed in Settings → Payees and in the transaction payee picker without a
      reload), the rule naming it, and fills the transactions. If a payee of that name already
      exists in another case or with punctuation (e.g. "starbucks."), the row and the editor show
      that payee without "(new)" and Save creates none; when such a payee was created on another
      device after the Inbox loaded, Save still creates none and the rule names that payee. If the only payee of that name is archived, the
      row and the editor show no payee (no "(new)"), and Save creates none and saves the rule
      without a payee. On a payee-only suggestion (no category) whose payee is archived, the
      editor says "The suggested payee is archived. Choose a payee, or close." and Save stays off
      until a payee or category is picked; when the payee is archived after the editor opened,
      Save posts no rule (no error toast) and shows the same message. On a suggestion naming an
      existing payee that is archived (in Settings → Payees) while the editor is open, Save posts
      no rule, the payee field empties and the same message shows until a payee is picked or the
      field is cleared. Picking another payee in the editor saves the rule with that payee and
      creates none. With the network dropped right after tapping Save and Save tapped again,
      Settings → Payees shows ONE "Starbucks".
- [ ] Suggested rule with a payee typed in the editor 📱: open a Suggested rules row, type a name
      no payee has in the payee field (e.g. "Corner Cafe") and choose "Add «Corner Cafe»": the
      field shows "Corner Cafe (new)". Cancel creates no payee (Settings → Payees unchanged). Done
      again, Save creates the payee, the rule naming it, and fills the transactions; this also works
      over a payee the suggestion already had, and with no category set. Typing an existing payee's
      name in another case or with punctuation uses that payee and creates none. A name only an
      archived payee has empties the field and says "You have an archived payee with this name.
      Choose another payee, or close.". Offline, no "Add" row is offered.
- [ ] Queued import double submit 📱: tapping Save twice quickly on a queued row creates ONE
      transaction; the row reads imported and is gone from the queue, with no error toast. Save
      from two tabs creates ONE transaction: the second tab says "This event is not waiting for
      review." and the row leaves its queue. Skip in one tab racing Save in another: if the Save
      lands first, the Skip is refused and the row reads imported; if the Skip lands first, the
      waiting Save still imports the (now skipped) row, as importing a skipped row from the
      history does. ONE transaction either way.
- [ ] Queued import lost answer 📱: with the network dropped right after Save on a queued row, edit
      the notes and Save again once online: ONE transaction. If the first attempt landed, the
      dialog says an earlier save went through and reopens that transaction in edit mode with the
      new notes on top; Update saves them.
- [ ] Suggested payee after a lost answer 📱: with the network dropped after Save on a suggested
      row that adds a new payee, tapping Save again once online leaves ONE payee of that name in
      Settings → Payees and the rule saved with it.
- [ ] Suggested rule retry 📱: when Save created the rule but the accept failed (an error
      toast), Cancel, reopen the row and Save again: Import rules shows ONE rule for it, and an
      edited match on the retry is saved into that same rule.
- [ ] A readonly (lapsed trial) user sees no Suggested rules section and no suggestions in
      the Inbox badge. 📱
- [ ] Offline, on a device that never loaded the suggestions, the Inbox shows the offline
      notice rather than loading forever. 📱
- [ ] In the rule prompt after an edit, tapping "Create rule" twice quickly creates one rule. 📱
- [ ] Suggestion creation (server with `ECONUMO_AI_DSN`): an Apple Pay tap at a merchant with
      no matching rule, whose category or payee stays empty, adds a Suggested rules row to the
      Inbox within about a minute, without a reload once the app is refocused (or within 60 s
      of a SimpleFIN sync on the page that ran it); with no AI configured, none appears. 📱
- [ ] Automatic assignment 📱 (server with `ECONUMO_AI_DSN`, "Auto-categorize" on): an Apple
      Pay tap at a well-known merchant (e.g. Starbucks), no rule matching it, gets a category
      and a payee within about a minute (the payee is created when the owner has none of that
      name); a tap at an unknown local shop gets a category and no
      payee. No Inbox item appears for the assignment itself. Without a reload (refocus the app
      after an Apple Pay tap; within 60 s of a SimpleFIN sync on the page that ran it), the
      transaction and the budget show the category and the new payee by name, and the payee is
      in Settings → Payees and the transaction payee picker. A tap that gets a payee this way
      loses its description (the merchant text, now the payee's job); one that gets only a
      category keeps it, and so does a tap whose description was edited before the AI answered.
      A SimpleFIN row given a payee keeps the bank's text as its description.
- [ ] AI mark 📱: a tap the AI filled shows a small sparkle instead of the import arrow in the
      account's list (on desktop, hovering it shows "Set by AI"), and its preview shows the same small
      sparkle in front of the category name and in front of the payee name (the payee only when it has
      one; no separate "Set by AI" line; hovering a sparkle shows "Set by AI"). A transaction the AI did not fill, or one a rule filled,
      shows no sparkle (an imported one shows the import arrow). Changing anything on it by hand
      (category, payee, description, amount, date, tag, labels or account; online, or offline
      while the change waits to be sent) swaps the list's sparkle back to the import arrow and
      drops both sparkles from the preview at once, and it stays that way after the sync; so does
      dragging it into another day. Opening it and saving without a change, or dragging it to
      another place within its day, keeps the sparkle. A
      rule applied to it afterwards that fills its
      empty payee removes the sparkle on every device after the next sync. "Set by AI" reads in
      all 11 languages.
- [ ] Automatic assignment never changes a value already set 📱: a payee a rule set is kept
      while the AI fills the empty category. A tap whose category a rule set (payee left empty),
      or one given a category by hand within the minute before the AI answers, gets nothing
      assigned: its payee stays empty, though a Suggested rules row may still appear for it.
- [ ] With "Auto-categorize" off 📱, new taps stay without a category
      and payee (rule suggestions still appear while "Suggest rules" is on); with both switches
      off nothing is assigned or suggested.
- [ ] Rule suggestions for auto-filled taps 📱: with both switches on, taps at the same merchant
      are filled AND listed under Suggested rules ("<n> transactions"); saving the rule fills
      nothing more on them and closes with no "Updated 0 transactions" toast. Changing anything on
      one tap by hand (even only its description) removes it from that suggestion.
- [ ] A hand edit after an AI fill 📱: change an auto-filled tap's category (or payee) by hand,
      then set it back to the value the AI chose: the tap is no longer listed under that Suggested
      rules row. Giving it another category and clearing its payee also removes it (it never
      comes back under a suggestion it disagrees with). Editing only its description or amount
      removes it too; saving it without a change keeps it listed. The same holds
      for a category or description changed through the MCP `update_transaction` tool, and a
      category or tag changed through `bulk_update_transactions`.
- [ ] With both switches on and a Suggested rules row that sets only a payee (no category) for a
      merchant, a new tap there still gets a category within about a minute and is listed under
      that row; with "Auto-categorize" off it is only listed, with no AI call. 📱
- [ ] Two taps at the same new merchant a second apart give ONE Suggested rules row with
      "2 transactions". 📱
- [ ] On a server with only `model`, a Suggested rules row keeps the chat model's category and gets a
      payee only when the merchant matches an existing payee name exactly; with both `model` and
      `decision_model` an existing payee with a similar name is picked by the decision. 📱
- [ ] A payee-only expense suggestion never takes an income row from the same merchant (a refund
      gets its own row, read as income). 📱
- [ ] Accepting a suggestion whose transaction already had a payee set by hand fills only the
      category; "Apply to all imports" afterwards counts that transaction as edited and, without
      "include edited", leaves its payee alone. 📱
- [ ] If the suggestion list fails to load, the Inbox shows the import error and Retry loads
      it again. 📱
- [ ] Archive the category of an open suggestion, then tap the same merchant again: a new
      Suggested rules row appears with a current category, the tap is not lost. 📱
- [ ] Suggested rule retry after the rule was deleted in Import rules: Save creates a new rule and
      the suggestion is accepted (no endless error). 📱
- [ ] In the rule prompt after an edit, if counting all imports fails after Apply, the dialog
      closes (the rule is saved) instead of showing "Loading" forever. 📱
- [ ] Suggested rule Save on a flaky connection (drop the network right after tapping Save, then
      Save again): Import rules shows ONE rule, and the suggestion leaves the Inbox without an
      error. Dismiss retried the same way leaves no error either. 📱
- [ ] Suggested rules list stays in the same order between visits (oldest first). 📱
- [ ] Suggestions come only from live imports: the first SimpleFIN sync's rows older than a
      week, and the queue replayed by mapping a card to an account, suggest nothing. A
      transfer, or a row the owner's rules already fully classify, suggests nothing. 📱
- [ ] A partner's tap on a shared account suggests to the account owner only: it appears in the
      owner's Inbox and never in the partner's. 📱
- [ ] Repeat taps at the same merchant (income and expense kept apart) join the one open
      suggestion: its "<n> transactions" count grows and no second row appears; a different
      merchant gets its own row. 📱
- [ ] Dismiss, then the next tap at that merchant suggests again (dismissal is not
      remembered). 📱
- [ ] The "Suggest rules" AI switch 📱: with it off there is no Suggested rules section and its
      rows leave the badge; switching it back on shows its open rows again.
- [ ] Switching "Use AI features" off clears Suggested rules from the Inbox and the badge at
      once; they do not come back after switching it on again. 📱
- [ ] The AI match text in "Create an import rule" (server with AI): opening the editor from an
      imported transaction fills the match with a short merchant text found in the payee,
      at least 3 characters (a row with no payee text keeps the default and sends no AI request), still editable; with no
      AI, offline, a readonly account or a transaction a rule classified (the prompt updates
      that rule) it stays the plain default, and an answer arriving after "Create rule" was
      pressed changes nothing. 📱
- [ ] A second tap with the same amount on the same card within ±3 days of a
      hand-entered transaction of that amount is adopted (no duplicate); a tap
      already linked from this source is never adopted twice.
- [ ] Rate limit: the 61st ingest within the window from one user is 429 with the
      frozen envelope.
- [ ] With `ECONUMO_RATE_LIMIT_IP=1`, a second failed login with another email from one IP in
      the same minute is 429, while a login from a different IP still gets through; ingest and
      rule preview from one IP stay past the cap.
- [ ] Five wrong passwords for an email from one IP lock only that IP: the owner signs in from
      another IP at once. Past the ceiling (50 failures across IPs) that email is 429 from any IP.
- [ ] Wrong guesses sent all at once count the same as one by one: with a 64-request burst of
      wrong passwords for an email from one IP, only 5 are answered as invalid credentials and the
      rest are 429, and the owner still signs in from another IP.
- [ ] Limits where every request counts hold under a burst too: 64 `remind-password` requests at
      once for one email from one IP send 3 emails and answer the rest with 429.
- [ ] A successful login does not reset the ceiling: signing in to an account while wrong
      passwords reach it from many IPs still ends in 429 after 50 failures. A success still forgives
      that IP's own typos.
- [ ] With `ECONUMO_CLIENT_IP_HEADER` set for the proxy, two clients through it are limited
      separately (unset, they count as one IP). With `ECONUMO_CLIENT_IP_TRUSTED_PROXIES` also set, a
      direct request with a forged header is limited by its real address.
- [ ] A tap whose merchant name exceeds 255 characters is imported with the
      name cut to 255 (no failed row).
- [ ] Manually importing a queued row whose card currency differs from the
      chosen account's opens the dialog with an EMPTY amount and a "Card
      amount: … EUR" line; a same-currency row is prefilled.

## 5b. Imports — SimpleFIN

Preconditions: a SimpleFIN Bridge account with at least one linked bank and a fresh setup token.

- [ ] `/settings/simplefin` (not connected yet, so no page links to it) on a device with no key: one card holds the intro, the setup
      token and passphrase (+ repeat) fields, each a card-style field with its label
      inside (as in the transaction and account dialogs); a passphrase under 12
      characters or a mismatch is rejected inline before any request. 📱
- [ ] The connect card and the foot of the connected page both say Econumo is not
      affiliated with SimpleFIN and that SimpleFIN Bridge is used at the user's own
      risk. 📱
- [ ] Under the setup token field, "SimpleFIN Bridge" in the help line is a link that opens
      https://bridge.simplefin.org/ in a new tab (in every UI language). 📱
- [ ] Connect: after "Connect" the page lists the bridge's accounts, each "Ignored · <currency>", with
      "Nothing is imported from an ignored account. Map it to one of your accounts to start."
      under the list and a "Map" button on each; the source row reads "Never synced", and the network log shows
      `create-source` carrying `credentialCiphertext` starting `v1:` — the access
      URL appears in no request other than `list-external-accounts`/`sync-source`
      bodies.
- [ ] A used/invalid setup token shows the server's error inline; nothing is
      created (`/settings/simplefin` still shows the connect form after reload).
- [ ] Sign out and back in on an unlocked browser (same user): Settings → Automatic import → SimpleFIN (legacy) asks for
      the passphrase again; the login form still has the remembered email when "Remember
      me" was on. 📱
- [ ] Second device (or the same browser after its site data is cleared): the page shows
      the unlock prompt; a wrong passphrase reads "Wrong passphrase."; the right
      one lists the accounts. 📱
- [ ] Two devices, no passphrase yet: open `/settings/simplefin` on device B (it shows the
      "create a passphrase" form), then set a passphrase and connect on device A. More than
      10 minutes later (or after a tap of the sidebar sync button), open Settings → Automatic import → SimpleFIN (legacy)
      on device B: the page settles on the unlock prompt ("Enter your passphrase to use
      SimpleFIN on this device."); the reconnect form, if it shows for a moment, does not
      stay. 📱
- [ ] "Reconnect"
      from the unlock prompt with "I forgot my passphrase" ticked accepts a new
      setup token + new passphrase and replaces the connection (account mappings
      kept). Only while it is ticked the form reads "This sets a new passphrase for all your
      bank connections. The others will need to be connected again." under the checkbox, asks for a new passphrase twice and the button
      reads "Set new passphrase and connect". Unticking it brings back the single "Your
      passphrase" field (emptied) and the "Connect"/"Reconnect" button; after a failed key
      save, unticking and entering the old passphrase connects without sending a new key. 📱
- [ ] "I forgot my passphrase" ticked with a used setup token: the token error shows and
      the passphrase is not replaced (another device still unlocks with the old one). With
      a good token and `create-source` failing (block it in the browser's DevTools),
      pressing "Set new passphrase and connect" again after unblocking connects without a new
      token.
- [ ] A passphrase set on another device in the meantime: open the connect form on device B before
      any passphrase exists, set one on device A, then submit B's form within 10 minutes. It reads
      "Your passphrase was set or changed on another device. Enter that one."; entering that one
      connects without a new setup token.
- [ ] Failed key read 📱: in a browser profile that never loaded the key (a private window),
      sign in with `get-credential-key` blocked in DevTools: Settings → Automatic import → SimpleFIN (legacy) shows the
      error with a "Retry" button and no passphrase fields, never the "create a passphrase"
      form; Retry after unblocking shows the usual form. The same holds in a profile that
      last saw "no passphrase yet" (a second device, before the first one set it): with the
      key request blocked, more than 10 minutes later, the page shows the error and "Retry",
      not the "create a passphrase" form.
- [ ] Connected page layout 📱: the sync card has the last-synced time, then "Sync now" and, before the first sync, "From" with a calendar
      date picker (a sheet on a phone); in a card of their own
      between the sync card and the accounts "How often to sync" (see below) and, for a bridge, "Show pending
      transactions"; after the first sync, "Syncs transactions since <date>" (30 days
      back, or 3 days before the last sync when that is earlier) with a "Change" link that opens the picker, back to the text
      after the next sync; under the last-synced time the same card says
      what the last sync did: only the counts above zero ("12 imported · 2 queued"), "No new
      transactions", "Completed with errors" or "Failed" with the time of that attempt and why; its last row is the plain link
      "Import history" (shown once a run exists). The name is only in the page title.
      During a sync the button reads "Syncing…" and neither it nor the card changes its size; an account row shows its currency; only Reconnect and the red "Disconnect SimpleFIN" sit centered at the
      bottom (there is no "Forget this device"). "Reconnect" there opens the reconnect form with a Cancel
      that returns to the page.
- [ ] "Disconnect SimpleFIN" asks "Disconnect SimpleFIN?" and says "Account links, import
      history and items waiting for review for SimpleFIN will be removed. Transactions
      already in Econumo stay, but lose their import details."; confirming removes the
      source (the page shows the connect form without a passphrase, the key stays on
      the device) and keeps the previously imported transactions, no longer marked as imported.
- [ ] After that passphrase reset, a device still unlocked under the OLD
      passphrase opens Settings → Automatic import → SimpleFIN (legacy) to the unlock prompt reading "Your
      passphrase was changed on another device…" (not the reconnect form); the
      new passphrase unlocks it and Sync now works. 📱
- [ ] Map a bridge account to an owned account: it moves to the mapped accounts and toasts
      "Mapped. Sync now to bring in its transactions."; no run appears in Import history. After
      "Sync now" the imported transactions carry the Imported badge and their provenance sheet
      names the SimpleFIN source.
- [ ] Create the account while mapping 📱: with nothing typed the account picker ends with "Add «<bank account>»" and
      "Type a name to create it"; a typed new name offers "Add «<name>»" instead. Either opens the New account form over the
      mapping with that name and the bank account's currency; Add returns to the mapping with the new account picked and Map
      enabled, Cancel returns with nothing picked. The suggestion is absent when an account of that name exists, when the bank gave no name, and offline.
      For an Apple Wallet card the form starts with the default currency.
- [ ] Unmap 📱: the question says the account becomes ignored and what was imported stays;
      confirming makes it "Ignored", and a sync brings nothing of it. Mapping it again and
      syncing brings the transactions made since the date the page shows, and none twice.
- [ ] A second account mapped after the first syncs 📱: until something came from it, the page
      shows the "From" date picker instead of "Syncs transactions since …", so that an earlier
      start can be chosen; the next sync uses that date.
- [ ] How often to sync 📱: SimpleFIN's, a bridge's and a bank connection's page have the
      select "How often to sync": every hour, 3, 6 or 12 hours, once a day (the default), a week
      or a month. The choice is saved at once and is the same on another device; offline the
      select is disabled. It is absent for a service that cannot sync without its user, and on
      Apple Wallet's page.
- [ ] Mapping a never-synced SimpleFIN account onto an account in another currency
      (USD bank → EUR account): picking the EUR account shows "This bank account is in
      USD. Its amounts will be converted to EUR, the currency of this account." under
      the picker, and Map still maps; the first sync then imports converted amounts.
      Picking a USD account, or a bank account that reports no currency, shows no
      such line. 📱
- [ ] Once that SimpleFIN account has synced, remapping it onto an account in another
      currency is refused with "The currency of this imported account does not match
      the selected account." (the dialog shows no conversion line then).
- [ ] "Sync now" pulls new transactions for a mapped account; a fully completed
      run toasts "{n} imported, {m} matched" (a partial or failed run shows no
      toast — the run summary card is the only record of it).
- [ ] Sync with a "From" date after today, or a range longer than 400 days, is
      accepted by the form (there is no client-side check) but rejected by the
      server (`import.sync_range_invalid`) and surfaced as a toast; "From"
      (after "Change" once synced) defaults to 30 days back, or to 3 days before the last
      sync when that sync is older (a sync 2 days ago still syncs 30 days; one 50 days ago
      syncs 53), never more than 399 days back. The sidebar's automatic sync uses the
      same window.
- [ ] Sync twice with the same window: the second run reports 0 imported, 0
      matched (exact duplicates are skipped) and the last-synced timestamp
      advances.
- [ ] An Apple Wallet tap transaction later confirmed by SimpleFIN's posted
      version of the same purchase (same merchant tokens, within the
      tip-tolerance window) is adopted and its amount corrected to the posted
      value ("amounts updated" count > 0) rather than creating a second
      transaction — needs Apple Wallet connected on the same account too.
- [ ] A hand-entered transaction with the exact same amount as an incoming
      bridge row, dated within a few days of it, is adopted (matched count)
      rather than duplicated.
- [ ] Ignored bridge account with transactions: a sync stores nothing of it, in the Inbox, in
      Import history or in the counts.
- [ ] Rows an older version queued for an unmapped bank account: the account stays under "Needs
      mapping" with Map and Ignore, and no sync adds to them. The Inbox's To review section
      shows them with the "Account not mapped" reason under a group headed "<account> ·
      SimpleFIN" with a "Map to account" link; mapping replays them ("{n} imported, {m} matched,
      {s} skipped"), Ignore removes them. Tapping a queued row
      opens the add-transaction dialog with a "SimpleFIN · <account> · Bank amount: USD …"
      line under the amount (Apple Wallet rows keep their card heading and "Card
      amount"). 📱
- [ ] Per-account failure (one linked account's transaction write errors
      mid-sync while another account succeeds — not triggered by a missing
      rate or a deleted account, both of which queue their events instead):
      the run shows "Completed with errors", the failing account's error is
      listed under the run summary, other accounts' rows still import.
- [ ] Bridge unreachable: "Sync now" toasts the server's "try again in a few
      minutes" message; the last result on the page's sync card and the Inbox's Sync problems row
      read "SimpleFIN could not be reached. Try again in a few minutes." (in the app's
      language), and the failed state stays on the page until the next successful sync.
      In Import history and on the run's page the Failed run reads "SimpleFIN could not be
      reached during this sync." (no "try again"), with no "This run touched no
      transactions." under it.
- [ ] Access URL revoked in the bridge (or the connection deleted there): "Sync
      now" toasts the "access URL is no longer valid, reconnect" message rather
      than the unreachable one, so the user reconnects instead of retrying. The last run
      on the page and the Inbox's Sync problems row keep that reconnect message; in Import history
      and on the run's page the Failed run reads "SimpleFIN rejected the saved connection
      during this sync." (no "Reconnect").
- [ ] A run where some bridge rows cannot be parsed reports "Completed with
      errors" with a non-zero failed count and no success toast (never a clean
      "Completed"); the rows are listed in the Inbox's Failed imports section.
- [ ] Run detail names each row's bank account the way the run summary does
      (the bank's own account name, falling back to the bridge id) — never a
      bare `ACT-…` id when the source's accounts are known. 📱
- [ ] Sidebar sync button 📱: with SimpleFIN connected, an account mapped and the device
      unlocked, a tap also syncs SimpleFIN if the time set in "How often to sync" has passed since
      its last sync, on any device (never synced counts as passed), and, when anything came in,
      toasts "N imported, M matched, F failed". Before that time a tap only refreshes, no new run
      in Import history; with the interval at "Every hour" a tap 61 minutes later syncs. With no
      account mapped it never syncs. Nothing syncs without a tap. A failed sync is tried again by
      a tap after 10 minutes; one that got no answer from the server (offline, a timeout) by the
      next tap. Each source has its own times. Locked on
      this device or on plain http a tap never syncs and never asks for the passphrase; with
      SimpleFIN off it never syncs SimpleFIN. The SimpleFIN page's Sync now has no limit.
- [ ] Settings → Data → Import & export files holds exactly two rows, "Import file" and
      "Export CSV", with or without SimpleFIN or bridge connections: no "Sync <name>"
      rows (a source syncs from its own page's Sync now and from the sidebar). 📱
- [ ] Import history is per provider; Settings → Data has no "Import history"
      row and `/imports/runs` is gone 📱.
- [ ] SimpleFIN → "Import history" (`/settings/simplefin/history`; crumbs
      Settings › SimpleFIN) lists that source's sync runs newest first with
      status, counts and errors; a run opens its detail
      (`/settings/simplefin/history/<id>`, back returns to the list); a
      transaction deleted after import shows struck-through with "Deleted
      since"; queued rows read "Waiting for review". Only a "Deleted since"
      row opens: a dialog with the payee, amount, Account (the bank's name),
      date, the deleted explanation and "Import again" (see below); the other
      rows have no actions. 📱
- [ ] Import again 📱: delete an imported SimpleFIN transaction, then sync again — it is
      NOT re-imported. Open its "Deleted since" row in the run detail → "Import again":
      the dialog closes with "Imported again", the row reads Imported (no strike-through)
      in the same place in the same run, and the transaction is back on the account. Offline the button is
      disabled. The same works for an Apple Wallet tap from Apple Wallet → Import history.
- [ ] Card payment as a transfer 📱: enter a transfer checking → credit card by hand,
      then sync SimpleFIN with both accounts mapped. The checking debit and the card's
      payment credit (same amount, within 3 days) are both matched to that one transfer
      (matched count 2, no new income or expense), in one sync or in two. A transfer in
      two currencies matches the card side by the recipient amount. Fixing an earlier
      wrong import: delete the income transaction the card payment created, enter the
      transfer, open the deleted row → "Import again" toasts "Matched to an existing
      transaction" and creates nothing; the run summary now counts it as matched (one
      fewer imported, one more matched) and the row stays where it was.
- [ ] Apple Wallet → status card → "Import history" (shown once a tap has
      arrived; `/settings/apple-wallet/history`; crumbs Settings › Automatic import ›
      Apple Wallet) lists every tap newest first, grouped by day on the device's
      clock: merchant, card name, local time, outcome (Imported / Deleted since
      — struck through / Waiting for review / Skipped) and the amount in the
      tap's currency. Taps whose payload could not be read are not listed (they
      stay under the Inbox's Failed imports). With more than 50 taps "Show
      more" loads the next 50 until none are left. A direct API request with
      an offset above 2,147,483,647 (including 4,294,967,296) returns an empty
      page on SQLite and PostgreSQL, without wrapping to the first page or
      returning a server error. 📱
- [ ] Tapping a history row 📱: an Imported row opens the regular transaction
      preview (Edit and Delete work as on the account page; tapped before the
      transactions have loaded, it opens once they have). A Skipped row (skip
      rule, ignored card or skipped by hand) opens a dialog with the merchant,
      amount, card and local date/time, "This transaction wasn't added to
      Econumo." and "Create transaction": the transaction form opens
      prefilled (type, mapped account, amount, merchant), saving it links the
      tap — the row reads Imported, it leaves the Inbox's Skipped list, and no
      unskip happens if the form is cancelled. A Waiting row says it is waiting
      in the Inbox and offers the same button; a Deleted-since row says it was
      imported and deleted later and offers "Import again" instead (no "Create
      transaction").
- [ ] Rate limits: the 6th `claim-setup-token` within 15 minutes and the 11th
      `sync-source` return 429 with the standard envelope.
- [ ] Ingest-scoped PATs get 401 on every SimpleFIN endpoint; a read-only
      (trial-ended) user gets 402 on `claim-setup-token`, `set-credential-key`,
      `sync-source`.
- [ ] Apple Wallet regression: §5a still passes unchanged (the `cards` list,
      queue, and provenance UI share code with the SimpleFIN account list).

## 5c. Imports — Rules

Preconditions: at least one import source with a completed run (§5a or §5b) whose transactions are still unedited.

- [ ] Edit an imported transaction and change only its category: after "Update"
      a "Create an import rule" prompt opens with the payee prefilled as a
      trimmed match value (store number, city, state and processor prefix
      dropped) and a live "Matches N transactions in this import" count that
      updates as the value is edited. 📱
- [ ] Edit the same transaction again changing only notes/amount/date: no prompt.
      Re-open it and pick the category the import already applied (or that a
      previous rule set): no prompt.
- [ ] After creating a rule from a transaction and applying it (that source row
      is counted as "skipped — you edited it"), re-open THAT transaction and
      save a notes-only change: still no prompt, and no second copy of the rule
      is ever offered. Changing its category again does prompt.
- [ ] Prompt → "Create rule" → "Apply": the matching unedited transactions in
      that import take the category; "N skipped (you've edited these)" names
      the edited ones and the "Also update the N transactions you edited"
      checkbox is off by default. Ticking it rewrites them too. Counts use
      singular and plural: "Also update the 1 transaction you edited".
- [ ] After applying to the run, the "Also apply to all your imports?" step
      shows its own count across every provider; "Apply to all imports" updates
      the older imports from any source, "Done" leaves them alone. "Not now" on
      the first step creates nothing. A transaction with no run (an Apple
      Wallet tap imported straight away) gets one step: "Apply this rule to N
      matching transactions across your imports?" ("1 matching transaction"
      when there is one). Rules created from the
      prompt or the Import rules page apply to imports from every provider.
- [ ] The live "Matches N transactions" line (prompt, suggestion editor, Import
      rules editor) counts every transaction the rule matches, also the ones it
      already classified (re-opening a rule already applied still shows its
      matches, not 0). While the count cannot be loaded (server error) the line
      stays empty instead of "Loading your data".
- [ ] The apply question appears only when the rule would change at least one
      other transaction: after "Create rule", if nothing else in that import
      would change, the run step is skipped (straight to "Also apply to all
      your imports?" when older imports would change); if nothing anywhere
      would change, the dialog just closes. The edited transaction itself is
      never counted. The all-imports step is likewise skipped after applying
      to the run when no other import would change.
- [ ] A transaction that a rule classified (Import rules page shows the rule):
      changing its category offers "Update rule" (match shown read-only, no
      editor) rather than a second rule; the rule's targets change.
- [ ] Same flow on a rule that sets two or more labels: add a THIRD label to an
      imported transaction and choose "Update rule" — the rule keeps its
      original labels and gains the new one (the label set is unioned, never
      replaced by the single added label).
- [ ] Settings → Data → Import rules (not linked from Import & export files) looks
      like the Categories page: "Add rule" above the info box on desktop (a "+"
      in the header on a phone, plus a full-width search), back returns to
      Settings. Rules list in priority order as plain rows: classify rules
      show their category's icon and the targets under the match, skip rules a
      red block icon and "Matching transactions are not imported". There is no
      archive switch and no "Reorder list" (A–Z) button — order matters. The
      row's ⋮ menu (a sheet on a phone) offers Edit and Delete; Delete asks
      "Delete this rule?"; drag (or focus the grip, Space, arrow, Space)
      reorders and the order survives reload. "Add rule" is available; there
      is no bulk "Suggest rules" action, even with an AI provider configured. 📱
- [ ] Rule editor layout: a "When" card reads as a sentence (Payee/Description
      and contains/starts with/is exactly pills above the text, an "Aa" toggle
      for case sensitivity), then "Then" with a Classify/Skip switch.
      Classify shows the transaction dialog's own Category and Payee pickers
      (type to search, "Not set" when empty) and the tag/label chips;
      Skip replaces them with "Matching transactions are not imported".
      As in the transaction dialog, typing a new name in Category or Payee
      offers "Add «name»", which creates it and selects it, and the Tag & labels "+"
      creates a tag or label and ticks it. The Category card's Expense / Income
      switch picks which kind the list shows and which kind a new category
      gets; switching it to the other kind clears a picked category. Only your own categories, payees, tags and labels are offered
      (not ones shared in by a connection), and a read-only user gets no
      "Add" row and no "+". The
      "Matches N imported transactions" count appears once the rule can be
      saved (a classify rule needs something to set) — no 400 from
      `preview-rule` while it cannot. The "Create an import rule" prompt uses
      the same "When" card. 📱
- [ ] A skip rule with prefix "PAYMENT THANK YOU" on description: the next
      sync/ingest of a matching row lands as `skipped` in the run summary and
      creates no transaction; a classify rule on payee sets category/payee/
      tag/labels on newly imported rows only where the row had none.
- [ ] A rule's category only reaches transactions of its own kind: with
      "Amazon → Shopping (expense) + payee Amazon" above "Amazon → Refunds
      (income)", an Amazon purchase gets Shopping and payee Amazon, an Amazon
      refund (income) gets Refunds and still payee Amazon. A rule whose only
      target is an expense category neither counts nor changes income rows in
      its "Matches N" preview and its apply. With a category picked, the
      editor says "Only expense (income) transactions get this category".
- [ ] Typing in either rule editor fires `preview-rule` on a 300 ms debounce and
      it is capped per user (`ECONUMO_RATE_LIMIT_PREVIEW_RULE`, default 120 per
      window): set it to 1 and the second preview returns 429 with the standard
      envelope while the rest of the editor still works.
- [ ] Ingest-scoped PATs get 401 on every rule endpoint; a read-only
      (trial-ended) user gets 402 on `create-rule`/`update-rule`/`delete-rule`/
      `apply-rule` and 402 on `preview-rule` as well, and 200
      on `get-rule-list`.

## 5d. Imports — Bridges

Preconditions: two copies of the example bridge (`github.com/econumo/bridge-example`), e.g.
`BRIDGE_TOKEN=<token A> PORT=8192 go run .` and `BRIDGE_TOKEN=<token B> PORT=8193 go run .`
(each token 32+ characters from `A-Z a-z 0-9 . _ ~ -`, e.g. `openssl rand -hex 32`), and
`ECONUMO_IMPORT_BRIDGES=Example=http://localhost:8192,Second Bank=http://localhost:8193`.
Run the section once with SimpleFIN on; run the items marked **(SimpleFIN off)** again with
`ECONUMO_IMPORT_SIMPLEFIN=false`. The guide is `docs/import-bridges.md`.

- [ ] Where they are 📱: Settings → Automatic import lists "Example" and "Second Bank"
      (in the setting's order); Settings itself has no
      row per bridge. They open
      `/settings/bridges/example` and `/settings/bridges/second-bank`, titled with the
      bridge's name, back returns to Automatic import. Once connected, a bridge is on
      Automatic import with the time of its last sync. An unknown id (`/settings/bridges/nope`)
      returns to Settings.
- [ ] Boot check: `ECONUMO_IMPORT_BRIDGES=Bad_Name=http://x:1` (or a host with an underscore,
      a path, a doubled comma, two entries on one address, 11 entries) stops the server with
      `ECONUMO_IMPORT_BRIDGES: entry N: …`, and the message never contains the URL.
- [ ] First connect, no key yet 📱: Example's page shows "Set up syncing through Example
      Bridge…", the disclaimer naming Example, the token field with no placeholder and "Paste
      the token set for Example. If someone else runs it, ask them for the token." under it
      (no link), and Passphrase + Repeat
      passphrase. Pasting token A (the bare token, no Base64) and a passphrase connects: the
      bridge's "Checking" and "Savings" accounts are listed as "Ignored" and the source
      reads "Never synced". While Connect runs, the token and passphrase fields are disabled.
- [ ] Connect with a key already set 📱: on Second Bank's page (same user, same device, key
      unlocked) only the token is asked; token B connects. On a device where the key is
      locked, the form asks "Your passphrase" plus the token; a wrong passphrase reads
      "Wrong passphrase." and the token is not spent (the same token works next).
- [ ] Forgot passphrase 📱: on a locked device the connect form offers "I forgot my
      passphrase, set a new one"; "This sets a new passphrase for all your bank connections.
      The others will need to be connected again." shows under it only while it is ticked, the button then reads "Set new passphrase and
      connect", and unticking undoes both. Ticking it and connecting with a new passphrase works; afterwards
      every other connection made under the old passphrase (the other bridge, SimpleFIN)
      shows its reconnect form, which also offers "Disconnect <name>".
- [ ] Wrong token 📱: pasting token B on Example's page shows "Example did not accept this
      token. Check that you copied the current token for Example." and creates
      nothing. With Example's bridge stopped, Connect shows "Example could not be reached.
      Try again in a few minutes."
- [ ] Standard setup token: `printf '%s' "http://localhost:8192/claim/<token A>" | base64`
      pasted on Example's page connects; the same for port 8193 pasted on Example's page is
      rejected with the "did not accept this token" message and the 8193 bridge receives
      no request.
- [ ] Mapping 📱: the "Map" button on Example's "Checking" (read aloud as "Map to account
      Checking"; the Inbox group's link reads "Map to account") opens the account picker and maps it
      (USD account), Remap, Unmap and Ignore work as on SimpleFIN's page. Before the first
      sync, picking an account in another currency (Example's USD "Checking" → a EUR
      account) shows "This bank account is in USD. Its amounts will be converted to EUR,
      the currency of this account." and still maps (the first sync imports 4.50 as the
      converted amount); an ignored, never-synced account mapped instead warns the same
      way. Once the account has synced, remapping onto another currency is refused with
      the currency message.
- [ ] Sync from the page 📱: Sync now on Example's page imports the mapped account's
      transactions and toasts "N imported, M matched"; the page then reads "Last synced …"
      and "Syncs transactions since <date>". A second sync of the same window imports 0.
- [ ] Sync errors 📱: with Example's bridge stopped, Sync now on Example's page toasts
      "Example could not be reached. Try again in a few minutes." After Example's token
      changes, it toasts "The saved Example connection is not valid. Reconnect Example with
      a new setup token." Settings → Data → Import & export files has no sync rows.
- [ ] Sidebar sync 📱: with SimpleFIN and both bridges connected and unlocked, a tap of the
      sidebar sync button syncs every source with a mapped account whose "How often to sync" time
      has passed (one new run in each source's Import history) and toasts the totals when
      anything came in; a second tap at once syncs none. Syncing Example from its page
      and then tapping the sidebar syncs only the other two. A source whose credential
      this device cannot decrypt (connected under an older passphrase) is skipped and the
      others still sync.
- [ ] Inbox sync problem 📱: with Example's bridge stopped, a sync of Example lists
      "Example sync failed" with the time and "Example could not be reached. Try again in a
      few minutes." under Sync problems and in the badge, in the app's language; tapping it
      opens `/settings/bridges/example`. The failed run in Example's Import history and on
      its run page reads "Example could not be reached during this sync." After Example's
      token changes, the Inbox reason reads "The saved Example connection is not valid.
      Reconnect Example with a new setup token." and the failed run "Example rejected the
      saved connection during this sync."; under a later successful run the history never
      asks to reconnect. A successful sync clears the Inbox row. A failed run that kept no reason (one from an
      older version) reads "The sync did not finish."
- [ ] Queue wording 📱 (rows an older version queued for "Savings" before it was mapped): they are in the
      Inbox's To review section under a group headed "<account> · Example", each reading
      "… · Account not mapped" (never "Card not mapped"); the group offers "Map to account"
      and "Ignore". With Second Bank also holding an unmapped account of the same id, its
      group is headed "<account> · Second Bank", so the two groups differ. The account is
      named by the bank's name; where the device does not know
      it, by "Unnamed account" and the end of its id. On Example's page the
      same account under "Needs mapping" reads the bank's name ("Savings"). Tapping a row
      opens the add-transaction dialog with "Example · <account> · Bank amount: USD
      <amount>" under the amount (never "Card amount"). On a 390 px phone with a long bridge name
      the group heading and that line wrap onto a second line (the source's name is never cut
      off), and "Map to account"/"Ignore" keep their size. Mapping "Savings" replays the queue.
- [ ] History 📱: Example → "Import history" (`/settings/bridges/example/history`; crumbs
      Settings › Automatic import › Example) lists Example's runs only, never Second Bank's or SimpleFIN's; a
      run opens at `/settings/bridges/example/history/<id>` with crumbs Settings ›
      Automatic import › Example › Import history. On a phone (no breadcrumbs) both pages read "Example" under the
      "Import history" / "Import run" title, and Second Bank's read "Second Bank" (SimpleFIN's
      read "SimpleFIN"). Opening that run's id under another provider's address
      (`/settings/bridges/second-bank/history/<id>` or `/settings/simplefin/history/<id>`)
      redirects to `/settings/bridges/example/history/<id>`; a SimpleFIN run opened under
      Example's address redirects to SimpleFIN's. After "Disconnect Example", the browser's
      Back to a run page (or its saved address) shows only "This import run no longer
      exists." with "Back to Example", never the run's old summary or rows. The same holds
      when Example is disconnected in another tab: opening the run again in this tab within
      a few minutes may show its summary for a moment, then the same "no longer exists"
      state, with no wait of several seconds.
- [ ] Provenance 📱: an imported Example transaction's preview shows the import line
      starting with "Example · checking · …"; the badge and "Deleted since" / "Import
      again" work as for SimpleFIN.
- [ ] Reconnect 📱: change the Example bridge's `BRIDGE_TOKEN` and restart it. Sync now on
      Example's page toasts "The saved Example connection is not valid. Reconnect Example
      with a new setup token." Reconnect opens "Paste a new setup token from Example
      Bridge…" with Cancel (back to the page); the new token reconnects, the mappings are
      kept and Sync now works again.
- [ ] Disconnect 📱: "Disconnect Example" asks "Disconnect Example?" with the same sentence
      naming Example ("Account links, import history and items waiting for review for Example
      will be removed. ..."); confirming removes the
      connection, its mappings, queue and history (the page shows the connect form without
      a passphrase) and keeps the imported transactions. Second Bank and SimpleFIN stay
      connected and unlocked.
- [ ] One passphrase 📱: with SimpleFIN and both bridges connected, sign out and back in
      (or open a second browser): each page asks for the passphrase; unlocking on one page
      unlocks the other two without asking again.
- [ ] **(SimpleFIN off)** Bridges without SimpleFIN 📱: Automatic import lists
      Example and Second Bank, not SimpleFIN; connecting, mapping, Sync now and the sidebar sync
      work; SimpleFIN appears nowhere and
      `/settings/simplefin` shows the not-found page. A SimpleFIN connection made earlier is
      not listed and not synced, and is back when SimpleFIN is switched on again.
- [ ] Renamed bridge, same id 📱: change the entry to `example=http://localhost:8192` and
      restart. After a reload, opening the bridge's page shows "example" as title and
      heading, the connection, mappings and history are intact, and the provenance line
      reads "example · …". Automatic import and the Inbox show "example" once
      the app has read the bridge list again (opening the page does it at once).
- [ ] Removed bridge 📱: remove Second Bank from the setting and restart. An open
      `/settings/bridges/second-bank` page (or its history, or a run) returns to Settings,
      Automatic import then has no Second Bank row, and the sidebar sync leaves it out. Put the entry back and restart: the
      connection, mappings and history are back.
- [ ] Empty setting 📱: with `ECONUMO_IMPORT_BRIDGES` unset Automatic import has no bridge rows
      and `/settings/bridges/example` returns to Settings. SimpleFIN looks as before except
      the forgot-passphrase sentence, the key-read Retry and the queue wording ("Account not
      mapped", "Bank amount").
- [ ] Failed key read 📱: in a private window, signed in with `get-credential-key` blocked in
      DevTools, a bridge's page shows the error with "Retry" and no passphrase fields; Retry
      after unblocking shows the usual form.
- [ ] Failed bridge list 📱: block `get-bridge-list` in DevTools while online, then reload a
      bridge page visited before (a bridge page always reads the list again): the page
      still shows its form, with the error row ("The list of bank connections could not be
      refreshed.") and "Retry" above it. Automatic import
      shows the same error with "Retry" below the bridge rows from
      the earlier visit (never as "no bridges"). Still blocked, reload it and the
      bridge page again, more than once: the rows and the page title ("Example") stay, with the
      error row and "Retry" once the read fails. Retry after unblocking removes the error.
      With SimpleFIN off, in a profile that never loaded the list, blocked, Settings still
      shows the Automatic import row and its page the error row.
- [ ] Plain http 📱: opened over plain http from another machine, a bridge's page shows only
      "Example needs Econumo opened over https (or on localhost)…".
- [ ] Offline 📱: a bridge's page opened offline after a visit shows the cached page with
      Sync now, Connect, Reconnect, Disconnect and Map disabled; never visited on this
      device, it shows the offline notice. Automatic import keeps bridge rows from the last visit.
- [ ] CLI `bridge:list`: prints one line per bridge, `<name>  configured  <n>
      connection(s)` for each entry and `<id>  not configured  <n> connection(s)` for a
      bridge found only in stored connections; with neither, `No bridges.`
- [ ] CLI `bridge:rename Example "Example Two"` (server stopped): prints `Moved N
      connection(s) from bridge:example to bridge:example-two.` and the order line; after
      changing the setting to `Example Two=http://localhost:8192` and starting the server,
      the connection, mappings and history show under "Example Two". It refuses an invalid
      new name, two names with one id, an id with no connections and a new id that already
      has connections, and changes nothing then.
- [ ] CLI `bridge:delete "Second Bank"` (server stopped): refused while the entry is in the setting
      (`… is still listed in ECONUMO_IMPORT_BRIDGES: remove the entry first`). With the entry
      removed it prints the count, the order line and `Run again with --force.`, deleting
      nothing; with `--force` it ends `Deleted N connection(s).`, the connections are gone
      as after Disconnect, and the imported transactions stay.

Pending bank rows: except the SimpleFIN item, every item here needs a bridge that returns
pending rows for `pending=1`, such as the example bridge with its companion change in
`econumo/bridge-example` (today's row is a hold until noon UTC, then booked). Map Example's
"Checking" onto a USD account first.

- [ ] Pending at bank 📱: before noon UTC, Sync now
      on Example's page toasts "N imported, M matched, K pending at bank". The mapped account's
      page shows "Pending at bank · <sum>" (the number of holds instead when any is in another currency) on a grey card with an amber clock above the transaction list, with
      clock-marked muted rows (payee, date or "No date", signed amount); a row cannot be opened, dragged or selected. The balance is
      the same as before the sync and "<sum> pending · not in balance" shows under it. On a phone the card is
      full width above the list.
- [ ] More than five holds 📱: the card shows five rows and "Show all K"; after "Show all K"
      every hold is reachable inside the card and the button reads "Show fewer".
- [ ] Fold the card 📱: the heading line ends with "Hide"; tapping the line folds the card to
      that one line, "Pending at bank · <sum>", now ending with "Show"; tapping again opens it. The choice is remembered on this
      device: reload, or open another account with holds, and the card is in the same state.
      The line under the balance and the clock marks stay either way.
- [ ] Pending only 📱: a sync that imports nothing but finds holds toasts "Nothing new
      imported, K pending at bank", on the source page and from the sidebar sync button.
- [ ] Clock mark 📱: the sidebar row, the collapsed rail button and the phone account tile of
      that account show a small amber clock; no other account does. A screen reader reads the rail
      button as "<account> · Pending bank transactions", and the row and tile include
      "Pending bank transactions".
- [ ] Pending with problems 📱: a sync whose answer carries an `errors` entry but still holds
      toasts "Synced with problems: N imported, M matched, K pending at bank". A sidebar pass
      where one source fails (stop Second Bank) and Example finds holds toasts "Nothing new
      imported, K pending at bank, 1 failed".
- [ ] Pending offline 📱: with the account page open, go offline: the card and the hint stay.
      A cold start offline (reload while offline) shows no card and no hint.
- [ ] Hold settles 📱: after noon UTC the next sync removes the hold from the card and
      imports the booked row once (a further sync imports 0); with no holds left the card,
      the hint and the clock mark are gone. A hold dated days before the sync's start date
      goes the same way once the bridge stops returning it: a clean sync covering today keeps
      only the holds the bank still reports, whatever their dates.
- [ ] Holds with a warning: when the bridge's answer carries an `errors` entry, the sync only
      adds or updates holds; one the bridge stopped returning stays on the card until a clean
      sync (or until it has gone unreported for 14 days, which the unit tests cover).
- [ ] Mapping changes 📱: Ignore or Remap Example's "Checking" and its holds disappear from the
      old account at once (no sync needed); Disconnect Example and they are gone; after a
      reconnect they stay gone until the next sync.
- [ ] SimpleFIN never pending: a SimpleFIN source never shows a pending card, hint or clock
      mark, and its sync toasts never mention "pending at bank".
- [ ] Shared and never counted 📱: a member with read-only access to the shared account sees the
      same card and clock mark. A hold never appears in a budget, a report or a low-balance
      warning.
- [ ] Show pending transactions 📱: Example's page has a "Show pending transactions" switch,
      on by default, with "Purchases your bank has not booked yet. They are shown on the
      account and not counted." under it; SimpleFIN's and Apple Wallet's pages have none.
      Offline the switch is disabled.
- [ ] Switch off 📱: turning it off removes the card, the hint under the balance and the clock
      marks of Example's accounts at once, for the owner and for every member of a shared
      account (another member's own bridge on the same account still shows its holds). A
      sync while off still runs but its toast never mentions "pending at bank". A read-only
      user's attempt fails with the read-only message and the switch returns to its state.
- [ ] Switch on again 📱: turning it back on shows the holds at once, with no sync (the
      sync kept them while hidden: a hold the bank added meanwhile is there too).

## 5e. Imports — Automatic import and bank connections

Preconditions: the fake bank of `github.com/econumo/bridge-kit` (`bridges/example`),
added with `bridge:add "Example" <address>` (its secret on standard input). Its services and
the answers they take are in its README; the common ones: name `demo`, password `pä ss"wörd`,
code `004217`. The protocol is described in `docs/econumo-bridges.md`.

- [ ] One page 📱: Settings → Automatic import lists what is connected first ("Connected"), each with
      one line, the first that applies: "Sign in", "Enter your passphrase" (this device is locked), "The last sync had a problem" (red),
      "Choose where its accounts go" (until one is mapped), "Never synced" or the last
      sync. Apple Wallet is always the first row, "On your iPhone" under its name (here and among the available), with "Needs mapping" (a card waits for an account), "No payments yet" or
      "Last payment <date>" (the phone's own time). A row opens that connection's own page, back returns. With nothing connected, one
      sentence says what the page is for instead.
- [ ] Available connectors 📱: below, as tiles, three in a row (on a phone
      more than three are one row that scrolls sideways, with a part of the next one in sight): Apple Wallet (a wallet icon) first while it is not set up, then the services that reach many banks
      (SimpleFIN, Plaid, "Bank Hub") by name, then the bridges of §5d. A tile has the logo its bridge sends, or the first letter,
      the name, "via <bridge>" unless it has that name, and where the service works: one or two countries by name ("US and
      Canada"), more as "3 countries", nothing if the bridge does not say. They stay, all of them, whatever is typed in the
      search. The built-in SimpleFIN is never among them; one that is connected is named "SimpleFIN (legacy)" here, on its own
      page and in the Inbox, to tell it from a bridge that offers SimpleFIN too. A connected service leaves the list if its
      users have an account there (SimpleFIN), and stays otherwise (Plaid), to add another bank.
- [ ] Find your bank 📱: under the connectors, a search field and the banks: direct ones by name, then those an
      intermediary lists, each "via <name>". A bank connected already is only found by its name, and choosing it offers to
      open it or to "Connect another login". With nothing left at all the page reads "There is nothing more to connect right
      now." Every row of an added bridge also names the bridge ("via Example" under "Lakeside Bank"), once and not when the
      row has that name itself, and so do the connected rows and the page of a connection. Five banks show at first, the rest
      is behind "Show all N". One line ends the list: "Can't find your bank? It may still work with one of the connectors
      above." with a service that reaches many banks on offer, otherwise "There are more banks. Type the name of yours to
      find it." when only a search finds some of them.
- [ ] Which banks a connector supports 📱: choosing SimpleFIN or Plaid itself (not a bank "via" it) shows "See which banks
      <name> supports" in the dialog, which opens its public list of banks in a new tab. It is not there for a service
      without such a page.
- [ ] Folding 📱: once a bank is connected (Apple Wallet alone does not count), the search and the list are hidden behind "Show" next
      to "Available connectors"; "Hide" folds them again and clears the search. With no bank connected
      they are open and there is no button. Reloading the page folds them again. Without any added bridge there is no search field.
- [ ] Search 📱: typing a bank's name searches all bridges at once; results that need an
      intermediary read "via <name>"; the start of a bridge's or an intermediary's name (from three
      letters: "exa") finds everything it offers, after the banks with such a name; from three letters on, banks the bridges look up
      elsewhere are added below without moving the rows above. A name nobody knows reads
      "Nothing found for this name." over the "Can't find your bank?" line, unless a connector above has that name.
- [ ] Password and code 📱: the first question asks for name and password, the second for the
      code. A wrong code reads "This was not accepted. Check it and try again." and what
      was typed is still there to correct, the password too (hidden, the eye shows it); "Send the code again" gets a new code and the question stays.
      "Econumo passes this on and never saves it. It keeps only the connection, locked with your
      passphrase." is under the fields. After
      the last answer the page of the connection opens with its accounts, each "Ignored" with a
      "Map" button.
- [ ] Approval 📱: "Waiting for an answer. This goes on by itself." shows and the dialog goes on
      without a tap once the approval is there.
- [ ] Captcha and choice 📱: the picture shows (it can be read aloud as "Picture with the
      characters to type"), then the choice.
- [ ] The bank's own page 📱: "Open <host>" names the host and opens it in a new tab; the dialog
      waits. Coming back on `/import/bridge-callback` in the same browser reads "You can close
      this page" and the dialog goes on. In another browser it offers the address to copy with
      the warning to paste it only into one's own Econumo; pasting it into the dialog goes on,
      an address of another sign-in is refused. The address bar of that page never keeps the
      code.
- [ ] Through an intermediary 📱: choosing a "via" bank explains the account it needs, with a
      link to get one; Continue connects the intermediary. Choosing the intermediary's own row
      explains the same. With the intermediary connected
      already it says to add the bank there and offers to open it. An intermediary without
      a signup link starts connecting at once, or opens its page if it is connected.
- [ ] Cancel: closing the dialog ends the sign-in; starting again asks from the beginning, at once and also when the
      closed dialog was waiting for an approval. If the
      accounts were already on their way, the connection appears on Automatic import
      without a message or a jump to its page.
- [ ] Sync from the page 📱: "Sync now" imports the mapped accounts and toasts the counts; a bank
      that wants a code asks for it there. The run is in that connection's own "Import
      history" only, and the sync card says what it did. On a locked or signed-out connection
      "Import history" is a row of its own.
- [ ] Sidebar sync 📱: a tap syncs the connections that have a mapped account and are due ("How
      often to sync", §5b), if this device is unlocked; one that needs an
      answer asks nothing and shows in the Inbox as a sync problem that opens its page.
- [ ] First passphrase 📱: with no passphrase yet, connecting asks for one first ("Choose a passphrase for your
      bank connections…", Passphrase and Repeat passphrase, at least 12 characters), then goes on to
      the bank's questions. The next connection does not ask again, and SimpleFIN and the bridges of §5d
      use the same passphrase.
- [ ] Another device 📱: every connection is listed there too. Its page asks for the passphrase
      ("Enter your passphrase to use your bank connections on this device."); a wrong one reads "Wrong
      passphrase."; the right one unlocks all connections, and "Sync now" works without signing in
      at the bank. Mappings, history and pending transactions are the same on both.
- [ ] Two devices at once: while one device syncs, "Sync now" on the other waits for it to
      finish and then syncs too. It never causes a second code or signs anybody out.
- [ ] Forgotten passphrase 📱: "I forgot my passphrase" warns that it ends all bank connections; "Set new passphrase"
      then offers "Sign in" on every connection, on all devices. Another device reads "Your
      passphrase was set or changed on another device. Enter that one." A page that was already
      open there and still asks for the passphrase takes the new one.
- [ ] Two logins at one bank 📱: "Connect another login" makes a second row for the same service with its own
      page, accounts, history and sign-out.
- [ ] "Sign out all devices" 📱 asks first; afterwards every device offers "Sign in" on that connection's page,
      and accounts, transactions, mappings and history stay. After "Fake Bank: SMS code" was signed out, the fake bank's log
      reads "connection ended" within two minutes.
      An account that was never mapped keeps its name, on every device.
- [ ] Disconnect 📱 removes the connection, its mappings and its history, keeps the imported
      transactions and returns to Automatic import, where it is offered again.
- [ ] After signing out of Econumo, or when another user signs in, the browser is locked: the passphrase is asked
      again. The browser never holds a sign-in (IndexedDB `econumo` has only the key).
- [ ] Bridge gone 📱: with the bridge stopped a sync reads "<name> cannot be reached right now.
      Try again later." and changes nothing. After `bridge:remove Example` its services are not
      offered any more; after adding it again its connections are back and ask to sign in.
- [ ] A lost key: `bridge:add` with the name of a bridge that encrypted answers before and offers
      no key now changes nothing and names `bridge:remove` as the way out.
- [ ] Nothing leaks: after connecting, neither Econumo's log nor its database holds the
      password, the code or the token typed.
- [ ] Offline 📱: Automatic import and a visited connection's page show what was loaded before,
      with the search, Connect, Sync now and both sign-outs disabled.
- [ ] Plain http 📱: over http from another machine the page explains that connecting needs
      https, and the services cannot be chosen.

## 6. Recurring transactions

- [ ] 📱 Create a recurring rule (from a transaction's "make recurring" and
      from Settings → Recurring): type, amount, schedule, accounts, category.
- [ ] Due occurrence appears on the account page as "not posted". Post from the
      account-page row preview posts immediately (dated today); Post from
      Settings → Recurring opens a pre-filled review dialog that you confirm.
      Both advance the schedule. Skip (advances without posting) is offered
      ONLY on the account-page row preview.
- [ ] Post an OVERDUE occurrence (schedule date in the past) both ways: the
      created transaction is dated TODAY, not at the missed date, and lands in
      today's group. The review dialog's date chip likewise pre-fills today —
      a template still ahead of schedule keeps pre-filling its scheduled date.
- [ ] 📱 On an account with several upcoming templates, scroll up into the
      future block, then Post (and separately Skip) a template row in view
      from its preview: the list stays where it was — it does NOT jump to
      the top of the future block where the next occurrence now sits.
- [ ] Month-end clamping (31st → Feb 28 → Mar 31) is long-horizon — covered by
      unit tests; in a manual run just note the next-date math looks right.
- [ ] 📱 The Repeats picker offers "Every 2 months" between Monthly and Every
      3 months. Making a transaction dated Aug 17 recurring with it pre-fills
      the next payment as Oct 17; posting it moves the next payment two months
      on, and the rule reads "Every 2 months" in Settings → Recurring and on
      the account page row. A debt's Repeats picker offers "every 2 months"
      too, with dues two months apart.
- [ ] 📱 Recurring double tap and stale tap: tapping Post twice quickly on a due row (account
      page, Inbox Due, global search) creates ONE transaction and moves the schedule on once, no
      error toast. Post the same occurrence from a second tab or device first, then tap Post on the
      stale row (including a rule's final occurrence): no second transaction, no "completed" error;
      the row refreshes and disappears. Skip a stale row the other device POSTED: the account
      balance and its transaction list show that posted transaction without a reload. With the
      network dropped right after a quick Post or Skip, the preview closes with a connection error
      toast; once online the row shows the occurrence the server holds (the next one if the tap
      landed), and the occurrence tapped is posted at most once.
- [ ] 📱 Recurring dialog lost answer: with the network dropped right after Save on a new rule
      (or Post in the review dialog), Save again once online: ONE rule (or one posted transaction).
      If the first attempt landed, edit a field before the second Save: the dialog says an earlier
      save went through and reopens the rule in edit mode with only that edited field on top of the
      saved values; saving it is an ordinary update. If the saved item was deleted meanwhile, the
      dialog says it is no longer available and stays open. For a transfer between two currencies,
      a recipient account changed (or the accounts swapped) before the second Save reopens with
      the recipient amount the form showed, in the new account's currency, not the saved one.
- [ ] 📱 Review dialog on a stale occurrence: open Post for a due rule, post the same occurrence
      from another tab, then tap Add: the dialog shows "This payment was already posted or
      skipped." above the form, with no error toast and no second transaction.
- [ ] Edit and delete a rule; delete asks for confirmation; posted transactions
      survive rule deletion.
- [ ] 📱 Editing a rule whose next payment is in another month, the date
      chip's calendar opens at that month with the date selected (not
      today's month), and offers the same month/year pickers (bottom sheet
      on a phone) as the transaction dialog.
- [ ] Recurring settings page groups rules by account; actions are gated by
      write permission on shared accounts.
- [ ] 📱 "Ends on" in the create/edit form is a small line inside the Repeats
      card, optional, with a clear button; empty reads "Never" and means the
      rule repeats forever. An active rule with an end date reads
      "Monthly · Until {date}" in the recurring list. Create with an end date earlier than the
      first payment is refused with an error on that field. Editing a rule to an
      end date earlier than its next payment completes it on save (it moves to
      the "Completed" block).
- [ ] The end date is inclusive: a rule ending on the 15th still has its
      payment due on the 15th. Post (or Skip) the last payment on or before the
      end date: the rule completes automatically and leaves the active list; a
      payment after the end date is never offered.
- [ ] 📱 Settings → Recurring shows a collapsed "Completed (N)" block below the
      active rules: closed by default, hidden when N is 0, newest completion
      first, each row reading "Ended {date}". Tapping a row opens the same
      preview/edit flow as an active rule; Edit and Save keep it completed.
- [ ] 📱 Row menu of an active rule: Post, Edit, Complete, Delete. Complete asks
      for confirmation ("No more payments will be expected. Transactions already
      posted stay."); confirming moves the rule to "Completed (N)", cancelling
      changes nothing. Transactions already posted stay.
- [ ] 📱 Row menu of a completed rule: Edit, Uncomplete, Delete (no Post, no Skip,
      no confirmation on Uncomplete). Uncomplete returns the rule to the active
      list; when its end date had already passed it also clears the end date, so
      the rule repeats again from its next payment (set a new end in Edit).
      A completed rule's preview shows "Ended {date}" and no Post/Skip.
- [ ] 📱 The edit dialog's "Ends on" line ends with "Complete now" (same
      confirmation as the row menu) for an active rule and "Uncomplete" for a
      completed one; the dialog closes after either. A new rule's dialog shows
      neither, and the recurring preview has no such button.
- [ ] Complete and Uncomplete are disabled offline (the other write controls'
      offline rule applies); they work again once back online.
- [ ] A completed rule is gone from the Inbox Due section and the Inbox badge,
      from the account page's not-posted rows, from global search's "Recurring"
      group, and from the Budget/Plan upcoming hints and still-due lists; its
      posted transactions keep the repeat badge.
- [ ] A transaction posted by a completed rule: its "Recurring · Monthly · Ended
      {date}" row still opens the rule (edit form). For an active rule the row
      reads "Recurring · Monthly" as before.

## 7. Classifications (categories, tags, labels, payees)

For **each** of categories / tags / payees (and labels inside the tags page):

- [ ] 📱 Create, rename, change icon (and type/kind where applicable:
      expense/income category tabs, kind toggle — "Tag" is the tag entity,
      "Label" is the label entity; kind locked after creation).
- [ ] Archive → item leaves active lists and pickers but history keeps it;
      unarchive restores; "active only" switch reveals archived entries.
- [ ] Delete an unused item; deleting one in use warns / behaves per rules.
- [ ] Merge two items (`MergeDialog`) → transactions of the source move to the
      target, source disappears; category merge warns when the source is bound
      to a budget envelope.
- [ ] Manual sort dialog + drag reorder persists order across reload and is
      reflected in transaction-dialog pickers.
- [ ] Search (inline on desktop, search dialog on compact) and empty states.
- [ ] 📱 A search field with text shows a ✕ at its right end (account page
      transaction search, the settings lists, every picker sheet's search and
      the desktop Currency dropdown); one tap empties it, restores the full
      list and leaves the cursor in the field. The ✕ is not a Tab stop. An
      empty field shows no ✕. Global search keeps its own ✕, which closes
      search; the transaction form's inline Category / payee / account fields
      on desktop have none.
- [ ] Creating from within the transaction dialog (create-on-type) lands the
      item in the settings list too.

## 7a. Global search

Hotkey-only entry (no on-screen button yet), so no 📱 markers: run on desktop,
and on tablet/phone only with a hardware keyboard.

- [ ] `Ctrl+K` (Windows/Linux) / `⌘K` (macOS) opens search from any page; the
      input is focused and empty on every open. While another dialog (e.g. Add
      transaction) is open the shortcut does nothing; pressed while search is
      open it stays in search and does not trigger the browser's own shortcut.
      Works with a Cyrillic keyboard layout active.
- [ ] Layout: on desktop the palette is a wide centered dialog (~670px); on a
      phone-width viewport it is a full-screen sheet.
- [ ] Empty query lists recent transactions across all accounts, newest first,
      grouped by day; each row names its account with the account icon on the
      right, under the amount; transfers read "From → To" (both icons) with no
      +/− sign; a long account name truncates without squeezing the title.
- [ ] Future-dated transactions (dated tomorrow or later) are not in the
      empty-query list; typing a query that matches one, or drilling into its
      category/payee/tag/label, does show it (dimmed).
- [ ] With at least one connection, every transaction row shows its author's
      avatar on the row icon (even on accounts that are not shared); with no
      connections there are no avatars. The account page keeps its own rule
      (avatars only on shared accounts).
- [ ] Typing filters accounts, your own categories, payees, tags, labels and
      transactions; a skipped letter still matches ("grcries" finds
      "Groceries"); amounts match the digits as typed or as displayed
      ("12.50" and "1,250.00" find those rows; "1250" does not find 12.50 —
      no skipped digits).
- [ ] Results start at the top: in a short window (about 640px tall), type a
      query that matches a category or a recurring template as well as many
      transactions; the first group and its heading are visible without
      scrolling up. The same after moving the mouse over the recent list or
      scrolling it before typing, after changing the query, and after opening a
      category/payee/tag/label and going Back.
- [ ] Accounts in a hidden folder and shared accounts appear; a hidden-folder
      account shows an eye-off icon after its folder name ("Hidden folder" on
      hover); selecting one opens the account page and closes search; `⋯` shows
      Edit / Access (admin only) / Delete (owner) or Decline (shared account).
- [ ] A hidden-folder account's page shows its transactions straight away
      (they are downloaded with every other account, not on opening), global
      search finds those transactions too, and adding, editing or deleting one
      there updates the list.
- [ ] Deleting or declining an account from its result `⋯` keeps search open
      and the row disappears from the list.
- [ ] Access control from an account result `⋯` opens the sharing dialog over the
      search; changes save and closing it returns to the search.
- [ ] Connected users' classifications never appear; archived ones appear
      after the active ones, dimmed with the archived badge, and `⋯` offers
      Unarchive.
- [ ] A classification result `⋯` → Edit opens its form over the search and
      the renamed item shows in the results; Archive moves it after the active
      ones (dimmed, badged); Merge into another item drops it from the results
      and its transactions now carry the target.
- [ ] Selecting a category/payee/tag/label shows only its transactions; typing
      narrows within it; Back (button, or Backspace on an empty input) returns
      to the results with the previous query restored; deleting or merging it
      from the header `⋯` returns to the results. An item with no
      transactions shows "Nothing found".
- [ ] A result group with more than 5 matches shows "Show all (N)", which
      expands the whole group.
- [ ] Selecting a transaction opens its preview; Edit opens the form (search
      closes); Delete removes it and the list updates.
- [ ] A query matching a recurring template (description, amount, payee,
      category, schedule name) shows it under "Recurring", soonest next payment
      first, the date red when due; a category/payee/tag/label drill-down lists
      that item's templates too; the empty-query feed shows none. Selecting one
      opens its preview: Post and Skip act on it (search stays open), the
      schedule row opens the template form (search closes).
- [ ] 📱 At 390px in Spanish, a biweekly template in the category "Comida" on an
      account with a long name ("Main checking account") shows the whole
      category name and its repeat icon in the search results, with
      "Cada 2 semanas" on its own line below; a name and label that fit side by
      side stay on one line. Inbox Due, Settings → Recurring and the account
      page also move the label down rather than cut the name for it.
- [ ] Keyboard: ↑/↓ move the highlight, Enter opens the highlighted row, Esc
      closes search.
- [ ] 📱 On a phone the search field reads "Search" with a ✕ to its right that
      closes the search and stays reachable while the on-screen keyboard is up;
      there is no Close button at the bottom, and the list scrolls below the
      field down to the bottom of the screen.

## 8. Currencies

- [ ] Settings → Currencies is one page with two sections, no tabs and no
      bulk toggle: "My currencies" (the user's custom currencies, each with an
      Edit/Delete menu, no switch) and "Econumo currencies" (a switch per row
      that enables/disables that currency). A fresh database lists the
      world's currencies there, every one switched on for a user created on it.
- [ ] Upgrade from a release before the seeded currency list, with a user who
      had only USD (and a custom "EUR" with a typed rate): after the upgrade
      the user's pickers are unchanged; "Econumo currencies" lists the added
      currencies switched off; turning on EUR there adds it to the pickers,
      next to the custom EUR (both listed, the custom one under "My
      currencies"), and the custom EUR keeps its typed rate and can still be
      edited and deleted. Creating a custom currency with a listed code (e.g.
      GBP) is refused with "Currency already exists". With both EURs on,
      picking the global EUR as the profile currency (Settings → Profile)
      keeps the global one after a reload (picking the custom keeps the
      custom); a CSV import whose currency column names EUR, or a statement
      read as EUR, puts the new account in the global EUR, and onboarding's
      language guess (a German browser) picks the global EUR too. Wherever a
      code is turned into a currency, the global one wins over a custom one
      with that code.
- [ ] Base currency and profile currency rows are locked with a reason. The
      base currency is never shown switched off, also on an instance whose
      base is a currency that was added switched off for existing users
      (e.g. `ECONUMO_CURRENCY_DSN=ecb://` on an upgraded database: EUR shows
      on and locked).
- [ ] Order and rates: "Econumo currencies" starts with the base currency (also
      when another code comes first alphabetically, e.g. AUD before a EUR base),
      then the enabled currencies, then the disabled ones, each group in code
      order. The base row reads "USD · base currency" under its name. Every
      other currency shows its current rate there in place of its code, with
      symbols, e.g. "€1 = $1.0836" (a provider rate to 4 decimals, a rate below
      1 to 4 significant digits; a currency without a symbol is written by its
      code). A currency the rates provider does not cover shows its code and no
      rate line. A custom currency under "My currencies" shows its fixed rate
      with the digits typed, in place of its "CODE · symbol" line.
- [ ] Rates source: under the info box a muted line reads "Exchange rates:
      Frankfurter" on a server without `OPEN_EXCHANGE_RATES_TOKEN` and
      `ECONUMO_CURRENCY_DSN`, "Exchange rates: European Central Bank" with
      `ECONUMO_CURRENCY_DSN=ecb://`, and "Exchange rates: Open Exchange Rates"
      with `OPEN_EXCHANGE_RATES_TOKEN` set; the name opens frankfurter.dev, the
      ECB's euro reference rates page or openexchangerates.org in a new tab.
      Once rates are stored the line ends with the day they were last
      downloaded, e.g. "Exchange rates: Frankfurter, last updated Dec 22, 2026";
      adding a custom currency does not change that day, and a server with no
      downloaded rate yet names only the source.
      It stays with `ECONUMO_CURRENCY_UPDATE_INTERVAL=0` (a cron may still load
      rates); it is absent with `openexchangerates://` lacking an App ID and in a
      tab pointed at another backend (custom API host).
- [ ] Rates download with no setup: a fresh server without
      `OPEN_EXCHANGE_RATES_TOKEN` and `ECONUMO_CURRENCY_DSN` logs "rate
      updater: rates refreshed" within a minute of boot; `instance_settings`
      holds `rates.last_fetch_at` at about the boot time (UTC);
      `get-currency-rate-list` has a EUR rate (dated today or a working day
      before); a restart within the day fetches nothing new; with
      `ECONUMO_CURRENCY_UPDATE_INTERVAL=0` nothing is downloaded.
- [ ] ECB: on a new database with `ECONUMO_CURRENCY_DSN=ecb://` (and
      `ECONUMO_CURRENCY_BASE` unset or `EUR`), the base is EUR, rates arrive
      for the ECB's 30 currencies (a currency it does not price shows no rate
      and converts 1:1), and with a GBP account `currency:backfill-rates
      <a date a month ago> --daily` prints "no fix of its own; kept <Friday>'s rates" for each
      weekend day; the daily fetch on a weekend (or before the day's fix is
      published) stores the rates under that day's date, so an import dated
      on a 1st that falls on a weekend converts at once. `ecb://?base=USD` or `ECONUMO_CURRENCY_BASE=USD` with
      `ecb://` refuses to boot. Switching an instance that fetched USD rates
      today to `ecb://` downloads EUR rates at boot (within the hour), not a
      day later. `ECONUMO_CURRENCY_DSN=frankfurter://?interval=0` downloads
      nothing (no "rates refreshed" line); `?interval=2` next to
      `ECONUMO_CURRENCY_UPDATE_INTERVAL=3` refuses to boot naming both variables.
- [ ] Create a custom currency (name, code, symbol, fraction digits, rate);
      it becomes usable for accounts; edit it. Deleting a custom currency an
      account uses is refused ("Currency is in use and cannot be deleted",
      shown above the list) and it stays; deleting an unused one removes it
      from the list (a soft delete: the row is kept with `is_deleted` = 1).
- [ ] Rates caption shows the rate and the SPA converts non-base balances in
      totals (sidebar total).
- [ ] Change profile default currency (Settings → Profile) → totals update.

## 9. Budgets — table & plan

- [ ] 📱 Create a budget (Settings → Budgets & Plans → Create budget): name,
      currency, ≥1 owned account required; appears in the Budgets & Plans list
      (the sidebar has no budget list); becomes default when first/chosen.
- [ ] 📱 New user with no budget: the Budget page offers "Add account" while
      there are no accounts; once one account exists it offers "Create a
      budget" right away, with no categories needed.
- [ ] 📱 A user whose last account was deleted (a folder is left over) can add
      an account from the empty Budget page; it lands in their first visible folder
      that does not hold only apps.
- [ ] Budget table: budgeted / spent / available columns; expanding an element
      shows details; totals row; uncategorized and labels sections appear with
      info notes when relevant.
- [ ] MCP `get_budget` Available: with 160 planned and 159.55 spent in a budget's first month, the app
      shows 0.45 under Available while `get_budget` returns `available` -159.55 and `budgeted` 160. The
      tool description (`tools/list`) and the budget prompts' glossary both say that the money left is
      `available + budgeted` and that a savings row's `available` is already `budgeted - spent`; asked
      "how much is left in Outings?", an MCP client answers 0.45.
- [ ] Plan grid: a tag with spending in the window expands like in the Budget
      view, one read-only line per category its transactions carry
      (Uncategorized for tagged rows without a category), each with that
      category's monthly actuals; the lines sum to the tag's actuals.
- [ ] 📱 Same-name tags (multi-user budget: you and a partner each have a live
      "Travel" tag in the same folder; case and surrounding spaces ignored)
      show as ONE folded line ("Travel · 2 tags") where the first of them sits,
      in the Budget view (desktop and phone) and the Plan grid. Its figures are
      the tags' sums (Budget / Spent / Available; per month actual · plan in
      the Plan grid), in their own currency when they share one, otherwise in
      the budget currency. Opening it lists each tag with its owner's name,
      each keeping its own limit, cell editing, ⋮ menu and category breakdown.
      Same-name archived tags group the same way inside Archived (never with
      a live tag of that name). A single tag, or same-name tags in different
      folders, stay ungrouped.
- [ ] An archived category, tag or envelope keeps an editable plan: in the
      Plan grid's Archived section its month cells edit, clear, paste and fill
      like a live row's; in the Budget view's Archive section its budgeted
      amount edits in place (desktop) or through the item sheet's "Set budget"
      (phone/tablet); an archived income row's Planned edits the same way.
      The new value shows on the row and survives a reload, while the
      Expenses / Income totals, Balance and the Archived line still leave
      archived plans out.
- [ ] 📱 Section order: the Labels folder is the last expense section,
      below Uncategorized and Archived (desktop: right above the Total row;
      phone: right above the Total card), and still shows when neither of those
      has anything to show.
- [ ] 📱 The Labels folder line shows in every month, also when no label
      has spending that month (and for a user with no labels): unfolded, it
      reads "No labelled spending this month" in grey; in a month with
      labelled spending it lists only the labels that have some.
- [ ] "Budget" / "Plan" (desktop and tablet) are plain words at the start
      of the month row, the current one underlined and bold. Switching between
      /budget and /plan moves neither the two words nor the ‹ › arrows by a
      pixel (same row height and place in both views): `Budget · Plan │ ‹ › month
      strip` on /budget, and on /plan at the start of the Plan grid's own
      month row (above the names). They swap between the two; the page header
      carries no view switch.
- [ ] 📱 The main menu's "Budget & Plan" link opens the view last opened on
      this device (/budget or /plan), also after a reload, with the month
      last shown there. Opening the app at / (the home-screen icon, the
      logo) shows that same view and does not reset the link to Budget. A
      browser that never opened either view (fresh profile, cleared site
      data) opens the Plan at / and the link points to /plan; on a phone that
      is the same month view as Budget. The selected month is shared by both views: pick a
      month in the strip on /budget (or page with ‹ › on /plan), switch
      Budget ↔ Plan (and back), and the same month is still selected.
- [ ] Budget view (desktop and tablet) uses the phone's order: Income
      (Planned · Received · To receive), Savings (Planned · Saved · Balance, only with
      savings accounts), Expenses (Budget · Spent · Available: folders, No
      folder, Uncategorized, Archived, Labels), then the Total row
      and the lines Income, Expenses, "Transfers outside budget" (only when not zero),
      Savings, Total savings and Balance at month end. Each section header
      folds its section; a folded header shows the section's sums in its
      columns, and the fold survives a reload. Budget and Plan fold on their
      own: folding a section, folder or envelope in one view leaves the same
      line in the other view as it was (and back). A future month shows "—" for
      received, saved and the Income / Expenses / Savings lines.
- [ ] Budget view, Income: grouped as in the Plan grid — each income
      folder as a thin line with its Planned / Received sums (in the budget
      currency), then the folder-less rows (under "No folder" when
      folders exist), the income Uncategorized row on its own (only in a
      month it received something), and an Archived line for archived income
      with money this month. An income envelope unfolds to its categories,
      each with its received amount (opens its transactions); the unfold
      does not carry over to the Plan grid.
- [ ] Budget view, Income "To receive": each income row shows what it is
      still expected to bring this month, Planned − Received, and 0 once it
      has received its plan or more (never negative); a row with no plan, and
      income Uncategorized, show "—". A folder line and the folded Income line sum their rows'
      figures, so one overpaid source does not hide another still unpaid.
- [ ] Budget view dashes: an income row with no plan shows a muted "—"
      under To receive, whatever it received; an expense row with nothing
      budgeted, nothing spent and nothing left from earlier months shows a
      muted "—" under Available (money left from earlier months keeps its
      figure). Folder and section lines follow the same rule. Every dash on
      the page is a light, half-strength grey (lighter than the muted
      figures), also in the totals lines. The planned/budget
      amount itself still reads 0.00, as the cell to edit.
- [ ] Budget view look (desktop and tablet): no boxes — thin rules
      separate Income, Savings and Expenses, folders are a softer grey line
      with their sums, rows sit indented under them, and every heading, sum
      and amount shares one set of right-aligned columns. The budget
      currency's code shows once, above Income; there is no per-row currency
      symbol, and a row in another currency carries a small code tag next
      to its name. An expense row's Available is a pill: green while it is
      zero or more, red once it is negative ("—" when there is nothing to
      show). Spent turns red only on an overspent row (spent more than its
      budget and earlier months do not cover it). Folder and total sums stay
      plain figures, red only when the folder as a whole overspent. Every
      figure, dash and heading in the last column lines up with the digits
      inside the pills. A future month shows "—" for Spent. The table
      spans the full width. The page title is in normal case.
- [ ] Budget view ⋮ menus: on a desktop (mouse) they show on hover and while
      open, with no mode to switch on; on a tablet or phone they show on every
      line only while Configure → Edit structure is on ("Done editing" turns
      them off again; with it off the view has no ⋮ and no grips):
      - an expense or income category/tag row: Edit (name, icon; greyed out
        as "Edit (no access)" for a category or tag another user owns),
        Change currency, Move to folder…, then the category's or tag's own
        Archive (Unarchive on an archived row), Merge into… (own items of the
        same kind and type) and Delete (with a confirmation), each greyed out
        as "(no access)" when another user owns it; an envelope adds Delete
        (owner/admin); an archived row keeps Edit and Delete (envelope);
        Uncategorized (expense or income) has no menu. An archived category
        moves to Archived at once, a merged or deleted one disappears, its
        figures folded into the target (merge) — also after a reload;
      - a category inside an unfolded envelope: Edit, Archive, Merge into…,
        Delete, the same way;
      - a savings row: Edit (the account) only, no Change currency, in both
        the Budget view and the Plan grid; a label: Edit ("Edit (no
        access)" for another user's tag);
      - a folder line: New envelope, New category, New tag (expense folders
        only), Edit (rename), Delete folder (greyed out as "Delete folder (not
        empty)" while the folder has items); the "No folder" line (Income or
        Expenses): New envelope, New category, plus New tag under Expenses;
      - the Expenses and Income lines: Create folder, New envelope, New
        category, plus New tag on Expenses; the Savings line: New account,
        Savings accounts (opens the budget's settings). No Income menu (line,
        folder or No folder) offers New tag.
      New category asks for a name and icon only (the type is the section's)
      and the category shows at once at the top of the folder the menu
      belongs to (or No folder). New tag asks for a name only, with no
      Tag/Label choice (it always makes a tag), and the tag
      shows at once at the top of the folder the menu belongs to (or No
      folder), in the Budget view and the Plan grid alike, and appears on the
      Tags & labels page under Tags; a name a label already holds is
      refused in the dialog, which stays open. New account opens the account dialog; the
      new account shows as a savings row of this budget.
      Regression: an income folder must stay under Income after a reload,
      also after New envelope created an envelope in it.
      The structure is the owner's and admins': a partner with the `user`
      role on a shared budget gets no New envelope, Create folder, Change
      currency or Move to folder…, and no drag to reorder; they set planned
      amounts and post comments. The server refuses their structure writes
      too (create/update envelope, folder writes, moves, element currency).
      A guest (or anyone on an archived budget) gets no structure actions:
      only Edit, Archive, Merge into… and Delete where they own the item. No menu offers Show transactions:
      a row's transactions open from its Spent / Received / Saved figure.
- [ ] Plan grid (/plan) ⋮ menu: Merge into… a category or tag that has plans
      → the source row disappears and the target's planned and actual
      figures include the source's AT ONCE, without the sync button or a
      reload; the same for Delete (the row disappears at once). Switch to
      the Budget view afterwards: it shows the merged figures too.
      Regression: the Plan grid kept the merged row until the sync button
      was pressed.
- [ ] Budget view, Create folder from the Income line: the new folder shows
      at once under Income, empty ("This folder is empty…", a muted dash in
      each figure column instead of zeros, on the phone too), and not under
      Expenses; an income row's Move to folder… offers it (and never an
      expense folder), and the folder stays under Income, empty, also after a
      reload, and in the Plan grid's Income section. Create folder from the
      Expenses line makes an expense folder the same way. An expense row's
      Move to folder… offers only expense folders. A folder's side never
      changes: an item of the other side cannot go into it, not even while
      it is empty (dragging across sections is not possible, and the server
      refuses it with "A folder cannot contain both income and expenses").
- [ ] Budget view lines highlight on hover like rows (pointer cursor): the
      Income, Savings and Expenses lines, folder lines, and Labels. A
      click anywhere on such a line folds it, its sums included; in Edit
      structure the grip and the folder's "⋮" menu (and the menu's
      items) keep their own action and do not fold.
- [ ] Budget view totals, desktop (mouse): hovering the Total row and each
      totals line below it (Income, Expenses, Transfers outside budget,
      Savings, Total savings, Balance at month end) tints it like a hovered
      row; the rule above Total stays straight. On a touch screen no tint
      sticks after a tap.
- [ ] Budget view nesting (desktop and tablet): a row inside a folder sits a
      half step in from the folder line, its chevron just right of the folder's (an
      envelope or tag in "No folder" reads as inside it, not beside it); an
      envelope's categories sit one step further in. Rows with no folder line
      above them (Uncategorized, every row when there are no folders, savings)
      sit at the folder line's step. Drag grips and insertion lines follow the
      same steps.
- [ ] Budget view Uncategorized (desktop and tablet, expense and income): the
      line reads like a folder line, not a row: the folder line's step,
      height, small muted text and no icon, its name lined up with the folder
      names above it; Budget/Planned and Available/To receive show "—".
- [ ] 📱 Phone budget Uncategorized (expense card and inside Income): the line
      reads like a folder header, not a row: small muted text, no icon, no
      bar, its name lined up with the folder names; Budget/Planned shows "—";
      a tap on the figures still opens the item sheet.
- [ ] Budget view folders fold (desktop and tablet): a folder's line, "No
      folder" and "Archived" hide their rows on a click and keep the line with
      its sums; income folders inside Income fold the same way. Folds survive
      a reload and are shared with the Plan grid and the phone.
- [ ] Budget view: the income and savings Planned amounts edit inline on a
      desktop (popover) and open the item sheet on a tablet; Received and
      Saved open the transactions dialog (income Uncategorized too);
      Balance, Total savings and the Income line match the Plan grid's
      figures for the same month.
- [ ] Element visibility rule: an active category or envelope always shows,
      in the Budget view and the Plan (a new expense category with no spending
      and no limit is listed); a tag shows only with **either** spending or a
      limit (incl. carried over and a plan of 0), so an unused tag without a
      plan is hidden; an archived category/tag/envelope shows only with
      spending or a non-zero limit.
- [ ] Set a limit via the inline editor on a budgeted amount (desktop) or the
      item sheet's "Set budget" (tablet and phone); formula input; limit shows
      immediately and carries into the next period per rules.
- [ ] Empty plan vs a plan of 0 📱: a row with no plan shows a dash, never 0
      (Budget view row, phone row, item sheet) and a blank Plan cell; entering
      0 saves a plan of 0 that shows as 0 (and keeps an unused active tag
      visible; an archived row with only a plan of 0 stays hidden);
      emptying the input and saving removes the plan (dash again). An expense
      plan of 0 with a payment still due shows red. In the Plan grid, copying
      or fill-dragging an empty cell clears the target months.
      A carry-over beside an empty plan shows no "+" ("−412.61 —"). Clicking
      the dash opens the plan editor, never comments; the editor closing
      leaves no focus ring on the cell. The add-comment corner shows while the
      Budget row is hovered and stays shown on the way to it.
- [ ] Spent cell drilldown opens the transactions dialog (filtered list,
      preview, delete works and refreshes figures).
- [ ] Transactions dialog rows: a row with a note shows the note, then
      "Category · Payee" beneath it; a row without a note shows
      "Category · Payee" on one line (payee muted), never the category alone.
- [ ] Period strip: navigate previous/next months; figures change. Months
      BEFORE the budget start remain browsable as read-only history (dimmed,
      scrolling keeps extending into the past) and show that month's real
      spending; limit cells are not editable there and set-limit is refused.
      Months past the end month are not offered (the active month stays
      visible even if the stored selection is outside); scrolling never
      extends past the end month.
- [ ] Period strip desktop arrows on /budget (‹ ›, left of the strip, hidden
      on mobile where the strip scrolls by touch): they PAN the strip only —
      the selected month and the table below never change; panning to either
      edge keeps extending the window (past months included). /plan on
      desktop and tablet has no strip (see "Plan grid header and window").
- [ ] 📱 The budget header shows no currency chips on /budget or /plan, and
      no "Spending progress" widget appears anywhere on the page.
- [ ] 📱 The budget header's Configure button (⚙, "CONFIGURE" from sm up)
      is the only control there besides the title. On a desktop, in the Budget
      view and the Plan grid alike, it opens the "Budget settings" dialog
      straight away. On a tablet or phone it opens a small sheet with two options:
      "Budget settings" and "Edit structure" (an option the user may not use
      reads "(no access)", greyed out); nothing else (no budgets list, no
      Hide empty rows). A guest on the desktop (Budget view or Plan grid) sees no
      Configure button.
- [ ] 📱 **Edit structure** on a tablet or phone (Configure → Edit
      structure, "Done editing" to leave): the Budget view shows Income,
      Savings and Expenses with a ⋮ menu and a drag grip on every line (on a
      phone this replaces the month view, on /budget and /plan alike), and
      everything the desktop ⋮ menus offer works the same. On a tablet the Plan
      grid (/plan) has the same mode, reached the same way, with the same ⋮
      menus and grips as the Budget view. On a desktop neither view has such a
      mode: the ⋮ menus and grips come with the pointer (hover).
- [ ] Budget view drag and drop (for anyone who may configure the budget):
      on a desktop hovering a row shows a grip in its left indent; on a
      tablet or phone every row shows one while Edit structure is on; dragging moves the row within its
      folder or into another folder of the same section (an expense row
      never into Income, an income row never into Expenses); a folder line's
      grip reorders folders within the section; savings rows reorder among
      themselves only, a deleted account's row has no grip; income
      Uncategorized and archived rows have none. The dropped order shows at
      once and survives a reload. Guests and archived budgets show no grips.
- [ ] Budget view, categories and envelopes by drag (Expenses and Income
      alike, desktop and tablet/phone Edit structure): an unfolded envelope's
      categories carry grips. While dragging, the item stays dimmed in place,
      a copy (icon and name) follows right beside the cursor, an empty "No
      folder" shows after the folders as a drop target (Income and Expenses,
      when it has nothing in it), and one insertion line with a
      dot at its start marks where it lands: a line starting where rows start
      means a place in a folder (before/after a row, or under the header of an
      empty or folded folder), a line starting where an envelope's categories
      start, under its list, means into that envelope. This holds for rows and
      envelopes moved between folders too. A category dragged out onto a row or
      folder leaves the envelope and lands there; dropped among another
      unfolded envelope's categories it moves into that envelope; a top-level
      category dropped there joins it the same way. A folded envelope takes a
      category dropped on the middle of its row (the row gets a ring and the
      category-level line shows under it); near the row's top or bottom edge
      the drop places the category next to the envelope instead. An
      empty envelope unfolds to "This envelope is empty…" and takes a drop.
      The moved category disappears from its old place at once and shows in
      the new one after the refresh, also after a reload. An income category
      never goes into an expense envelope (no ring), nor the other way; an
      envelope or a tag never goes into an envelope; dropping a category back
      on its own envelope changes nothing; archived envelopes take no drops
      and their categories have no grips.
- [ ] Envelopes: create via New envelope in a folder's or section's ⋮ menu on
      the Budget view (name, currency, categories multi-select). Under Income
      it makes an income envelope: the picker lists only income categories,
      the envelope shows under Income (Planned / Received / To receive) and in
      the Plan grid's Income section, and it takes one plan for all its
      categories;
      transactions of member categories aggregate under the envelope; edit
      membership; delete envelope returns categories to top level.
- [ ] Envelope in a shared budget whose currency is the owner's custom
      currency: an admin partner creates an envelope
      from the UI (Expenses line ⋮ → New envelope) keeping the dialog's default currency (the budget's) and it is saved in
      that currency; editing another envelope to the budget's currency also
      saves. Picking the owner's custom currency for an envelope is refused
      only when it is not the budget's currency.
- [ ] Tag on a transaction: spending counts toward the **tag** element, not the
      category (tagged-spend accounting rule).
- [ ] 📱 **Plan grid header and window** (desktop and tablet): there is
      ONE row of months — the grid's sticky month row, no strip above it. It
      starts with `Budget · Plan ‹ ›` over the names, then the month names
      over their columns, also while the page scrolls. A click on a month
      name highlights its column (see Plan crosshair); the CURRENT calendar month's name
      is bold, and no column is tinted. The window starts one month before the
      month selected in the Budget view. ‹ › move the window by one month,
      disabled at the budget's first and last month. Switching Budget ↔ Plan
      keeps the month. No horizontal scroll.
- [ ] Plan crosshair: selecting a month cell (click or arrows) lightly
      highlights its whole row and its whole month column — the month
      header, section/folder lines, every row and the totals; moving the
      selection moves both. A click anywhere else in the grid moves the
      highlight too (the selected cell keeps its ring for the keyboard, and
      the highlight returns to it once the selection moves): a month header highlights its
      column alone, a name its row alone, and a month of a section, folder,
      envelope-category, tag-group or totals line both that line and that
      month. With nothing selected yet, ↑ / ↓ / ← / → after such a click
      select a cell in the clicked month (in the clicked row when it is an
      element row).
- [ ] Plan keyboard stops, desktop: the keyboard cursor lives only in month
      cells. A name is never selected (by click or keys) and a click on it
      only highlights its row — only its chevron folds the row's breakdown, and editing
      the element is the row ⋮ menu's Edit (Enter, Space, ← / → and Ctrl/⌘+C
      on the grid never open a dialog, fold a row or copy a name). Section
      and folder lines (including "No folder") are no stops either: ↑ / ↓ go
      row to row in the same month, stepping over them and over the rows of
      a folded folder or section; a click on a folder line folds it and
      selects nothing; the arrows never fold or unfold anything.
- [ ] Plan name column width, desktop: drag the edge between the names and
      the first month in the month row (it highlights on hover): the name
      column follows the pointer between about 160 and 480px; on release the
      months re-fit (a wider name column can mean one month fewer). The
      width survives a reload and applies to every budget on this device.
      With the edge focused, ← / → resize it in small steps without moving
      the grid's selection; a double-click resets it to the default width.
- [ ] 📱 Plan window at the edges: with the budget's start month selected
      the grid has no history column and starts at the start month; a
      completed (ended) budget shows only months up to its end month: no
      columns after it (a budget shorter than the window shows fewer columns,
      never empty or later ones), and no month after the end is editable; when
      only one month fits (a narrow window) the single column is the selected
      month. Resizing the window adds/drops future columns without
      changing the selected month; at about 1280px 4–5 months show and the
      history month's `actual · plan` is neither clipped nor wrapped onto a
      second line. Every month up to the current one always shows its
      actual; should a column ever run short of room, only the actual is cut
      short, never the plan figure.
- [ ] 📱 Plan rows are one line, in the Budget view's row height and indents
      (folder → row → envelope category), icon and name, and hairlines between
      rows; where one section ends and the next begins there is a single rule,
      never a double one. Matching vertical hairlines separate the name column
      and every month column, from the month header down to the Balance line,
      like a spreadsheet (an empty folder's note covers them under its text;
      the Budget view has no vertical lines). Every month cell has one fixed
      layout: the small actual (or "—", or a savings balance) at the cell's
      LEFT edge, the plan at its RIGHT edge, no dot between — and editing
      swaps only the plan for the editor, so nothing moves when editing
      starts or ends, with or without an actual. Below, `actual · plan` means
      that pair. A month up to the CURRENT calendar month reads `actual · plan`
      (smaller, muted actual, then the plan figure), whichever month is
      selected; later months show the plan alone. An unplanned month shows a blank plan (never 0.00) and no "·";
      a planned month with no actual yet shows `— · 55` (a muted dash, not a
      link); a month with neither an actual nor a plan is blank, never
      `0.00`. A plan set to 0 is a plan (#394) and shows `0.00`: alone in a
      later month, `— · 0.00` next to a zero actual, `12 · 0.00` next to a
      non-zero actual/balance; only an empty plan is blank. Income: received · planned;
      savings: balance · planned (see the Savings section item); expenses:
      spent · budget. No bold anywhere in
      the grid. There is no `$` column and no per-cell balance line; a row in
      another currency shows its currency code next to its name. Names are
      readable at the full name column width.
- [ ] 📱 Plan actual colours: the actual is red only on an expense row that is
      over its plan, or has spending with nothing planned, in any month up to
      the current one (an expense row under plan is plain grey, never
      green); income and savings actuals are never red or green.
- [ ] 📱 Plan section and folder lines (Income, Savings, Expenses, folders, "No
      folder", Archived) use the Budget view's thin-line style, with no boxes
      and no bold. Sections (Savings, Expenses, Archived, the totals) open
      with a heavier rule than the rows' hairlines. A section or folder line
      shows NO figures by default, folded or open (an empty folder no dashes
      either). Its sums, when shown, use the same `actual · plan` form (`— · 55`
      when nothing happened yet against a plan), on one line. Hovering a line
      shows a Σ button before its ⋮; the ⋮'s room is kept while it is hidden,
      so the Σ does not move when the ⋮ appears (on a tablet both show
      without hover); Σ shows that line's sums
      and stays visible, pressed, until pressed again — only that line, and
      the choice survives a reload (per device). Hovering one month cell of
      an open line shows a Σ in that cell: clicking it shows that month's sum
      only (click the sum to hide it again; also remembered per device). The
      line's Σ overrides the months' own choices: after showing two months
      one by one, the line's Σ shows every month, and pressing it again hides
      every month, the first column included. A shown month with nothing to
      sum reads as a dash. A section/folder line sums
      every row listed under it (the Archived line shows its rows' actuals,
      with no plan). A section with folders groups its loose rows under a "No
      folder" line. A click on a line folds it; folds are shared with the
      Budget view and the phone and survive a reload.
- [ ] 📱 Plan totals, in order (as in the Budget view): Income, Expenses,
      "Transfers outside budget" (money moved between the budget's accounts and others;
      only when not zero; a negative one is not red), Savings (only with savings
      accounts),
      Total savings (only with savings accounts), then a sticky Balance at the
      bottom (no bold on the current month; a negative balance is red). Past
      months show actuals; the current and future months' Income and
      Expenses lines are the sum, row by row, of the larger of actual and plan
      (an archived row counts its actual), so a current month with Food spent
      160 of a 100 plan and Car spent 0 of a 500 plan reads 660 for those two
      rows, not the 160 actual; Balance chains on the same figures.
- [ ] Plan totals, desktop: hovering the "Transfers outside budget" and Balance lines
      shows their tooltips; clicking a past or current month's "Transfers outside budget"
      figure opens that
      month's transfers. Hovering a cut-short actual shows its full value.
- [ ] Plan totals hover, desktop (mouse): hovering a totals line (Income,
      Expenses, Transfers outside budget, Savings, Total savings) and the
      sticky Balance line tints it like a hovered row, and the selected
      cell's column highlight still runs through it.
- [ ] Plan cell editing, desktop (mouse): clicking a cell selects it (ring)
      and the arrow keys move the selection between month cells (never onto
      a name or a section/folder line).
      - the editor takes only the plan's part of the cell: the month's actual
        (on a savings row, its balance) stays in view on the left while the
        plan is edited;
      - the editor draws no box or ring of its own: the cell's selection ring
        is the only border while editing, and the figure stays exactly where
        the read-only plan was (no shift when editing starts or ends);
      - no outline is ever drawn around the whole grid while a cell is
        selected, including after Enter/Esc out of an editor or closing a
        transactions list with Esc;
      - typing a digit, `-`, `.` or `,` edits the cell in place, replacing
        the value with what was typed;
      - F2, Enter or a double-click edit the current value, caret at the end;
      - while editing: Enter commits and moves down to the next row (over any
        folder line); Tab / Shift+Tab commit and move right / left (Shift+Tab
        on the first month commits, then pages the window back like ←);
        ↑ / ↓ commit and move; ← / → move the caret; Esc
        cancels (the value is unchanged); clicking another cell commits;
      - a formula works (`=100*3`); an invalid formula keeps the editor open
        with the validation message, and an unchanged value sends nothing;
      - the value shows at once and survives a reload; an IME composition's
        Enter and switching to another window never commit an edit.
- [ ] Plan clear and read-only cells, desktop: Delete / Backspace on a
      selected cell clears the plan (the cell goes blank and the plan is gone
      after a reload). A read-only cell (guest, a deleted savings account,
      before the budget start, archived budget) can be selected but never opens an
      editor: typing, F2, Enter, double-click and Delete do nothing there.
      Ctrl/⌘+C / V (single cell), the fill handle and Shift+→ fill, and
      Shift+Enter / Shift+F2 comments work as before; Enter on a read-only
      cell opens no dialog and shows no toast.
- [ ] Plan multi-cell sum, desktop: dragging across month cells, or
      Shift+clicking a cell, selects the rectangle from the selected cell
      (which keeps its ring; the others tint); Ctrl/⌘+click adds or removes
      one cell. With two or more selected, a floating hint under the
      selection's bottom-right corner (above it near the Balance row) reads
      "N cells · Plan … · Actual …" in the budget currency: a foreign-currency
      row converts at each month's rate, actuals count only up to the current
      month, and a savings row adds what was saved, not its balance. The hint
      scrolls with the cells. Esc, a plain click, an arrow key, opening the
      editor or paging the months goes back to one cell. Typing, F2, Delete,
      paste and fill still act on the ringed cell only. Dragging from the fill
      handle still fills, and dragging a row by its grip still moves it.
- [ ] 📱 Plan multi-cell sum on a tablet: Shift/Ctrl+tap and drags select
      nothing extra and show no hint.
- [ ] Plan edge paging, desktop: → on the last column moves the selected
      month forward by one; ← on the first month column moves it back by one
      (the selection stays in the first column). The window and the month row
      move together, so the next (or previous) month appears (at a clamp at
      the start or end of the budget the selected month may jump by two so
      the window still moves by exactly one month); at the budget's first and
      last month it stops.
- [ ] Plan keys on a focused control, desktop: with a cell selected, Tab to a
      row's ⋮ (or open and Esc-close its menu so focus returns to it) and press
      Enter or ↓: only the menu opens — no in-cell editor, no edit dialog.
      Enter or Space on a focused fold chevron folds/unfolds the row, and a
      digit typed there opens no editor.
- [ ] 📱 Plan actuals open transactions: clicking a past or current month's
      actual figure (desktop; on a tablet the item sheet's "Transactions")
      opens that row's transactions for that month, as clicking Spent /
      Received / Saved does in the Budget view — except for income
      Uncategorized, which has none; the clicked cell becomes the selection.
      Desktop: close the list (Esc or ×) and type a digit right away — the
      selected cell opens its editor and the arrow keys move, with no extra
      click (same after an "Transfers outside budget" figure's list).
- [ ] Plan hover and structure, desktop: the hovered row highlights and the
      hovered cell gets a light outline; the ⋮ menu and a drag grip appear
      only on hover (the ⋮ takes no room otherwise and overlays the end of
      the name only while it shows). The menus offer the same actions as in
      the Budget view, with the same "(no access)" / "(not empty)" reasons
      (shown in full in every language, the menu grows with them):
      section, folder, "No folder", row, envelope category and savings (Edit
      only); dragging rows, folders and an envelope's categories works as in
      the Budget view, including a category into and out of an envelope; a
      drop on a folded folder lands last in it. Guests and archived budgets
      show no grips.
- [ ] 📱 Plan grid on a tablet: tapping a cell opens the item sheet; typing,
      Delete, F2 and Enter never edit in place, and there is no fill handle.
      Configure offers Budget settings / Edit structure (see Configure above);
      with Edit structure on, ⋮ menus and grips show on every line.
- [ ] There is no "Hide empty rows" option (all rows show) and the Plan grid
      has no desktop Edit structure mode, no boxed folders and no Configure
      chooser on a desktop.
- [ ] 📱 **Budget settings — Accounts and Savings accounts pickers**: the
      create and edit budget dialogs show Name, Currency, then two picker rows
      (styled like Currency): "Accounts" (the included accounts' names, and
      "N of M included") and "Savings accounts" (the savings accounts' names,
      or "None"). The dialog stays that size with 30 accounts. Tapping
      Accounts opens a searchable checklist (search from six accounts up;
      accounts in hidden folders last, under "In hidden folders"): tapping an
      account checks/unchecks it, OK closes and the row updates. A member with
      past transactions shows checked with a lock icon, cannot be unchecked,
      and the list ends with "Accounts with transactions in past months can't
      be removed". Tapping Savings accounts opens the same kind of checklist
      over the INCLUDED accounts only ("Money moved into these accounts counts
      as saved, not spent." above, "Savings accounts are shown by name, with
      their saved amounts and balances, to everyone with access to this
      budget." below). With nothing included the Savings row is disabled and
      reads "Include an account above to mark it as savings."; excluding a
      savings account also drops it from Savings accounts. The savings role
      can be changed at any time — when creating the budget, or later on an
      existing (even locked) member. Escape (desktop) closes only the picker,
      not the budget dialog. On a 320px phone in German or Ukrainian the rows
      truncate long name lists with "…" and the pickers open as bottom sheets.
- [ ] 📱 **Budget settings — "Month start day"**: the create and edit
      budget dialogs show a "Month start day" picker (1 to 28) between
      Currency and Accounts, defaulting to 1 on create and to the budget's
      stored day on edit (a dropdown on desktop and tablet, a bottom sheet on
      a phone, no search). Picking another day shows no note or warning.
      Saving an unchanged day sends no day; a user
      who cannot configure the budget sees the picker disabled. A day the
      server refuses shows its message under the picker, and the dialog
      stays open. Against a server older than this setting (budgets carry no
      day) neither dialog shows the picker; creating the first budget there
      still shows it. After saving a new day, the transaction list a cell
      opens shows the new window's rows straight away.
- [ ] 📱 **Shifted budget — figures split at the boundary**: set a budget to
      day 28 and add two expenses in the same category, one dated 27 Oct and
      one dated 28 Oct. Every period is named after the month it starts in:
      "September" (28 Sep - 27 Oct) counts only the 27 Oct expense and
      "October" (28 Oct - 27 Nov) only the 28 Oct one: in the
      Budget view's Spent (desktop and the phone month view), Available,
      totals and Income/Savings lines, in the Plan grid's September and
      October columns (actuals, plan hints, Total savings / Balance), and in
      the transaction list a cell opens (Spent drilldown, phone item sheet,
      Plan cell list) — each list shows exactly its period's rows with their
      real dates. The account page still shows both expenses on their real
      dates, and Reports still bucket them into calendar October. A day 5
      budget behaves the same way with "October" = 5 Oct - 4 Nov, a day 15
      budget with "September" = 15 Sep - 14 Oct.
- [ ] 📱 **Shifted budget — date range under the selected month**: on a
      budget whose day is not 1 the selected month of the period strip shows
      its real dates ("Oct 28 – Nov 27", in the UI language) as a small muted
      second line under the month name, styled like the Plan grid's month
      header, on desktop /budget and in the phone month view; the other months
      show their names only, aligned with the selected one, and picking
      another month moves the range to it. Nothing trails the strip on the
      right. A screen reader announces every month with its range. A day-1
      budget's strip shows month names only, at its usual height.
- [ ] **Shifted budget — date ranges in the Plan grid**: on desktop /plan, a
      budget whose day is not 1 shows each month column's dates ("Oct 28 – Nov
      27", in the UI language) as a small muted second line under the month
      name, and the month header keeps its height. At the narrowest columns
      (a wide name column, a narrow window) the month name stays whole on one
      line; a range that does not fit ends in an ellipsis and shows in full on
      hover. Paging the window updates the ranges. A day-1 budget shows only
      the month names.
- [ ] 📱 **Shifted budget — default period**: on 5 Oct, opening a day-28
      budget with no month picked in this session opens "September" (28 Sep -
      27 Oct, the period containing today), with its spending, Available and
      plan hints for September, loaded directly (no October flash before it);
      Plan's current-month marker sits on September. On 30 Oct the same
      budget opens "October" (28 Oct - 27 Nov). Opening a
      day-1 budget afterwards opens October again, and the default does not
      move without the budget being opened. A month the user picked on the
      strip is kept when switching budgets in the same session and survives a
      reload, the calendar month included: on 10 Nov a day-28 budget opens
      "October"; picking "November" and reloading still shows November. With the budget list request failing (DevTools: block
      `get-budget-list`), the page still loads right after the first failure
      instead of waiting out the list's retries, and settles on "September"
      from the budget's own day; with the list request stalled (no answer)
      it loads after about 2 seconds the same way. A day-5 budget opened on
      10 Nov (its period is "November") and reopened on 6 Dec opens
      "December"; a day-1 budget keeps a month left from an earlier session
      as before.
- [ ] **Shifted budget — changing the day keeps plans**: a budget with plans
      in October and November changed from day 1 to day 28: the plans stay
      on "October" and "November" with the same
      amounts and comments; only the dates each month covers change (the
      date range appears, spent/actuals re-split at the 28th). Changing back
      to day 1 restores the original figures exactly.
- [ ] **Shifted budget — changing the day near the start**: create a budget
      on day 1 in the current month (e.g. on 5 Oct, starting "October"), then
      change it to day 28. The budget still starts with "October" (now 28 Oct
      - 27 Nov) and has not started yet: the page opens on October (not on
      September, never greyed out), the strip and Plan grid start at October,
      a plan and a comment can be saved on it, and 1-27 Oct spending belongs
      to no month. Completing it defaults the last month to October, and
      "Continue in a copy" / Duplicate (with and without "Start from this
      month") succeed and copy October's plans and comments. An end month set
      before the change stays valid. Changing back to day 1 restores every
      figure exactly. A day-28 budget created on 30 Oct and switched to day 1
      keeps October as its first month with its plans counted. A shared
      budget's `user`-role participant sees the day picker disabled, and a
      forced request changing the day is refused (403); an admin can change
      it.
- [ ] 📱 **Shifted budget — shared**: A sets a shared budget to day 28; B (any
      role) sees the same day in the budget settings, the same date range,
      the same period opened by default and the same figures per month, on
      desktop and in the phone month view.
- [ ] **Shifted budget — end month**: completing a day-28 budget with end
      month "October" stops the strip at October, refuses plans for
      November, and October's figures still cover 28 Oct - 27 Nov
      (transactions from 28 Nov on are not counted).
- [ ] 📱 Turn off (or remove) a savings member that still carries plans or
      comments in that budget: saving asks "Delete planned savings?" —
      "Planned amounts and comments of the savings accounts you turned off or
      removed will be deleted from this budget. Saved amounts and
      transactions are not affected." Cancel closes the confirmation; the
      settings dialog stays open with your edits and nothing is saved — the
      account keeps its savings flag, plans and comments,
      unchanged; "Delete plans" resends the same edit and it goes through,
      deleting that budget's plans and comments for the account (its
      transactions and balance are untouched). A savings member with no plans
      or comments in the budget toggles off or removes without asking.
- [ ] The same account can be a savings member of one budget and an everyday
      member of another: flip it to savings in Budget A only — Budget A shows
      its Savings row/section/block, Budget B keeps it as an ordinary budgeted
      account, and neither budget's plans/figures affect the other.
- [ ] In a budget shared with another participant (any role), that
      participant's own copy of the budget settings dialog lists only their
      own accounts — an account you own never appears there, so another
      participant has no switch to flag or unflag your account as savings,
      regardless of their role.
- [ ] 📱 Deposit into a savings account (e.g. in January), give it no plan,
      then delete it (e.g. in June). The deletion writes a correction that
      zeroes its balance from the deletion month on, so view a Plan window
      that ends BEFORE the deletion month and has no activity on the account
      (e.g. one over March): the account drops out of the Plan grid's
      Savings section and the phone month view's Savings rows entirely (no
      row), yet
      its balance still counts as Total savings, not everyday Balance — the
      split still sums to the Balance.
- [ ] 📱 **Plan grid — Savings section**: with a savings account in the
      budget, a "Savings" section appears right below Income and above the
      expense folders,
      one row per savings account in their saved order; a budget without
      savings accounts shows no such section. Each savings cell shows the
      balance at its LEFT edge and the plan at its right (no dot between; a
      muted "—" where nothing is planned), in EVERY month, so balances line
      up down the column. The balance is the account's balance at the month's
      end (not what was saved that month) — the booked balance for past
      months, the projected one from the current month on (the balance so far
      plus the plans still to come; without a plan it stays flat). A past or
      current month's balance opens that month's transactions; a later one
      is plain text, its tooltip saying it is a balance. The Savings line's Σ
      sums the balances the same way.
- [ ] 📱 Fold the Savings header: its rows hide, and stay hidden after a
      reload; unfold brings them back.
- [ ] Plan grid keyboard: ArrowDown from the last income row lands on the
      first savings row, and from the last savings row on the first expense
      row (past the Expenses and folder lines, which are no stops); with
      Savings folded it skips straight to the expenses.
- [ ] 📱 Plan a savings top-up (e.g. 6,000) in every month of the next year,
      then pick a month several months past the current one (the strip on
      /budget, the month row or ‹ › on /plan, or → past the grid's last
      column on a desktop): the Total
      savings and Balance lines read the same as they did when that month
      was in an earlier window (they still count the current month's unmet
      plan), and keep growing by the top-up through the last planned month.
- [ ] 📱 Edit a savings row's planned amount (in place on a desktop; on a
      tablet or phone the item sheet's "Set plan"): the new value shows at once
      and survives a reload.
- [ ] Fill-right a savings planned amount (drag handle and Shift+Arrow): every
      covered month gets the value.
- [ ] 📱 Savings rows (desktop hover grips; tablet/phone Edit structure)
      reorder by drag among themselves only (the order survives a reload); a
      savings row cannot be dropped into a folder or the Income/Expenses
      area, and its ⋮ menu is Edit only (no "Move to folder…", no "Change
      currency"), in the Budget view and the Plan grid alike.
- [ ] 📱 A deleted savings account stays in the Savings section, read-only (no
      amount editor, no drag grip), only in months where it had activity; a
      plan alone does not keep it. Delete a savings account with plans set
      for past months without transactions and for months ahead: in those
      months (Budget and Plan views) the row is gone and the Total's planned
      figure leaves its plan out, while a month with transactions still shows
      the row with its plan. Activity that nets to zero within a month (money
      in, then the same amount out) does not count as activity.
- [ ] An everyday→savings transfer counts toward "Saved" (the savings row's
      Actual, and the monthly block's Saved column); a savings↔savings
      transfer and a transfer with an account that is not a budget member do
      not move it either way.
- [ ] 📱 Totals: a "Savings" line appears below "Transfers outside budget" (actual for past
      months, the larger of actual and planned for the current and future
      months); without savings accounts the line is absent.
- [ ] 📱 Balance split: the sticky area shows "Balance" (everyday accounts) and
      "Total savings"; for every month the two add up to the single
      Balance the same budget showed before its savings account was marked
      savings. Without savings accounts only "Balance" shows, unchanged.
- [ ] 📱 Two savings accounts in the current month, one planned 500 with
      nothing saved yet, the other planned 0 with 300 saved: the Savings line
      shows 800 and the Total savings rises by exactly 800 over the previous
      month (Balance drops by the same). A transfer dated in a future month
      counts in neither until its date: it shows in that month's editor list.
- [ ] 📱 Book a future-dated transfer of 20 from a savings account to an
      account that is not in the budget: the Savings balance, the everyday
      Balance and the savings row's Saved stay as before the transfer (it has
      not happened yet); editing that month's savings plan lists it as -20.
- [ ] 📱 A past month where a savings account saved less than planned: the
      cell does NOT take a green under-plan style, and is never red (the Plan
      grid shows no green anywhere; only an over-plan expense reads red).
- [ ] 📱 Edit a savings account's balance (the correction transaction), then
      switch to the Plan view in the same tab: the Total savings updates
      without a manual reload.
- [ ] 📱 "Total savings" is a plain label with no info icon. Record
      interest (income) on a savings account: its Saved / Actual and the
      Savings line rise by it, as does the Total savings; the everyday
      Balance does not move. A fee (expense) on it lowers them the same way,
      and a transfer into it from an account that is not in the budget counts
      as saved too.
- [ ] 📱 Income and expenses booked on a savings account stay out of the
      category rows: interest in an income category and a fee in an expense
      category leave both categories' amounts (monthly Budget view and Plan
      view) and their "Show transactions" lists unchanged; the same
      transactions on an everyday account do show there.
- [ ] 📱 A savings cell carries comment threads like any other cell: the
      corner marker shows on a commented cell, and Shift+Enter (desktop) or a
      tap on the marker opens its thread.
- [ ] 📱 A savings account's balance at the END of a month (the tablet or
      phone item sheet's Balance; the Plan grid's savings cell shows none, its
      balances live on the Total savings line), in the row's currency: a past
      month shows the actual booked balance; the current month shows the balance so far plus the plan not
      yet met (planned 200, saved 50: 150 higher than booked); a future month
      adds its own unmet plan on top (planned 200 more: 350 higher). A month
      saved over plan adds nothing. Total savings
      is the sum of these across the savings accounts; the same figure reads in
      the item sheet on a phone for the same month. Expense and income cells
      carry no such line.
- [ ] 📱 Save into a TFSA all year, then transfer the lot to an RRSP (both
      savings accounts in the budget): that month the TFSA row's Saved / Actual
      drops by the amount and the RRSP row's rises by it, the Savings line and
      the Total savings are unchanged, and from that month on the TFSA's
      balance (item sheet) is that much lower and the RRSP's that much higher.
- [ ] **Budget view Total row counts expenses only**: with a savings account
      in the budget, the Savings section lists it, while the Total row's
      Budget, Spent and Available still match the expense folders' sums.
- [ ] 📱 Phone month view, Savings unfolded: one row per savings account with
      Planned and Saved (the row's item sheet adds Balance at month end); at
      320px and 375px, also in German, Polish and Ukrainian, a long account
      name truncates rather than pushing the amounts, and a five-digit amount
      such as 12,345.67 fits without overlapping its neighbour.
- [ ] 📱 A savings account's Balance at month end (the tablet and phone item
      sheet) is its balance at the end of the
      selected month: a past month
      shows the actual booked end-of-month balance; the current month shows
      the current balance plus the plan not yet met this month; a future month
      also adds every unmet plan from the current month through it. Saving
      more than planned in a month adds nothing (and does not cover another
      month's shortfall). A deleted savings account shows its booked balance.
- [ ] 📱 Change a savings account's planned amount in the current month (Plan
      view, or the phone item sheet): its Balance at month end (item sheet) and
      the Total savings move by the change at once; then open a later month — its Balance reflects the new
      plan too (no manual reload).
- [ ] Plan view: savings rows show a drag grip on hover on a desktop (and on
      a tablet in Edit structure); a deleted account's row has none. They
      reorder among themselves only; the order survives a reload and is the
      order of the phone month view's Savings rows.
- [ ] 📱 A commented savings cell in the Plan view carries the corner marker;
      clicking (tapping) it opens that cell's thread. A comment posted there
      shows in the phone month view's item sheet for that account and month.
- [ ] **Budget cell comments** 📱: post a comment on a plan cell; it appears
      immediately and survives a reload.
- [ ] 📱 Open the same cell in the monthly view for that month: the comment is
      there (cross-view sync).
- [ ] 📱 A comment's time reads short, like "Sep 29, 6:42 PM" (no seconds),
      in the thread and in the hover preview; a comment from an earlier year
      also names the year.
- [ ] 📱 Comment retry: with the network dropped right after Post, Post again once online: the
      thread shows ONE comment, with Edit and Delete enabled only once it has its server id.
- [ ] Edit your own comment: the text updates and "(edited)" appears.
- [ ] Desktop: a comment's pencil (edit) and bin (delete) icons appear only
      while the pointer is over that comment (or it has keyboard focus); 📱 on a
      phone or tablet they are always visible.
- [ ] Another participant cannot edit your comment; the budget owner can
      delete it.
- [ ] 📱 A guest (read-only role) can post, edit and delete their own comment.
- [ ] A cell with comments shows the purple corner marker; a cell without
      shows none (only the faint hover corner below); the uncategorized row
      never shows one.
- [ ] Desktop: click a cell's corner marker (Budget view, Plan view, a
      savings Planned cell): the thread opens in a popover beside that cell.
      Clicking another cell's marker switches to that cell's thread.
      Opening a thread from the keyboard (Tab to the marker, Enter) and
      pressing Esc closes it and puts focus back on the marker.
- [ ] Desktop: rest the pointer on a commented cell: after a moment a card
      previews its latest two comments (plus "+N more"); it disappears when
      the pointer leaves (it stays while the pointer is on the card itself),
      and never shows while the thread or the editor (the Plan grid's in-cell
      editor) is open — not even
      when the pointer drifts off the open editor and back over the
      cell. Tabbing onto a cell's amount shows no card.
- [ ] Desktop: hover a cell with no comments (Budget view budgeted amount,
      Archive rows included; savings Planned cell; Plan view month cell): a
      faint grey triangle appears at its top-right, where the purple marker
      would be, and disappears when the pointer leaves. Clicking it opens the
      empty thread in a popover beside the cell (no editor opens). A guest gets it too. It never appears on the uncategorized row,
      in edit-structure mode, on an archived budget or a month outside the
      budget's range, or on phones and tablets. Right-clicking a cell shows
      the browser's normal context menu.
- [ ] Desktop, monthly view: Tab to a budgeted amount (or a savings Planned
      amount) with no comments yet and press Shift+F2: that cell's thread
      opens in a popover beside it, ready for a first comment.
- [ ] 📱 Tablet (640–1023 px), Budget view: tap a budgeted amount (editable or
      not, Archive rows included) or a Savings planned amount: the item sheet
      opens ("Food · July": Budget, Spent, Available, the two latest comments,
      "Comments (N)" / "Add comment", "Set budget", "Transactions"). "Set
      budget" replaces the sheet with the amount dialog (no comments in it);
      "Comments" replaces it with the thread. A savings row's sheet also has
      "Transactions". A guest's sheet has no "Set budget". The Available figure is not a button; tapping Spent still lists
      the transactions; the corner marker still opens the thread beside the cell.
- [ ] 📱 Tablet, Plan view: tap any month cell (not the Uncategorized row):
      the cell is selected and the item sheet opens for that element and
      month — Budget/Spent (Planned/Received for income, Planned/Saved/Balance
      for savings), the two latest comments, "Set budget" ("Set plan" for income
      and savings, whose amount dialog is titled "Set plan" with a "Plan" field),
      "Comments", and "Transactions" (every row but Uncategorized; the list is
      that column's month). The sheet's month and
      any foreign-currency rate are the tapped column's. The corner marker still
      opens only the thread.
- [ ] 📱 Tablet: holding a finger on a cell opens nothing extra (no actions
      menu, no text-selection callout from the app) and the tap still works.
- [ ] 📱 Phone: a comment thread opens as a sheet whose composer stays pinned
      above the keyboard, on the sheet's own background (no darker box behind
      it). It ends in the full-width Cancel | Post row of the Set plan sheet,
      with the n/500 counter right under the field; Cancel closes the sheet.
- [ ] On the plan grid, select a cell and press Shift+F2 (or Shift+Enter):
      its thread opens in a popover beside the cell; Esc closes it and the
      arrow keys keep moving the selection. Plain Enter on the same cell edits
      the amount in place, with no comments section.
- [ ] On desktop, a non-editable cell (guest role, a deleted savings account,
      or a month outside the budget's range)
      cannot be edited, but its comment thread still opens from the hover
      corner (or Shift+Enter / Shift+F2) in a popover beside the cell, so a
      thread can be started there too.
- [ ] Double-click Post (or press Post then Cmd/Ctrl+Enter quickly): exactly
      one comment is created, and Post stays disabled until it lands.
- [ ] Post a comment, then start typing the next one before the first lands:
      the new text stays in the composer.
- [ ] Archive the budget: comment threads are readable, the composer is gone.
- [ ] Reset the budget (REST route only — there is no UI for reset): planned
      amounts AND comments are cleared.
- [ ] Clone a budget with plans: comments at or after the start month come
      across with their original authors; cloning without plans copies none.
- [ ] Merge two categories: the source cell's comment thread appears on the
      target cell.
- [ ] Revoke a participant: their comments on surviving cells still render
      their name.
- [ ] Budget with accounts in two currencies: per-currency balances section is
      correct.
- [ ] Rates loaded by `currency:update-rates` (or the in-process updater) are
      applied, on SQLite AND PostgreSQL: an expense from a foreign-currency
      account in a budget-currency category counts in the category's spent at
      the converted amount (not 1:1), in both the table and the Plan grid, and
      `get-budget` `currencyRates` lists the global rates, not only custom ones.
- [ ] `currency:show-rate-gaps` on an instance with a foreign-currency account
      and a month with no rates: that month is listed with the account's
      currency; `--daily` lists days instead; a global currency used only by
      a debt (for example a paid-off debt whose envelope later moved to
      another currency) is listed too; currencies nobody uses, custom
      currencies and the base are never listed.
- [ ] `currency:backfill-rates <start>` fills those gaps from the configured
      provider (one request each, dated the 1st, or each day with `--daily`):
      `currency:show-rate-gaps` then reports no gaps for the range (with
      `--daily`, days without a fix of their own, such as weekends, stay
      listed and print "kept <date>'s rates"), and the budget converts that
      month's foreign amounts at the loaded rate.
- [ ] Transaction dated exactly 00:00 on the 1st of the budget month (e.g. a
      date-only CSV import row), on SQLite AND PostgreSQL: it counts ONCE, in
      that month's income/expenses, not also in its starting balance; every
      month's starting balance equals the previous month's ending balance.
- [ ] SQLite instance upgraded from a release before this fix: after the first
      boot, account balances and transaction lists (dates included) match the
      pre-upgrade figures. Include transactions imported from a CSV whose date
      column carried an RFC3339 offset (e.g. `2024-04-10T10:00:00+03:00`):
      they list and export at the UTC time after the upgrade instead of
      failing the list.
- [ ] SQLite instance whose history passes through v1.5.x (v1.5.x -> v1.6.x ->
      this release, and v1.5.x straight to this release): signing in with email
      and password succeeds instead of failing with 500 / "no such column:
      provider", and existing sessions and personal tokens (an ingest-only token
      still limited to ingest) keep working after the upgrade. Then sign in
      through a provider and check Settings -> Sessions lists the session. On a
      fresh install and on an instance upgraded from v1.6.x or later, login works
      unchanged, Settings -> Sessions still names each session's provider, and a
      custom-OIDC session signed in before the upgrade still logs out through
      the provider's end-session page (its stored provider/id_token survive).
- [ ] Instance on v1.3.x or older (SQLite AND PostgreSQL) holding a deleted
      account with a non-zero balance, upgraded straight to this release: the
      first boot completes instead of failing with "no such column:
      recipient_sort_key" at migration 20260817000001; the deleted account's
      history now ends with one "Balance adjustment (account deleted)"
      correction, and budgets still count its earlier transactions.
- [ ] 📱 **Upcoming recurring payments mark a short plan**: with an active
      recurring expense on a budget account (category X, due later this month,
      nothing planned for X), the current month's Budget view (desktop, phone
      and the item sheet) shows X's plan exactly as before: empty / 0, with no
      grey or italic suggested number. Spent, Available, the month's totals,
      folder and tag-group sums are real money only and do not move.
- [ ] 📱 An expense row (category, tag or envelope) whose plan is below spent +
      still due shows its plan in red, in the current and in future months; a
      plan at or above it stays normal. Income and savings rows are never
      red.
- [ ] No red hint shows on folder, tag-group, total, label or child rows, nor
      in a past month.
- [ ] 📱 In the Plan grid the same rules apply per cell: a cell without a plan
      stays blank, a short expense plan is red, and the Income / Expenses /
      Savings totals, Balance, Total savings, the savings rows' Balance and
      every carry-over to later months ignore upcoming money.
- [ ] 📱 Editing the plan of a cell in the current month or later that has
      money spent or due (desktop Budget editor, phone set-limit dialog, Plan
      grid in-cell input) shows a small, muted list under the input: still-due
      recurring payments (repeat icon, overdue marked) and your own
      transactions dated later this month, merged by date (savings signed).
      Every figure carries a currency symbol: each row in its own currency
      (a row from an account in another currency keeps its own amount and
      symbol), Total in the item's currency. Below the rows: "Already spent"
      ("Already received" on income, "Already saved" on savings) = what is
      already behind us (the cell's spent, which leaves out the future-dated
      rows listed above), hidden when 0; then "Total" = spent + still due, so the column adds up (e.g.
      60 + 55 + Already spent 300 = Total 415). "Coming up", "Already …" and
      Total are in the brighter text colour; the figures line up in one
      right-aligned column. In the Plan grid the list opens below the edited
      cell, never covering it. A cell
      with nothing to list, a past month, or a read-only cell shows no list;
      hovering a cell never shows it. The list offers no Post, Skip or Edit.
- [ ] 📱 Tapping anywhere on the list (e.g. 300 spent + 250 due, Total 550) replaces the
      input's value with that plain number and keeps the cursor in the input;
      in the Plan grid the cell stays in edit mode and nothing is saved until
      Enter / Tab / clicking away. A future-dated real transaction listed in
      the panel counts once in Total (it is upcoming, not spent).
- [ ] 📱 **Future-dated transactions are not spent yet**: book an expense of 40
      in category X dated later this month (and one dated next month). This
      month's Spent / Available for X, the month's totals, Balance and the Plan
      grid's Actual leave the 40 out; the plan turns red when it is below spent +
      40 (+ any due payments) and X's editor list shows the 40 with Total
      including it. Next month's Spent stays 0 and its editor list shows the
      other one. On the day it is dated (in your timezone) it moves into Spent.
      Same for income (Received) and a transfer into a savings account (Saved,
      the savings Balance and Total savings move only on its date).
- [ ] 📱 In the phone plan dialog the list sits above the amount field, so the
      field and the Save / Cancel buttons stay in the same place whether the
      list is there, still loading, or long.
- [ ] 📱 The cell's transaction list (tap Spent / Actual) opens with a
      "Coming up" group when anything is still to come, laid out like the
      plan editor's list (short date, name, amount in one aligned column,
      soonest first): your own transactions dated after today and the
      recurring payments still due (repeat icon). Those lines are display
      only: tapping does nothing, no Post / Skip / Edit. Below, a "Posted"
      heading over the past transactions in their day groups (tappable as
      before). With nothing still to come, neither heading shows. A cell with
      nothing real yet shows a dash in the Plan grid (the Budget view's 0 stays a
      link to the empty list).
- [ ] A weekly template counts one occurrence per week in a month (four or
      five, matching the month's weeks) in the red rule and the editor list; a
      monthly template counts one.
- [ ] An overdue template (next payment date in the past) counts once in the
      caller's current month, marked overdue in the editor list; later months
      count only occurrences after today.
- [ ] Posting the overdue payment of a template due once moves the amount from
      the editor list's recurring rows into Spent (Total is unchanged). Posting the overdue payment of a template several
      cycles behind (e.g. weekly, three weeks late) brings the next missed
      cycle in as the new overdue payment in the editor list.
- [ ] A recurring template on a deleted budget account, or a transfer into
      one, adds no red hint and no editor-list row in any month.
- [ ] 📱 A partner's template that sources or receives into a budget member
      account counts in the red rule and the editor list; a transfer into a member
      from an account outside the budget shows no account name to a
      participant who cannot see that account.
- [ ] Editing, posting, skipping or deleting a recurring template refreshes
      the Budget view, the Plan grid and an open editor list without a reload.

### Phone month view 📱

- [ ] 📱 On a phone (< 640 px, the iOS home-screen PWA included) `/budget` and
      `/plan` show the same single month view: header with the budget name in
      normal case, the month strip, and no Budget/Plan switch in the settings
      menu. At the top, under a "USD · Planned · Actual" heading (the
      budget's currency code at the left), two cards: one with the "Income"
      line (planned, received), one with the "Savings" line (planned, saved,
      in the budget currency). Both section lines are darker and slightly
      larger than the folder lines inside them (regular weight, not bold), so
      Savings never reads as one more income folder. Below them, after a wider gap,
      "Expenses · Budget · Spent" heads the expense folders.
- [ ] 📱 The Income and Savings lines start folded; tapping one unfolds its
      rows inside its own card, and the fold state survives a month switch
      and a reload.
- [ ] 📱 Income unfolded is grouped as in the Plan grid: each income folder
      opens with a line naming it and its Planned / Received sums, followed
      by its rows; then the folder-less rows (under "No folder" when income
      folders exist, with no line otherwise), the income Uncategorized row
      (only in a month it received something), and "Archived" for archived
      income with money this month. Tapping an income envelope's name unfolds
      its categories, each with its received amount, which opens that
      category's transactions.
- [ ] 📱 Phone folders fold: tapping a folder's line (an expense folder,
      "No folder", "Archived", or an income folder inside the Income card)
      hides its rows and keeps the line with its sums, the chevron pointing
      right; tapping again brings the rows back. Folders start open, and a
      fold survives a month switch and a reload. Uncategorized has no line and
      never folds.
- [ ] 📱 Each expense row shows Budget and Spent with no currency symbol and a
      thin bar under the row. Spent and the bar turn red only when the month
      spent more than its budget and money left from earlier months does not
      cover it; otherwise they stay gray. The bar measures spending against
      the budget plus what earlier months left; a red row always shows a full
      red bar, including spending on a 0.00 budget with nothing left from
      earlier months. A row with a 0.00 budget and nothing spent still shows
      the empty light-gray track. A future month shows `—` for
      Spent, the empty track, and no colour.
- [ ] 📱 Income and savings rows (unfolded) show the same thin bar,
      measuring Actual against Planned. It stays gray until the plan is met
      and turns green once received/saved reaches the planned amount; the
      figures themselves never change colour. A row with no plan, or a
      savings withdrawal, shows the empty track; so does every row in a future
      month, even one whose plan is already met.
- [ ] 📱 What earlier months left shows read-only right before the budget, so
      the two read as one figure, e.g. "530.00 + 700.00" — on phone rows and in the Budget table (desktop and
      tablet, with a "Left from earlier months" tooltip); only the budget is
      editable. Nothing shows when nothing is left; an earlier overspend shows
      as a red negative amount ("−30.00 +").
- [ ] 📱 The Total row (desktop and tablet) leads its budget with the sum of
      what earlier months left, in the budget currency ("2,530.00 +
      3,725.00"); on a phone the Totals card's Budget line reads "left +
      budget". Savings and Uncategorized add nothing to it.
- [ ] 📱 Open September, then August; change a category's August budget (e.g.
      to 0), then go back to September without reloading: September's
      leftover for that category follows the change at once (it equals
      August's Available).
- [ ] 📱 A category/envelope in another currency carries a small code tag
      (`Travel EUR`) and its amounts are in that currency.
- [ ] 📱 Month view: the right edges of the Budget/Planned and Spent/Actual
      figures line up down the whole screen — the section column labels, the
      Income and Savings lines, every folder header's totals and every row
      (a carry-over lead-in grows leftwards without moving them).
- [ ] 📱 Income is one collapsed header like a folder's: "Income", the
      planned total under Budget and the received total under Spent (— in a
      future month); tapping it unfolds
      the income rows (Planned / Received), and the fold state survives a
      month switch. The income Uncategorized row, and an archived income
      category, appear only in a month that received something, so the rows
      always add up to the received total; an archived row's sheet has no
      "Set plan".
- [ ] 📱 Tapping a row's Budget or Spent figures opens its item sheet ("Food · July"): Budget, Spent,
      Available, each centred in its column; "Over by … — covered by … left
      from earlier months" when carry-over covers an overspend (no sentence
      when Available is negative: it shows in red); the two latest comments
      (author and text) and "Comments (N)", or "No comments yet." in gray with
      "Add comment";
      "Set budget" and "Transactions". A foreign-currency item adds its code to
      every amount, the amount in the budget currency, and the month's average
      rate.
- [ ] 📱 From the sheet, "Set budget", "Comments" and "Transactions" each
      replace the sheet (never stacked); closing them returns to the list.
      Saving a budget updates the row at once and survives a reload.
- [ ] 📱 An income row's sheet offers "Set plan" (Planned / Received); a
      savings row's sheet shows Planned, Saved and Balance (the month-end
      balance; each label fits on one line) and offers "Set plan", which opens
      the amount dialog titled "Set plan" with a "Plan" field (an income
      row's dialog too; an expense row's keeps "Set budget" / "Budget").
- [ ] 📱 Every item sheet (phone month view and tablet Plan view) shows the
      item's icon before its title and a pencil at the header's end (beside
      the corner X on a tablet). The pencil opens the item's own edit dialog in
      place of the sheet: an envelope's, a category's, a tag's, or the account
      dialog for a savings row. It is greyed out and does nothing when you may
      not edit the item: an envelope in a budget where you are a guest (or an
      archived budget), a category or tag that belongs to another user, a
      savings account you neither own nor administer, or one that was
      deleted. The Uncategorized row's sheet has no pencil. Renaming an item
      from there updates its row at once.
- [ ] 📱 A savings row's sheet → "Transactions" lists every transaction on that
      account in the month — transfers in and out, interest, fees — money in
      positive, money out negative, in the account's currency; their signed sum
      equals Saved. An income row's sheet → "Transactions" lists that
      category's (or income envelope's) income on the everyday accounts, all
      positive, summing to Received; income booked on a savings account is not
      in it. The income Uncategorized row's "Transactions" lists the
      everyday accounts' income with no income category, summing to its
      Received.
- [ ] 📱 A guest, an archived budget, a month outside the
      budget's range, an archived element and the Uncategorized row get no
      "Set budget" in the sheet; Uncategorized has no comments link, and an
      empty read-only thread shows none.
- [ ] 📱 The Totals card lists, in order: Budget ("left + budget", with
      "… available" under it, red when negative; expenses only), Income
      (received), Expenses (spent), "Transfers outside budget" (only when money
      crossed the budget boundary that month), Savings (saved, only with
      savings accounts), Total savings (with savings accounts), Balance at
      month end. A future month shows "—" for received, spent and saved. Balance and Total savings match
      the Plan view's figures for the same month on a desktop, including a
      month several months ahead of the current one whose earlier months
      carry unmet plans.
- [ ] 📱 Tapping an item's name never opens a sheet: on an envelope/tag with
      children it folds/unfolds them (chevron in place of the icon), on any
      other row — expense, income, savings, a child, a label — it does
      nothing. Tapping a child's Spent opens its transactions directly.
- [ ] 📱 Tapping a label's Spent opens its sheet ("kid-A · July"):
      Spent only, no comments, no "Set budget", and "Transactions", which
      lists that tag's transactions for the month. The pencil opens the
      label's own edit dialog (kind locked) in place of the sheet; it
      is greyed out for a label that belongs to another user. A rename
      shows on the row at once.

### Debts

A debt is a loan tracked on an expense category or an envelope of a budget
(`internal/debt`); it is not an account and not a budget row, so it shows in no
account list, account total or net worth, and the element keeps its own plans,
comments, spending, folder and position. A debt belongs to one budget, not to a
user: everyone who may plan in that budget manages it, a guest reads it, and only
payments on the budget's member accounts count. An element has one active debt
plus a history of paid-off ones. Share a budget with a partner ("Can edit") and a
guest, and in it have a top-level expense category "Car" (USD) with a plan of
500.00 and a debt "Car" (payment 500.00 monthly) finished up (amount borrowed
10,000.00, start date four months ago, last payment date 20 months out), and add
a second budget member account in USD, before running these.

- [ ] 📱 Settings has no Debts entry and `/settings/debts` is not a page: a debt
      is reached only from the row of its category or envelope.
- [ ] 📱 **Track as debt** (⋮ menu of a top-level expense category row or of an
      envelope, in the Budget view and the Plan grid, on a phone or tablet in the Budget view's edit mode,
      for anyone who may
      plan in an unarchived budget) opens a short form: the header shows the
      element's icon and name, and there is only the Payment card (amount and
      "every month ▾"); no name, icon, category picker, "Which payments count"
      lines or Budget row, and no currency line (the payment shows the element's
      symbol). The Payment is prefilled, still editable: this period's plan or
      its spending so far, whichever is larger, else the average spending of the
      three periods before (left empty when all are 0); typing before the
      figures arrive keeps what was typed. Saving creates the debt and opens its review screen. The entry is
      not offered on an archived element, on income, a tag, a savings row or
      Uncategorized, nor on a category inside an envelope (the envelope itself
      has it), nor to a guest, nor in an archived budget; once the element has an
      active debt, or a paid-off one, the menu has one "Debt" submenu instead (Track as debt only without an
      active debt, Debt details, Move debt to… for an active debt, Mark as paid off for set-up debts, Past
      debts (N), a separator, Delete debt in red); with neither, a lone "Track as debt"; a guest or an
      archived budget gets a lone "Debt details". On a phone the submenu opens by tap.
- [ ] 📱 **Move debt to…**: on a category carrying an active debt, the dialog lists the budget's other
      top-level expense categories and envelopes in the debt's currency that carry no active debt, not
      archived (an envelope says "All its spending counts as payments"); with none it says why. Picking
      an envelope moves the debt: the category row loses its debt line, the envelope row shows it, the
      review keeps the amount borrowed, statements and rate changes, and its payments become the
      envelope's spending. The category can then be moved into the envelope. A paid-off debt has no such
      item; a refusal (another device gave the target a debt) shows under the list. Offline the items are
      disabled.
- [ ] 📱 On a 360 px wide phone the Payment card and the "every month ▾" card sit side by side
      at the same height.
- [ ] 📱 **Start date only when needed**: the create form has no start date field. Create a debt on an element whose
      previous debt ended on a given date, then pick a start date on or before it
      through the field that appears after a refusal: "The start date must be after the end of the
      previous debt on this category or envelope." is shown under it; a later date saves.
- [ ] **The element keeps everything**: after tracking a debt on "Car" its plans,
      comments, Spent, Available, folder, position and drill-down are exactly as before, and
      so are its folder's and envelope's totals and the Totals block; the same on the
      Plan grid. No "Debts" block and no debt row exists anywhere; tracking a debt on a
      category inside a folder leaves it in the folder, and on an envelope the envelope's
      children and sums are unchanged.
- [ ] 📱 **The row shows the debt**: under the element's name a quiet line gives payments left and the
      payoff month (e.g. "36 payments left · paid off by Mar 2029"), opening the debt's
      review; a debt not set up shows "Finish setup" to anyone who may plan and nothing to a
      guest; a paid-off debt reads "Paid off" in the period it was paid off or before and the row
      shows no debt in later periods. On a phone the item sheet has a debt line laid out like the
      comments line under it: "N payments left" with "Paid off by <month>" muted under it (no
      month-end balance or "paid off N months earlier" line), and a "Debt details" link (or
      "Finish setup") across from them, styled like "Add comment"; on the Plan grid each cell
      shows the debt in force in its own month. Spent, Planned and Available figures are the
      element's own in every case. In the current month the row's "N payments left" and payoff month
      are exactly the review Overview's "N payments left" and Last payment, also with an extra
      planned in a later month; a later month's row counts the payments after that month, and the
      count matches its payoff month. On the Plan grid, while the current month's payment is
      still unpaid, the current cell and the next one differ by two payments (that payment and the
      next month's), not one.
- [ ] 📱 **Past months show the debt then**: in a month the debt was in force the row shows it, in
      a month before the debt started or after it was paid off the row shows none (a newer debt
      on the same element shows in its own months).
- [ ] **Payments are the element's Spent**: an EXPENSE in the element's category (an envelope's child
      categories) dated from the debt's start (any date while not set up) counts as a payment;
      transfers never do; an expense carrying a tag counted on its tag row, and one on a savings
      member account, is not a payment; a category added to the envelope later counts from then on.
      A debt not set up still matches: such payments show in its payment list with interest 0.
- [ ] 📱 **A plan above the scheduled payment is an extra**: plan the element for a coming month above
      its regular payment (500.00 payment, plan 5,000.00): the debt's payoff and payments left move
      earlier on the row and in the review, and the same plan is the element's ordinary plan (Planned,
      Available, Totals unchanged by the debt). A plan below the scheduled amount in the current or a
      future month shows in red on the element's row (a plan of 0 too, an empty plan not); an expense
      hint of "plan below spent plus upcoming" is not shown on the row while its debt is active.
      Months before the debt starts or after it ends are ordinary: editable, never an extra.
- [ ] 📱 **Mark as paid off with a date** (review screen's Danger zone tab, or the element's ⋮ menu; set-up
      debts only, asks first with a date field defaulting to today): the debt becomes paid off as of
      that date: "Paid off" shows in the review, the payment list keeps its history, a statement of 0
      is added to the Balance tab's history as "Marked paid off" (one entered that day is replaced),
      payments after the date no longer count as payments (they stay in the element's Spent), the
      element is a regular element again and its menu offers "Track as debt" and "Past debts (1)".
      The date picker offers only possible days (after the start date, no earlier than the latest statement,
      no later than today; Balance statement dates, rate-change dates, the Return by day and Settings' Last
      payment date are limited the same way); a date the server still refuses shows under the field with
      the specific reason ("can't be in the future", "after the loan's start", "on or after the latest
      statement"); the debt can be marked while it still owes (refinancing: mark the old debt paid
      off, then track a new one on the same element, starting after the old end). A debt not set up
      cannot be marked paid off.
- [ ] 📱 **Reopen** (Danger zone of a paid-off debt, opened from "Past debts"): removes the end, the status and the
      closing statement of 0, payments after the old end count again, and the debt is the element's active
      one; it is how a wrong paid-off date is fixed (reopen, mark again with the right date). Refused with a
      message when the element already has an active debt or a debt that started after it, and when the
      element can no longer carry a debt (it was moved into an envelope). Reopening is not offered to a guest.
- [ ] 📱 **Past debts (N)** (⋮ menu of an element with paid-off debts): a short list newest first (start and end
      dates, amount borrowed) opening each debt's review read-only: Overview, Balance (summary and
      history, no forms) and a Danger zone with Reopen and Delete only; no Settings tab, no Finish setup, no
      reconcile or rate-change forms and no delete buttons on the Balance tab. The list's opening fires its
      analytics event.
- [ ] 📱 **Envelope rules**: dragging or moving a category with an ACTIVE debt into an envelope (move-element,
      the envelope's category picker in create and edit) is refused with "A category that tracks a debt cannot
      go into an envelope" (after a drag as a toast, the row back where it was; in the envelope dialog under
      its categories, the dialog staying open), also through the MCP; a category with only paid-off debts can go in; adding a
      category to an envelope that carries a debt is allowed and its expenses count as payments from then on.
      A category inside an envelope has no "Track as debt" (the envelope has).
- [ ] **Element currency change** (change the currency of a category or envelope row in the budget): the active
      debt follows it (stored numbers kept and read in the new currency, payments converted and split
      again, no statement added); a paid-off debt on that element keeps the currency it ended in, and
      takes the element's currency when reopened. Changing the BUDGET's currency moves the active debt of
      a category whose row never had a currency of its own (it showed the budget's) to the new currency;
      a row with its own currency keeps its debt where it is. The debt screens refresh at once after an
      element currency change and after any envelope edit (create, edit, delete, a category dragged in or out).
- [ ] **Deleting**: deleting the category or the envelope deletes the debts attached to it, active and past,
      with their history; a partner or guest deleting their own category that carries a shared debt succeeds.
      Merging category A into B moves A's debts to B only when B has no debt at all, is a top-level
      category and its row has the same currency; otherwise A's debts are deleted with it. Payee and
      label deletes and merges, and tag merges, never touch debts; deleting a tag can add payments:
      the expenses it carried in the debt's category now count for the debt (the debt's figures refresh
      at once). Deleting a debt (review screen's Danger zone, or the element's menu) asks first: "The debt
      and its history are deleted. The plans and transactions of its category or envelope are not
      changed."; afterwards the element's plans, comments and transactions are untouched; it is offered
      on active and past debts, and a guest cannot.
- [ ] **Participants and clones**: removing a participant (or the participant leaving) keeps the budget's debts;
      those on the leaver's categories show again if the category returns. Deleting the budget deletes its
      debts. Duplicating (cloning) a budget copies its debts with their elements, start dates, terms,
      statements and rate changes (set up or not as before, past debts too); the copies are separate debts of
      the new budget, their payments show on the copy at once, and deleting one leaves the original alone.
- [ ] **Guest and archived budget**: a guest sees the debt line and opens Details read-only (Overview, and for
      a set-up debt the Balance tab with no forms); no Track as debt, Mark as paid off, Reopen, Delete,
      Settings or Danger zone anywhere; the same on an archived budget.
- [ ] 📱 **Offline**, debts need the server: the create form's Save, the review's Settings Save, Danger zone
      actions (Mark as paid off, Reopen, Delete), statements and rate changes are disabled under the
      offline notice, and the element menu's Track as debt, Mark as paid off, Delete and Past debts' Reopen
      are greyed out. An offline limit on an element carrying a debt shows the new plan at once with the
      not-saved icon and the element's Available moves; payments left keep the server's figures until the
      change is sent, then the debt screen's future payments reflect the extra payment.
- [ ] 📱 **Shared loan**: the partner's categories are theirs: only elements of the budget's owner or participants
      can carry a debt (the element must appear in the budget); a payment from the partner's account in
      the budget in a category of the element counts for the debt; one from an account outside the budget
      (or removed from it) does not and stays out of the payments list, and the balance goes back up on the
      next load after removing it.
- [ ] 📱 **Two budgets, one account**: an account in two budgets, each with a debt on its own element
      including the same category: a matching payment counts once in each budget's debt, never on the
      other budget's debt.
- [ ] 📱 In a budget whose months start on the 15th, a debt paid on the 10th counts in the period holding that
      day (the period starting on the 15th of the previous month); the debt shows in the periods from the
      one holding its first day to the one holding its end.
- [ ] 📱 **Owed now follows the recorded payments**: with no statement,
      Owed now (the Balance tab's balance today; the Overview's caption shows
      the amount borrowed less it as repaid) is the amount borrowed less the principal of the payments
      recorded since the start date: a payment dated before the start date
      does not count, one ON the start date comes fully off (no interest, no
      payment counted in the progress), a missed month adds no interest, an
      extra payment comes fully off, and the first month's interest is only
      the share of the days from the start date to the first payment (a loan
      starting on the 25th with payments on the 1st owes about a fifth of a
      month's interest at its first payment). With the details or the budget
      open, add a matching expense, then open the Settings tab and save
      without changes: no snapshot is written (the Balance tab's history
      does not grow) and the payment keeps counting.
- [ ] 📱 **Settings tab** (active debts only) holds one form with the loan contract's facts: Amount borrowed,
      one row of two same-height date cards (Start date first, then Last payment date; no
      clear X on a set-up debt; it fits a 360 px phone, the hints are read
      only by screen readers), and the Payment row (amount and its "every month ▾"
      card, as on the create form), then Cancel and Save; there is no name, icon, category line
      or currency (they are the element's). Save sends one request and returns to the Overview with the
      new figures; Cancel puts back what was loaded. Switching to the Overview and back keeps unsaved
      edits; with no edits, each visit reloads the debt. No date is filled in or recalculated while
      typing. Saving payments that cannot cover the amount borrowed, a last payment date not after the
      start date, or a start date after today shows the error next to its field. A partner who may plan
      edits the shared debt the same way.
- [ ] 📱 **Balance tab** (set-up debts only; a debt not set up has no such
      tab): ONE card: "Balance today" with the amount (on a phone with a large amount the amount
      moves under the label, right-aligned, rather than squeezing it), one short muted line ("Compare
      it with your bank statement."; a Return-by-a-date debt reads "Compare it
      with what you agreed.") (just the hint, no button) and below a divider the table of the amount
      borrowed and every statement (date, statement, Econumo, difference, e.g.
      -120.00; no separate heading), whose last line is a link-styled "+ Add a
      statement" (none for a guest, an archived budget or a paid-off debt;
      disabled offline). The link is replaced in the same spot by the form:
      a statement balance and a statement date (today by default); an empty
      balance is "Required field", a date on or before the start date shows
      "Pick a date after the start date and no later than today. To change what
      was borrowed, correct Amount borrowed in Settings." (the server also
      refuses a date after today); Cancel collapses it
      unsaved and brings the link back; Reconcile writes it, the form collapses, and the table shows the
      new statement and difference, Owed now following. A statement dated on a payment's day
      leaves that payment's row in the Overview's Payments table adding up: its Balance is the
      previous row's less its Principal (Econumo's figure, as in the statement's Econumo
      column), and the next payment starts from the statement. Story: a loan started five years ago with monthly
      dues and no payments entered: reconcile today with the statement
      balance; the Balance tab shows that balance as today's and the
      Overview "60 of N paid" with the amount borrowed less it as repaid.
      A statement keeps the loan's rate: reconciling the demo Car loan
      (16,500 borrowed, 450 a month) to 10,000 today drops payments left
      well below the contract's count, moves the payoff date earlier than
      the last payment date and the next payment's interest in "Show future
      payments" to about 1% of 10,000; a statement above Econumo's balance
      moves the payoff past the last payment date; a balance the payment
      can never repay (its interest at least the payment) is refused with
      "The payments do not cover the balance." A loan still owed after its
      contract's last payment date reconciles too: the payments continue
      past that date until the balance is repaid.
      A statement dated in the past re-splits only the payments after its
      date (the earlier ones keep their interest); a second statement on the
      same date replaces the first. The history lists the start (marked
      "Amount borrowed", no delete button) first, then each statement with
      Econumo's figure then (hidden on a phone) and the difference; deleting
      one asks first, then removes it and the payments after its date are
      split again. After Mark as paid off the history shows a 0 entry marked
      "Marked paid off" (no difference; a statement entered the same day is
      replaced, not doubled); deleting it is refused on a paid-off debt (it is Reopen that removes it). Both
      actions are greyed out offline.
- [ ] 📱 **Rate changes** (Balance tab, one card under the balance card, no heading; set-up
      debts only): with no change recorded the table has one row, "From the
      start" with the rate implied by the loan's terms and the payment,
      captioned "from your loan's terms" on its own line under it (as "Amount borrowed" and
      "Marked paid off" sit under their dates in the statements table), and no delete button. The card's top
      row shows "Rate today" with the rate and payment in force; "+ Add a
      rate change" (last line of the table; hidden read-only, disabled
      offline) expands the form in place, prefilled with them, and Cancel or
      a save collapses it. Adding a change dated after
      the start (e.g. 3.69% and the same payment) lists the start row as a
      stored one (implied rate, origin payment, now with a delete button)
      plus the new row, oldest first; with the payment unchanged and a higher
      rate, Last payment on the Overview moves later than the contract date
      (shown "contract: ...") and payments left grows; a lower rate or a
      higher payment moves it earlier. Changing only the payment in a new row
      moves payments left and the next payments in "Show future payments".
      Settings then reads "Payment at the start" (the contract's, unchanged)
      with "Now <payment>, after a rate change (Balance tab)." under it, at
      once, no reload; with no change in force it reads just "Payment".
      Adding on a date that already has a change replaces it (one row per
      date). A date before the start is refused under the field; a payment
      the balance can never be repaid with shows "The payments do not
      cover the balance.". Deleting a row asks first; deleting the start row
      brings the derived "From the start" row back; the payments after the
      deleted date are split again. A correction in Settings that puts the
      start date after a change other than the start row is refused ("Delete
      that rate change first."); moving the start later than the start row but
      before the next change is accepted and the start row moves to the new
      date (same rate and payment); correcting the payment there changes the
      start row's payment, its rate kept. A guest and an archived budget
      see the table without the form or delete buttons. Offline the form and
      deletes are greyed out.
- [ ] 📱 **Return by a date** (schedule `none`, a loan returned by a date, e.g. a personal loan from a friend):
      Track as debt on a category and pick "Return by a date" in the Repeats picker (after "every year"): the
      Payment card turns into "Amount" (empty, not prefilled) and a "Return by" date (empty)
      appears (there is no "Borrowed on" field); picking "every month" again brings the payment back. Add with no amount or no return-by date, or a
      return-by date on or before today, is refused under the field without a request. With both
      filled, Add creates the debt in one request and opens its review already set up (no Finish setup; the
      Balance tab is there). With any other repeat a payment of 0 or empty is refused. The last date reads
      "Return by" (Settings and Overview). With 3,000.00 borrowed and a return-by date in December 2027 the Overview top
      reads "$3,000.00 left · return by Dec 2027" (no "payments left", no progress bar) with "≈ N a month to
      finish on time" under it, N being the balance over the budget's periods from the current one through the
      one holding the return-by date; Paid extra and Next payment are not listed; the budget row line and the
      item sheet read the same "X left · return by <month>" and the plan is never red for it. Planning
      amounts on the row moves the payoff in "Show future payments" and the planned extra; plans after the
      return-by date still count and a loan the plans never repay has no end month to plan until. The
      Balance tab has no "Rate changes" card, and adding a rate change by the API is refused. A statement
      and payments split with rate 0. Once the return-by period is past the monthly hint disappears.
- [ ] 📱 **Danger zone tab** (the fourth tab): a red-tinted card lists, for an active set-up debt, Mark as paid off
      (asks the date, default today) and Delete (its confirm says the element's plans and transactions are
      not changed); for a paid-off debt Reopen and Delete. Each is a row with its description and button; on a
      phone the button sits under its description. Neither is on the Settings tab. After Mark as paid
      off the screen returns to the Overview.
- [ ] 📱 Correcting the amount borrowed, start date, payment, repeats or last payment date rewrites the first entry
      of the Balance tab's history (the loan's start) instead of adding one, and every listed
      payment's interest is recomputed from the corrected facts; a statement
      on file keeps its date and balance and takes the corrected payment,
      repeats and last payment date. A correction that would put the start
      after a statement, or the last payment date on or before one that
      still owes, is refused with "This conflicts with a balance you entered
      from a statement..." under the field. Saving the form without touching
      the start date sends no start date (a start changed on another device
      meanwhile stays). With the review screen open on two devices, edit the terms on the second, then
      save a different fact on the first without reloading: the debt keeps the second device's terms and
      the history does not grow.
- [ ] 📱 **Review screen** (one entry, "Details": the
      row's ⋮ menu "Debt details", the debt line on the row, or on a phone/tablet the item
      sheet's "Details" button; for every participant, there is no separate
      Edit entry or pencil): on desktop a centred dialog about 90% of the screen's
      height and only as wide as its content (about 52rem, narrower on a
      small window) that scrolls inside, its four corners rounded (the
      header never squares the top ones); on a phone a full page. The header is the element's (category's or envelope's) icon, name and the close X, with no ⋮
      menu on any width. Under it the tabs Overview (selected on open),
      Balance (set-up debts only), Settings and Danger zone (a paid-off debt has no Settings tab). The header and the tabs are one opaque block
      with a bottom border that never scrolls: scroll a long Overview (or
      Settings on a phone) and nothing (no "N payments left", no card title)
      shows between the header and the tabs or above the tabs; content
      disappears exactly at the border. The selected tab's underline is
      exactly as wide as its label and lies on that border, for each tab, on
      desktop and on a phone. Overview is
      read-only. Top: "N payments left" in large text (or "Paid off"), a
      progress bar whose grey track is the whole loan and whose filled part
      is what is paid, captioned "77 of 360 paid ($110.00 of $1,200.00)":
      the principal repaid (amount borrowed less what is owed, never below 0)
      of the amount borrowed (hidden when both counts are 0); no "Owed now"
      or "Paid off by" line. Once paid off: "Paid off", "N of N paid" with no
      amounts, and "Owed now $0.00".
      The "Loan" card (no Edit button) lists first Balance today (the amount owed
      now · the rate in force, e.g. "CA$588,465.22 · 3.69%"; the amount alone for
      a Return-by-a-date debt; no such row once paid off), then Borrowed (the amount · the start
      date), payment · repeats, next payment, Last payment, Total paid, Interest paid, Principal paid, Paid extra and
      Planned extra (no Owed now, Left to pay or Currency row). Last payment is where the budget's plans
      end the loan: plan an extra payment and it moves earlier, with
      "contract: <date>" beside it in grey; with no extras it is the
      contract's last payment date alone. Paid extra is what the payments went
      above the regular payment, due window by due window, up to today: a
      payment of 1,000 against a payment of 450 shows 550.00; a second
      payment of 300 in a window already paid 450 shows 300.00; a payment on
      the start date counts only what it took off the amount borrowed (it pays
      up to a month's interest first: a mortgage's interest adjustment of
      1,175.27 on its start date shows Interest 1,175.27, leaves the balance at
      the amount borrowed and adds 0.00); a future-dated payment adds nothing
      until its day; with nothing extra it reads 0.00 (not hidden). Planned
      extra is what the budget plans above the regular payment from now on
      (0.00 with no plans); it appears only once the plans have loaded and
      stays hidden offline with nothing loaded before. Total paid,
      Interest paid and Principal paid (before Paid extra) are the sums of the
      payments dated up to today (Total paid = Interest paid + Principal
      paid; with the payments $100.00 = $10.00 + $90.00 and $100.00 = $5.50 +
      $94.50 they read $200.00, $15.50, $184.50; a future-dated payment is
      listed below but not counted until its day; 0.00 with no payments); a
      Return-by-a-date debt shows Total paid only and a debt not set up none
      of them (its top card has "Paid so far"); below it the
      payments (Date / Payment / Interest / Principal / Balance, newest
      first; Balance is what was owed after that payment, the newest one
      matching the Balance tab's balance today when it is not dated after
      today; on a phone the
      Principal column is left out); there is no "History of terms" section
      (the Balance tab holds the history). The figures
      follow the entered payments with no typing: add a matching expense and
      the balance drops by its debt part, the payment appears in the list and
      the progress moves by one when the payment lands in a new due window
      (several payments in one window count once; payments from before setup
      count).
- [ ] 📱 **Large amounts on a phone** (a mortgage of 438,250.00 CA$ with the number format
      "3 456,78 CA$", and one in IDR in the billions; 402, 360 and 320 px wide, light and dark):
      the PAYMENTS heading names the currency once ("PAYMENTS · CA$", the code when the currency
      has no symbol) and no payment cell carries a symbol; the Loan card keeps it on every
      figure. No two figures touch and nothing is wider than the screen. A table that does not
      fit steps down, the whole table at once: amounts from 1,000 up lose their decimals, then
      each payment's date moves to its own line above its amounts (the Date column heading goes
      away), then amounts shorten ("4.3B"); at worst the table scrolls sideways inside its card,
      never the page. Below 1,000 an amount keeps its decimals. Hovering a shortened amount on
      desktop shows the exact one (on a phone the exact amount is not available: known limit).
      The same applies to the Balance tab's statements and rate changes tables. "Show future
      payments" and "Show N more payments" re-fit the table to the rows now shown. A Loan card
      row too long for one line puts its second part ("· Apr 1, 2026", "· 3.89%") on the next
      line, right-aligned; a Return-by headline ("… left · return by …") wraps at words, and an
      amount too wide for the card (a not-set-up debt's "Paid so far", the Balance tab's
      balance) shrinks its font instead of running off the card.
- [ ] 📱 **Guest review**: a guest of the budget opens the debt's Details (row debt line or
      item sheet) and gets a read-only screen: the Overview and,
      for a set-up debt, the Balance tab with the summary and the history but no
      reconcile form and no delete buttons; there is no Settings or Danger zone tab
      and no Finish setup button. Opened from a "Finish setup" path (an old link)
      it shows the Overview.
- [ ] 📱 **Overview follows the plans**: in the debt's budget, plan the element's row above
      its regular payment in a coming month, then open the debt's Details: "N payments left" and the "X of Y paid" total drop (an
      earlier payoff) and Planned extra shows the plan above the regular
      payment (a plan of 5,000 against a payment of 450: 4,550.00) while the repaid
      amount in brackets stays. Clear the plan:
      the Overview returns to them. Opening the screen fires no "future payments"
      analytics event. Offline, or while the server cannot answer, the Overview
      shows the plan-free figures with no error and no Planned extra row.
- [ ] 📱 **Future payments**: on a set-up debt that is not paid off, "Show
      future payments" sits beside the PAYMENTS heading. It adds the
      projected payments to the TOP of the same payments table (one table,
      same columns, newest first): the last projected payment (balance 0,
      possibly smaller) on top, down to the next due, in muted italics, then
      a "Recorded" line, then the booked payments (a booked payment dated
      after today stays below it). Over 24 projected rows the
      table shows the 3 at the payoff end and the 12 nearest today, with
      "Show N more payments" between them opening the rest. The note of which
      plan they follow sits under the heading, above the table; the link
      turns into "Hide future payments", which takes the projected rows, the
      Recorded line and the note away again. Wherever the screen was
      opened from (a budget row or the item sheet), the plans
      are those of the debt's own budget: a month whose plan for the element
      is above the regular payments adds the difference to that month's first
      payment and the note reads "Includes extra payments planned in
      <budget>"; with no extra planned the list is the regular schedule and
      the note reads "Regular payments only". A plan outside the debt's
      months is ignored. A debt not set up or paid off shows no link.
      Opening the list fires its analytics event once (a refresh does not).
      A payment recorded with a date after today is not projected again: the
      list starts after the last recorded payment, its first balance being
      the newest booked Balance less that row's principal. A projected due
      dated before today is marked "overdue". Change the element's plan in
      the budget (a cell, Fill or Copy), reopen the screen or hide and show
      the list: it reflects the new plan at once.
- [ ] 📱 **Not set up**: a debt created without terms shows "Paid so far" (the
      sum of its payments dated up to today; a future-dated payment is listed
      but not counted), the hint "Add the amount borrowed and the loan's
      dates to see payments left" and a "Finish setup" button; there is no balance
      or progress bar, the Loan card is short (payment · repeats, start date,
      currency) and the payment list shows Date and Payment only (no
      Balance column, no "Show future payments"). Mark as
      paid off is not offered (and the server refuses it). Finish setup
      switches to the Settings tab with the Amount borrowed field focused (the
      start date chip when the amount is there, then the last payment date);
      the row's debt line "Finish setup" and the item sheet's "Finish setup" button
      of such a debt open the screen straight on
      that tab (offline Finish setup is hidden). Saving with the amount borrowed, start date and last payment
      date finishes the setup (Owed now optional on top); once any of them or
      Owed now is typed the missing ones are field errors, and with none of
      them Save keeps just the other fields (payment, repeats,
      start date). After finishing, the Overview shows payments left, the progress and
      the Loan card, payments entered before setup are split into interest and
      principal, and "Finish setup" fires its analytics event once.
- [ ] Interest and principal: a payment equal to the schedule splits into an
      interest part and a debt part; an extra payment in the same period goes
      entirely to the debt; a period with no payment adds nothing to the
      balance (it never rises on its own); a foreign-currency payment is
      converted to the debt's currency with the rates the app uses for its day
      (the month's average) and shows in the
      payment list in the debt currency.
- [ ] MCP `get_budget` carries the `debt` object on a category or envelope with a debt in force that
      month (payments stay in the element's Spent; there is no `structure.debts`), `set_limit` takes no
      debt id, and `move_element` refuses putting a category whose debt is active into an envelope. The debt
      itself has no MCP tool.
- [ ] Analytics: creating (converting from the budget), editing, deleting, marking paid off, reopening and
      opening the Past debts list each fire their event once; saving terms on a debt that was not set up
      fires the "finish setup" event once (and not the edit event).
- [ ] Budget view with large numbers (a budget in IDR or IRR with plans and spending in
      the billions), desktop at 1440px and ~1100px with the sidebar open: Budget, Spent
      and Available never touch or overlap (Total and savings rows included); each column
      is as wide as its widest amount and lines up on every line. When even that leaves
      too little room for the names, the whole table shows whole amounts, then short ones
      ("20.9B"); widening the window brings the exact amounts back.
- [ ] 📱 The same budget on a phone (390px): no figure is cut at the card's edge; the
      rows show whole amounts (or short ones) and the names keep a few letters; a folded
      Savings or Income total larger than every row still lines up and never touches.
      A row's sheet shows Budget, Spent and Available side by side, or one per line with
      every digit when they do not fit side by side.
- [ ] Plan grid with large numbers: a cell's small spent figure turns short ("20.9B",
      then "21B") before it is cut, its exact amount in the tooltip; the plan figure never
      shrinks; widening the window or dragging the name column narrower brings the exact
      figure back. Spent figures and the totals rows show the currency's decimals only
      (no "…54000001" float noise).

## 10. Budget lifecycle & list

- [ ] Budgets list (Settings → Budgets): set default, open, edit (name +
      accounts replace-set), delete with confirm.
- [ ] **Accounts membership**: adding/removing accounts in edit; an account
      may leave a budget only while it has no transactions between the
      budget's start and the caller's current month (transactions in the
      current month or later do not hold it; for a completed budget the window
      ends with its end month); otherwise removal is refused with "This account
      has transactions in past months and can no longer be removed from the
      budget"; hidden-accounts note and
      included counter are correct (never "N of M" with N>M).
- [ ] **Duplicate** (clone): name pre-fills with a localized "(copy)" suffix;
      deep copy with/without plans from a chosen start month (a savings
      account's Savings row carries over, and its planned limits carry over
      too when plans are copied); copy starts unarchived/open-ended;
      structure and sharing carried. The budget's debts are copied too (with their
      elements, start date, terms, statements and rate changes; set up or not as before);
      the copies are separate debts of the new budget, and editing or deleting one leaves the
      original alone. Their payments show on the copy at once.
- [ ] **Duplicate/Complete as shared admin** ("Full control", not owner): both
      actions are offered and succeed; the cloner owns the copy, the former
      owner appears in its sharing set as an accepted "Full control"
      participant, and all member accounts (the former owner's included) carry
      over. A "Can edit"/read-only participant is offered neither action.
- [ ] **Complete**: sets end month; optionally continues with a copy (+ plans,
      new name). Ended budget: period strip clamps at end month, the Plan grid
      shows no month after it (see Plan window at the edges), and set-limit
      for a period outside the budget's range (before its start or after its
      end month) is refused (HTTP 400).
- [ ] **Archive**: archived budget is hidden from the main list (archived
      section toggle reveals it) and is read-only — every write is refused
      with the "budget archived" error except unarchive/delete/sharing-exit
      actions; unarchive restores writability.
- [ ] Reset budget (if surfaced in UI) clears plans after confirm.

## 10a. Reports

- [ ] The report list offers "What do I spend money on?", "Do I earn more than I
      spend?", "Am I getting richer or poorer?" and "Suggest a report"; Suggest a report opens the feedback
      form on the feature-request type (no card when `ECONUMO_FEEDBACK=false`) 📱
- [ ] **Entry point**: Reports is a chart icon right before the sync button in the
      sidebar footer (expanded, collapsed rail, and the phone menu); there is no
      Reports entry under Budget & Plan 📱

Seed at least two years of transactions over several categories, a payee and a
tag. Every report covers My accounts: the accounts the user owns (hidden
folders included), never a partner's shared account; there is no scope picker
and no budget in any report.

- [ ] **Tabs**: Reports opens on the FIRST tab, whichever was active last
      time. "+" adds a New tab (report list);
      double-click renames (blank name goes back to the generated title:
      report name, then the selected row and "2026 vs 2025" in Compare);
      close removes it and a last closed tab leaves one New tab; drag
      reorders (Duplicate exists only in the phone pill menu, below; a
      desktop tab has no right-click or Shift+click menu). At 12 tabs "+" is
      disabled with "Up to 12 tabs". Desktop tabs are underlined text like
      the Budget / Plan switch; the × shows on hover; renaming keeps the
      tab's width (the field grows only as the name does).
- [ ] Tabs are per user and per device: another user on the same browser
      sees only their own tabs. A tab saved by an older build in a budget
      scope opens in My accounts with no row selected, and the console stays
      clear.
- [ ] 📱 Phone: tabs are pills; long-press a pill (or Shift+click) opens the
      Rename / Duplicate / Close menu; the back arrow returns home.
- [ ] **One layout for every report** (Net worth, Spending, Cash flow), top to
      bottom: the question; the headline (what it covers, a large exact
      amount with cents, one line of context; no scope control anywhere);
      the filter row (the period dropdown, plus Expenses / Income and
      Group by where they apply) with "Updated …" under it when cached; the
      chart views as underlined tabs with icons (Spending: Breakdown / Trend /
      Compare years; Cash flow: Bars / Flow, desktop only); Month / Quarter /
      Year as small chips at the chart's top right (arrow keys move them, a
      chosen step is kept). The headline, filters, views and chart sit in one
      rounded card (Spending's look, light and dark); "Details" and its table
      follow below it, outside the card. Axis labels read clearly in dark mode. Choosing any card
      from the list opens its report on This year, as the card quotes it. 📱
- [ ] **Long numbers, every report** (a user in IRR with amounts in the
      billions, at 390px and in a ~1100px window): every table (Net worth,
      Spending Details and a selected row's periods, Cash flow) shows exact
      amounts while they fit, then whole ones, then short ones ("IRR 26.7B"),
      the whole table at one level; a phone starts at whole amounts; hovering
      a shortened amount shows the exact one; at whole amounts a row's
      Change / Saved is taken from the rounded figures, so it adds up.
      Spending's Breakdown amounts turn short instead of wrapping, and each
      headline figure steps down only when it would not fit on its line.
      Nothing overlaps or runs off the screen. 📱
- [ ] The report list has no scope picker, also for a user with budgets
      (archived or not). Its cards and every report count only the user's own
      accounts: a partner's transactions on an account shared with the user
      are left out.
- [ ] A new user with no transactions sees “No transactions yet” on both
      report cards and inside Spending. The console stays clear on login and
      opening Reports in light and dark mode. 📱
- [ ] Spending counts transactions through today. A future-dated expense is
      absent from both the actual and the My accounts drill until its day.
- [ ] A new Spending tab opens on This year and Breakdown. The top five
      groups and Everything else show a capped bar alongside a compact amount,
      share and change cluster. Breakdown amounts and changes use whole units
      (the headline gives exact amounts, as every report's does).
      Expanding Everything else lists the remaining groups. Income increases
      are green and expense increases are red. 📱
- [ ] **Trend** stacks the top five groups and Everything else. A segment or
      legend chip selects its group. Automatic steps are monthly through 36
      months and quarterly beyond. A manual step survives period changes
      and reopening the tab.
- [ ] The headline and Details use the same comparison. This year uses the
      same months last year. Other fixed ranges use the preceding equal-length
      period. When the last month is open, both stop after the same number
      of days in that calendar month. The headline gives the signed exact
      change, percent in parentheses and one localized comparison range ending
      at the earlier cutoff.
      Later transactions are excluded from each drill. An incomplete baseline
      uses the two most recent complete January–December years inside the range
      when available, and the later year's December must have closed. The headline keeps the
      range total, Breakdown keeps range shares, and their changes and the
      two Details columns compare the named years. With fewer than two full
      years, the history note and dashes remain. An unchanged amount has a neutral dash,
      activity from zero is marked New, and bases under one currency unit have
      no percentage. Details shows exact amounts while they fit (see Long
      numbers). 📱
- [ ] Previous-period history is available when the first matching transaction
      touching my accounts falls in or before the baseline’s first reporting
      month. A subsequent month with no matches contributes zero. Verify the
      same cutoff in Compare years and the selected row’s annual changes.
- [ ] Select Business and Reimbursable. All three views, estimates and
      drills include any matching transaction once, including a charge with
      both labels. Clearing Labels restores the unfiltered report.
- [ ] 📱 At 390px the filter controls scroll in one row. The Labels sheet
      finds archived labels by search and shows checked items. The closed
      control shows the selection compactly. Reopen a tab named “Business +1”,
      delete a label and verify that the remaining selection survives. Offline,
      previously opened label combinations use their own cached results.
- [ ] In Trend, a running month shows its actual with a dashed outline,
      an asterisk and “To date” in the caption and tooltip. Paying rent on
      the first never produces a monthly estimate, including offline. 📱
- [ ] A running quarter or year can show a dashed estimate only after a full
      reporting month ends. Future months use the average of the completed
      months. An open month already above that average keeps its actual.
      Check the estimate caption and tooltip, the first month of a quarter
      and a clipped start. The
      headline and Details always show actuals. Previously cached day-scaled
      estimates fall back to actuals. 📱
- [ ] The period presets include This year, Last 12 months, Last 3 years,
      All time and Custom. Range labels and chart ticks follow the UI
      language. From cannot follow To and To cannot be in the future.
- [ ] **Details** lists all groups and defaults to the largest absolute change
      when a comparison exists. Sort either way by name, earlier or later
      amount, change or monthly average. Only the active header shows its arrow
      at rest and announces its direction. Hover and keyboard focus reveal an
      inactive header’s arrow and Enter sorts it. Expanded children are
      preserved. At 390 px, amounts and changes remain visible. 📱
- [ ] Select a row. Details switches to its chronological chart periods with
      actual amount and change from the same months one year earlier; there
      is no plan column. Activate a period using touch or keyboard
      to open its matching transactions. The chip’s × restores all groups. 📱
- [ ] Switching Expenses / Income clears the selection. Category / Payee /
      Tag grouping is always offered. Unassigned payees and tags have
      translated names.
- [ ] **Compare years** pairs monthly bars, earlier grey and later in colour.
      Set a custom range ending in August of a past year. Compare uses matching months in both years,
      including a custom start within the same year. The headline, both
      table columns and either bar’s drill use those months. The unfinished
      month is outlined and its tooltip says “To date”. Compare a nonadjacent
      year and verify the detail periods still use the year immediately before. 📱
- [ ] **Drill-down**: with a row selected, "Show transactions" next to the
      row chip (reachable with Tab + Enter) opens its transactions for the
      period shown. Its adjacent menu opens transactions for a single
      bucket in either comparison year using the keyboard. Closing the dialog
      returns focus to its trigger. Tapping a bar (Over time) or a
      month bar of either year (Compare) opens that row's transactions for
      the bar's months, newest first, grouped by day: my own accounts'
      matching transactions only. When a deleted account of mine has transactions in
      the bar, the listed amounts add up to less than the bar and a muted
      note says that transactions of deleted accounts are counted in the
      report but not listed. A transaction opens its preview; edit and delete
      work from there, and the report figures refresh after the write.
- [ ] Light and dark theme: bars, outline, change colours and
      table stay readable. 📱 At 390px the controls wrap, the chart fits
      the width and the table shows Name, the later period and Change %.
- [ ] **Cash flow, layout**: the answer comes first, as on Net worth: the
      period ("Jan – Dec 2026"), then the amount large ("$13,379.36 saved";
      red "… overspent" when spending is higher), then "N% of income" (left
      out when overspent or there is no income) with the Income and Spent
      totals. Layout as in "One layout for every report": the period in the
      filter row, Bars / Flow as tabs, the step at the chart's top right. A
      period with only transfers says
      "Only transfers in this period". Amounts show cents. 📱
- [ ] Choosing the Cash flow card opens it on This year, by month (the
      months the card quotes); an existing Cash flow tab keeps its settings.
- [ ] **Cash flow, Bars**: per step bucket, income (green) above the zero
      line, spending (orange) below, and a thin dashed "Net saved" line with
      no dots (a dot appears on the hovered bucket only). The running bucket
      is drawn as Spending draws it: faded with a dashed outline, and "* To
      date" under the legend chips (Income, Spending, Net saved). The tooltip names
      the bucket's months ("Dec 2026 so far" for the running one) with its
      exact Income, Spent and signed Saved.
- [ ] 📱 Cash flow (Bars) and Spending (Trend, Compare): the value axis shows whole labels in
      every language, negative and large ones too: in Russian "−15 тыс." and "−450 тыс.",
      never a clipped "5 тыс.". Short labels ("15K") leave the chart where it was.
- [ ] Cash flow table: one row per bucket, newest first: Period, Income,
      Spent, Saved (green "+", red "−" for a month that spent more than it
      earned). "Transferred in / out" columns appear only when money moved
      in or out of my accounts (hidden at 390px). The running
      bucket ends in "*"; nothing is projected. "Show N more" after 12 rows.
- [ ] **Flow (Sankey)**, desktop only: Bars / Flow switch; Flow draws the
      top 5 income rows (+ "Other income") and "Transferred in" into the
      hub, then out to the top 5 expense rows (+ "Everything else"), the
      same rows, colours and Everything else total as Spending's Breakdown
      for the period,
      "Transferred out" and what was left; transfer nodes appear only when
      non-zero. What was left reads "Saved" and equals the headline when no
      transfer crossed my accounts' boundary, and "Remaining after transfers"
      when one did; it is always one node. When the outflows are higher than the
      inflows, a "From balance" source covers the gap and nothing is shown
      as saved. A category whose refunds exceed its spending in the period
      feeds the hub as "{name} refunds" (an income row below zero leaves it),
      so Saved still equals income minus spending. The hub reads "Income"
      (equal to the headline Income) when only income feeds it, "Available"
      otherwise. In Flow, Month / Quarter / Year sits at the right of the
      Details heading, as it sets only the table's rows; Group by regroups
      the rows.
- [ ] A quarter or year cut by a Custom period is named by the months it
      covers in the table and on the chart ("Feb – Mar 2026", not "Q1 2026").
- [ ] Offline, a Cash flow or Spending tab switched to a period never
      loaded on this device says the data isn't available without a
      connection, never the previous period's figures.
- [ ] 📱 At 390px the Bars / Flow switch is not shown, a tab left in Flow
      on desktop opens as Bars, and the chart and four table columns fit
      the width. Light and dark theme: bars, line, Sankey labels and links
      stay readable.
- [ ] **Net worth**: one line for the total with a soft fill under it (no
      stacked colours, no legend); hovering a month shows each folder with its amount and the Total at the
      bottom. The period is the shared dropdown (This year, Last 12 months,
      Last 3 years, All time, Custom). The headline
      shows the months the period covers (e.g. "Jan 2024 – Nov 2026"), the
      latest total, and "+/-{amount} this year / in the last year /
      in the last 3 years / since the start" (a custom period: "since <the
      month before>"). All's label and chart start at
      the month of the first transaction, and its change and Start column count
      from zero, so the change equals the latest total. Amounts show cents.
- [ ] Net worth's latest total counts transactions through the end of today in
      the device's timezone: a transaction dated later this month is left
      out of the current month until its day comes (earlier months are
      unchanged). A report of a single month shows its total without a
      change line.
- [ ] Net worth: rows are my account folders, plus "No
      folder" when such accounts carry a balance; accounts that are zero in
      every month are not listed. Columns Start,
      Now, Change (green up, red down) and a Total row equal to the
      headline; a folder opens (chevron or row tap) to its accounts, each
      with its sidebar icon, and closes again. Rows use the Budget page's
      look: rounded hover on every row, no lines between rows.
- [ ] Net worth, desktop: before any selection a quiet hint under the chart
      reads "Drag across the chart to pick a period" (not on touch screens).
      Dragging across the chart shades the range; a chip with × at the
      chart's top right names the months whose transactions make the
      change ("Apr – Dec 2025", the Transactions list's own title). The
      headline names the same months, then the balance at their end and the change "since
      <the month before>"; a Transactions button appears under it, in the same
      row as the chip. Selecting moves nothing below the headline. The
      table's Start/Now/Change follow the range. Transactions lists every transaction of the report's
      accounts in those months; offline with nothing cached the
      report, its card and the Transactions list say "This data isn't saved on this
      device. Connect to the internet to load it." (no endless placeholder, no "Something
      went wrong"), while a report the device already loaded still shows; online, a
      server error still shows "Something went wrong. Please try again." A plain click on the chart or
      the chip's × clears the range; changing the period drops it.
      Clicking the chart draws no outline around it.
- [ ] Net worth: an account row inside an opened folder opens its
      transactions over the shown period (or the selected range), transfers
      in and out included. An account that is not in my account list is not
      clickable. A transaction dated after today is not
      listed, as the balance does not count it yet.
- [ ] Net worth "All" reaching back before the instance's first stored
      currency rate: a foreign-currency account (e.g. RUB in a CAD budget) is
      converted at the earliest rate in those months, never shown at face
      value (40,000 RUB is not 40,000 CA$), also when RUB's own rates start later
      or stop earlier than other currencies' (it then takes its latest earlier
      rate, else its first).
- [ ] Net worth leaves deleted accounts out entirely: no row,
      none of their past balance in the chart or Total, and a deleted
      account's old transactions do not move the start of "All".
- [ ] Offline (or after a failed refresh) a report shown from the cache
      carries a muted "Updated {date and time}" line under its filters; it
      goes away after the next successful load. Reports longer than 36
      months (e.g. All time over several years) are not kept for an offline
      start, shorter ones are. Switching offline to an uncached Spending
      period shows OfflineUnavailable. Returning to the cached period
      restores its figures. 📱
- [ ] All time over more than 20 years of history shows the last 240
      months instead of an error; a Custom range longer than 240 months is
      refused.
- [ ] 📱 Net worth on a phone: the table's Now and Change show whole amounts
      (no cents, the currency kept, e.g. "+CA$48,450") and never run into
      each other; Change equals Now minus Start as shown; the headline keeps
      cents. With amounts too big even for that (a user in IRR with balances
      in the billions) they show short, e.g. "IRR 371.4B", the names keep
      at least a few letters, and nothing overlaps or scrolls sideways.
- [ ] Net worth on desktop with large numbers (a user whose currency is AMD,
      IDR or IRR, balances in the billions), in a ~1100px window with the
      sidebar open and at 768px: Start, Now and Change never overlap or
      spill into the name; each column is as wide as its longest amount and
      lines up across rows. When the exact amounts do not fit, the table
      shows whole amounts, then short ones ("IRR 371.4B"); hovering a
      shortened amount shows the exact one. Widening the window brings the
      exact amounts back, with no flicker. A change too small to show reads
      "0.00" in grey, never a red "−0.00". In Russian the chart's value
      axis shows whole labels ("450 млрд"), not a clipped "млрд".
- [ ] 📱 At 390px the Net worth header fits, the chart fits the width and
      the list shows the name, Now and Change; light and dark theme keep the
      line, the fill and the change colours readable.

## 11. Sharing — connections, accounts, budgets (multi-user)

Run with Users A and B side by side (two browser profiles/windows), verifying
User C sees none of it.

**Connections**
- [ ] 📱 A generates an invite code; B accepts it via the dialog → both see the
      connection with avatars; wrong/expired code → clear error; rate limiting
      after repeated bad codes: the 429's "Too many attempts. Try again
      later." shows inline under the code field (not a toast).
- [ ] 📱 At 390px Settings → Shared access shows its whole title in every language
      (e.g. "Acesso compartilhado" in Portuguese): "Create invitation" and "Accept
      invitation" sit under the header, both with their full label. On a desktop they
      are under the large title.
- [ ] 📱 Settings → Shared access with billing on and a read-only connection, in every
      language at 360 and 390px and on a desktop: the name, "Read-only" and the whole
      "Pay for {name}" show. When the button does not fit next to the person (Russian
      "Оплатить подписку: {name}", or a 20-character name in English) it moves to its
      own line under the name; the ⋮ stays on the first line. A long name or button
      text wraps, never ends in "…".
- [ ] Delete the connection (confirm) → shared grants are revoked on both
      sides.
- [ ] 📱 A read-only account (trial ended, or `user:set-access <email> readonly`) removes a
      connection from Settings → Shared access → ⋮ → Delete → confirm: it succeeds (no
      read-only toast), the connection is gone on both sides and the grants are revoked.
      "Generate invite code" and accepting an invite are still refused with the read-only
      toast.
- [ ] Three users: A and B are both members of C's budget. A removes the connection with B: B stays a member of C's budget with their categories and plans.
- [ ] 📱 A connected user is marked for deletion (user:mark-deleted): the
      partner's Inbox shows "<name>'s data is scheduled for deletion..." under
      Sharing without changing the Inbox badge count; it disappears when that
      user signs in.
- [ ] Same setup, with `get-connection-list` throttled in the browser's dev tools: opening
      the Inbox never shows "All caught up" before the "<name>'s data is scheduled for
      deletion..." notice appears.
- [ ] With `ECONUMO_AUTO_CONNECT=true` (separate boot): a new sign-up, a user
      created by a first provider sign-in and one made with `user:create` each
      appear at once in every existing active user's Settings → Shared access
      list and in their account/budget share pickers, and see those users in
      theirs; a deactivated user is not connected. With it unset or `false`, a
      new user starts with no connections, as before.
- [ ] With `ECONUMO_AUTO_CONNECT=true` and `ECONUMO_EMAIL_VERIFICATION=true`:
      a new sign-up does not appear in any existing user's Shared access list
      (nor they in its) until it enters the emailed code; right after
      confirming, it is connected to every active verified user. A second
      sign-up that has not confirmed yet is not connected to anyone, and
      `connection:connect-all` leaves it out too.
- [ ] `connection:connect-all` on a server with unconnected active users prints
      "Connected N new pair(s)" (N = the pairs that were missing) and every
      active user then lists every other one; deactivated users and users who
      have not verified their email are left out.
      A second run prints "Connected 0 new pair(s)".

**Account sharing**
- [ ] A shares an account with B (`guest`, then upgrade to `user`, `admin`):
      B's Inbox badge increments; the Inbox Sharing section lists the invite
      with folder selection (a folder holding only apps is not preselected while there is
      another visible one); Accept places the account in the chosen folder
      and A's categories/payees/tags resolve on B's side immediately (no
      "Uncategorized" rows, no stale caches).
- [ ] Decline works (with confirm) and removes the pending invite.
- [ ] Role behavior: `guest` = read-only (no add transaction button, no row
      ⋮ menu; the transaction preview, desktop dialog and phone sheet, shows
      Edit, Delete and Make recurring disabled (greyed), not hidden); `user` can write
      transactions; `admin` can also edit the account. Verify on desktop
      dropdowns AND mobile bottom sheets.
- [ ] B as `admin` ("Full control") renames the shared account and changes
      its balance: Save succeeds (no "Access denied"), A sees the new name,
      and the balance correction lists B as its author. Saving with a custom
      currency only B holds is refused: the server's "Currency is not
      available" shows as a toast and the dialog stays open with the
      entered values.
- [ ] Shared account shows the owner's avatar/mark in B's sidebar; A sees B's
      avatar on the account's shared stack.
- [ ] B sees A's categories/payees/tags via the shared account and can use
      them on transactions in that account; B cannot edit A's classifications.
- [ ] A revokes access → the account disappears from B's sidebar immediately
      (or on next sync) and its transactions disappear from B's lists and
      global search; B's own data untouched.
- [ ] B accepts an account share → the account's whole transaction history
      appears for B (lists, account page, global search) after the next sync
      without a reload.
- [ ] A shared account where B has write access: B adds, edits or deletes a
      transaction → A sees it after tapping sync (or refocusing after 10
      minutes), with B shown as the author; B changing their own name or
      avatar also reaches A's transaction rows after a sync.
- [ ] Owner deletes a shared account → it disappears for B too.

**Budget sharing**
- [ ] A shares a budget with B (reader and admin roles): B accepts via the
      Inbox Sharing section; accepted budget becomes B's default; B sees
      elements, figures, and A's shared accounts inside the budget.
- [ ] Budget roles: reader cannot change limits/structure (entry points
      disabled, not just failing); admin can set limits and edit structure.
- [ ] A participant leaving (decline after accept / revoke) removes their
      accounts from the budget with them.
- [ ] Archived shared budget: B can still leave/decline but not write.

## 12. Profile & security settings

- [ ] 📱 Avatar picker: icon + color; persists; shows in the partner's shared
      stacks (a shared account's or budget's people) and on the user's
      transaction rows on the partner's side (there is no avatar in the
      user's own sidebar).
- [ ] Name inline edit with validation (length limits).
- [ ] Default currency picker and language dialog persist (language also
      server-side: `users.language` changes with the dialog). Signing in stores
      the language the signing-in device sends (`Accept-Language`: the login
      page's language, by default the browser's), so signing in on another
      device whose browser is in another language switches the stored language
      (and the emails' language) to that one.
- [ ] 📱 **Number format** (Settings → Profile → Preferences, right after
      Language): the row's value is a sample in the default currency
      (`$1,234.56`, `1.234,56 €`; a JPY default shows no decimals).
      **Capture**: a new user signing in on a browser set to German (Germany)
      gets that format stored once, without any action: the row reads
      `1.234,56 €`-style at once, and signing in on a second browser set to
      English keeps the German format (a stored format is never overwritten by
      a browser's). Signed in offline for the first time, the app uses the
      browser's format and stores it once back online.
      **Picker**: the row opens a searchable list (a bottom sheet on a phone)
      of regions named in the UI language, with the language where a region
      has several ("Switzerland (German)", in German "Schweiz (Deutsch)"),
      each with a sample amount, in alphabetical order; the current one is checked and
      scrolled into view. Typing
      a region or language finds it. Picking one closes the list, updates the
      sample and fires `appNumberFormatChange` once (never on capture). The
      row and the list are disabled offline. A read-only user (lapsed trial)
      can still change it.
      **App-wide**: after picking German (Germany), Russian (Russia) and
      English (India) in turn, every amount follows at once without a reload
      (account tiles, sidebar, account header, transaction rows, Budget, Plan,
      the item sheet, debts, Reports tables, cards, chart axes and tooltips,
      Inbox, the CSV import wizard): `1.234,56 €`; `12 345,67 ₽`, and in
      Polish (Poland) a four-digit amount stays ungrouped (`1234,56 zł`, but
      `12 345,67 zł`); `₹12,34,567.50`. A minus is the
      "−" sign in front of everything (`−$5.00`, `−5,00 €`); an amount that
      rounds to zero has no sign; a currency whose symbol is letters or empty
      is set apart by a space (`CHF 1'234.56`, `12 345,67 zł`). Short forms
      take the UI language's words and the format's marks (`$1.2M`;
      `1,2 Mio. €` in German; `1,2 млн ₽` in Russian). A second signed-in
      device shows the new format on its next load.
      **Fit**: switching the format with the window size unchanged re-fits
      Budget, Plan, the item sheet, report tables and account tiles: with
      amounts in the billions and with many decimals, at 390px and 1440px,
      nothing overflows or stays cut and no column overlaps its neighbour.
      **Notifications**: a low-balance warning for a user with a stored format
      writes the amounts in Telegram and web push exactly as the Inbox shows
      them (`1.234,56 €`), also when the format was changed on another device;
      a user who never stored one (never opened the app since) gets the old
      text (`12.50 USD`).
      **Typing and paste**: an amount field opens with the plain stored value
      (`-1234.5`: ASCII minus, `.` decimal, no groups), and saving a form with
      that amount untouched leaves it exactly as stored (a balance of
      -1000000000.00000001 included). In German format, pasting `−1.234,50 €`
      into an account balance gives -1234.5, and `1.234,50 €` into a
      transaction amount, a Plan cell, the Set budget dialog, a debt field or
      a credit limit gives 1234.5; pasting `1.234` (a thousand, or 1.234?) is
      refused (the Plan grid says so in a toast; a form field keeps its
      value); a short form (`1,2M`) is refused; a cell copied in the Plan grid
      pastes back as the same amount. Typing a budget or plan amount (a Plan
      cell, the Set budget / Set plan dialog) refuses characters it does not
      read (a typed "−50" with the U+2212 minus, `1,2M`): the cell is marked
      invalid, the dialog says the number is invalid, and nothing is saved,
      instead of the characters being dropped silently (−50 saved as 50).
      **Search**: in German format, global search (Ctrl/⌘+K) and an account's
      search find a 1250 transaction by `1.250,00`, `1250,00` and `1250`, and
      a 12.50 expense by `12,50`, `−12,50` and `-12,50`; `12,50` never finds
      1250. In French (France) format `1 250,00` typed with a space is one
      term and finds the 1250 transaction.
- [ ] **Change password**: wrong old password rejected. Changing the password
      from Settings signs out the other sessions, keeps this one and personal
      tokens, cancels a pending email change and any outstanding reset code,
      and a login with the old password that was already in flight gets
      "Invalid credentials."
- [ ] **Change email**: request (new email + password) → code sent to the new
      address → confirm; resend with cooldown; wrong code rejected; login works
      with the new email only. The heads-up notice to the OLD address is CC'd
      to the account's linked-provider addresses; the CODE to the new address
      goes to that address alone, with no Cc.
- [ ] **Sessions** 📱: list shows device descriptions, current badge, relative
      last-active; revoke one (other) session logs that device out; revoke-all-
      others keeps only the current; revoking the current session logs out.
- [ ] **Personal access tokens** 📱: create with expiry presets + custom date;
      token revealed exactly once with copy button; API call with the PAT
      works (e.g. `GET /api/v1/user/get-user-data`); revoked PAT stops working;
      list shows last-used/expiry. A custom expiry date reads back in the list
      as the date picked, in any time zone (a browser in Asia/Tokyo or
      America/Los_Angeles picking 15 Jan 2027 sees "Expires 2027-01-15").
- [ ] Usage statistics 📱 (Settings → Profile → Preferences, the row after
      Language): the page shows only a plain row with a chevron — no status,
      no switch and no explanation text on the page itself. Tapping it opens
      a dialog (a bottom sheet on a phone) that leads with the privacy promise
      (financial and personal data stays private and is never included in
      the statistics),
      then why statistics help, with the "Help improve Econumo" switch
      showing the current state. Switching it off persists across a
      reload; log out and back in — the switch still reads off; a read-only
      user (lapsed trial) can still flip it, unlike other writes on that
      account. There is no Privacy group on the Profile page any more.
- [ ] AI features 📱 (Settings → Profile → Preferences, after Usage
      statistics): the row shows only when the server has an AI provider
      (`ECONUMO_AI_DSN`); without one it is absent. Tapping it opens a dialog
      (bottom sheet on a phone) laid out like Usage statistics: first "Econumo
      sends AI only what a feature needs, and asks or tells you before any of your financial
      data is sent.", then,
      muted, "AI helps you keep your finances organized and makes Econumo easier
      to use.", then a card with a "Use AI features" switch (no other text), on
      for a user who never touched it. Check the same order and register in
      another language (e.g. German "Ihre ... Daten", Russian «Ваши ... данные»). The switch is
      disabled offline. Switching it off persists across a reload; a read-only
      user can still flip it. While off: open rule suggestions vanish from the
      Inbox at once and do not come back after switching on again; a new Apple
      Wallet tap or SimpleFIN sync brings no suggestion (also for a partner's
      tap on an account this user owns); the import rule dialog makes no
      `suggest-match-text` request; onboarding's finish-import and
      save-accounts start no AI job, and neither does a CSV import (icons stay
      default, no savings flagged); the import wizard's column guess reaches no
      AI (`suggest-import-columns` logs `outcome=opted_out`).
      Switching it back on brings suggestions for new imports only.
      While on, four more switches appear right below that card, with no group
      headings, all on by default, in this order: "Auto-categorize", "Suggest rules",
      "Suggest icons" and "Analyze import files" (German "Automatisch kategorisieren",
      "Regeln vorschlagen", "Symbole vorschlagen", "Importdateien analysieren").
      Each shows only when the server has the model its feature needs: with a
      chat model only (`ECONUMO_AI_DSN` with `model=` and no `decision_model=`)
      "Suggest icons" is missing; with a decision model only, "Suggest icons" is
      the only one; with both, all four show;
      they are disabled offline and vanish when "Use AI
      features" is switched off. Turning one off persists across a reload and
      keeps the others as they were; turning two off in quick succession leaves
      both off. A refused switch write shows one error toast, even when a
      quick second toggle after it went through.
- [ ] "Suggest icons" off 📱 (AI on): the New category, New account and New
      envelope dialogs and onboarding's Categories and Accounts steps show no
      icon preview while a name is typed (no `suggest-icon` request), the CSV
      wizard creates its new accounts on the empty ring, a CSV import's icon
      review sends no request (imported items keep the ring), and items
      created anywhere keep the ring. Rule suggestions, Auto-categorize and
      the savings flags in Getting started still work. Switching it back on
      brings icons for items created afterwards only.
- [ ] "Analyze import files" off 📱 (AI on): the CSV import wizard's Your
      file step shows no "sends the file's first row to AI" notice and does not
      wait on "Reading your file…"; no `suggest-import-columns` request is made
      (a hand-made request answers empty roles, server log `outcome=opted_out`)
      and every step starts unanswered, as with AI off. Icons, rule suggestions
      and Auto-categorize still work. Switching it back on brings the column
      guess for the next file.
- [ ] **Statement import** (AI on with `ECONUMO_AI_DSN` on `openrouter://`
      or `econumo://` with a chat model, "Use AI features" and "Analyze import
      files" on): the wizard's Your file step lists "CSV, Excel, PDF, a photo of a
      statement or a text file" and accepts .pdf, .txt and images besides .csv and .xlsx.
  - [ ] Text PDF: choosing it first shows "Read this statement with AI?"
        (the AI sees the whole file; Econumo saves nothing until Import) with
        Cancel and "Read with AI" and sends nothing yet (Network: no
        `transaction/read-statement` request); the "sends the file's first
        row to AI" notice is not shown behind it. "Read with AI", even
        tapped twice quickly, sends one request and shows "Reading
        your file…" with a Cancel, then opens the wizard on the Account step
        with Date, Amount and Description answered; Check and import lists
        one row per transaction (no balances, totals or repeated headers),
        money out negative; no `suggest-import-columns` request is made. The
        sidebar shows the PDF's own file name; the server log line carries
        `kind=pdf`, `bytes`, `rows`, `complete=1` and no file text, file name
        or cell. Nothing is saved until Import; Import adds the rows to the
        picked account like a CSV.
  - [ ] Scanned PDF (pages are pictures): reads the same way.
  - [ ] 📱 Photo of a paper statement (JPEG; PNG and WebP too): after consent
        the rows are read; on a phone the camera picture is re-encoded in the
        browser before sending (orientation kept, large side at most 2400 px).
        A HEIC photo on a browser that cannot decode it says the file type is
        not supported and sends nothing.
  - [ ] Text file (.txt): a text export that is a table (two rows or more,
        nearly every row as wide as the header) goes the CSV way with no
        dialog; plain text lines show the consent dialog and are read by AI,
        also when the first line happens to hold a comma ("ACME Bank, N.A.")
        and when the file is in a legacy encoding (Windows-1251). An empty
        .txt shows "This file is empty" with no dialog and no request. A
        picture named .txt is read as a picture (the browser's file type
        wins over the extension).
  - [ ] 📱 Consent Cancel: Cancel returns to Your file with no file loaded
        and no request sent (an `appTransactionImportStatementDeclined` event);
        picking the same file again asks again (nothing is remembered).
        Cancel during "Reading your file…" aborts the wait and a late answer
        is ignored.
  - [ ] AI off on the server, "Use AI features" off, or "Analyze import
        files" off: the picker accepts only .csv, the hint says "CSV" only and
        dropping a PDF shows the existing "couldn't be read" error, while a
        dropped .txt that is a table loads as a CSV as before; a
        hand-made `read-statement` request answers
        `transaction.statement_unavailable`. Offline: only CSV is accepted.
  - [ ] Incomplete statement: a very long statement shows "This statement
        was too long to read in full. Only the first N transactions were
        read; import the rest from a shorter file." ("Only the first
        transaction was read" for one row) on Check and import; the rows that were read import normally.
  - [ ] Unreadable and unsupported files: a PDF with no transactions, a
        damaged file, a provider failure or an upload that breaks off shows
        "The statement could not be read…" and stays on Your file; a file that is not a PDF, image or
        text (a ZIP renamed .pdf) shows "This file type is not supported…";
        a file over 10 MB says it is larger than 10 MB.
  - [ ] Currency: the statement's currency preselects a NEW account's
        currency; picking an existing account in another currency shows "This
        statement is in USD; the account is in EUR. Amounts are imported as
        they are." and never blocks. A credit-card statement with the opposite
        sign is fixed with the Amount step's flip.
  - [ ] Getting started's "Import a file" link (Categories or Accounts) with AI available: dropping a PDF
        on the wizard opens it on the consent dialog; with AI unavailable dropping it shows
        "Only CSV and Excel (.xlsx) files can be imported here." and opens nothing.
- [ ] AI data info 📱 (the AI features dialog): "Suggest rules",
      "Auto-categorize", "Suggest icons" and "Analyze import files" each have an (i) button after their label ("Use AI features" has none)
      (screen reader: "What data the AI uses"). Tapping it opens a modal (a
      bottom sheet on phones) over the AI dialog, titled with that switch's
      name, with a Close button; the switch does not flip. Close, Escape or
      tapping outside it closes only the modal: the AI dialog stays open and
      keyboard focus is back on the (i) button.
      "Suggest rules" and "Auto-categorize" each give one line on what the
      switch does, one on the AI possibly creating a payee for a well-known
      brand (for a rule, only when you save it), "The AI sees:" with six items (merchant text, income or
      expense, account name and currency, category names, payees that might
      match, language and time zone), the same "Never sent" line and a note
      that both use the same requests. "Suggest icons" says it picks icons for
      categories, accounts and envelopes added or imported without one and
      suggests one while a name is typed, never changing a picked icon, then
      "The AI sees:" with four items (the item's name, a category's type, an
      account's currency, language and time zone) and the same "Never sent"
      line. "Analyze import files" says it recognizes the columns of an
      imported file and that it also lets you read a PDF, photo or text
      statement with AI (asked for each file), then
      "The AI sees:" with three items (the file's first row, or the first
      transaction's text cells when there are no column names; each column's
      kind of values and whether its numbers include negatives; the language)
      and a line saying choosing columns never sends the other rows, amounts,
      balances, your name or email, while a statement you choose to read with
      AI is sent in full, only after you confirm. The buttons also work offline; the same
      in German ("Welche Daten die KI verwendet").
- [ ] Create a personal token with scope "full" — it works everywhere; an
      "ingest" token (created via "Configure on this iPhone" or the API) is
      rejected with 401 on every non-import route and accepted on
      `import/ingest-apple-wallet-event`.
- [ ] Analytics come only from official builds (the `edge`/`dev`/`latest` ship
      channels and the release image): `/econumo-config.js` carries
      `"PRODUCT_ANALYTICS":true` there, and the analytics checks below run on
      such a build. A local build (`go run`, `make go-build`,
      `make release-binaries`, a self-built image, the desktop app) serves
      `"PRODUCT_ANALYTICS":false` and, signed in with analytics on in Settings,
      loads no `twillingate.js` and sends nothing to `t.econumo.com` (DevTools →
      Network); a billing link from such a build carries no `#a=` fragment.
- [ ] Analytics reach the collector for signed-in sessions only (DevTools →
      Network, filter `t.econumo.com`): the login/register pages load neither
      `twillingate.js` nor send any request; after login the SDK script loads
      once and every `ingest/events` body carries `$user_id`, `$consent: 0`,
      a detected `$os` and `$device` (`mobile` on a phone, `desktop` on a
      laptop, whatever the window width), and no `$install_id`; a reload of a signed-in page
      sends its page view once the user data has loaded; log out — the logout
      event goes out, nothing after it. With analytics switched off in
      Settings, a reload loads no `twillingate.js` at all. DevTools →
      Application: no `twillingate_*` or `econumo_*` key in localStorage and no
      cookie from it.
- [ ] Page views are real views (same Network filter): navigating between
      pages sends events named `$page_view` (not `page_view`) whose `$host` is
      `app.econumo.com` on the cloud and `selfhosted_<id>` on a self-hosted
      instance, whose `$path` has every UUID replaced by `:id`
      (`/account/:id`), and which carry no `$referrer`.
- [ ] App events say which app only for our own apps (same Network filter): opening,
      installing, allowing, updating and uninstalling Checklists or Share, opening it offline,
      resetting it, changing its permissions (AI included) or its Alerts, Badge and Status text
      switches, and opening or dismissing its notice in the Inbox carry `app` = `checklists` or
      `share`; any other app, official on this server or installed by address, carries
      `app` = `custom`, and its name and address appear in no app event.
- [ ] System and session keys ride every event, view or product (same
      Network filter): each entry in `events` carries `$host` (as above),
      `$path` (the page that event happened on, UUIDs as `:id` — it differs
      between events in one batch when you navigate mid-flush), `$app_locale` (switch the UI
      language and the next event carries the new code), `access_state` and
      `deployment`; none carries `host`, `locale`, `mode` or `current_url`.
      A product event also carries its own data where it has any (merging a
      payee sends `type: payee`). `window.dataLayer` is undefined in the
      console.
- [ ] Profile facts are totals (same Network filter, in each event's
      `attributes`, once the relevant page has loaded its list): `accounts`,
      `categories`, `payees`, `tags` and `labels` count hidden and archived
      items too (archive one → the count does not drop), `budgets` counts
      archived budgets but not an unaccepted invite, `months_since_signup` is
      the whole months since registration (`0` in the first month), and no
      `accounts_hidden`, `*_archived` or `signup_month` key is sent.
- [ ] The user attribute `import_apple_wallet` is `on` when an Apple Wallet source
      exists (even before the first payment) and `off` when none exists or only
      SimpleFIN exists. It is omitted until the source list has loaded. The
      connection event already carries `on`; `import_source_disconnect` already
      carries `off` after disconnecting Apple Wallet. A failed disconnect sends
      no event and does not change the attribute. These facts ride every
      subsequent event and page view, like the other profile attributes; logging
      into another account uses that account's fresh source cache.
- [ ] Auth-method flags say which sign-in methods the user HAS (same Network
      filter, in each event's `attributes`):
      `auth_password`, `auth_google`, `auth_apple`, `auth_sso` are each `on`
      or `off`. A password account with Google linked sends
      `auth_password: on`, `auth_google: on`, `auth_apple: off`,
      `auth_sso: off`; an OAuth-only account (never set a password) sends
      `auth_password: off`. They are present from the FIRST batch after
      sign-in without opening Settings, and survive a reload. Link a provider
      in Settings → its flag flips to `on` on the next event; unlink it →
      back to `off`. The custom OIDC provider reports as
      `auth_sso`. Log out and sign in as someone else → the flags describe the
      new user, never the previous one's.
- [ ] 📱 Sign-in methods (Settings → Profile → Sign-in methods): lists every
      linked provider with its email and linked date; linking an unlinked
      provider goes through the provider flow and returns with a "linked"
      toast AND the newly linked provider already in the list (no manual
      reload — the return trip is what writes the link) AND the owner's notice
      email naming the provider (console transport prints it to server stdout
      in dev); linking a SECOND
      provider straight afterwards, without leaving the page, works the same
      way; unlinking a provider (with confirm dialog) removes it from the
      list AND emails the owner a notice naming the unlinked provider.
- [ ] Linking a provider account that is ALREADY linked to this same Econumo
      account again (unlink then relink is a fresh link, so use a second pass
      through the flow while it is still linked) succeeds without sending a
      second notice email — only a newly gained sign-in method is announced.
- [ ] Unlink a provider while a sign-in through it is mid-flight (callback
      done, handoff not yet exchanged): the exchange fails with the
      sign-in-link-invalid error and no session is opened.
- [ ] Unlink is refused for a passwordless user's last remaining identity
      (button disabled, hint text shown: "Set a password before unlinking
      your only sign-in method."), including two unlink requests sent at the
      same time — one succeeds, the other is refused. A refused unlink sends
      no notice email; the concurrent pair sends exactly one.
- [ ] Both identity notices (linked and unlinked) arrive in the ACCOUNT's
      stored language, not the language of whoever triggered the flow: set
      the UI language to e.g. Russian, link and unlink a provider, and check
      both emails are Russian.
- [ ] Both identity notices are CC'd to the account's linked-provider
      addresses. With two providers linked under different addresses, unlink
      one: the notice goes To the account email and Cc's the address of the
      provider that is STILL linked — the just-unlinked address is not copied,
      and no address ever appears twice.
- [ ] A password reset on an account with a provider linked under a DIFFERENT
      email unlinks that identity (the reclaim) and sends NO unlink notice —
      the reset itself is the announcement.
- [ ] For a passwordless user, Settings → Profile shows a "Set a password"
      row in place of "Change password"; it sends a reset code to the
      account's email (the email field pre-filled/locked) and, after
      entering the code and a new password the app signs the user out (the
      reset ends every session, including this one) and lands on the login
      page; signing in with the new password works and Settings → Profile
      now shows "Change password" instead of "Set a password".
- [ ] Sessions list (Settings → Profile → Sessions) shows "via Google" (or
      Apple/SSO) under a session opened through a provider; a password
      session shows nothing extra.
- [ ] On an SSO-only (passwordless, single-identity) account, signing in
      again after the provider reports a changed email updates the account's
      stored email to match; the same drift on an account that has a
      password, a second linked provider, or where the new email already
      belongs to another user leaves the stored email unchanged.

- [ ] **App lock** 📱 (Settings → Profile → App lock, the row after Sessions,
      reading On/Off): the page explains the lock covers this device only,
      a forgotten PIN or pattern means logging in again and data on the device
      is not encrypted. Turning the switch on asks for a PIN (4–8 digits, Continue
      enabled from 4) and then for it again; typing a different PIN the second
      time shows "The PINs don't match" and starts over; closing the dialog
      leaves the lock off. After confirming, the switch reads on, the current
      tab stays unlocked, and "Change PIN or pattern" and Lock after (default 1 minute)
      appear; there is no biometrics option. Everything works offline.
- [ ] App lock: "Change PIN or pattern" asks for the current PIN first (a wrong one says
      "Wrong PIN" and counts towards the same limit as the lock screen; once
      fewer than 5 attempts are left, "N attempts left" stays under the pad
      after a wrong try and through the lockout countdown), then
      the new one twice; the next lock asks for the new PIN. Turning the lock
      off asks for the current PIN and the Profile row then reads Off.
- [ ] App lock 📱 cold start: with the lock on and the app last unlocked more
      than "Lock after" ago, a new tab and opening the installed PWA show the
      lock screen (logo, avatar, name, "Enter PIN") with no balance or
      transaction visible; the right PIN opens the page that was asked for.
- [ ] App lock reload and relaunch 📱: with "15 minutes", reloading an unlocked
      tab, opening a new tab, or closing the installed PWA (swiped away in the
      app switcher) and opening it again within 15 minutes stays unlocked;
      doing any of these after more than 15 minutes, after the app locked, or
      with "Immediately" shows the lock screen. A tab that is locked stays
      locked on reload even while another tab is in use, including the reload
      that follows changing the PIN or "Lock after" in another tab.
- [ ] App lock 📱 background timeout: with "1 minute", leaving the app for under
      a minute returns unlocked and for over a minute returns locked; with
      "Immediately" any switch away locks; a phone left asleep with the app
      open past the timeout is locked on wake.
- [ ] App lock 📱 app switcher: with the lock on, the app-switcher preview shows
      the Econumo logo on a plain background, not the page (best effort: note
      the platform if a snapshot still shows data).
- [ ] App lock wrong PINs: dots shake and "Wrong PIN" shows; from the 5th
      failure the keypad is disabled with a "Try again in 0:30" countdown
      (longer after each further failure) that survives a reload; the
      remaining attempts show once fewer than 5 are left; the 10th failure
      logs out, and after logging back in as the same user the changes that
      were waiting to be sent (make one offline first) are still sent. A right
      PIN before that resets the count.
- [ ] App lock "Forgot PIN?": confirming logs out; logging back in opens
      without a PIN and the Profile row reads Off; the offline queue survives
      as above.
- [ ] App lock sign-out: signing out clears the app lock on this device. User
      A turns the lock on and signs out; signing back in as A is never asked
      for a PIN and A's Profile row reads Off. With two users on one browser,
      user B logging in after A's sign-out is never asked for a PIN either,
      and B's Profile row reads Off.
- [ ] App lock fresh login: logging in with a password (or a provider) right
      after a sign-out or a "Set a password" never asks for the PIN in that tab,
      also with "Immediately". Turning the lock on right after a login and then
      reloading shows the lock screen.
- [ ] App lock in two tabs: with the lock on and tab 2 locked, logging out in
      tab 1 reloads tab 2 onto the login page; changing the PIN (to another
      length) or switching to a pattern in tab 1 reloads tab 2, whose lock
      screen then matches; unlocking one tab never unlocks the other.
- [ ] App lock on a plain-http instance (not localhost): the PIN lock works end
      to end: the Profile row is a link, turning the lock on with a PIN works,
      a reload shows the lock screen and the PIN unlocks it in about a second;
      the settings page looks the same as over https.
- [ ] App lock PIN pad 📱 (set-up sheet, settings prompts, lock screen; phone and
      desktop, light and dark): the title, then the dots, then one quiet line
      under them ("4 to 8 digits", attempts left, or the error in red) that
      never makes the keypad jump; a typed digit fills its dot with a short
      pop; set-up shows empty slots up to 4 that grow to 8; the delete key
      appears only once something is typed and the key left of 0 stays blank; tapping a key leaves no focus
      ring on it (Tab still shows one); a wrong PIN turns the dots red and
      shakes them (no shake with reduced motion), then clears. Set-up's
      "Continue"/"Save" is a full-width button in sentence case.
- [ ] App lock pattern set-up 📱: the PIN | Pattern switch at the top of the set-up
      dialog swaps the keypad for a 3x3 grid ("Draw a pattern", "Connect at least 4
      dots") and back. A line follows the finger;
      crossing a dot straight on (corner to corner) picks up the dot in
      between; fewer than 4 dots shows "Connect at least 4 dots" in red and
      clears; 4 or more ask to draw it again, a different second pattern says
      "The patterns don't match" and starts over. Then the row "Change PIN or
      pattern" shows "Pattern". Swiping on the grid never scrolls the page nor drags the sheet
      closed; dragging the sheet by its handle still closes it.
- [ ] App lock pattern unlock 📱: a reload shows "Draw your pattern" with the
      grid; the
      right pattern opens the app; a wrong one turns the line red with "Wrong
      pattern" for a moment, clears, and counts towards the same 5-failure
      lockout (grid greyed with the countdown) and 10-failure sign-out as a
      PIN; a too-short pattern is not counted and says "Connect at least 4 dots"
      even right after a wrong try; a fast flick that lifts on a dot keeps
      that dot. "Forgot pattern?" logs out like
      "Forgot PIN?". Change pattern and turning the lock off ask for the
      current pattern; changing can switch to a PIN and back.
- [ ] App lock pattern with a keyboard or screen reader: Tab reaches each dot
      ("Dot 1" ... "Dot 9"); Enter or Space picks it (a single tap does the
      same), Clear and Done appear, and Done submits once 4 dots are picked.
- [ ] Inactivity (ECONUMO_INACTIVE_USER_MONTHS=1 on a test server, a user idle for
      32+ days): after the daily pass the user gets ONE email, is signed out
      everywhere, and `user:list-pending-deletion` lists them with reason
      `inactive`.
- [ ] The same with a connected user who signed in today: the idle user is NOT
      marked.
- [ ] Two connected users both marked inactive; one signs in: after the next
      daily pass the other is no longer in `user:list-pending-deletion`.
- [ ] Exclude pattern (ECONUMO_INACTIVE_USER_MONTHS=1,
      ECONUMO_INACTIVE_USER_EXCLUDE=tester+*@example.com): after the daily pass an idle
      `tester+one@example.com` gets no email and is not in `user:list-pending-deletion`,
      while an equally idle `other@example.com` gets the email and is listed.
      `user:mark-deleted tester+one@example.com` still marks it.
- [ ] Per-user period (ECONUMO_INACTIVE_USER_MONTHS=2): a user who chose 4 months
      (`update-inactivity-period` `{"months": 4}`) and is idle 70 days is NOT marked by
      the daily pass; idle 125 days they are, and the email says 120 days. A user without
      a choice idle 70 days is marked and the email says 60 days.
- [ ] `update-inactivity-period` with a value outside the user's `inactivityChoices`, or any
      value while ECONUMO_INACTIVE_USER_MONTHS=0, answers 400 "This value is not valid." on
      `months`; get-user-data then shows `inactivityMonths` 0 and `inactivityChoices` [].
- [ ] Upgrading a server with lifetime accounts (full access, no end date): each gets the
      `inactivity_months` option 36 once (`migration:seed-lifetime-inactivity`, also runnable by
      hand, a second run seeds 0); trial and read-only accounts get nothing.
- [ ] 📱 Settings → Profile ends with a "Danger zone" group whose only row is "Delete my data";
      the Profile page has no "Automatic deletion after inactivity" row.
- [ ] 📱 With ECONUMO_INACTIVE_USER_MONTHS=12, Settings → Profile → Delete my data starts with
      the row "Automatic deletion after inactivity" reading "12 months" for an account that never
      chose; below it the box "What will be deleted" (what goes, that people you share with
      lose access, that they keep their own data, "Apps you connected are asked to delete the
      data they keep about you." only where apps are on (absent with ECONUMO_APPS off and in
      the desktop app); nothing about signing in) and the password.
      The row's dialog is titled "Automatic deletion after inactivity", says "We'll email you
      before deleting your inactive account. Signing in before deletion keeps your data. Your
      account is also kept while someone you share with keeps using Econumo." and
      lists "6 months", "12 months" and "24 months" in sentence case, 12 checked; tapping 6
      saves it, closes the dialog, the row reads "6 months" at once and still does after a
      reload, and the page stays on its first step; tapping the checked entry closes without
      a request; offline every entry is greyed out and nothing is saved. The row is gone on
      the code step.
- [ ] 📱 With ECONUMO_INACTIVE_USER_MONTHS=0 the row is absent: Delete my data starts with
      the box "What will be deleted".
- [ ] An account that had lifetime access at the upgrade shows 36 months on the row; its
      dialog lists 6, 12, 24 and 36 (checked, last); tapping 36 changes nothing; after
      choosing one of the three, 36 is no longer listed.
- [ ] A read-only account (trial ended) can still change the period from that dialog.
- [ ] ECONUMO_USER_DELETION_DAYS=1: a user marked 2 days ago is gone after the
      daily pass; with the setting at 0 they stay until `user:delete`.
- [ ] 📱 **Delete my data**: Profile → Delete my data → password → "Send confirmation code" →
      step 2 is headed "Enter the code", says "We sent a confirmation code to your email." and
      has the code field, focused and ready to type (no tap needed; with or without a
      password step), and a "Continue" button in the ordinary (not red) style; the
      inactivity row and "What will be deleted" are gone. The code from the email → Continue →
      step 3 is headed "Confirm deletion": the card "Download your data" says "Download a file
      with the transactions of your accounts. You can schedule the deletion once you have it."
      (nothing about accounts deleted earlier) and offers "Download my transactions"; nothing
      downloads by itself. "Schedule deletion" is disabled until the file is saved; tapping
      the download saves the CSV of your own accounts, says "Your transactions were
      downloaded." (a second tap downloads it again) and enables "Schedule deletion", which
      sits right under "Signing in again before your data is deleted cancels the deletion." →
      Schedule deletion → the sign-in page says in how many days the data will be deleted (the
      server's ECONUMO_USER_DELETION_DAYS, "in 1 day" for 1).
      Every other device is signed out; signing in again cancels the deletion and nothing is lost.
- [ ] 📱 Delete my data, sharing note: with at least one connection, the first step's "What will
      be deleted" box ends with "People you share with keep seeing the accounts and budgets you
      shared until your data is deleted. To stop sharing sooner, remove the connection yourself
      before you continue." and an "Open Shared access" link that opens Settings → Shared
      access; the note is not on the code or "Confirm deletion" steps. Without any connection
      the note is absent. After scheduling, the connected person still sees the shared accounts
      and budgets, and their Inbox shows the notice that this user is scheduled for deletion.
- [ ] Delete my data with ECONUMO_USER_DELETION_DAYS=0 (the default): the sign-in page says the
      data will be deleted after a manual review of the request, with no number of days.
- [ ] Delete my data on a page pointed at another server ("Use a custom server" on sign-in):
      the sign-in page says the data is scheduled for deletion, with no timing at all.
- [ ] Delete my data, passwordless account (provider sign-in only): no password is asked.
- [ ] 📱 Delete my data: a wrong code is refused at step 2 ("The confirmation code is not
      valid."); the page stays on "Enter the code" and a screen reader announces the error.
      An empty or malformed code, and an empty password on the first step, also mark the field
      as invalid with the error as its description. Entering the right code then moves on;
      this browser is still signed in after step 2 (other pages still load).
- [ ] 📱 Delete my data, step 2 with no answer: make `confirm-user-deletion` hang rather than
      fail (a dev-tools throttling profile with a latency above 30 seconds, or a proxy that
      holds the connection open; blocking the request fails it at once and does not test
      this) and press Continue: Continue stays disabled, then about 30 seconds after the tap
      the page shows "Something went wrong. Please try again.", Continue is enabled again and
      the code is still in the field; restore the network and press Continue: it moves on to
      "Confirm deletion".
- [ ] Delete my data, the code's 15 minutes: reach "Confirm deletion", wait 16 minutes after
      pressing Continue, download and press Schedule deletion: the page returns to the first
      step with "The code is expired" and asks for the password again in an empty field (typing
      does not append to the earlier password, and no earlier password error shows); nothing is
      marked, and the new code's steps start over (the download is needed again).
- [ ] Delete my data, the app keys around the final tap: with an embedded app opened once, reach
      "Confirm deletion" and block `schedule-user-deletion` in devtools, then press Schedule
      deletion: while the request is pending, localStorage holds no `econumo-app-stop:` key and
      still holds the `token`. Unblocked and answered with a wrong code (400), the page returns
      to the first step, still signed in; answered 429, it stays on "Confirm deletion", still
      signed in.
      If another tab signs in (as anyone) while the request is pending, a successful answer signs
      nothing out: this tab reloads into the new session, which stays signed in.
- [ ] Delete my data, session revoked meanwhile: reach "Confirm deletion", download, revoke
      this session from the Sessions list on another device, then press Schedule deletion:
      the sign-in page says the session expired (not that the data will be deleted), signing
      in again shows the account unmarked, and changes refused earlier are still listed under
      "Not saved" in the Inbox.
- [ ] Delete my data with the final tap answered 502 (a proxy in front, server stopped right
      after the request): the page shows the error and stays on "Confirm deletion"; any later
      refused request within 10 minutes signs this browser out to "Your data will be deleted…"
      (the mark may have committed). A refusal (400) on a first tap drops that state: a later
      expired session reads as expired. After a tap that got no answer (dev tools: throttle to
      offline after the request leaves, or block it), a second tap refused with 400 returns to
      the first step with the message but keeps that state: if the first tap did mark the
      account, the next refused request signs this browser out to "Your data will be deleted…".
      That state still ends 10 minutes after the unanswered tap, not after the later one: more
      than 10 minutes after it, revoke this session from the Sessions list on another device
      (do not sign out here: a deliberate sign-out always clears local data) and open any page
      in this browser: it lands on the sign-in page saying the session expired
      (`/login?reason=expired`). On that page, before signing in, check in dev tools that the
      data is still in the browser: the `econumo` IndexedDB database still has rows in
      `accountTransactions` and `pendingWrites`. (Signing in clears the persisted query cache
      even for the same user, so checking after sign-in proves nothing.) Then sign in as the
      same user: the waiting changes are sent. Sending a new code from the first step drops
      that state at once.
- [ ] Delete my data, final tap rate-limited (429): with ECONUMO_RATE_LIMIT_IP=1, reach
      "Confirm deletion", then from the same IP send an authenticated `schedule-user-deletion`
      (this session's bearer token) with a well-formed but WRONG code, e.g. `{"code":"000000"}`
      (it answers 400; an unauthenticated or blank-code request is refused before the limiter,
      and the right code would schedule the deletion), and within the minute tap Schedule
      deletion in the page, which answers 429: the page stays on
      "Confirm deletion" with "Too many attempts. Try again later.", the download line and the
      enabled "Schedule deletion" stay, and a tap a minute later, still within the 15 minutes,
      schedules with the same code (no new code needed).
- [ ] 📱 Delete my data, "Confirm deletion": with the download failing (block
      `export-transaction-list` or `get-account-list` in the browser's dev tools), the card
      says the download failed, "Schedule deletion" stays disabled and a quieter "Continue
      without the file" appears under that line; tapping it enables "Schedule deletion" (which
      then schedules with no file saved) and the download button still works. Without a
      failure, and after a successful download, "Continue without the file" is not shown; a
      download that fails after one succeeded leaves "Schedule deletion" enabled. A user
      that owns no account sees "You have no accounts of your own to export." and "Schedule
      deletion" enabled.
- [ ] 📱 Delete my data, "Confirm deletion": while a download runs, "Download my transactions"
      shows a spinner and both buttons are disabled. While changes made offline are waiting to
      be sent, both buttons are disabled and the page says why; once they are sent the
      download enables. Offline, "Continue" on step 2 and both buttons on step 3 are disabled.
      After "Schedule deletion" is pressed, "Download my transactions" is disabled too.
      Changes listed under "Not saved" do not block them.
- [ ] Delete my data, tab closed at once: press Schedule deletion and close the tab right away,
      before the sign-in page appears; open the app again: it starts on sign-in, or, if the tab
      closed before that request's response arrived, its first refused request once the closed
      tab's in-flight stamp has expired (at most 10 seconds; reload if nothing happens) lands on
      the sign-in page saying the data is scheduled for deletion; either way this
      browser holds none of the account's data (dev tools: no `econumo.query-cache` in Local
      Storage, the `econumo` IndexedDB stores `accountTransactions` and `pendingWrites` are
      empty, no `econumo.deletionCleanupOwed` key).
- [ ] 📱 Delete my data with push on (https server with a push key, push turned on for this
      device in Settings → Notifications, a low-balance warning showing in the system
      notification centre): after Schedule deletion lands on the sign-in page, the warning is
      gone from the notification centre, Local Storage holds no `econumo.push.<origin>.<id>` key
      for the deleted account and no `econumo.deletionCleanupOwedUser` key; signing in on this
      device as another account, Turn on works and Send test on its line brings a "Test
      notification" push to this device.
- [ ] API, `confirm-user-deletion` `{"code": …}` with the emailed code answers `{}` and deletes
      nothing: `user:list-pending-deletion` does not list the user and every session and personal
      token still works. Sending it again with the same code (within the code's 10 minutes)
      answers `{}` again; a wrong code answers 400 "The confirmation code is not valid.".
- [ ] API, `schedule-user-deletion` `{"code": …}` with the emailed code: before any confirm it
      answers 400 "The confirmation code is not valid." and marks nobody; within 15 minutes of
      the confirm it answers `{}`, the user is listed by `user:list-pending-deletion` and every
      session is signed out, also when the code's own 10 minutes have passed (confirm at minute
      9, schedule at minute 20); 16 minutes after the confirm it answers 400 "The code is
      expired", marks nobody, and a new code has to be requested (the confirm with the old code
      is refused). A blank code answers 400 "Form validation error" with "This value should not
      be blank." under `code`. A read-only (trial-ended) account gets the same answers, never
      402.
- [ ] API, `schedule-user-deletion` with a wrong code after a confirm: 400 "The confirmation code
      is not valid.", nobody marked; the same call with the right code then answers `{}`. Wrong
      codes on schedule and on `confirm-user-deletion` add up: after five wrong codes in total
      across the two, both answer 429 "Too many attempts. Try again later." even with the right
      code.
- [ ] API, schedule from a second session without the code: confirm the code with one session,
      then call `schedule-user-deletion` from another session (or a personal token) of the same
      user with `{}` or a guessed code: 400, nobody marked, the first session can still
      schedule with the code.
- [ ] API, a confirmed code is dropped by a password change, a password reset or
      `user:change-email`: `schedule-user-deletion` then answers 400 "The confirmation code is not
      valid."; a new `request-user-deletion` after a confirm also needs the new code confirmed
      before scheduling works.
- [ ] `user:delete <email>` after the above: the partner's shared accounts and budgets are gone,
      transfers with them show as "Original transaction deleted: ..." on the same dates, and the
      partner's balances are unchanged.
- [ ] Low-balance warnings and `user:delete`: with a channel connected, let a low-balance warning
      become pending for the user (their own account) and one for the partner about the user's
      shared account, then `user:mark-deleted` and `user:delete` while the notification worker
      runs: the command succeeds; the partner's Inbox no longer lists the warning about the
      user's account, while a warning about the partner's own account stays (and can still be
      sent). A send already claimed before the deletion may still arrive; no NEW message about
      the deleted user's accounts is sent afterwards. On PostgreSQL the server log has no "deadlock detected" error from the
      wipe or the notification worker.
- [ ] PostgreSQL, a wipe that has to wait: in `psql`, `BEGIN; SELECT 1 FROM transactions WHERE
      account_id = '<an account of the marked user>' LIMIT 1 FOR UPDATE;` and keep it open, then
      run `user:delete <email>`: after a few seconds it prints a lock-timeout error
      (`SQLSTATE 55P03`) and the user is still there; the `psql` session is not aborted and
      can `COMMIT`. Running `user:delete` again then succeeds.
- [ ] Deleted notice, verified address: `user:mark-deleted` then `user:delete` (or the daily pass
      after ECONUMO_USER_DELETION_DAYS) for a user whose email is verified: once the command
      reports the deletion, exactly one email "Your Econumo account was deleted" reaches the
      address the row held, in the user's language (English for an empty or unknown one),
      greeting with no name, no code, no "Open Econumo" button and no link to this
      installation, no CC; below the text "We hope to see you again. Here are the Econumo
      website and our GitHub repository:" two separate buttons,
      "econumo.com" and "GitHub" (the console transport prints both full URLs on their own
      lines). An operator's
      `user:change-email` after the mark sends it to the new address. Running `user:delete`
      again fails at the address lookup: it prints "error: User not found", exits 1, and no
      second notice arrives.
- [ ] Deleted notice, unverified address (sign-up still behind ECONUMO_EMAIL_VERIFICATION): the
      user is deleted as usual and no email is sent. A mark released by the household rule, or
      cancelled by a sign-in, sends nothing either.
- [ ] Deleted notice, send failure: with MAILER_DSN pointing at a server that refuses the
      address, `user:delete` still succeeds and the daily pass still counts the user as wiped;
      the log has one WARN "deletion: deleted notice failed" with `user_id` and `err_type`, never
      the address; `/admin/deleted-users` lists the deletion exactly as without the failure.

## 12a. Connected apps (MCP OAuth)

Needs `ECONUMO_URL` set (for a local run, `ECONUMO_URL=http://localhost:8181`)
and an MCP client — Claude Code (`claude mcp add --transport http econumo
<URL>/mcp`, then `/mcp` > Authenticate) is the easiest. Setup guide:
`docs/mcp-setup.md`.

- [ ] Discovery: `<URL>/.well-known/oauth-authorization-server` and
      `<URL>/.well-known/oauth-protected-resource/mcp` return JSON naming `<URL>`
      (no double slash when `ECONUMO_URL` is set with a trailing slash); an
      unauthenticated `POST <URL>/mcp` answers 401 with a `WWW-Authenticate`
      header pointing at the protected-resource document and carrying
      `scope="mcp"`. With `ECONUMO_URL`
      unset, or set to a plain `http://` address on a non-loopback host (the log
      shows one "mcp oauth disabled" warning at start-up), the well-known, `/oauth/register`, `/oauth/token`,
      `/oauth/introspect` and `/oauth/app-data-deletion` routes answer a JSON 404 and `/mcp` sends no `WWW-Authenticate`.
- [ ] 📱 Signed in, the consent page (`/oauth/authorize?...`) is headed "Connect
      an app to Econumo" and shows the app's name followed by "wants to access
      your Econumo account.", "After you allow, you'll be sent to <host>." for a
      web client, "It will be able to read and change your data.",
      "Signed in as <email>" with "Not you? Switch account", and the Allow and
      Deny buttons. Allow stays disabled for about half a second after the page
      appears (or until you move the mouse or press a key); Deny works at once.
      A double-click that lands on the page as it opens does not approve.
- [ ] The consent page of an app that asks for the `read` scope alone
      (`&scope=read`) shows "wants to read your Econumo data." and "It can't change
      anything." (not
      the read-and-change sentence). No scope, `mcp`, or `mcp read` shows the
      read-and-change sentence. A read-only (lapsed trial) user can Allow the
      `read` request, but Allow on an `mcp` one shows the read-only message.
- [ ] A consent link asking for an embedded app's permission (`&scope=users`, `write`, `import`,
      `notifications`, `ai` or `app`, alone or next to `read` or `mcp`) shows "This app sent an invalid
      request" with no Allow, and "Return to <host>" sends the client back with
      `error=invalid_scope`; nothing appears under Connected apps.
- [ ] After a `read` app is allowed, it appears under Settings > Profile >
      Connected apps; revoking it makes its next request fail, and its token
      answers 401 on any route other than the nine read-only GETs (for example
      `get-budget`, `/mcp`, `apps/set-app-launcher`, or any POST). With the OAuth server turned off
      (`ECONUMO_URL` unset), its token answers 401 everywhere.
- [ ] Switching to another window or tab and back (or clicking outside the
      browser window) disables Allow again; it re-enables about half a second
      after the consent page is visible and focused again, or on the next mouse
      move or key press made while it is focused. Deny stays usable throughout.
- [ ] 📱 A client that registered a loopback redirect (Claude Code, Codex) shows
      "After you allow, you'll return to an app on this computer." instead of a
      host.
- [ ] 📱 An app registered with `app:register` shows an "Official" badge next
      to its name on the consent page and in Connected apps, and the consent
      page has no "Registered by the app itself" line for it.
- [ ] 📱 An app that registered itself shows no badge. On the consent page a
      web client (Claude) has the muted line "Registered by the app itself.
      Econumo doesn't verify its name; check the address below." above the
      "After you allow, you'll be sent to <host>." line; a loopback client
      (Claude Code, Codex) has "Registered by the app itself. Econumo doesn't
      verify its name." (no "check the address below") above the "return to an
      app on this computer" line. Connected apps shows nothing extra for it.
- [ ] "Not you? Switch account" signs out and returns to the same consent page
      after signing in as the other user.
- [ ] Allow sends the browser to the client's callback; the client finishes
      connecting and its MCP tools (for example listing accounts) return the
      signed-in user's data.
- [ ] `POST /api/v1/budget/create-budget` and `clone-budget` with an `id` /
      `newId` that an existing budget already uses (your own or another user's)
      are refused with the field error "That budget id is already in use"
      (`budget.id_in_use`), and that budget keeps its name, currency, start day
      and member accounts. A fresh id still creates normally.
- [ ] In the connected client, a read tool (`list_accounts`, `get_budget`) runs
      without asking for per-call confirmation, and a destructive one
      (`delete_transaction`, `delete_budget_comment`, any `merge_*`,
      `add_budget_account`, `remove_budget_account`, `bulk_update_transactions`,
      `update_transaction`, `update_envelope`) prompts every time. Recording an
      expense with `create_transaction`, renaming a tag or setting a limit does
      NOT prompt. Each tool shows a readable title rather than its
      raw `snake_case` name.
- [ ] Deny sends the browser back to the client with an `access_denied` result;
      the client reports that the sign-in was refused and nothing appears under
      Connected apps.
- [ ] Opening the consent link while signed out lands on Sign in first (also
      after Google/Apple/SSO sign-in and the email-verification step), then
      returns to the same consent page; the remembered link is dropped after 10
      minutes, after Allow/Deny, and an ordinary page is never remembered.
- [ ] A consent link for an unknown client or a redirect URI the client never
      registered shows the server's error and no buttons, and does not redirect;
      for an unknown client the error reads "This app's registration has expired
      or is unknown. Remove Econumo from the app and add it again." A client that
      registered up to 30 days ago and was never approved is still known, unless
      1,000 newer unapproved registrations arrived since: the oldest then make room,
      and a client that was ever approved is never removed this way.
      An unusual `scope` value (for example `scope=openid`) does not fail: the
      app is connected with full MCP access as usual.
      One with only a malformed parameter (missing PKCE challenge, wrong
      `resource`, two `resource` parameters even if both are the server's own) shows "This app sent an invalid request" and does
      NOT leave the page until you press "Return to <host>" (or "Return to the
      app" for a loopback client).
- [ ] Signed in as user B, opening a consent link for an app user A already
      connected (the same Claude Code or Codex registration) shows "This app is
      connected to a different Econumo account. Remove Econumo from the app and
      add it again.", no buttons and no redirect, and the page names nobody. The
      same happens when the link also carries a redirect URI the app never
      registered.
- [ ] User A disconnects the app in Connected apps and connects again from the
      same client: it works.
- [ ] One account approves an app registered with `app:register` twice (for
      example from two Claude accounts): Connected apps lists two rows for it,
      both keep working, and revoking one leaves the other connected. Approving
      a self-registered app a second time still leaves one row. An eleventh
      approval of the same official app removes the row used longest ago.
- [ ] Read-only account: pressing Allow shows "Your account is read-only, so apps
      can't be connected." and "Return to the app" sends the client back with an
      `access_denied` result; Deny works on a read-only account too.
- [ ] 📱 With `ECONUMO_URL` unset, carrying a path, or plain `http://` on a non-loopback host
      (OAuth off), Settings > Profile has no Connected apps row; opening
      `/settings/profile/connected-apps` directly shows "Connecting AI apps
      isn't available on this server. The administrator needs to set
      ECONUMO_URL to the server's https address, with no path." with no address and no Copy button, and
      any apps connected earlier are still listed with Revoke.
- [ ] 📱 Settings > Profile > Connected apps lists each approved app with its
      name, "Sends you back to <host>" (or "Runs on this computer" for a
      loopback client), "Connected <date>" and "Last used <when>".
- [ ] 📱 An app that opens inside Econumo (12d, needs `ECONUMO_APPS=true`) is ONE entry in Connected apps
      however often it was opened: its name (with "Official" for an official
      app), "Opens inside Econumo", ONE "Connected <date>" / "Last used <when>"
      line (connected since its first connection, last used at its latest; no
      count), and Uninstall instead of Revoke. Uninstall
      asks "<app> will lose access to your Econumo data and leave the menu.";
      confirming removes the entry, the app's launcher leaves the sidebar, and
      an official app moves to "Available apps" in Settings > Apps.
- [ ] Connecting the same app again (for example Claude Code: `/mcp` > Clear
      authentication, then Authenticate) leaves ONE entry for it under Connected
      apps, not two, and the old connection's tokens stop working.
- [ ] Revoke on a connected app (an ordinary client such as Claude or Codex) asks for confirmation ("<app> will lose access
      to your Econumo data."); confirming removes it from the list and the
      client's next tool call is rejected with 401 and it prompts to sign in
      again; Cancel keeps it. Works on a read-only account too.
- [ ] 📱 An assistant connected to both Econumo and an app's own MCP server (12d) has two rows in
      Connected apps with the same name; the app's one has "for Checklists" under it. Its Revoke
      asks "<assistant> will lose access to Checklists."; confirming removes that row only, and
      the assistant still works with Econumo (and the other way round).
- [ ] After an app changes its name in the manifest (Checklists to Lists, `app:update <id> --refresh`),
      Connected apps shows "Lists" for the app and "for Lists" under its assistants.
- [ ] 📱 Connected apps shows an app's name in the interface language when its manifest has a
      translation in `names`, as the menu and Settings > Apps do: with `"name": "Checklists"`,
      `"names": {"ru": "Списки"}` and Econumo in Russian, the app's own entry and the "for <app>"
      line under its assistants say "Списки"; in a language without a translation they say
      "Checklists".
- [ ] 📱 Changing the language in Settings > Profile renames that app at once, without a reload or
      a focus change: with `"names": {"de": "Checklisten"}`, English to German turns "Checklists"
      into "Checklisten" in the menu (on a phone, in the account list's Apps tiles), and opening
      the app shows "Checklisten" in its header.
- [ ] 📱 Connected apps always starts with the MCP address the server reports
      (`<ECONUMO_URL>/mcp`, the same address the client is told to use), a Copy
      button (the button shows "Copied") and the hint on adding it to Claude or
      Codex: with nothing connected, followed by "No apps are connected yet.";
      with only an app that opens inside Econumo connected, and with an
      assistant connected, followed by the list.
- [ ] An MCP-issued token works only on `/mcp`: using the same token against a
      REST route (for example `get-user-data`) answers 401 "Invalid access
      token".
- [ ] After an hour the client keeps working without asking you to sign in again
      (silent refresh).
- [ ] With an MCP client connected and idle, stopping the server takes no longer than
      without one (no request on `/mcp` stays open).
- [ ] A JSON-RPC batch of 51 messages sent to `/mcp` answers 400 "JSON-RPC batch exceeds 50
      messages" and none of its calls runs; a batch of 50 is answered in full.
- [ ] Resetting the password through the emailed link (or the CLI
      `user:change-password`) disconnects every connected app: the list is empty
      and each client's next call is rejected.
- [ ] Changing the password in Settings > Profile keeps connected apps connected;
      their next tool call still works.
- [ ] `user:deactivate` for the account makes every connected app's next call
      fail.
- [ ] `user:deactivate <email>` on the server: an MCP client connected as that user can no longer refresh its access.

## 12b. Notifications (low balance and daily reminder)

Settings → Profile → Preferences → Notifications (`/settings/profile/notifications`). Telegram
items need `ECONUMO_NOTIFY_TELEGRAM_TOKEN=<bot-token>` of a bot with no webhook (see
`docs/telegram-setup.md`); push items need `ECONUMO_NOTIFY_WEBPUSH_KEY` and an `https://`
`ECONUMO_URL` (see `docs/webpush-setup.md`). A "second device" is another browser profile or
phone signed in as the same user.

- [ ] 📱 The page shows, top to bottom, as grouped lists with no intro box and no text buttons:
      "Send notifications between" with a Start time row [09:00 or 9 AM, in the browser's clock
      style] and an End time row [22:00 or 10 PM] ("In your time zone." under them), "What to
      notify about" with one "Low balance" toggle ("An account can't cover an upcoming payment"),
      then "Channels" with an Inbox toggle, the Push notifications row (when a key is set) and the
      Telegram row, each of those two with a status line and a chevron, then "Apps" (one row per
      app with its logo, name and a chevron, and "These apps may send you notifications. Open an
      app to change that." under them) only when `ECONUMO_APPS=true` and an approved app may notify (see 12f). No text names a channel
      outside its own row. There is no look-ahead setting. The layout fits the phone without
      horizontal scrolling.
- [ ] 📱 Tapping a time row (its label or value) opens the hour picker directly (no sheet in
      between). The start offers 05:00-22:00; the end offers only hours after the start,
      up to 23:00. Choosing a start at or after the end moves the end to the
      next hour. Each change is saved at once and survives a reload.
- [ ] Inbox toggle off: the Low balance section disappears from the Inbox and
      the badge stops counting it (other Inbox items stay); Telegram messages
      still arrive. Turning it back on shows the current warnings at once.
- [ ] The Channels section shows only the channels the server lists, the
      Inbox first: without a bot token and without a stored link the Telegram
      row is not shown; with a stored link it is shown, and its sheet offers Disconnect, even
      when the server cannot connect.
- [ ] 📱 The channel rows' status lines: Push reads "On for this device" (or "Off for this
      device", "Add to Home Screen to turn on", "Unavailable on this device", "Checking…") plus
      "· N other device(s)" counting only other devices that are active (a signed-out one is not
      counted); Telegram reads "Connected · <name>", "Reconnect needed", "Waiting for Telegram",
      "Enter the code" or "Not connected". Tapping a row opens its sheet (a bottom sheet on a
      phone, a dialog on a desktop).
- [ ] 📱 Closing the Telegram sheet while waiting for the bot or with the code entry shown, then
      reopening it, keeps the same step (the pairing is not lost).
- [ ] In the Telegram sheet, Connect shows an "Open Telegram" link; tapping it opens the bot, Start
      makes the bot send a 6-digit code, entering it in Settings shows Connected.
- [ ] Cancel during pairing returns to the Connect state.
- [ ] A pairing that expired or was replaced (Connect again elsewhere) shows a
      notice and the user can start over; 5 wrong codes drop the pairing.
- [ ] A personal access token cannot link Telegram; a session can.
- [ ] Disconnect removes the link; password reset, `user:change-password` and
      `user:deactivate` also disconnect it.
- [ ] A bot with a webhook set makes linking unavailable (no Connect offered).
- [ ] With the Settings page open while the server restarts (or right after
      the bot token changes, or a bot is configured for the first time), the
      Telegram row updates by itself within about 30 seconds once the server
      reaches the bot: Connect appears, or a link made with the old bot changes
      to "Reconnect needed", with no reload or window switch.
- [ ] After the bot token in `ECONUMO_NOTIFY_TELEGRAM_TOKEN` changes to another bot, a stored link
      shows "Reconnect needed" with the bot-changed hint, Connect Telegram and
      Disconnect; no messages go to the old chat, and connecting again shows
      Connected.
- [ ] An account the user can write to that cannot cover an unposted recurring payment (or a
      transaction entered in advance) due today or in the next 3 days gets an
      Inbox "Low balance" warning after two checks at least 4 minutes apart (the checks run every
      `ECONUMO_NOTIFY_CHECK_INTERVAL`, 1 h by default, so allow up to two intervals),
      above Due, counted in the Inbox badge, with the needed amount in red.
- [ ] Every payment after which the balance is below the account type's floor warns, with
      what must be moved in to cover it and everything before it: a Not set account at 60
      with payments of 70 then 20 warns for both (needs 10, then 30).
- [ ] The floor follows the account type set in the account dialog:
      - a Credit card with a credit limit of 2000 at -1900 and a payment of 50 does not
        warn (-1950 is within the limit); a payment of 150 warns (needs 50);
      - a Credit card without a credit limit never warns, however negative it goes;
      - Checking without an overdraft warns below 0; with an overdraft of 500, at 100
        with a payment of 550 it does not warn (-450), with 650 it warns (needs 50);
      - Savings warns as soon as a payment takes it below 0;
      - a Not set account already below zero before today (e.g. -1200 with a monthly 15
        subscription) now warns on each payment (owner decision, 2026-12-07); setting it to
        Credit card with no limit clears the warning after the next check.
- [ ] 📱 Tapping the warning opens the account on the payment's day (or the
      recurring editor for a recurring payment, also when tapped right after
      the Inbox opens on a slow connection or when the recurring payment was
      created on another device a minute ago); Dismiss removes it.
- [ ] With Telegram connected, the warning arrives as one message (with an
      "Open the Inbox" link only while the Inbox toggle is on) and is not
      sent again on later checks; posting the recurring payment does not send it
      again.
- [ ] Topping up the account resolves the warning: it leaves the Inbox as soon
      as the Inbox refetches (reopen it), without waiting for the next check.
      Moving the payment more than 3 days ahead does the same.
      Editing its amount shows the new amount and needed amount right away.
      Moving it to another day within the window makes the warning disappear
      on the next refetch; it comes back with the new date only after the next
      two checks (a warning needs two checks at least 4 minutes apart).
- [ ] A recurring transfer whose recipient account was deleted never shows a
      warning.
- [ ] A warning is not promoted to the Inbox or sent before the range start
      or at/after the range end in the user's time zone; one found outside the
      range waits for the next start.
- [ ] Shared account: share an account with one user as "Manage transactions"
      (or "Full control") and with another as "View only". A payment the
      account cannot cover warns the owner AND the write member, each in their
      own Inbox (and Telegram, if connected) on their own range and time zone; the "View only" member gets nothing. Dismissing it as one of
      them leaves the other's warning; the member hiding the account in a
      hidden folder removes only their own warning. Changing the member to
      "View only" or revoking the share removes their warning and no Telegram
      message goes to them. A member who leaves the shared account (Decline in
      account settings) no longer sees its warnings in the Inbox.
- [ ] Accounts the user can only read, deleted accounts and accounts in the
      user's hidden folders never produce a warning.
- [ ] A readonly user can change these settings and still gets warnings.
- [ ] Turning the Low balance toggle off stops new warnings and Telegram and
      push messages.
- [ ] 📱 Push, https server with a key, browser that supports push: the
      Push notifications sheet shows "This device" with a switch. Switching it on asks for the
      browser's permission, then stays on and the row reads "On for this device"; the same
      device then lists under "Other devices" on a second device with "Connected <date>".
      Switching it off removes it from that list. With the permission blocked in the browser,
      the switch stays off and "Notifications are blocked for Econumo in this browser ..."
      shows under it.
- [ ] Turn on refused by the server (e.g. a browser whose push service host is not on the
      server's list, answered 400): the sheet shows an error and the switch is off, not
      "Checking…", and the refused request is not sent again on the next app start. An answer
      that never arrives, a 408, 429 or 5xx keeps "Checking…" and is retried.
- [ ] 📱 A device that can push, has not asked yet and has not enabled push shows a one-line
      prompt with Not now and Turn on, above the Low balance warnings in the Inbox (when there is
      one) or on the Notifications page; Turn on enrols the device. The prompt shows once per
      browser profile: after it has been shown it does not return after a reload, Not now or
      turning push on and off. It never shows when the permission is already granted or denied.
- [ ] 📱 iOS Safari in a normal tab: the Push row says "Add Econumo to your Home Screen to
      get notifications on this iPhone." in the sheet (the row: "Add to Home Screen to turn on")
      and offers no switch, but an "Install the app" button that opens the Add to Home Screen
      steps. Installed to the Home Screen, the sheet offers the switch.
- [ ] 📱 Cold iOS Home Screen app (swiped away, phone locked): a warning arrives as a
      notification with the title and the full message (account, payment, needed amount);
      tapping it opens the app on that account's page.
- [ ] 📱 With App lock on (Settings → Profile), the push still shows the full
      message (owner decision: always the full warning, the lock does not apply to push); tapping
      it opens the app, which asks for the PIN or pattern before showing anything.
- [ ] Remove in another device's ⋯ menu deletes that device (it
      leaves the list on both devices) and no warning is pushed to it afterwards.
- [ ] 📱 This device's own row while it is not on (e.g. "Needs to be turned on again" after a
      key rotation, also with push turned off on the server) is listed under "This device" (not
      under "Other devices") with its state and Turn off in its ⋯ menu, which removes it; no ⋯
      shows while "Checking…". Any other row of this sign-in is listed there with Remove.
- [ ] A browser that turned push on and then lost the push APIs on the same origin and sign-in
      (e.g. in DevTools, delete `window.PushManager` and reopen Settings → Notifications): the
      sheet says "This browser can't show notifications.", and this device's own row is listed
      with Remove in its ⋯ menu (no Turn off); Remove deletes it from the list on every device and clears this
      browser's push state, and a failed Remove shows an error and keeps the row.
- [ ] 📱 Turn off that fails (connection lost during the removal), then Turn on again once
      online: the old device row is removed first and the new one turns on and reads "On";
      if the removal fails again, Turn on shows an error and nothing is turned on.
- [ ] 📱 First visit after a deploy that ships a new service worker: the Push sheet's switch
      becomes usable within seconds, once the new worker takes over, without a reload.
- [ ] First visit ever in a desktop Chromium browser (Chrome, Brave, Edge; DevTools →
      Application → Service workers → Unregister, then reload): while `/sw.js` installs the sheet
      shows "Checking…" with the switch disabled, and it becomes usable within seconds without a
      reload. With no worker at all (a `pnpm dev` build, or one that went redundant) the sheet says
      "Push notifications aren't ready on this device yet. Reload the page and try again." and
      the row reads "Not ready on this device"; "This browser can't show notifications." is only
      for a browser without push support.
- [ ] Brave with Settings → Privacy and security → "Use Google services for push messaging"
      off: switching push on asks for the permission, then the switch stays off and the sheet
      says that Brave can't deliver push notifications while that setting is off (no "Something
      went wrong" toast). The same text shows in the Inbox/Notifications prompt and on the phone
      onboarding Notifications step (with Try again and Continue). Another browser whose push
      service refuses the subscription shows "This browser couldn't reach its push service. Try
      again later." With the setting on and Brave restarted, Turn on works.
- [ ] Telegram connected, two push devices on: a warning arrives once on Telegram and
      once on each device, and not again on later checks. With a device removed or signed
      out it gets nothing.
- [ ] Explicit sign-out (online) removes this device: it disappears from the list on
      another device at once, the browser's push subscription is dropped, and the next
      warning is not delivered to it.
- [ ] Sign-out with push on after the session was revoked elsewhere (the session removed in
      Settings → Sessions on another device): the sign-out finishes as usual on the login page,
      without "Your session has expired. Please sign in again."
- [ ] Two users on one browser, online: A signs out, B signs in; the next warning for
      A is not delivered to that browser, and B's own push state (the switch) is separate.
- [ ] Password change (`update-password`) on a second device: the list shows this
      device's row now reads "Signed out" and no push reaches it. Signing in again on this
      device (permission still granted) re-enables it without the switch; the row
      reads "On for this device".
- [ ] Password reclaim (`reset-password`, `user:change-password`): this user's device rows
      are gone for good. Signing in again and opening the app does not bring the device back
      (no row, no push) until the switch is turned on.
- [ ] Rotating `ECONUMO_NOTIFY_WEBPUSH_KEY` and restarting: before a device opens the app its
      row (on another device) reads "Needs to be turned on again" and no push reaches it;
      opening the app on the device (permission granted) re-enrols it silently and the row
      reads "On for this device" again.
- [ ] A device that stays inactive (signed out, expired or needing repair) for more than 90 days
      is deleted by the server and leaves the list.
- [ ] Plain-http server: with `ECONUMO_URL=http://...` the server refuses to boot while a
      push key is set; without a key Settings shows no Push notifications row (only Inbox and
      Telegram, if set), and sign-out works as usual. The same https server opened over plain
      http (not a secure context) shows the row as "Unavailable on this device" and the sheet
      as "This browser can't show notifications." with no switch.
- [ ] Desktop app: no Push notifications row, also when `ECONUMO_NOTIFY_WEBPUSH_KEY` is set
      with no https `ECONUMO_URL`: the app starts and the key is ignored.
- [ ] Telegram connected: the sheet shows Send test above Disconnect (not while Reconnect
      needed or not connected). Pressing it toasts "Test sent. It should arrive in a few seconds." and
      a message reading "This is a test notification from Econumo." arrives in the chat, also
      outside the notification hours and with the Low balance toggle off.
- [ ] Telegram connected, then the bot blocked in Telegram: Send test toasts "Telegram can't
      reach you. Check that you haven't blocked the bot."
- [ ] 📱 Push on for this device (permission granted): Send test under the switch toasts
      "Test sent…" and a "Test notification" push arrives on this device; pressed again more
      than 5 seconds later it shows a second time. No Send test while it reads "Checking…".
- [ ] Another listed device that is active has Send test in its ⋯ menu, and the push arrives on
      that device, not this one; a device that is signed out, expired or needs repair has none.
- [ ] Offline: every Send test is disabled. While a test is on its way (Telegram or push), every
      Send test stays disabled.
- [ ] 📱 On a narrow phone in German and in Russian, the channel rows' status lines and the
      sheets' device names fit without overflowing or hiding the names.
- [ ] A second Send test to the same channel or device within 5 seconds, and the 11th within 15
      minutes, toast "Too many attempts. Try again later." and send nothing.
- [ ] Boot with a leftover `ECONUMO_NOTIFY_URL` (non-empty) fails with an error naming
      `ECONUMO_NOTIFY_TELEGRAM_TOKEN`.

### Daily reminder

The reminder is opt-in (off by default). It is created by a pass that runs every 5 minutes, so
allow up to 5 minutes after the reminder hour. "Today" is the user's own day (their timezone).

- [ ] 📱 Settings → Notifications shows a "Daily reminder" switch (hint "Only on days with no new
      transactions") under "What to notify about", off for a user who never set it. Switching it
      on shows a "Remind me after" row with the hour (default 20:00 or 8 PM); tapping the row
      opens the hour picker directly. Each change is saved at once and survives a reload.
- [ ] The reminder hour is always inside the notification hours: with the range 9-22 it offers
      the hours from the start to one before the end; moving the End time to 18:00 with the hour
      at 21 shows and stores 17:00, and moving the Start time past the hour moves it up to the
      start.
- [ ] With the switch on and no channel on (Inbox off, no Telegram chat, no push device), a line
      says no channel is on yet; turning a channel on removes it. No text names a channel
      outside its own row.
- [ ] A readonly user can switch the reminder on and change its hour (the change saves), but the
      page shows "The reminder is paused while your account is read-only." directly under the Daily
      reminder switch (inside its row) and no reminder is
      ever created for them. A user whose only accounts are ones they can read but not write
      sees "The reminder is paused until you have an account you can add transactions to."
      and gets none; the line shows with the switch on, and goes once access is back.
- [ ] Changing the reminder switch or hour on one device leaves another device's Low balance
      toggle, Inbox toggle and Start/End times intact (the reminder is saved by its own
      request): on device A open the page, on device B change the End time, then on A change
      the reminder hour; reload both and B's End time is still there. Saving the Start or End
      time or a toggle keeps the reminder switch and hour.
- [ ] On a day with no transaction created by the user (or on an account they own), once the hour
      has come the user gets one reminder: a card in the Inbox (title, text, "Add transaction",
      "Dismiss"), and one message on Telegram and on each push device that is on. It is not
      sent again later the same day, after a restart, or after Dismiss.
- [ ] 📱 Add transaction on the card opens the new-transaction form (also offline: the add
      queues and sends on reconnect). Saving a transaction clears the card, and a Telegram or push
      message sent earlier stays but no further one comes.
- [ ] Dismiss removes the card for the day and no new reminder is created that day; the next day
      brings a new one. Dismiss is disabled offline.
- [ ] Nothing is sent, and no card shows, on a day with any transaction already created that day
      (including an Apple Wallet tap or a bank import adding a row, and a transaction dated
      another day but created today); the same for a transaction logged by a member on an
      account the user owns.
- [ ] Hours: nothing is created before the reminder hour or at/after the End time. A card shown
      earlier disappears from the Inbox at the End time and at the local midnight (also when a
      page was left open); a push that arrives after that is not shown.
- [ ] Moving the reminder hour later after today's reminder has been shown keeps today's reminder
      (the card stays; the hour only governs creation); the next day waits for the new hour.
      Moving the End time earlier than now closes today's card at once.
- [ ] Switching the reminder off removes today's card at once and stops Telegram and push; turning
      it on again before the hour creates nothing, and after the hour (no transaction yet) creates
      today's reminder within 5 minutes unless one was already created today.
- [ ] Turning the Inbox toggle off hides the reminder card (the Telegram and push messages still
      go).
- [ ] A user marked for deletion (Settings → Delete my data, or `user:mark-deleted`) gets no
      reminder; one who signs in again and cancels the mark gets them again. A deactivated user
      gets none.
- [ ] 📱 Telegram connected: the message reads the reminder with a link line "Open Econumo" to
      `<ECONUMO_URL>/?add=transaction&src=telegram` when `ECONUMO_URL` is an http(s) address,
      and has no link line when it is empty. Tapping the link signed in opens the new-transaction
      form once and the address bar is cleaned of `add` and `src`.
- [ ] 📱 Push: a reminder arrives as a notification with the reminder title and text; tapping it
      with the app signed in opens the new-transaction form. Signed out or with an expired
      session: the sign-in page shows first and, after signing in, the form opens. With App lock
      on, the PIN or pattern is asked first and the form opens after unlocking. A link tapped
      offline opens the form once the connection is back.
- [ ] Reminder rows are kept for 7 days after creation and then deleted by the daily purge (an
      old card is never listed anyway: a reminder is only ever shown on its own day).
- [ ] Two devices on at the same time, and a server restart at the reminder hour: still one
      reminder per day, one message per channel.

## 12c. Embedded apps (platform)

Needs `ECONUMO_URL` set as in 12a, `ECONUMO_APPS=true` (apps are off by default; every
item of 12c to 12f needs it unless it says otherwise) and a small static site serving
`/.well-known/econumo.json` (the app). Requests go straight to the API with a
session token (`login`), or with the app's own token from `issue-app-code` and
the `/oauth/token` exchange. The app UI is checked in 12d.

- [ ] `app:register Notes --app-url https://<app>` prints `client_secret: none`;
      `app:show <id>` prints `Embeddable: yes`, the origin, a `Permissions:` line with
      the manifest's list (for example `read write import`) and the "Manifest fetched"
      time; `app:list` has the ORIGIN, PERMISSIONS and FETCHED columns. An unreachable
      or invalid address fails and stores no app.
- [ ] A manifest whose `permissions` names an unknown permission (`["read", "admin"]`),
      repeats a name, has neither `read` nor `users` (`["notifications"]`), has `write` or
      `import` without `read` (`["users", "write"]`), or is missing (an old manifest with
      `"access": "write"`) is invalid: `app:register ... --app-url` fails and stores no app, and
      Install a custom app answers "This address doesn't serve a valid Econumo app."
      An installed app whose refreshed manifest becomes invalid keeps its previous copy
      and keeps working.
- [ ] 📱 Off by default: with `ECONUMO_URL` as in 12a and `ECONUMO_APPS` unset, an
      official app registered with `app:register ... --app-url` does not appear:
      no app in the sidebar or in Settings > Accounts, no Apps row in Settings, no Apps list on
      Settings > Profile > Notifications, no Apps section in the Inbox, and no
      `get-app-list` or `get-app-notification-list` request is made. Opening
      `/apps/<id>`, `/settings/apps` or `/settings/apps/<id>` goes to the home
      page. Settings > Profile > Connected apps and an MCP client (12a) work as
      before: the activity page (Profile > Security > Activity) lists the MCP
      client's requests, and its breadcrumb and back arrow lead to Profile. With `ECONUMO_URL` unset as well, the activity
      page still opens from Profile > Security and lists API tokens' requests.
- [ ] With `ECONUMO_APPS` off, `get-app-list` answers an empty list;
      `approve-app` and `issue-app-code` for an official app answer "App not
      found."; `preview-app` and `install-app` by address answer "Installing apps
      by address is not available on this server." even with
      `ECONUMO_APPS_USER_INSTALL=true`; an app token issued before answers 401
      "Invalid access token"; `/oauth/token` refuses the app's codes and refresh
      tokens (`invalid_grant`); a CORS preflight from the app's origin gets no
      `Access-Control-Allow-Origin`; the daily manifest refresh fetches nothing.
      `uninstall-app` still works.
- [ ] Turning it on: an instance that ran with apps on (official app approved,
      an app installed by address, an app notification waiting) restarted with
      `ECONUMO_APPS` unset shows nothing of them; restarted again with
      `ECONUMO_APPS=true`, the apps, their approvals, their unexpired tokens and
      the waiting notification (Inbox row and dot) are back. A notification sent
      less than a day before the switch went off and turned on again within
      that day is then delivered to the external channels; an older one is not
      (its delivery lifetime is 24 hours).
- [ ] `app:update <id> --refresh` after the app changes only its name keeps
      users' approvals (the next `issue-app-code` still returns a code); after it
      changes `permissions` (a name added or removed, `notifications` included), the
      next `issue-app-code` answers "This app needs your approval before it can open."
      and the app's existing tokens answer 401.
- [ ] `app:update <id> --app-url` on an MCP client that had no app URL keeps
      its connected apps working; `app:update <id> --redirect-uri ...` on an
      embeddable app keeps its origin among the redirect URIs; ten
      `--redirect-uri` values that leave the origin out are refused
      ("between 1 and 10 redirect_uris are required") and change nothing.
- [ ] `app:register Notes --app-url https://<app>:0443` stores the origin
      `https://<app>` (no port), and the app's CORS preflight and code exchange
      work.
- [ ] With `ECONUMO_APPS_USER_INSTALL=false`, `POST /api/v1/apps/preview-app`
      answers "Installing apps by address is not available on this server.";
      with it unset (on by default), an address on a private network (for example
      `https://192.168.1.10`) answers "Econumo couldn't load this app. Check the
      address and try again." and no request reaches that host.
- [ ] Install an app by address with `ECONUMO_APPS_USER_INSTALL=true` and get
      its token, then restart with it `false`: `get-app-list` lists only
      the official apps; `approve-app`, `issue-app-code` and `update-app` for it
      answer "App not found."; its token answers 401 "Invalid access token"; a
      CORS preflight from its origin gets no `Access-Control-Allow-Origin`;
      `/oauth/token` refuses its refresh token (`invalid_grant`). Official apps
      keep working. `uninstall-app` still removes it. Set it `true` again
      instead: the app, its approval and its token work again.
- [ ] With `ECONUMO_APPS_ALLOW_HTTP` unset, the Install a custom app popup shows the
      placeholder `https://app.example.com` and the hint "Install only apps you
      trust."; `preview-app` with `http://192.168.1.10:8080` answers a 400 on the
      `url` field and no request reaches that host; `https://192.168.1.10`
      answers "Econumo couldn't load this app. Check the address and try again.".
- [ ] With `ECONUMO_APPS_ALLOW_HTTP=true` (and `ECONUMO_URL=http://localhost:<port>`,
      browser at that address), the field shows the placeholder
      `http://nas.local:8080` (a host name, never an IP address) and the hint adds "This server also accepts http
      and local network addresses."; an app served at `http://127.0.0.1:<port>`
      previews (its address shown), installs, opens in its frame, signs in, and
      its menu shows the address and Check for updates; uninstall removes it.
      Its manifest may name an `http://` website. A manifest that redirects to
      another host still answers "Econumo couldn't load this app.".
- [ ] Install an app at an http or private address with
      `ECONUMO_APPS_ALLOW_HTTP=true`, then restart with it unset: the app is
      gone from Settings > Apps and the sidebar, its token answers 401 "Invalid
      access token", its origin gets no CORS answer and the daily refresh skips
      it; official apps and https apps on public addresses keep working.
      Restart with it `true` again: the app, its approval and its token work
      again.
- [ ] With `ECONUMO_URL=https://...`, an app at `http://192.168.x.x` installs but
      its frame stays blank (the browser blocks mixed content); with Econumo at
      `http://192.168.x.x` Settings shows no Apps at all, with or without the
      switch.
- [ ] With `ECONUMO_APPS_USER_INSTALL=true`, the 51st app a user installs by
      address answers "You have reached the limit of installed apps. Uninstall
      one to add another." and is not stored.
- [ ] The app routes (`get-app-list`, `issue-app-code`, `approve-app`,
      `set-app-permissions`, ...) called with a personal access token or an OAuth token
      answer 401 "Invalid access token".
- [ ] The five routes an app calls answer 401 "Invalid access token" to anything but an
      embedded app's own token: `POST /api/v1/apps/set-app-launcher` with
      `{"text": "x"}` and a session token (`login`), a full personal API token, an MCP
      client's token, or a `read` token from 12a; the same for `send-app-notification`,
      `clear-app-notification`, `ask-ai` (`{"prompt": "x"}`) and `make-ai-decision`. The
      app's own token gets 200 on `set-app-launcher`.
- [ ] The code exchange answers `"scope": "app"`. After the user approves the app again
      (uninstall, install and Allow), the token from before answers 401 "Invalid access
      token" and its refresh token is refused at `/oauth/token` (`invalid_grant`).
- [ ] A code from `issue-app-code` taken before `uninstall-app` is refused at
      `/oauth/token` afterwards: `invalid_grant` for an official app,
      `invalid_client` for an app installed by address (its client is gone).
      The app's earlier tokens answer 401.
- [ ] The token of an app granted every permission but `ai` (`"permissions": ["read", "write",
      "import", "notifications"]`, notifications switched on at approval) answers 401 on
      `user/update-password`,
      `user/get-session-list`, `connection/generate-invite`,
      `import/suggest-match-text`, `import/classify-rows`,
      `transaction/suggest-import-columns`, `transaction/read-statement`,
      `notification/add-channel-device`, `notification/update-reminder`,
      `onboarding/turn-on-reminder`, `notification/dismiss-notification`,
      `apps/get-app-notification-list`, `apps/set-app-permissions` and `/mcp`, and 200 on
      `transaction/create-transaction`, `budget/create-comment`,
      `connection/get-connection-list`, `import/import-queued-event`,
      `apps/send-app-notification` and `clear-app-notification`; with an `Origin` header
      other than the app's origin it answers 401 everywhere; for a user whose trial lapsed
      its writes answer 402, except `set-app-launcher` and the two notification routes (an
      AI app's `ask-ai` and `make-ai-decision` answer 402 too, see 12g). A
      request with an app token and an `X-Timezone` header, admitted or refused, leaves
      the user's stored timezone unchanged.
- [ ] A read-only app (`"permissions": ["read"]`): the approval screen lists only "Read
      your data", with no "It can't change anything." line; its token gets 200 on
      `budget/get-budget-list`, `budget/get-budget`, `budget/get-budget-plan`,
      `report/get-flow-report`, `report/get-net-worth-report`,
      `connection/get-connection-list` and `set-app-launcher`, and 401 "Invalid access
      token" on `transaction/create-transaction`, `budget/create-comment`,
      `transaction/import-transaction-list` and `import/import-queued-event`.
- [ ] 📱 A people-only app (`"permissions": ["users"]`): the approval screen lists only "See
      your profile and connected people", with no "It can't change anything." line; its token gets 200
      on `user/get-user-data`, `connection/get-connection-list` (the connected people, each
      with an empty `sharedAccounts` even when an account is shared) and `set-app-launcher`,
      and 401 "Invalid access token" on `account/get-account-list`, `budget/get-budget-list`,
      `transaction/get-transaction-list`, `user/get-option-list` and
      `transaction/create-transaction`. `init.permissions` is `["users"]`. When the app's
      manifest changes from `["read"]` to `["users"]`, a refresh asks every user to approve
      again.
- [ ] An import-only app (`"permissions": ["read", "import"]`): its token imports a CSV
      file with `transaction/import-transaction-list` (200, the rows appear; an account the
      file names and the user does not have is made in their first visible folder that does
      not hold only apps, or in "General", shown again or made, when there is none; a name of
      two letters is refused for its rows and leaves no new or shown folder) and imports a
      queued bank transaction with `import/import-queued-event` (200; queue one first as in
      5a: ingest a tap for an unmapped card with `import/ingest-apple-wallet-event`, and take
      its `linkId` from `import/get-queued-event-list`), and answers 401
      "Invalid access token" on `transaction/create-transaction`,
      `transaction/update-transaction` and `budget/create-comment`.
- [ ] An app token changes no structure, whatever its permissions: 401 on `tag/create-tag`,
      `category/create-category`, `payee/create-payee`, `label/create-label`,
      `account/create-account`, `budget/create-budget`, `budget/set-limit`,
      `currency/create-currency`, `debt/create-debt`,
      `recurring/post-recurring-transaction`, `user/update-name`,
      `import/create-rule`, `import/skip-queued-event` and
      `import/accept-suggestion`. A personal API token calling `tag/create-tag`
      is listed on the Activity page as "Tag: added", not "Request: sent".
- [ ] A CORS preflight to `/api/v1/...` from the app's origin is answered with
      that origin reflected (and `Vary: Origin`); from any other origin it is
      not; an origin listed in `ECONUMO_CORS_ALLOW_ORIGIN` behaves as before. A
      newly registered app's origin is answered within about a minute.
- [ ] `user:change-password` and `user:deactivate` from the CLI revoke the
      user's connected apps (MCP clients included; they did not before) and
      clear app approvals: the next `issue-app-code` answers "This app needs
      your approval before it can open."
- [ ] User deletion and apps: a user who approved an official app and installed
      another by address, with the app's token in hand, is marked
      (`user:mark-deleted`): the app's token gets "Invalid access token" and its
      refresh token is refused at `/oauth/token`; a sign-in cancels the mark and
      the next `issue-app-code` answers "This app needs your approval before it
      can open." Marked again and wiped (`user:delete`): `app:list` no longer
      shows the app installed by address, the official app is still there, and
      another user's approval of the official app still opens it (`issue-app-code`
      returns a code).
- [ ] `revoke-connected-app` on a grant of an embeddable app also clears that
      user's approval: the next `issue-app-code` for the app answers "This app
      needs your approval before it can open." Revoking an ordinary MCP
      client's grant behaves as before.
- [ ] 📱 `app:install <id>` on an official app asking `read write`, with two users, prints
      "Installed for 2 user(s): <origin>, permissions read write, granted read write." and
      "They open it with no consent screen. Users who already had it, or uninstalled it, keep it
      as it was; users created later install it themselves."; both users open it from the
      sidebar with no approval screen, and its settings popup lists the permissions and says
      nothing about who installed it. A user created afterwards finds it under "Available apps"
      (and in Getting started's Apps step) and approves it after Install; running the command
      again prints "Installed for 1 user(s)" and gives it to that user. `app:list` has no FOR
      EVERYONE column and `app:show` no "Installed for everyone" line; `app:preinstall` and
      `--off` no longer exist.
- [ ] `app:install <id> --notifications` on an app whose manifest does not list
      `notifications` is refused ("--notifications: the app's manifest does not ask to send
      notifications"); on one that lists it, the output's "granted" list includes
      `notifications` and the popup shows "Allow notifications" switched on, with "Alerts",
      "Badge" and "Status text" on under it. Without the flag the command also prints "The app asks
      to send notifications; without --notifications it may not.", the app opens, the popup
      shows "Allow notifications" off with no switches under it, and
      `send-app-notification` answers 400 `authserver.app_notifications_not_approved`.
      The user can switch it on in the popup; the app can then send. `app:install` on an app installed by
      address, or on an MCP client with no app URL, is refused; `make-global` of an app
      installed by address does not install it for anyone.
- [ ] After `app:install`: a user who uninstalls the app keeps it uninstalled, also when the
      command runs again; Install puts it back needing the user's approval.
      `revoke-connected-app`, `app:disconnect <id> --user <email>` and `user:change-password`
      leave that user needing to approve again (a re-run does not approve it for them), while
      the other users still open it with no screen. A deactivated user, or one marked for
      deletion, gets nothing.
- [ ] After `app:install`: an app refresh that changes its permissions, or `app:disconnect <id>`,
      keeps the app in every user's sidebar and shows each of them the approval screen on the
      next open. A refresh that changes only the name changes nothing. With `ECONUMO_APPS` off
      the command warns.
- [ ] Upgrading an instance where `app:preinstall` was run: every active user who had the app
      from it keeps it and opens it with no approval screen, with the same notifications and AI
      grants; `oauth_apps.preinstalled_at` is cleared. Users who opened it before keep their
      approval as it was.
- [ ] 📱 An app whose manifest has `"issuers": ["https://other.example"]` (not this
      server's `ECONUMO_URL`): Install a custom app with its address shows "This app isn't
      available on this server." and stores nothing; `app:register X --app-url <app>` and
      `app:install` on it are refused ("the app's manifest does not list this server among its issuers"). The same app
      with `issuers` listing this server installs, opens and signs in as usual. A manifest
      with `issuers: []`, a path, a `*` or a duplicate entry is refused as invalid.
- [ ] 📱 An installed, approved app whose refreshed manifest (`app:update <id> --refresh`)
      drops this server from `issuers`: the command stores it and exits with an error
      saying users cannot open it; `app:show` marks the Issuers line "(not this server:
      users cannot open it)". The app stays in the sidebar and Settings > Apps, opening it
      shows "This app doesn't work with this server. Its developer limits it to other
      Econumo servers." and no frame, its old token answers 401 "Invalid access token",
      and its notifications are not delivered. A refresh that lists the server again opens
      it with no new approval screen and its pending notifications go out.
- [ ] App data deletion on uninstall: an app whose manifest has `dataDeletion` (Checklists
      declares it), opened once so it signed the user in, with some data in it (a checklist).
      Uninstall it: within seconds the app's server gets a `POST` to its `dataDeletion` path
      with `{"econumo": 1, "type": "delete-user-data", "issuer", "clientId", "token"}`,
      confirms it at `/oauth/app-data-deletion` (200 with the user's id, the app's origin and
      `"reason": "uninstalled"`), deletes the user's data and answers 2xx. Install and approve
      it again: it opens empty, as a new user. The server log shows "app data deletion
      delivered" with the deletion and client ids, and no token, URL or user id.
- [ ] 📱 App data deletion, app unreachable: stop the app's server, uninstall it, Install and
      approve it again, and open it: the app's page shows "This app is still deleting your
      earlier data. Try again in a few minutes." with Try again, and no frame. Start the app's
      server; after the next attempt (1 minute after the first failure, then 5, 30 minutes…)
      Try again opens the app, which signs in as a new user.
- [ ] App data deletion, who is asked: an official app installed with `app:install` and never
      opened, an app without `dataDeletion`, and an app whose access was only taken away but
      that stays installed (revoked under Connected apps, `app:disconnect`,
      `user:change-password`, a permission switched off) get no request; neither does an app
      removed by `app:delete`. Uninstalling an app already uninstalled sends nothing more.
- [ ] App data deletion on account deletion: a user who opened two apps with `dataDeletion` (an
      official one and one installed by address) and uninstalled neither is marked
      (`user:mark-deleted`): no request is sent. After `user:delete` both apps get a request
      within about 30 seconds and their confirmations answer `"reason": "user_deleted"`.
- [ ] App data deletion, the confirmation route: with a request in flight, a confirmation with
      another app's `client_id`, with the fields in the query string instead of the form body,
      or with the token of an attempt that already ended answers 400 `{"error":"invalid_request"}`;
      an app that answers 2xx without confirming gets the request again later. The 61st call
      from one address within a minute answers 429 `{"error":"temporarily_unavailable"}` with
      `Retry-After`. With `ECONUMO_APPS` off, an uninstall from Connected apps sends nothing until
      apps are on again.

## 12d. Embedded apps (shell)

Same setup as 12c, plus one official app (`app:register ... --app-url`) whose
page uses the reference client `docs/apps/econumo-app.js` (guide
`docs/apps.md`) and can send `route`, `navigate` and `launcher`. A second app
served from another origin is installed by address. Open Econumo at the
`ECONUMO_URL` address itself. With `ECONUMO_URL` unset (or `ECONUMO_APPS` off)
there is no app in the sidebar and no Apps row in Settings, and
`/apps/<id>` and `/settings/apps` go to the home page.

- [ ] 📱 Opened at the `ECONUMO_URL` address, the apps appear (sidebar,
      Settings > Apps). Opened at another address of the same instance (a LAN
      address or IP, or `pnpm dev` on :9000), Settings has no Apps row, the
      sidebar lists no app, no `get-app-list` request is made, and
      `/apps/<id>` shows "Apps aren't available on this server."

- [ ] 📱 An official app is opt-in: a new user does not have it until they install it from
      Getting started's Apps step or Settings > Apps > "Available apps"; `app:install` gives it to
      the users who exist when it runs, with no action from them. An installed app shows in its folder among
      the accounts: on a desktop as a row, on a phone as a tile, and in the collapsed rail as an
      icon in the same order, with no separator. Logos are shown, or the app's
      icon when it has none. Opening `/apps/<id>` of an official app the user has not installed
      shows "This app isn't installed. Install it to open it." with Install.
- [ ] Upgrading an instance from a release before official apps became opt-in: every existing
      user keeps every official app they had in the sidebar (they approve it on the next open as
      before); a user created after the upgrade sees it under "Available apps" only.
- [ ] 📱 First install: a user with accounts and no app installs Checklists: a group "Apps" (in the
      user's language) with the app appears after the last folder, without a reload, and no folder is
      added in Settings > Accounts. Every later app goes to that group too, also when Checklists stands
      in a folder. The group can be folded but not renamed, hidden or deleted.
- [ ] Move Checklists into a folder "Tools" and delete "Tools": Checklists moves to the first other
      visible folder. Hide a folder that holds an app: the app leaves the sidebar and the phone's app
      menu but stays in Settings > Apps.
- [ ] Uninstall an official app that stands in a folder and install it again: it is back at its old
      place (after that folder was deleted, in the one that took its rows). One that stood in the group
      "Apps" comes back there.
- [ ] Upgrading an installation that already has apps: each user's apps stand in the group "Apps" after
      the account folders, in the order they had before (also one set by dragging); no folder is added,
      and accounts keep their folders and order.
- [ ] 📱 The first tap shows the approval screen in place of the app (never over
      it): "Open an app in Econumo", the logo, the name, "Official", the
      description and an "Access" list with one grey row per permission the manifest
      lists, in this order: "Read your data" with the hint "It will see your accounts,
      transactions, budgets, ... and who you share accounts with."; for `write`, "Add and
      change transactions" with the hint "It will be able to add, change and delete
      transactions and comment on budgets. It can't edit your accounts, categories or
      budgets, or change your settings."; for `import`, "Import data" with the hint "It will
      be able to import files and bank transactions. An import can add accounts,
      categories, payees, tags and labels."; for `notifications`, one row "Send you
      notifications" with the hint "Notifications from this app reach you the same way as
      Econumo's own.", "Optional" and a switch, on; for `ai` (official apps only), "Use AI with
      your data" with the hint "It will be able to send your data, including amounts and
      transaction descriptions, to the AI provider.", "Optional" and a switch, on. No
      "It can't change anything." line appears under the list, whatever it lists.
      An app installed by address shows "From
      <host>" and "Installed by its address. Econumo doesn't check what this app
      does." instead of "Official".
- [ ] Allow is disabled for about half a second after the approval screen
      appears (or until you move the mouse or press a key), and again after the
      window loses focus until it is focused again; Not now works at once.
- [ ] 📱 Allow opens the app in the page; Not now returns to the page you came
      from (the home list when the app was opened directly), in one press even
      when the app had moved between its own pages before it asked again.
- [ ] After `app:update <id> --refresh` with a changed `permissions` list in the
      manifest, the next tap on the app (or the open app's next sign-in)
      shows the approval screen again with the new permission rows. A manifest
      that changes while the approval screen is open makes Allow answer "This app
      changed since you looked at it" on that screen (never in the settings popup),
      with the new permission rows shown; a second Allow approves it.
- [ ] 📱 Text the app sends with `launcher` (or stores with `set-app-launcher`) appears on
      the second line of its sidebar row (on a phone under the tile name; in the collapsed
      rail in the icon's tooltip), cut to 40 characters, only for an app allowed to notify
      with "Status text" on in its settings popup. Turning "Status text" or "Allow
      notifications" off hides it at once, on every device after the next list refresh;
      turning it back on shows the same text again. An app that does not ask for
      `notifications` shows no text there. An app that is not allowed yet shows "Action
      required" there instead of its own text.
- [ ] 📱 The app page's header shows the app's logo, its name and a gear on
      the right. On a phone or tablet the name has a small down arrow and opens a
      menu; there is no Back arrow in this header. On a desktop the name is plain text.
- [ ] 📱 Phone, the menu on the app's name: "Econumo" (with the three gold rings), then the installed apps in
      the order of the home list (none from a hidden folder, except the open one), the open one highlighted. "Econumo" goes to the
      home list (to the menu while Getting started is not finished) in one step from
      any page of the app. Another app opens that app. The open app: from an inner
      page (with Checklists: inside a checklist) it goes to the app's first page (the
      list of checklists) without reloading the app; on the first page nothing
      changes, and one Back still leaves the app. A tap outside the menu closes it. The menu also works while the app is
      loading, on the approval screen, on a notice ("The app couldn't be opened.") and
      for an app that is not installed; for an unknown address the name is "Apps".
- [ ] 📱 Phone: from a checklist opened from the list, the app's own "<", the browser's
      Back, Android's Back and the edge swipe of the iPhone home-screen app go to the
      list.
- [ ] 📱 iPhone home-screen app: in an app, tap a text field so the keyboard
      opens, then choose "Econumo" in the menu on the app's name. The home list fills the
      screen as before: its top row sits below the status bar, and the footer
      (Settings, reports, sync) sits at the bottom edge with no empty band
      below it. Repeat with the keyboard closed, and after switching
      away from Econumo and back.
- [ ] 📱 iPhone home-screen app, with an account list longer than the screen and
      an app whose tile shows the notification dot: open the app, choose "Econumo" in the menu on its name, and
      scroll the home list to the end. The list stops with the footer at the
      bottom edge; the window never scrolls past the footer into an empty band.
- [ ] 📱 The gear opens the app's settings popup over the app, without leaving it
      (the address gains `settings=1`; on a phone the popup is a full-screen
      page). Move inside the app first (so `?p=` changes), then close the popup
      with its X, Escape, a tap outside it (desktop), and (opened again) the
      browser's or phone's Back: each time you are back in the app on the same
      inner page, the app is not reloaded (no loader, what you typed in it is
      still there), and Back after closing never reopens the popup. (The one exception:
      a popup closed with a different set of granted permissions than it opened with
      restarts the app; switched on and back off restarts nothing. See below.) When the
      app changed its own page while the popup was open, the address keeps the
      old `?p=` until the popup is gone; closing it any way (X, Escape, Close,
      Cancel, Save, Back) keeps the app on its new page without reloading or
      moving it, and the next Back steps through the app's pages as if the popup
      had never been there. The popup has no Open and no Uninstall. When the app shows its
      approval screen because its approval was lost (also while the popup is open), the
      popup has no Allow and no Not now, only the app's card, description and Close;
      closing it shows the approval screen on the app's page, and one Allow there opens
      the app again.
- [ ] 📱 The app's own navigation updates `?p=` in the address bar without
      reloading the app, and browser Back and Forward step through the app's
      pages. A report of the page the app is already on adds no history entry.
      A link to `/apps/<id>?p=/x` opened while signed out lands on that
      app page, at `/x`, after sign-in. An app link left in a tab whose session
      expired or was signed out in that tab returns there only for the same
      user: another account signing in in that tab lands on the home page.
- [ ] An app's `navigate` to `/budget` opens the Budget; `navigate` to
      `/settings/profile/sessions` (or any page outside home, an account,
      Budget, Plan, Reports and Inbox) does nothing.
- [ ] 📱 Settings > Apps looks like Settings > Categories: its only toolbar button
      is "Install a custom app" (only while installing by address is on), placed
      like Categories' Create: a + icon in the phone header, a labelled button
      under the desktop title (no Activity); then the info card, then plain rows with
      the logo on the left (no drag grip), the name with "Official" in small grey
      text (not bold) on official apps, the description below it (nothing marks an
      app that is not allowed yet), and on a desktop the same 3-dots button on the
      right as a category row (no chevron). The installed apps
      are in the sidebar's order, those in hidden folders included; the info card says that a
      press and hold moves a row in the menu, as the one in Settings > Accounts does.
- [ ] 📱 An installed app that still waits for the user's consent (an official
      app installed but not allowed, or one whose approval was taken away) has
      a dot on its logo in the sidebar and "Action required" under its name in
      place of the app's own text (below the name on a phone tile, in the
      tooltip on the collapsed rail); allowing it removes both.
- [ ] 📱 The row menu works like a category's: on a desktop a click on the row or
      its 3 dots opens the menu; on a phone there is no 3-dots button and a tap on
      the row opens a sheet titled with the app's name. Its items, in this order and
      only where they apply: Settings (every app, allowed or not: opens the settings
      popup, which never asks for approval), Check for updates (apps installed
      by address; it reports "Checked for updates."), and Uninstall in red, last.
      There is no Open and no Allow, also for an app not allowed yet or changed:
      it is allowed only on its own page. Offline, Check for updates and Uninstall
      are greyed out; Settings still opens the popup.
- [ ] 📱 Uninstall from the row menu asks first ("<name> will lose access to your
      Econumo data and leave the menu.", Cancel / Uninstall; for an app whose manifest has
      `dataDeletion`, followed by "<name> will also be asked to delete the data it keeps about
      you.", also in Connected apps' Uninstall dialog, and not for an app without it), then the row
      disappears and you stay on Settings > Apps; while it runs the item is greyed
      out, so it cannot be sent twice. It works in every state: allowed, not allowed
      yet, changed, and an app on Econumo's own address. Offline, the dialog's
      Uninstall is greyed out (Cancel still closes it).
- [ ] 📱 Settings opens that app's settings popup over the list (a
      full-screen page on a phone, a dialog on a desktop); the address becomes
      `/settings/apps/<id>`. The X, Escape, a tap outside and Back close it and
      the address returns to `/settings/apps`; Back once more leaves Settings >
      Apps (it does not reopen the popup). Opening `/settings/apps/<id>` from a
      link (the Notifications page's Apps list, a bookmark) shows the list with
      the popup open; closing it leaves `/settings/apps`. Reached from
      Settings > Apps, the phone's back arrow still returns to Settings after a
      popup was opened and closed.
- [ ] 📱 An official app the user has not installed, or uninstalled, is listed under
      "Available apps" with Install; Install brings its launcher, and the next tap asks for
      approval.
- [ ] 📱 Install a custom app opens one popup (a full-screen page on a phone, a
      dialog on a desktop, titled "INSTALL A CUSTOM APP"); the page itself has no
      address field. Step 1: the App address field, focused, the hint "Install only
      apps you trust.", and Cancel / Continue in the footer; Continue is greyed out
      while the field is empty or the preview loads, and Enter works like
      Continue. A refused address shows the message under the field. An address
      already installed shows "This app is already installed." and Open takes
      Continue's place in the footer (it opens that app); editing the address
      brings Continue back. Step 2, in the same popup: the card with the app's logo and name, the
      "App address" row with the previewed address, the description and the
      access list, and Not now / Install in the footer (Install's half-second
      protection applies). Not now returns to step 1 with the address still in
      the field; the X and Escape close the popup. Install opens the app, which
      can call the Econumo API at once (no CORS refusal in the browser console
      for its first calls); a refusal (for example too many apps) stays on step 2
      under the facts. With `ECONUMO_APPS_USER_INSTALL=false` the button is gone.
- [ ] 📱 On a read-only account the Install a custom app button is greyed out and
      "Installing a custom app isn't available on a read-only account." shows once under
      the info card; the official apps' Install (in "Available apps", on an app's page and in
      Getting started) still works, and the app then asks for approval as usual. `install-app`
      with a `url` from a read-only account answers 402. Offline the buttons are greyed out.
- [ ] 📱 An official app whose manifest does not list this server is not offered under
      "Available apps" or in Getting started to a user who has not installed it; its
      `/apps/<id>` page shows "This app doesn't work with this server. …" with no Install.
- [ ] Install a custom app with the address of an official app the user has not installed shows
      its approval step like any address, with the server's stored copy of the app (its name and
      permissions as of the last refresh, even when the live manifest changed since); Install then
      puts the official app (not a second copy) in the sidebar, already approved. For an official app the user has, the same address
      shows "This app is already installed." with Open.
- [ ] Uninstall (in the Settings > Apps row menu or in Connected apps) of an app
      installed by address removes it from the sidebar, Settings > Apps and
      Connected apps; opening its `/apps/<id>` link afterwards shows "This app
      isn't installed."
- [ ] 📱 The app's settings popup looks like Edit account: an "App settings" title (a
      full-screen page on a phone), a card with the app's logo, name and, for an
      official app, "Official" in small grey text; for an app installed by address
      a grey "App address" row under the card with its full address
      (`https://...`, selectable, wrapping on a phone, not editable; official apps
      have no such row), the description, an "Access" list of the permissions the app
      asks for except notifications (grey rows with their hints as on the approval screen;
      "Use AI with your data" with "Optional" and a switch), and, for an app that asks to
      notify, a "Notifications" section below it: one grey card with "Allow notifications"
      and a switch and, only while it is on, "Alerts" ("Reach you the same way as Econumo's
      own notifications."), "Badge" ("A dot on the app's icon while it has notifications
      waiting.") and "Status text" ("A short line the app shows under its name in the
      menu."), each with a switch. The footer is a single Close. There is no Open, Uninstall or Check for
      updates in the popup, no frame of the app and no Activity section.
- [ ] 📱 MCP connector in the popup: for an approved app whose manifest has `"mcp": "/mcp"`
      (Checklists), an "MCP connector" section below Notifications shows the app's address plus
      `/mcp` in full (a long one wraps, nothing scrolls sideways at 320 px) and
      nothing else but a copy icon on the right, without text ("Copy address" on hover). It
      puts the address on the clipboard and turns into a check mark ("Address copied"), offline
      too. There is no switch. The section is there for an official app with or without a
      client secret and for one installed by address, and absent for an app without `mcp`, one
      installed from a plain `http://` address on the local network and one not approved yet.
- [ ] 📱 Connecting an assistant to an app: add the copied address to an MCP client. The approval
      page is headed "Connect an assistant to Checklists" and shows the assistant's name, "wants
      to use Checklists as you.", "It can do what Checklists offers to AI assistants, which can
      include changing, sharing and deleting." and "It can't use Econumo itself, but it sees what
      Checklists shows. Checklists can use from Econumo:" with the permissions granted to the
      app (one switched off in its settings is missing), and not "It will be able to read and
      change your data.". Right below "wants to use Checklists as you.": "The assistant chose this
      name itself. Econumo doesn't verify it; check the address below." (a loopback client: without
      "check the address below"), and nowhere "Registered by the app itself". Allow connects it and
      its tools work on the user's data in the app. A read-only account can do this too.
- [ ] 📱 The same with an app the user has not opened or not approved: the page shows "Open
      Checklists in Econumo first, then connect the assistant again." and "Open Checklists",
      which goes to the app; there is no Allow or Deny and nothing is sent to the assistant.
      After opening the app, connecting again shows the approval page. If the app is uninstalled
      in another tab while the approval page is open, Allow connects nothing and the page
      changes to this state. If it is uninstalled, installed and opened again there, Allow
      connects nothing either: the page shows the permissions as they are now and "Checklists
      has changed since you opened this page. Check again what it can use.", Allow is grey for
      a moment, and pressing it then connects. Changing the language on the page greys Allow
      out for a moment too.
- [ ] 📱 The same with an app installed by address (`"mcp": "/mcp"` in its manifest, no secret): the
      approval page shows "From notes.example.test" (the app's host) under "Connect an assistant
      to …", also while it asks to open the app first; an official app shows no such line. After
      Allow the assistant's tools work. A second user who installed the same address connects
      an assistant of their own and reaches only their own data; for a user who did not install
      it the page shows "This app sent an invalid request", as for an unknown address.
      If the app is uninstalled in another tab while the approval page is open, Allow connects
      nothing and sends an `invalid_target` error back to the assistant, on a read-only account too
      (not "Read-only access").
      Uninstalling the app refuses the assistant's next call. With `ECONUMO_APPS_USER_INSTALL`
      off the calls are refused too, and work again without a new sign-in once it is back on
      (within the token's hour).
- [ ] Uninstalling the app (or `app:disconnect <id>`) disconnects the assistants connected to it
      at once: their rows leave Connected apps, the next tool call is refused, and installing the
      app again does not bring them back. The assistant's own Econumo connection stays. Changing
      or removing `mcp` in the manifest (`app:update <id> --refresh`) disconnects them too, while
      the app itself keeps opening with no approval screen.
- [ ] A token issued for the app answers 401 "Invalid access token" on Econumo's `/mcp` and on
      every REST route, and `/oauth/introspect` with another app's credentials, or with another
      address as `resource`, answers `{"active":false}` for it. With only `token` and the app's own
      address as `resource` it answers the user for an app without a secret, and 401
      `invalid_client` for an app with one; without `resource` and credentials it answers 400
      `invalid_request`.
- [ ] 📱 Every switch in the popup (Use AI with your data, Allow notifications, Alerts,
      Badge, Status text) saves at once (there is no Save): while one saves they are greyed out; offline and until the apps list has been refreshed it
      is greyed out too; a failed save shows "Couldn't save. Try again." and the switch
      turns back.
- [ ] 📱 An optional permission switched off at approval, switched on later: approve an app
      listing `notifications` after switching it off; it opens, and its
      `send-app-notification` answers 400 "This app isn't approved to send notifications.".
      Open the gear, switch "Allow notifications" on: "Alerts", "Badge" and "Status text"
      appear under it, all on, and a reopened popup shows the same. Close the popup: the app reloads in its frame (a loader, then
      the page it was on) and its new `init` carries `permissions` with `notifications`; a send from the
      token it held before now answers 200 and shows in the Inbox. Switching "Allow
      notifications" off again hides the three switches, removes the app's notices from the Inbox and the dot, and the next send answers 400
      again. Switching it on and back off before closing the popup reloads nothing; a
      switch changed in Settings > Apps in another tab reloads the open app there too,
      at once, or, if that app's popup is open there, only when it closes.
      No approval screen shows at any point, and Settings > Profile > Connected
      apps keeps the app's entry.
- [ ] 📱 With every notification switch on, turning "Badge" off keeps the app's
      notifications (they still reach you, no dot); turning "Alerts" off as well keeps the
      permission while "Status text" is on (sends answer 200, the launcher text shows);
      turning "Status text" off as well turns "Allow notifications" off and withdraws the
      permission: the app's notices go, and its sends answer 400 "This app isn't approved to
      send notifications.".
- [ ] 📱 For an app not allowed yet (or one whose approval was taken away) the popup
      never asks for approval: it shows the app's card, the description and a single
      Close at the bottom. There is no Allow, no Not now, no "Access" list, no
      notification switches, no Open, no Uninstall and no "Open an app in Econumo" heading.
      An app installed by address shows its "App address" row here too, once (no
      "From <host>" line). Close, the X, Escape and Back close the popup and approve
      nothing; the approval screen shows only when the app itself is opened (from
      the sidebar). An approval lost while the popup is open
      replaces its settings with this state; an approval given meanwhile (another
      tab) turns it into the settings above.
      Until the app list has been checked with the server the popup shows a
      loader (never Open); when the server answers that check with an error (a 500) it
      shows "Your apps couldn't be loaded." and Try again, still without Open; when it
      does not answer at all (the browser online), neither that text nor Open shows. An app not allowed yet
      whose address is Econumo's own shows "This app can't be opened: it uses
      Econumo's own address." and no Allow and no Uninstall (it is uninstalled
      from the row menu).
- [ ] With an app that saves its data open, change something in it, reload the page 10 times,
      then go offline and reload once more: the app opens every time and offline shows the
      latest data, not what it had before the change.
- [ ] 📱 Offline, an app opened before on this device that saved its data opens from
      it, readable, with the line "Offline. Saved … ago. You can read but not change
      anything." above it; an app never opened here, or one that never saved, shows the
      offline notice and no app;
      an app already open when the connection drops stays as it was (same page,
      nothing reloads) under the offline notice, which goes away when the
      connection is back. The
      settings popup shows the offline notice with the switches
      disabled (Close still closes it); the sidebar still lists the launchers with their logos.
- [ ] A read-only (lapsed trial) account can approve and open apps, and switch an
      app's notification switches in its popup; the approval screen of an app that
      lists `write` or `import` adds "Your account is read-only, so this app can't
      change anything for now." Install by address is disabled there, with
      "Installing a custom app isn't available on a read-only account."; the Install
      of an official app under "Available apps" and on an uninstalled app's page
      works.
- [ ] 📱 With the app lock on, locking the app hides the open app; unlocking
      loads it again.
- [ ] In a new browser profile, sign in and load an installed app's address
      (`/apps/<id>`) directly, 10 times, each time in a new profile: the app opens
      every time, never "The app couldn't be opened."
- [ ] 📱 Signing out (or into another account) in another tab replaces an open
      app with "You signed in or out in another tab." and Reload, and the
      notice stays: after a minute or more (the list's refresh) the app does
      not come back by itself, for the old or the new account. The same
      happens on an app's approval screen and in the app's settings popup.
      With the app lock set up, the tab reloads instead, as it does for other
      pages.
- [ ] Opening an app's own page directly in a browser tab, outside Econumo,
      shows the app's "open this inside Econumo" state (the reference client's
      `init` rejects with `not_in_econumo`).
- [ ] An app page that never answers shows "The app didn't respond." with Try
      again after about 10 seconds (for an app with `offline: true` online, only after
      the reset below); Try again starts it over. The same happens
      about 10 seconds after an open app's frame goes to a page that never
      answers (for example a server error page after the app reloaded itself).
- [ ] An open app stays open when a later refresh of the apps list fails (for
      example a short network drop); an app page whose list never loaded because the
      server answered with an error (a 500) shows "Your apps couldn't be loaded." with
      Try again (no answer at all is the offline case below).

The next items need an app with `"offline": true` in its manifest that keeps its code with a
service worker and serves the reset page (`docs/apps.md`, "Keeping the app's code in the
browser"), for example Checklists from `econumo-apps` as a production build. Open it twice
first, so its code comes from the worker. DevTools > Application shows the app origin's
service workers and Cache Storage.

- [ ] 📱 Reset app: the app's settings popup ends with a "Reset app" row, pressed as a
      whole, with a reset icon on the right and the hint
      "Downloads the app again. Unsaved changes are lost." in it, only for an allowed app with `offline: true`
      (not for an app without it, not for an app not allowed yet). The data the app
      saved on this device is deleted too. It is greyed out offline, and also while Econumo's server does not answer
      with the browser online. Pressed over the app, the app goes away at once, "The app was reset." shows,
      and once the popup is closed the app loads again at the page it was on and works.
      With a permission switched in the same popup, the app starts once, after the popup
      closes, with the new permission. From Settings > Apps the same button shows the same
      message and opens nothing. Over the app the worker and cache come back with the app's
      reopen; from Settings > Apps only with the app's next open.
- [ ] An app that never starts repairs itself: put a build into the app's cache that
      never says `ready` (or posts `failed`): in DevTools > Application > Cache Storage
      replace the cached app page, or run the browser check in econumo-apps'
      `run-app-in-local-econumo` skill, which does it for you. Opening the app shows the
      loader for about 10 seconds, then the app opens from the network, working, with no
      notice. A cached page that reloads itself every few seconds is repaired the same way
      after about 20 seconds. When it
      breaks a second time in the same visit the notice shows ("The app didn't respond." or
      "The app couldn't be opened."), and Try again resets once more and opens the app's
      first page.
- [ ] 📱 Reset failure: with the app's server stopped, Reset app over the app shows "Could
      not reset the app. Check your connection and try again." after about 10 seconds: in
      the popup as text alone, and in the app's place (behind the popup, then once it is
      closed) with Try again and Open anyway (both greyed out offline). Open anyway opens the app with the
      code the browser holds; the reset is still owed. With the server started again, the
      next open (or Try again) runs the reset first, then the app opens working. A tab
      closed during a reset finishes it on the app's next open.
- [ ] A reset page that loads but never answers stops delaying the app: serve the reset
      page with `Content-Security-Policy: frame-ancestors 'none'` (the app itself unchanged)
      and press Reset app: "Could not reset the app" shows after about 10 seconds. The next
      two opens of the app (online) each show the loader for about 10 seconds, then the same
      notice; the third open and every one after it shows the app at once, without the
      loader or the notice. Reset app still tries the reset (a new request, so the next two
      opens wait again). With the header removed, Reset app succeeds and the app opens at
      once from then on.
- [ ] An app open in a second tab keeps working while Reset app runs in the first: it stays
      on its page, nothing reloads, and it can still save. The first tab's app loads again
      as above.
- [ ] Clear the cache and reload (Settings) with the app closed: the next open of the app
      runs the reset first (a short loader), then the app opens working, and its worker is
      registered again. An app already open in another tab is left alone. DevTools >
      Application > IndexedDB > `econumo-apps` > `saved` is empty afterwards. With
      Econumo's server hanging (the browser online, an app page open so the list is
      checked), it only shows the offline message and deletes nothing. 📱 On a phone with no
      app open, airplane mode on and off, then Clear the cache and reload at once: the first
      press reloads (it waits up to 4 seconds for the app list), no offline message.
- [ ] 📱 Uninstall an app with `offline: true` (Settings > Apps or Connected apps): the app
      origin's service worker and Cache Storage are gone (best effort; nothing shows to
      the user).

Saved data and opening offline: Checklists from `econumo-apps` as a production build (it saves
its list and the checklists opened on this device). DevTools > Application > IndexedDB >
`econumo-apps` > `saved` shows one row per app; Local Storage shows `econumo-app-stop:<id>` and
`econumo-app-repair:<id>`.

- [ ] 📱 Open Checklists online twice and open a checklist, then go offline (airplane mode on
      the phone, DevTools > Network > Offline on a computer) and open it again: the checklist
      shows, readable, with "Offline. Saved … ago. You can read but not change anything."
      above it, and its controls that write are disabled. Reload the page while offline: it
      is still readable with the line.
- [ ] 📱 Back online with Checklists open from saved data: the line goes without a reload
      (the same page, nothing flashes), and ticking an item works and stays after a reload.
      Go offline again and reload: the item is still ticked (the app saved after coming back).
- [ ] Sign out, sign back in as the same user, then go offline before opening Checklists:
      the offline notice shows, no app. After one online open it opens offline again.
- [ ] Uninstall Checklists (Settings > Apps), go offline, open its address
      (`/apps/<id>`): the offline notice shows, no app, and the sidebar no longer lists it.
- [ ] 📱 Online, open Checklists (saved data present) from the sidebar, from another page of
      Econumo and by reloading its address: its saved screen shows at once, with no Econumo
      loader, no blank or white flash between them and no "Offline. Saved …" line; its write
      controls turn on a moment later (one answer from the server) and ticking works. Repeat in
      the dark theme. An app opened for the first time (no saved data) shows nothing for half a
      second, then the loader, then the app.
- [ ] Open Checklists (a build that posts `painted`) a few times, with and without saved data,
      in the light and the dark theme, on a phone and in Firefox: the page background goes
      straight to the app's screen, never through an empty frame. With DevTools > Network
      throttled to Slow 4G and the app's cache cleared, the open shows Econumo's loader until the
      app has drawn (at most about 3 seconds after it said `ready`), then the app.
- [ ] With the browser online but Econumo's server hanging (stop it with `kill -STOP`),
      open Checklists: it opens at once from its saved data, read-only, and after about 4
      seconds the line appears above it (the same frame, no reload).
      Resume the server (`kill -CONT`): within a minute the line goes and the app works as
      online. With every `get-app-list` answer delayed 6 seconds (a proxy delay or DevTools
      throttling), Checklists opens at once from its saved data, shows the line after 4
      seconds and goes online when that answer arrives; it does not stay offline.
- [ ] With `get-app-list` answering 500 (a proxy rule or DevTools > Network > override),
      open Checklists: its saved screen may show for a moment, then "Your apps couldn't be
      loaded." with Try again replaces it; Try again does not bring the saved screen back
      before 4 seconds.
- [ ] With Econumo behind a reverse proxy, stop the Econumo server so the proxy answers
      `get-app-list` with 502 (DevTools > Network shows it), and open Checklists: it opens
      at once from its saved data, with the line as soon as the 502 arrives, not "Your apps
      couldn't be loaded.". Start
      the server again: within a minute the line goes and the app works as online.
- [ ] With `ECONUMO_APPS_USER_INSTALL` off, open the address of an app installed by address
      (`/apps/<id>`; the app is hidden, the page shows it is not installed). Turn the setting
      on and restart the server, and leave the page open without reloading: once the list is
      asked again (within a minute, or switch tabs away and back) it shows "The app couldn't
      be opened." with Reload, not an endless loader; Reload opens the app.
- [ ] Reset app on Checklists from Settings > Apps: right after, the `econumo-apps` row of
      Checklists is gone, and going offline and opening Checklists shows the offline notice.
      Repeat with Checklists open in a second tab: that tab keeps working (it stays on its
      page and ticking still works; it may save its data again).
- [ ] Checklists installed by the operator (`app:install <id>`, never opened by this user): its
      first online open signs in with no approval screen and leaves an `econumo-apps` row once it
      loaded; going offline then opens it from its saved data.
- [ ] 📱 A worker the browser dropped: with Checklists saved and closed, remove only its
      service worker and its Cache Storage in DevTools > Application (not Reset app, which
      deletes the row), check that the `econumo-apps` row is still there, go offline and
      open Checklists: the offline notice replaces the loader within about 10 seconds of
      the app's frame appearing. Run it in Safari, Firefox and the installed iPhone app.

## 12e. App activity

Same setup as 12d, with an app granted `read`, `write` and `import` and Claude connected as
in 12a. The combined list is
Settings > Profile > Security > Activity (`/settings/profile/activity`), its only entry:
Settings > Apps has no Activity button, Connected apps has no Activity links, and an app's
settings popup has no Activity section. The page needs neither `ECONUMO_APPS` nor the OAuth server: it also lists
the requests of the user's API tokens, which work on every install.

- [ ] 📱 Settings > Profile > Security has an "Activity" row as the last row of the section (below "Connected apps" where that row shows), in the
      same style (no badge, a chevron), on every install: with `ECONUMO_URL` unset, with
      `ECONUMO_APPS` off, and in the desktop app. It opens the page titled "Activity" with
      the info card "What apps and API tokens did with your data."; its breadcrumb reads
      Settings > Profile and the back arrow returns to Profile.
- [ ] Settings > Apps has no Activity button (on a phone no History icon) and Connected
      apps rows have no "Activity" link. However the page was reached (also typed into the
      address bar after visiting Settings > Apps), its breadcrumb reads Settings > Profile
      and the back arrow returns to Profile.
- [ ] 📱 API tokens: create an API token named "Backup script" (Settings > Profile > API
      tokens), then with it call `GET /api/v1/account/get-account-list` and `POST
      /api/v1/transaction/create-transaction`. The Activity page lists "Transaction: added"
      (plain text: only accounts are links) and "Accounts: read 1 time", each
      under "Backup script" with "API token" after it in small grey text (not bold). The
      select offers "Backup script API token" next to the apps and filters to it.
- [ ] An API token calling a route no app may call: `POST /api/v1/user/update-password` with
      an empty body shows "Request: sent" with "Refused" under it; `GET
      /api/v1/audit/get-audit-event-list` (the log itself, sessions only) is summed as
      "Requests: read 1 time" with "Refused: 1".
- [ ] An Apple Wallet shortcut tap (its `ingest` API token) shows "Bank transaction:
      received" under the token's name; the same token calling `GET
      /api/v1/account/get-account-list` shows "Requests: denied 1 time".
- [ ] An API token used as Claude's MCP credential (`/mcp` with `Authorization: Bearer
      eco_pat_...`): each tool call counts once ("Accounts: read 1 time" for one
      `list_accounts`), with no extra "Request" line.
- [ ] Repeats that name nothing share an entry: an API token sending the same refused
      write (`POST /api/v1/user/update-password` with an empty body) three times within a
      minute shows one "Requests: sent 3 times" with "Refused" under it. Writes that
      name a resource (three transactions added) stay three entries.
- [ ] Deleting the API token keeps its entries listed and filterable under its name; an expired or deleted token's further calls answer
      401 and add nothing.
- [ ] A readonly user's API token: a write answers 402 and is listed as "Request: denied";
      reads are listed as usual.

- [ ] 📱 A transaction the app adds appears as "Transaction: added" with the time and the
      app's name, newest first, under a heading for its day.
- [ ] The app's reads appear as one line per kind of data and day, for example
      "Transactions: read 14 times", with "last at" and the time of the latest read.
- [ ] A write the app was allowed to make but that failed validation (for example
      `create-transaction` with no account) keeps its own name, "Transaction: added", with
      "Refused" under it.
- [ ] A request refused before it ran shows as "Request: denied" with no "Refused" under it:
      an app token sent with an `Origin` header of another website, an app token calling
      `POST /api/v1/tag/create-tag`, or a read-only app's token calling
      `POST /api/v1/transaction/create-transaction`. Reads refused this way (a `GET` with the other
      website's `Origin`) are summed per day as "Requests: denied N times", with no
      "Refused: N" under it when every read of that line was refused; a "Failed: N" still
      shows.
- [ ] An account created through an API token (`create-account`) or Claude's
      `create_account` tool shows "Account: added" and opens that account's page when
      tapped (an embedded app cannot create one); after the account is deleted (or no longer shared with you) the same entry is
      plain text.
- [ ] A recurring payment posted through an API token (`post-recurring-transaction`;
      an embedded app cannot post one) reads "Recurring transaction: posted" and links
      nothing. A CSV import by the app (`import-transaction-list`) reads "Transaction:
      imported" and links nothing.
- [ ] 📱 The combined page "Activity" lists every app's and API token's entries; the "App or
      API token" select filters to one and "All apps and API tokens" clears the filter; "Show more" loads the next 50
      entries until there are no more. With no activity it shows "No activity yet."
- [ ] `/settings/profile/activity?app=<unknown or another user's app id>` shows the "All apps
      and API tokens" placeholder in the select and "No activity yet.", with no error.
- [ ] Opening `/settings/profile/activity?app=<an app with history>` on a slow connection
      (DevTools throttling "Slow 3G"): until the list loads the "App or API token" select is
      greyed out and shows no app and not "All apps and API tokens"; then it shows that app's
      name.
- [ ] With the combined page open, sign out in a second tab and sign in there as another
      user: the first tab at once shows "You signed in or out in another tab." with
      "Reload" instead of the select and the list, and none of the first user's entries or
      app names stay on screen (also with the select open). Reload shows the second
      user's activity.
- [ ] With every app uninstalled, an uninstalled app's entries stay listed and filterable.
- [ ] User deletion and activity: user A uses an app A installed by address and an official
      app, and user B has Activity entries for both (B's entries for A's app inserted into
      `audit_events` by hand if B cannot connect to it). Wipe A (`user:mark-deleted`, then
      `user:delete`): no `audit_events` row names A as its user, and B's Activity page still
      lists every entry, those of A's deleted app under its name.
- [ ] With Econumo opened at another address of the same instance (as in 12d), the
      combined page and its app filter work the same.
- [ ] Another user with whom the account is shared sees none of the app's entries for
      changes it made on that account on their own Activity page.
- [ ] 📱 Offline, the combined page shows "Not available offline", even when a list was
      loaded before.
- [ ] With `ECONUMO_RATE_LIMIT_APP=5`, Claude's requests beyond five within a minute
      (protocol traffic counts) answer HTTP 429 "Too many attempts. Try again later." and
      the day's list shows "Requests: denied N times". A second sign-in of the same app (a
      new connection) gets its own five.
- [ ] After the browser's timezone changes (then reload), the list groups entries by days
      in the new timezone and the times move with it.
- [ ] 📱 On a phone the combined page fits the screen: long app
      names are cut, and the select and "Show more" are usable.

## 12f. Notifications from apps

Same setup as 12d, with an app whose manifest lists `notifications` in `permissions`, approved
with "Send you notifications" switched on, and a page that
sends `POST /api/v1/apps/send-app-notification` (and `clear-app-notification`) with
its own token (guide `docs/apps.md`, section Notifications). External channels as in 12b.
"Switches" are Alerts, Badge and Status text under Allow notifications in the app's settings popup.

- [ ] 📱 The approval screen of an app that asks shows one "Access" row, "Send you
      notifications", with "Optional" and a switch, on; an app that does not ask shows none.
      Allow with it on grants notifications with every switch on (the popup shows "Allow
      notifications" with "Alerts", "Badge" and "Status text" on); Allow after switching it
      off opens the app without notifications (its sends answer 400 "This app isn't approved
      to send notifications.").
- [ ] An approval sent with a permission list other than the manifest's (`approve-app`
      with `permissions` from before a manifest change, or without `permissions`) answers
      "The app changed since you looked at it. Review it again." and approves nothing.
- [ ] After the upgrade that brings the permission list, every app asks for approval again
      on its next open, the tokens it held answer 401 "Invalid access token", and the app
      notices sent before the upgrade are gone. Allow from the new screen opens the app.
      An MCP client connected through a client that also has an app URL keeps working
      without connecting again.
- [ ] 📱 A notice appears in the Inbox's "Apps" section, the last section, with the app's
      logo and name and the text as plain text (markup, a URL or a right-to-left override
      shows literally, not as a link); it is counted in the Inbox badge.
- [ ] 📱 Open on a notice opens the app at the notice's path (`?p=` in the address bar)
      and does not dismiss it. Dismiss removes it from the Inbox and the badge.
- [ ] After Dismiss, the app sending the same id again brings nothing back. Turning "Allow
      notifications" off and then on again frees the id: the next send of it shows again.
- [ ] Sending the same id again while it is shown replaces its text in the Inbox and sends
      nothing again on Telegram or push. Clear removes it from the Inbox at the next refresh.
- [ ] A 21st active notice of one app drops the oldest one from the Inbox.
- [ ] 📱 The launcher shows a dot while the app has a notice waiting: on the sidebar row,
      in the collapsed rail and on the phone tile. On the selected (open) launcher the dot
      is white. It goes after Dismiss or a clear (at the next list refresh), is absent
      offline and after sign-out. While the app's folder is folded no dot
      shows in the expanded sidebar or on the phone (known limit); the collapsed rail still shows it.
- [ ] A screen reader announces "<app name>: notifications waiting" on the row, the rail
      button (together with the launcher text, when the app set one) and the tile.
- [ ] 📱 Offline, right after the connection comes back (until the lists have been
      refreshed), and after a failed refresh, the Apps section, its part of the badge and the
      dots are absent; the Inbox never flashes "All caught up" while the app notice list is
      still loading.
- [ ] 📱 The app's settings popup shows the "Notifications" section for an approved app
      that asks to notify, with a single Close below. The switches are
      disabled offline, while a save runs and until the apps list has been refreshed after
      opening the page. A change takes effect at once (see 12d). A save that fails
      (connection lost) shows "Couldn't save. Try again." and the switch turns back.
- [ ] Alerts off: the app's notices leave the Inbox and nothing more is sent on Telegram or
      push, also a message that was on its way; the dot stays. Alerts back on: the notices
      still active show in the Inbox again, but nothing sent before (or in the second of the
      change) goes out on Telegram or push.
- [ ] Badge off hides the dot only. Status text off hides the launcher text only. All
      three off (or Allow notifications off) withdraws the permission: everything the app
      sent this user is removed (dismissed notices too), and sends answer 400 until
      notifications are allowed again.
- [ ] The Inbox switch (12b) off hides the Apps section and its part of the badge, but not
      the dot and not the Telegram or push copies.
- [ ] Telegram: a notice arrives as one message starting "App: <app name>", then the text,
      then "Open in Econumo: <link>"; it is not sent again on a repeat of the id.
- [ ] 📱 A push shows "App: <app name>" as the title and the text as the body; tapping it
      opens the app in Econumo at the notice's path (after the app lock, when set).
- [ ] Nothing arrives on Telegram or push outside the user's notification hours; a notice
      first sent more than 24 hours before the hours open, or expired by then, never
      arrives.
- [ ] Uninstall (in Settings > Apps or in Connected apps), a password reset and
      `user:deactivate` remove the app's notices (Inbox and dot). A send after an uninstall
      answers 401 "Invalid access token".
- [ ] A read-only (lapsed trial) user still receives the app's notices (the app's sends
      answer 200), and can dismiss them and change the switches.
- [ ] 📱 The Notifications page (12b) lists under "Apps" every approved app that may notify,
      with its logo and name, each opening the app's settings popup over Settings > Apps;
      with no such app the group is absent.
- [ ] The app's sends and clears appear in its activity (12e) as "Notification: sent" and
      "Notification: removed", without the notice's id or text.
- [ ] 21 sends of one app within a minute: the 21st answers 429 "Too many attempts. Try
      again later.", refused and malformed sends included in the count.
- [ ] A send from an app whose notifications are off (switched off at approval or
      in the popup) answers 400 with
      `"messageCode":"authserver.app_notifications_not_approved"`; `set-app-notifications`
      for such an app answers the same code and changes nothing.
- [ ] A send whose `path` holds a malformed percent-escape (`/a?x=%zz`) or an encoded
      line break or invisible character in its query (`/a?x=%0A`) answers 400; `/a?q=caf%C3%A9`
      is stored and Open leads to it.
- [ ] User deletion and app notifications: user A has a notice from an official app in the
      Inbox, and user B has notices from the official app and from an app A installed by
      address (B's install and notice of A's app inserted by hand if B cannot approve it).
      `user:mark-deleted` A: A's notice is gone at once (a sign-in
      cancels the mark and shows no notice). `user:delete` A: B's notice from A's app leaves
      B's Inbox (and B's app dot), no `notification_deliveries` row of it is left, and B's
      notice from the official app stays.

## 12g. AI for apps

Same setup as 12d, plus `ECONUMO_AI_DSN` with both a chat model (`model=`, and the `json`
flag) and a decision model (`decision_model=`), and an official app whose manifest lists
`"permissions": ["read", "ai"]` and whose page uses the reference client's `askAI` and
`makeAIDecision` (guide `docs/apps.md`, section AI) and shows `init.ai`. The user's own AI
switch (Settings > Profile) is on unless an item says otherwise.

- [ ] 📱 The approval screen shows "Use AI with your data" with its hint, "Optional" and a
      switch, on. Switch it off and Allow: the app opens, `init.permissions` has no `ai`,
      `init.ai` is `{ask: false, decisions: false}`, and an ask answers 400
      `authserver.app_ai_not_approved` ("This app isn't approved to use AI.").
- [ ] 📱 Switching "Use AI with your data" on in the app's settings popup saves at once (greyed
      out while it saves and offline); closing the popup restarts the app, and its new `init`
      has `ai` in `permissions` and `ai: {ask: true, decisions: true}`. An ask from the
      app answers 200 with a text, an ask with a schema answers 200 with a JSON `text`
      following it, and a decision with a `yesno` and a `choice` question answers 200 with
      one answer per question id.
- [ ] 📱 With AI on for the app, clear the site's storage (or open it for the first time after a
      new release) and open the app's page directly: the loader shows until the profile has
      loaded, then the app starts with `init.ai` `{ask: true, decisions: true}`. With the
      server unreachable the app starts after about 5 s with `init.ai` false.
- [ ] Switching it off again in the popup: the app restarts with `init.ai` false, and an ask
      or a decision made with the token it held before answers 400
      `authserver.app_ai_not_approved`. No approval screen shows at any point.
- [ ] Two tabs with the app's settings popup open: switch AI off in the first tab, then
      switch "Send you notifications" in the second (stale) tab. After both tabs reload, AI
      is still off and notifications have the second tab's value.
- [ ] With AI on for the app, switch the user's own AI off in Settings > Profile: the open app
      is not restarted (its `init.ai` still says true), and its next ask and decision answer
      400 `authserver.app_ai_off` ("AI is switched off for this account."). After the app
      reloads, `init.ai` is `{ask: false, decisions: false}`. Switching the user's AI back on
      makes the calls answer 200 again.
- [ ] `init.ai` follows the server: with only `model=` in `ECONUMO_AI_DSN`, `{ask: true,
      decisions: false}` and a decision answers `authserver.app_ai_unavailable`; with only
      `decision_model=`, the other way round. Without the `json` flag, an ask with a schema
      answers `authserver.app_ai_unavailable` and one without a schema answers 200.
- [ ] Without `ECONUMO_AI_DSN`, the app approved with AI on gets `init.ai` false, and both
      an ask and a decision answer 400 `authserver.app_ai_unavailable` ("AI isn't
      available for this request on this server.").
- [ ] Limits: the 21st call within a minute (asks and decisions together, from any of the
      app's sign-ins for this user) answers HTTP 429 "Too many attempts. Try again later."
      with `Retry-After`; another user of the same app still gets 200.
- [ ] Bad requests answer 400 with the field in `errors` and no `messageCode`: an empty
      `prompt`, a schema with a property not in `required`, a `yesno` question whose criteria
      are not exactly `true` and `false`, a choice with one option, 26 questions, a body over
      131072 bytes for an ask.
- [ ] `ask-ai` and `make-ai-decision` with a session token, a full personal API token or an MCP
      client's token answer 401 "Invalid access token"; the app's token sent with another
      website's `Origin` header answers 401 too.
- [ ] A read-only (lapsed trial) user: both routes answer 402 for the app's token, and
      `init.ai` is false; the user can still switch the app's AI in the popup.
- [ ] 📱 An app installed by address whose manifest lists `ai`: Install a custom app shows
      "Only official apps can use AI." at the preview and installs nothing; an app installed
      by address whose refreshed manifest adds `ai` (Check for updates) answers the same,
      keeps its previous manifest and keeps working. `app:make-global` on it, then
      `app:update <id> --refresh`, takes the new manifest and asks every user to approve again.
- [ ] `app:install <id>` on the AI app prints "The app asks to use AI; without --ai it may
      not."; with `--ai` the "granted" list includes `ai`, a user without the app then opens it
      with no approval screen and its asks answer 200, and the popup shows the AI switch
      on (switching it off stops the asks). `app:install <id> --ai` on an app whose
      manifest does not list `ai` is refused ("--ai: the app's manifest does not ask to use
      AI").
- [ ] 📱 Settings > Profile > Security > Activity lists the app's calls as "AI: asked" and
      "AI: decided" under the app's name (repeats within a minute as "AI: asked 3 times"),
      with "Refused" under refused ones (a provider failure, `authserver.app_ai_failed`, is
      an HTTP 400 and shows as refused too); no prompt, question or answer text appears
      anywhere on the page, and the server log has none of it either.

## 13. Cross-cutting & platform

- [ ] Dark theme: text inputs, selects, textareas and the amount/plan fields
      (Add transaction, Set plan) carry no fill of their own: they show the
      surface they sit on, as in the light theme. 📱
- [ ] Desktop: every enabled control shows the hand cursor on hover: buttons,
      ⋮ menu and dropdown items, picker and select options, switches,
      checkboxes, tabs. Disabled ones keep the arrow (or the not-allowed sign).
- [ ] 📱 Offline start of the installed app: open the app online once (in
      DevTools → Application → Service workers, `/sw.js` is activated and Cache
      storage holds `econumo-config` and one `econumo-shell-…` cache), then go offline (airplane
      mode on the phone) and launch it from the Home Screen or reload a deep
      link such as `/settings` — the app opens with its data instead of the
      browser's "can't connect" page. `/api/doc` still loads from the server,
      never the app shell.
- [ ] Service worker install behind a proxy that marks every file `Cache-Control: no-store`
      (as a Cloudflare cache rule with Browser TTL "Bypass cache" does): in desktop Chrome or Brave with a fresh
      profile, `/sw.js` reaches "activated and is running" within seconds (not "trying to install"
      for minutes, then "redundant"), and Cache storage holds one `econumo-shell-…` cache with every
      shell file.
- [ ] Repeat visit in a desktop browser with the service worker unregistered (DevTools → Network,
      "Disable cache" off): the second load takes every `/assets/` file, the icon font
      `/assets/material-symbols-rounded-….woff2` included, from the disk or memory cache with no
      download, while `/`, `/econumo-config.js` and `/sw.js` come back `304 Not Modified`. Account
      and category icons render on the first load and offline (no ligature text in their place).
- [ ] After a deploy that changes only part of the bundle, the new worker's install (DevTools →
      Network, the worker's own requests) takes the unchanged `/assets/` files from the disk cache
      and downloads only the changed ones; Settings → Data → "Clear cache and reload" downloads
      every shell file again.
- [ ] `curl -sI <ECONUMO_URL>/health` shows `Cache-Control: no-store`, and through Cloudflare
      `cf-cache-status` is never `HIT`.
- [ ] Database down: on PostgreSQL, `curl -i <ECONUMO_URL>/health` answers `200` with
      `"database":true` and `econumo healthcheck; echo $?` prints `0`. Stop PostgreSQL: within 5
      seconds the same calls answer `503` with `"success":false` and `"database":false`, and `1`;
      `docker compose ps` shows the container as `unhealthy` after the configured retries. Start
      PostgreSQL again: `200` and `0` come back without restarting Econumo.
- [ ] After a deploy, a dev one from `main` included (its version label stays
      `dev`), the next online launch runs the new build with no reinstall:
      Cache storage holds `econumo-config` and a single `econumo-shell-…` cache
      with a new hash, and no `econumo-runtime`.
- [ ] Offline launch after a deploy the app has not run yet: keep the app open
      while a new build deploys, let the worker update (DevTools → Service
      workers → Update), go offline and reload — every transaction is still
      there. Back online, the app moves to the new build and downloads again.
- [ ] A launch on a connection that hangs (DevTools throttling "Offline" off,
      custom profile with a 30 s latency) opens the cached app after about 4 s
      instead of waiting for the network.
- [ ] A launch while the server is down behind its proxy (a Cloudflare 502/530
      page, or a proxy's 404) opens the cached app, not the proxy's error page.
- [ ] 📱 A device that used the old (Vue) app: after one launch of this build,
      Local Storage holds no `store/…` key and does hold `econumo.query-cache`;
      its text contains no `Authorization` and no `eco_ses_`.
- [ ] 📱 iOS (Safari tab and Home Screen app), light and dark: pulling down
      at the top or up at the bottom of the home screen (account list) and of
      any other page never drags the whole app away to show a strip of
      another colour; the strip under the status bar on the home screen is
      the account list's own colour.
- [ ] 📱 Send feedback: the last Settings row, "Send feedback" (under
      "Feedback"; the sidebar has no feedback entry), opens a dialog with
      Feedback / Feature request / Bug report (Feedback selected), a Message
      box, and an empty "Email (optional)" field showing the signed-in address
      as a chip inside it. Tapping the chip fills the field; a filled field
      (typed or from the chip) shows an X that empties it and brings the chip
      back. "We read every message, but may not reply." sits under the title.
      Send with an empty message shows "Write a message first." and sends
      nothing; a real message shows "Thanks for your feedback!" and closes the
      dialog, and the submission appears in the econumo project's `feedback`
      form in Twillingate with its type, message, email, app version and
      `cloud`/`self-hosted`. Opening the dialog again starts empty. Offline
      (or the collector blocked), Send shows "Couldn't send your feedback.
      Please try again." and keeps the text.
- [ ] With `ECONUMO_FEEDBACK=false`, the Settings row does not appear.
- [ ] 📱 One top banner at a time: with the subscription banner up (trial
      ending within 3 days, or read-only) the install banner is not shown
      under it; dismissing the subscription banner brings the install banner
      back in its place.
- [ ] 📱 Install banner, iOS Safari (not yet added to the Home Screen): a
      one-line banner "Econumo works best as an app" with an "Install" button
      and × sits at the top of every page — `/login`, `/register`, the app
      pages and the OAuth consent page — and Settings shows an "Install the
      app" row below the Billing group (under the profile card when there is no
      billing). The button (or the row) opens the steps
      (Share → "Add to Home Screen" → "Add") ending with "Already added it?
      Open Econumo from its Home Screen icon…". × hides the banner on every
      page for good, also after a reload and a logout; the Settings row stays.
      Launched from the Home Screen icon, neither the banner nor the row
      appears.
- [ ] 📱 Install popup, iOS Safari: on a device that never saw it, the first
      signed-in page once onboarding is complete opens the install steps by
      itself, once; after "Got it"
      it never opens again on that device (reload, logout and login included),
      and it never opens after the banner was dismissed, in the installed app,
      or in Chrome/Edge (they get the browser's own install dialog instead).
      It also never opens for a phone that skipped Getting started's
      Notifications step (the skip counts as seeing it).
- [ ] Install banner, Safari 17+ on macOS: the same banner and Settings row;
      Install opens the Dock steps (File → "Add to Dock" → "Add") ending with
      "Already added it? Open Econumo from the Dock…"; the one-time popup
      opens at the first signed-in visit; neither appears in the Dock app.
      Safari 16 shows neither.
- [ ] 📱 Install banner, Firefox for Android: the same banner and row; Install
      opens the Firefox steps (⋮ menu → "Install" → confirm); the one-time
      popup opens at the first signed-in visit; neither appears once launched
      from the home-screen icon.
- [ ] Install banner, Chrome/Edge on desktop or Android (HTTPS or localhost): the banner's Install button and the Settings row
      open the browser's own install dialog; once installed (or opened as the
      installed app) both disappear. Desktop Firefox shows neither.
- [ ] 📱 Install as an app: in Chrome DevTools → Application → Manifest the
      manifest shows no errors or warnings, with name and short name "Econumo"
      and both `any` and `maskable` icons (the maskable preview keeps the whole
      logo inside the circle). On Android, "Install app" puts an icon on the
      home screen that is not shrunk inside a white frame; on iOS, Share → Add
      to Home Screen opens a full-screen app labelled "Econumo".
- [ ] i18n: switch to a non-English language — spot-check every page for
      untranslated keys/overflowing labels; server-rendered errors (e.g. bad
      login) arrive translated; switch back.
- [ ] Sync button: spins during refetch; failure (kill the server briefly)
      turns it amber with a tooltip; recovery clears it. App restores from the
      persisted cache on reload without a boot-loader flash.
- [ ] 📱 No network (airplane mode, or DevTools "Offline"), both while the app
      is open and when it is opened that way: the sync button is replaced by a
      no-connection icon that cannot be pressed and does not spin, its tooltip
      says "No connection" with the last sync time, and the network log shows
      no retries. When the network returns the button is back and the data
      refreshes by itself. A transaction or budget plan saved while offline
      shows at once, the icon carries a badge with the number of changes
      waiting (its tooltip says so too), and they are sent when the network
      returns. Every other write is visibly disabled instead (buttons, menu items,
      confirm buttons, create rows in the pickers, drag handles); nothing waiting
      is written to local storage. Signing
      in offline fails at once with an error. A budget cell's transaction list
      that was never loaded says "This data isn't available without an internet connection" offline,
      never a spinner or "List is empty".
- [ ] 📱 Offline, a page whose data this device never loaded says so in the page
      (a cloud icon, "Not available offline", then "This data isn't available without an internet connection.": one message for every page, month, report and list)
      instead of a loader that never ends, a "LOADING" screen with "Having trouble? Log
      out", a generic error, or an empty list. Check: Budget view and phone view on a
      month never opened (the month strip stays and switching back to a loaded month works),
      the page opened on such a month, the Plan grid shifted to months never loaded (the
      ‹ › arrows stay), Reports > Net worth and its card on a period never loaded,
      Settings > Profile > Sessions, Personal access tokens, Connected apps, Sign-in methods,
      Import rules, Apple Wallet history, SimpleFIN or a bridge's history and a run, and the Inbox
      (the same message, the other sections
      still listed). The sidebar and every page already loaded stay usable, and when the
      network returns the page loads by itself.
- [ ] 📱 Offline notice: with no network, a small bordered line with a cloud icon, "No internet connection. Data is view-only.", sits under the page
      header (below the action button on desktop), readable in light and dark mode, on: Settings,
      Personal settings and each of its pages (Change password, Change email, Sessions, API
      tokens, Connected apps, Sign-in methods), Accounts, Shared access, Budgets & Plans,
      Recurring transactions, Categories, Tags & labels, Payees, Currencies, Import & export files (Import file
      and Export CSV both disabled), Apple Wallet and its history, SimpleFIN and each bridge with their history and
      runs, Import rules, Getting started, the OAuth consent page, and inside the account and
      recurring dialogs. It is NOT on Home, an account page, Budget, Plan, the Inbox or Reports.
      It disappears as soon as the network returns, without a reload, and never shows online.
- [ ] 📱 Budget months kept offline: sign in online and open only Home (never the budget), then go
      offline. The default budget's previous, current and next month open in the Budget view and
      the Plan with their figures; any other month says "This month isn't saved on this device".
      Still true after a day away (device clock forward 25 h) once the app was online at the start.
      The Plan shows its figures offline at phone width and on a wide desktop (1440 px), and the
      Plan at 1920 px, on the current and the next month; a budget that starts this
      month also opens the month before it offline.
- [ ] While online, saving several transactions in a row on Home (no budget page open) does not
      fire a burst of `get-budget` / `get-budget-plan` requests per save: the budget months refetch
      once, about 3 s after the last save.
- [ ] 📱 Offline, a budget opened on a month this device never loaded keeps its header with the
      back button on a phone (the budget name next to it), so the page can be left.
- [ ] Offline, the OAuth consent page (`/oauth/authorize?...`) says "Not available offline"
      instead of a loader that never ends; SimpleFIN or a bridge never opened on this device says the same
      instead of "Loading your data"; Net worth on a period never loaded shows no "…" headline.
- [ ] 📱 Offline, Settings > Personal settings: the Name reads as plain text in its card
      (slightly faded like the Currency picker below it, no grey bar behind the text) and
      cannot be edited; the same for every other card field disabled offline.
- [ ] 📱 Offline, what stays usable and what is off: adding, editing and deleting
      a transaction, and changing a budget limit (Budget view, phone sheet, Plan grid,
      fill right) work; the Inbox "Try again" on a refused change works; Sign out works.
      Off: creating a category, payee or tag from the transaction form (no create row, no
      "+"), posting a recurring template, make recurring, drag reorder (transactions,
      budget lines, folders, accounts, lists), the non-limit items of the budget line
      menus (greyed out, labelled "No connection"), every settings page save, sharing,
      connections, imports and the import rules; no "save as a rule" prompt appears after
      editing an imported row. A transaction still waiting or refused cannot be dragged
      even online.
- [ ] 📱 Offline add: tap Add transaction, fill it in, Add. The dialog closes at once, the row is on
      top of its day in the list, the account balance moves and the sidebar's no-connection icon
      counts one change. The row looks like any other row; tapping it opens the preview, which says
      "Not saved". The category, recipient and tag pickers offer existing entries only (no create
      row for a name that does not exist, no "+").
- [ ] 📱 Offline edit: change the amount of a saved transaction. The dialog closes at once and the
      list and the balance show the new amount. Editing a transaction added offline keeps one
      waiting change (the badge does not grow) and only the last version is sent.
- [ ] 📱 Offline delete: delete a saved transaction. It leaves every list at once and the balance
      moves. Deleting a transaction added offline removes it and sends nothing on reconnect.
- [ ] 📱 Offline limit: change a plan in the Budget view, the phone sheet, the Plan grid (single
      cell and fill right). The new number shows at once with a small not-saved icon beside it and
      Total follows; changing the same cell again keeps one waiting change.
- [ ] 📱 Budget figures do not guess offline: Spent, Available and the budget cell's transaction
      list keep the server's numbers for a waiting transaction (an edit or delete of a listed row
      shows there, a new one only once sent), and update when the server confirms it.
- [ ] 📱 Reopening with waiting changes: with changes waiting, close the app or reload while
      still offline. It opens with every change in place: rows, balance, the plan and its icon, the
      "Not saved" preview and the badge. Open it again with the network back and each change is
      sent once by itself; also with a slow server, no row shows twice and the balance counts
      each change once at every moment, over https and over plain http alike.
- [ ] 📱 Back online: each waiting change goes out once, oldest first, the badge and the
      icons and "Not saved" labels clear, the list shows one row per change (no flash of a
      duplicate) and the balance stays right. With the network log open, every request of one
      change carries the same `Idempotency-Key`; a change whose response was lost (no network
      just as it arrives) is sent again, answered 409 and still leaves one row, the balance
      counting it once the whole time. With two tabs open, only one of them sends. Open an
      account's Edit dialog while a change on it goes out: the Balance field moves to the new
      stored balance unless you already typed in it, and saving writes no correction.
- [ ] A slow server while online: no answer within about 10 seconds closes the dialog and the
      change waits and goes out later, one row in the end. The same for a 5xx from the app: the
      dialog closes and the change is retried under the same key, one row in the end; a delete
      whose server failed after committing does not come back as a failure.
- [ ] 📱 A change whose response was lost, app killed: add a transaction with the response cut
      off, kill the app, reopen it online. The row appears once and the balance counts it once,
      at every moment, including while the app refreshes after opening.
- [ ] With two tabs open and the network off, edit the same waiting transaction in the second
      tab just as the first reconnects: the row ends with the last values on the server, and
      nothing is left waiting.
- [ ] Dropped connection on a screen with its own error (add a tag, delete a currency, skip an
      import row): one message appears, not two. Two failures in a row collapse into one toast.
- [ ] 📱 A refused change in the Inbox: go offline, add a transaction on an account, delete that
      account from another session, come back online. The Inbox badge counts it and its "Not saved"
      section shows the row with the server's reason; other waiting changes still went through.
      Tapping a refused add or edit opens the transaction dialog with the entered values and saving
      sends it again (refused again: it returns to the Inbox with the reason; accepted: it leaves
      the Inbox and one row is left). A refused delete or plan offers Try again and Discard; Discard
      brings back the row or the server's number. The preview of a refused row shows the reason.
- [ ] 📱 Signing out with changes unsent, waiting or refused: no confirmation mentions them (Settings and
      Profile ask only "Are you sure you want to log out?", Sign out on this device's row in Sessions
      only "Sign out of this device?"; the "Log out" link under a stuck loader and "Switch account" on
      the consent page go straight to sign-out). Signing out drops them and the next user of the device
      never sees or sends them. Signing back in as the same user keeps them if the session ended by itself.
      "Set a password" with changes waiting: after signing back in as the same user they are still waiting and get sent.
- [ ] 📱 Budget view with a plan waiting, offline, switching to a month not yet downloaded: it says "This data isn't available without an internet connection", and switching back shows the month with the not-saved icon still on the cell.
- [ ] Plan edits in flight on a flaky connection: edit one cell and then another before the first answers; when the requests time out both cells keep their new numbers with the not-saved icon, and discarding one in the Inbox brings back the server's number there and leaves the other.
- [ ] 📱 Budget transaction list (Spent drill-down) with a transaction edited offline: a transfer shows the amount of the side listed; a new date within the period moves it under that day with no repeated day heading; a date outside the period, or another category or tag, takes it off the list until it is confirmed; a new category shows its name.
- [ ] Sync button tap = incremental refresh: after an edit made on another
      device, one tap shows it, and the network log shows a single
      `get-account-transaction-list` request whose `accountIds` names only the
      changed account (a tap with nothing changed sends no such request; a first
      load or a full reload downloads every account in a few requests packed
      by size: small accounts share one request, an account with 2,000 or more
      transactions gets its own, at most two at a time).
- [ ] 📱 Sync button hold (about 0.6 s) or Shift+click on desktop = full
      reload: every account's transactions are downloaded again, a toast
      confirms the reload, and a short tap does not trigger it.
- [ ] 📱 Transactions survive a reload while the server is unreachable: load
      the app, stop the server (or go offline), reload — the account pages,
      the transaction lists and global search still show the previously
      synced transactions instead of an empty list; the sync button shows its
      failure state (the no-connection icon when the device itself is offline).
- [ ] 📱 Offline start more than 24 h after the last visit: use the app, close
      it, wait over a day (or set the device clock forward 25 h), go offline
      and open it — accounts and transactions show at once, with no "Loading
      your data" screen; going online refreshes them in the background.
- [ ] 📱 Offline start with localStorage cleared but IndexedDB kept (in
      DevTools, Application → Local storage → delete only
      `econumo.query-cache`, then go offline and reload): accounts and
      transactions show, with no "Loading your data" screen.
- [ ] A full reload interrupted part-way (go offline during the downloads
      of "Clear cache and reload") resumes once back online: only the accounts not
      yet downloaded are requested, and after the next offline reload every
      account still shows its transactions.
- [ ] "Clear cache and reload" while the server is unreachable but the
      device is online (stop the server, or block its host): the reload fails,
      and after going offline and reloading the page every account still
      shows its transactions. Once the server is back, the next sync downloads
      every account again (in requests packed by size).
- [ ] While a sync is downloading (throttle the network, then edit a
      transaction on another device so an account is re-downloaded), delete a
      category used by transactions of a different account: once the download
      lands those transactions still show no category, also after a page reload.
- [ ] Log in as B in a browser where A was signed in before (no logout):
      after a reload, none of A's transactions appear, even offline.
- [ ] Interrupted first load resumes: on a fresh browser profile (or after a
      full reload), throttle the network and go offline once a few
      `get-account-transaction-list` requests have finished, then go online
      again (or reload) — the requests that follow name only the accounts
      that had not arrived yet, one account per request.
- [ ] 📱 Settings page → Data group → "Clear cache and reload" (the group's
      last row, after Import & export files and the import rows; not on the Import &
      export files page; no hint; a refresh icon instead of the arrow, spinning while it
      runs): no confirmation, the "Clearing the cache and reloading…" toast
      appears, every account is downloaded again (in requests packed by size:
      a few small accounts come back in one request), and the row is disabled until the download
      finishes (or first fails); pressing it or holding the sync button again
      meanwhile starts nothing new. Offline, it (and the sync-button hold)
      only shows "You're offline. Clear the cache and reload when you're back online."
      and an offline reload afterwards still shows every transaction.
      Online, it also downloads every app file again: DevTools → Cache
      storage then holds `econumo-config` and the `econumo-shell-…` cache,
      refreshed (no `econumo-runtime`). With the server unreachable it keeps the old copy, so
      an offline launch afterwards still opens the app.
- [ ] Cross-device edit: with the app open on devices A and B, edit or add a
      transaction on A, then tap sync on B (or refocus B after 10 minutes) —
      B shows the change without a manual reload; only the touched account
      is re-downloaded.
- [ ] Logout, then log in as another user in the same browser: none of the
      previous user's transactions, accounts or search results appear, even
      for an instant, and a reload keeps it that way (the local transaction
      store is cleared on logout and on a login that changes the user).
- [ ] Update notices (environment-dependent — needs `ECONUMO_CHECK_UPDATES`
      and reachability of econumo.com): with a newer release available, the
      dismissible sidebar notice and the settings "update available" row
      appear (simulate with a binary built at an older version — Docker
      `--build-arg ECONUMO_VERSION=v0.0.1`; the runtime variable no longer
      moves this, it only relabels the UI).
- [ ] What's new notice 📱: after the server moves to a newer major or minor
      line, an existing user sees "What's new in vX.Y", with no patch number,
      in the sidebar (expanded sidebar and the phone drawer; not the
      collapsed rail). The link opens `https://econumo.com/releases/vX.Y.0`
      (`https://econumo.com/de/releases/vX.Y.0` with the app in German, and so on;
      with `utm_campaign=whats-new` tags)
      in a new window, whatever patch is running (v1.6.x -> v1.7.2 shows
      v1.7 and links v1.7.0); a patch upgrade within
      the line (v1.7.0 -> v1.7.2) shows no card. Hidden while onboarding is
      in progress; it appears once onboarding is completed; opening it or pressing ✕ hides the card, and it stays
      hidden after a reload and on the user's other devices. A user
      registered on the current version never sees it; a `dev` build or a
      downgrade shows nothing. Works for a read-only (lapsed) user too (no
      402).
- [ ] Website links carry UTM tags 📱: every link to econumo.com (the sign-in
      footer, the sign-up Privacy Policy and Terms of Service links, the Settings
      footer and new-version row, the sidebar update notice, What's new, the Apple
      Wallet guide) opens with `utm_source` (`econumo-cloud` on app.econumo.com,
      `econumo-desktop` in the desktop app, `econumo-selfhosted` elsewhere, never
      the server's address), `utm_medium=app` and a `utm_campaign` naming the
      spot; an anchor stays after the tags. Home page links (the sign-in and Settings
      footers, the desktop location chooser) open the page in the language shown,
      `https://econumo.com/fr/` for French and `https://econumo.com/` for English, and
      follow a switch without a reload. So do the release links (What's new, the update
      notice, the Settings new-version row): `https://econumo.com/fr/releases/vX.Y.Z/` for
      French, which opens the English notes, tags kept, while there is no translation,
      and the docs links (the Apple Wallet guide): `https://econumo.com/fr/docs/…`, which
      opens the English page, tags and anchor kept, while there is no translation. Legal
      links (`/docs/legal/…`) stay the same in every language. The account-deleted email's
      econumo.com button opens the page in the email's language and carries `utm_source=econumo-email&utm_medium=email&utm_campaign=account-deleted`.
- [ ] Version label: with `ECONUMO_VERSION=demo-42` set at RUNTIME, the
      sidebar header reads `demo-42`, while the update notice above still
      compares the real binary version (so a current build shows no update
      prompt). The Settings footer shows the label only when it is a release
      version (`vX.Y.Z`): with `demo-42` it reads just "Econumo · API", with
      `ECONUMO_VERSION=v9.9.9` "Econumo v9.9.9 · API".
- [ ] Readonly/trial gating (cloud only, `ECONUMO_TRIAL` set): expired user
      gets 402 toasts on writes, subscription banner shows; security actions
      (logout, password, sessions) still work.
- [ ] Subscription view (cloud only, billing answering
      `get-access`): for a subscriber billing reports as renewing, with access
      ending within 3 days, no "Your subscription ends in N days" banner shows,
      not even for a moment while the page loads. Settings > Billing > Manage
      subscription reads "Renews <date>" (ru "Продление …"), or "Active
      subscription" (ru "Подписка активна") while the renewal date has just
      passed and the payment is landing. A partner who
      renews shows no "ends in" status and no Pay button on Connections, and
      gets no partner banner. A scheduled cancellation reads "Subscription
      ends <endsAt>". A failed renewal payment brings the dated warnings
      back. With billing unreachable, an older billing, or no
      `ECONUMO_BILLING_URL`, everything looks as before (`get-billing-access`
      answers `available: false`, and without the URL the server makes no
      outbound call). After a purchase changes the access, the next
      `get-billing-access` asks billing again instead of serving the cached
      answer.
- [ ] 📱 Billing portal dialog (cloud only, billing that allows the app to
      frame it): Settings > Billing > Manage subscription, the banner's button
      and Connections' "Pay for <name>" open the portal full screen inside the
      app (title "Subscription", ru "Подписка"), not in a new tab. A spinner
      shows until the portal has loaded. "← Back to Econumo" in the portal and
      the ✕ close the dialog, and access (banner, Settings status, partner
      rows) is fetched again. "Open in new tab" opens the portal in a tab with
      a fresh link (also after the dialog has been open over 10 minutes),
      then closes the dialog; a purchase made there shows once back in the
      app. With App lock on, the portal opens in a tab as before (the lock
      would replace the dialog mid-payment). Buying through Paddle's checkout happens inside
      the dialog; after it activates, the banner updates without closing.
      "Manage" for a running subscription opens Paddle's portal in a new tab.
      With an older billing that refuses the frame, after 10 seconds the
      dialog reads "The subscription page did not load here…" with an "Open
      in new tab" button.
- [ ] Sale banner request (DevTools > Network, `get-offer`): it is sent only
      after `get-billing-access` has answered, and each entry, the user's and
      every connection's, carries `paid` (true for one who already pays) and
      no user id.
- [ ] 404 page renders for an unknown route; deep links (e.g. `/settings/
      profile/sessions`, `/account/<id>`) survive a hard reload.
- [ ] API docs reachable from settings footer (`/api/doc`).
- [ ] No console errors during a full pass (keep dev tools open); no PII in
      server logs (spot-check).

## 14. Responsive-specific sweep 📱

A dedicated pass on Mobile (375×812) and Tablet (768×1024):

- [ ] Navigation: `/` shows the sidebar-as-home; entering any page shows a
      back-button header; back always returns to the logical origin.
- [ ] Sidebar top row 📱: the colour logo (yellow mark, same as the login screen) + version label link Home; no avatar or
      user name appears anywhere in the sidebar. The Search button opens
      global search (its tooltip shows the Ctrl/⌘+K shortcut) and Inbox opens
      the Inbox. The sidebar footer has a Settings button (at least 44px
      tall) that carries the update dot when an update is available, and a
      Sync button with at least a 44x44 tap area. On the Settings page, the
      header card leads to Personal settings (name, email, the "Personal
      settings" hint) and has a separate Log out button.
- [ ] Every dialog used in the suites above renders as a bottom-sheet drawer
      (short content: previews, action lists, confirms) or a full-screen sheet
      (long forms, e.g. Add transaction) on mobile (<640px), and a centered
      dialog on tablet — content scrolls, safe areas respected, keyboard does
      not cover inputs.
- [ ] 📱 New / Edit category on a phone (Categories page, Budget menus)
      opens as a bottom sheet like New tag / New payee, not a full-screen
      page: the icon picker shows 4 rows per page, swiping or the dots
      move between pages, and it opens on the page holding the current icon.
- [ ] 📱 Bottom sheet with a text field (Send feedback, Set plan) on an
      iPhone: focusing the field puts the sheet's action row right on top of
      the keyboard, with the header still visible and the body scrolling in
      between. Switching keyboard language, opening the emoji keyboard or the
      suggestion bar appearing keeps it attached; closing the keyboard returns
      the sheet to its normal size (no blank area, no squeezed body).
- [ ] 📱 Dismissing a bottom sheet that stood on the keyboard (pick a category
      in Add transaction) on an iPhone: the sheet slides all the way off the
      bottom of the screen and is gone in about a fifth of a second. It must
      not stop part-way down, hang there covering the lower third of the
      screen and then vanish on the spot. The dim lifts with it and the form
      behind is tappable as soon as it is clear.
- [ ] 📱 Full-screen form with the keyboard up (Add transaction: the amount
      is focused on open) on an iPhone: the page shrinks to the area above the
      keyboard. The header, date and account switcher stay visible at the top
      and usable without closing the keyboard, the form scrolls down to Notes,
      and the Save row sits right on top of the keyboard. Closing the keyboard
      returns the page to full height.
- [ ] 📱 Account / Category / Recipient pickers on a phone (Add transaction,
      recurring template, import rule): tapping one opens a sheet with the
      search field at the bottom, right above the keyboard (which comes up on
      the tap), and the list above it; typing filters, Enter or a tap picks and
      closes the sheet, a new name offers "Add «name»". The form behind never
      scrolls or resizes while you move between pickers. Desktop keeps the
      inline dropdown, and opening it does not change the dialog's size.
- [ ] 📱 Phone picker edge cases (Add transaction): a scroll of the form that
      starts on Category or Recipient scrolls it without opening the picker;
      typing a name with a Chinese / Japanese / Korean keyboard and pressing
      Enter to confirm the word keeps the sheet open (a second Enter picks);
      picking with the keyboard up, or hiding the keyboard inside the sheet and
      then picking, leaves the form still as the sheet closes, and the next
      picker opens over an unchanged page. With a hardware keyboard, ↑ / ↓
      from the sheet's search move through the rows and Enter picks; Tab /
      Shift+Tab leave the sheet for the next / previous field.
- [ ] One way to choose, everywhere. A field like Category (inline searchable
      dropdown on desktop / tablet, picker sheet on a phone): the Inbox folder
      for an accepted shared account (hidden folders marked with a crossed-out
      eye), the account under the import wizard's "An account I already have". A picker row that opens a checklist sheet: an
      envelope's categories, like a budget's Accounts / Savings accounts (the
      row names the ticked ones and counts them). A short fixed list (envelope
      status, recurring schedule, the end month when completing a budget): the
      dropdown on desktop / tablet, the picker sheet without a search on a
      phone, the current choice checked.
- [ ] Currency on the account, new budget, budget settings and envelope
      forms, and on Profile, is a field like Category: desktop and tablet open an inline
      searchable dropdown under it (no separate dialog), a phone opens the
      picker sheet; the field shows the picked currency's code, symbol and
      name; there is no row that clears it; a budget member who cannot
      configure the budget sees it disabled.
- [ ] 📱 On a phone, a labelled picker inside a form card (Currency on Profile
      and the account / budget / envelope forms; From, To, Category and Payee
      on transactions, recurring templates and import rules) shows its value
      at the same text size as the card's other fields and rows, not larger.
- [ ] 📱 Every picker sheet with a search behaves the same (Category /
      Recipient / account on transactions and recurring templates; the
      currency field on forms; Currency on Profile and on a budget line's menu;
      a budget's Accounts / Savings
      accounts checklist with 6+ accounts; Merge into on categories, tags and
      payees; the account on Map to account for Apple Wallet / SimpleFIN cards;
      the account under the import wizard's "An account I already have"): on a phone
      the search is the sheet's bottom row, right above the keyboard (above the
      sheet's OK / Merge buttons where it has them), with the list above it;
      typing filters and the first row is highlighted, ↑ / ↓ move the
      highlight with a hardware keyboard, and Enter picks it. The selected row
      carries a check mark. Search-first pickers (Category, Recipient, account,
      Currency) raise the keyboard on open; the checklist and Merge into do
      not. Desktop keeps the search above the list, with the same keys.
- [ ] 📱 iPhone home-screen app: open Category on Add transaction with 10+
      categories, hide the keyboard, then tap the search (repeat a few times,
      and with another keyboard language). Every time the sheet shrinks to
      the space above the keyboard: the handle, the title and the first rows
      stay on screen and the rest of the list scrolls; the top of the sheet
      never goes off the screen. Hiding the keyboard (✓) lets the sheet grow
      back down to its full height without first jumping up to the top of
      the screen. Opening Category from the amount (number keyboard up),
      hiding and re-raising the keyboard show no one-frame blink of the sheet
      in the wrong place. A list longer than the screen opens up to just
      below the status bar and its top stays there: the keyboard coming and
      going (✓, tapping the search, the number keyboard switching to the text
      one) only moves its bottom edge and the list between them scrolls, so
      with the keyboard up about 4 rows stay visible. A shorter list (Income
      with about 9 categories) rises above the keyboard as far as its rows
      need, up to the status bar, so 6 or more rows show, not 2, and it comes
      back down to its own height when the keyboard is hidden (✓). Filtering
      does not move the top in either case. The Add transaction page behind
      it stays still. From the second time a picker's keyboard has been up
      on the device, the sheet is already keyboard-sized when the search is
      tapped or the picker opens with the keyboard coming (it then fades in
      instead of sliding up), and the screen does not slide as the keyboard
      comes or goes. The "Type a name to create it" row stays reachable at
      the end of the list, with and without the keyboard.
- [ ] 📱 Rows in every picker sheet on a phone (a budget's Accounts /
      Savings accounts checklist, Category, Currency, Merge into) have the
      same rounded corners as the sheet's search field and OK button, not
      near-square ones.
- [ ] Row actions open bottom sheets (accounts, transactions, classifications,
      recurring, sessions, tokens, budgets).
- [ ] Long lists scroll smoothly; sidebar scroll position is remembered when
      navigating back.
- [ ] Plan grid is usable on tablet (taps open the item sheet; the fill handle
      and in-place cell editing are desktop-only, as expected).
- [ ] Toolbar buttons collapse labels to icons without overflow; no horizontal
      page scrolling anywhere.

---

## 14a. Desktop app (macOS and Windows shells)

Run in the desktop app (`APP_MODE` is `desktop`) after choosing "On this computer" (the
chooser and Econumo Cloud have their own sections below); a server install must be unchanged.
Every item applies to both shells unless marked Windows; the Windows-only ones follow, then
the store builds (`docs/desktop.md`, "Store builds"). "Direct" means the dmg, the Windows
installer or `make desktop-run`; the items above "Store builds" hold for the store builds too
unless they name the direct build. None of these is a phone item.

- [ ] No service worker is registered in the desktop app; a server install
      still registers it in production builds.
- [ ] Exchange rates with no setup: on a new local database, within a minute
      of the first launch with network, a EUR account's balance is converted
      into the USD total in the sidebar with a downloaded rate, and onboarding's
      "+ Add currency" lists the world's currencies. Started offline, the rates
      arrive within an hour of the network coming back.
- [ ] The app never shows the offline notice or the no-connection icon, and
      writes stay enabled when the machine has no network.
- [ ] The install banner and the Settings "Install the app" prompts do not
      appear.
- [ ] The app window opens on the user list, never on Sign in / Sign up:
      visiting `/login` or `/register` there lands on it, and so does a
      signed-out visit to any app page.
- [ ] First run (no users): "Create a user" with Name, Email (helper:
      only an identity for a later move to a server, no email is sent) and
      "Password (optional)" (helper: a forgotten password is reset only from
      Terminal), shown in the card itself with no dialog, no Cancel and no
      user list. "Create user" with the password
      left empty opens the app as the new user at once; the next launch shows
      its row without a lock. With a password of fewer than 8 characters the
      form refuses it; a taken email shows the server's "User already exists".
- [ ] With users: "Who is using Econumo?" lists the active users one under
      another (a row each: a round avatar, the name, a lock icon on a user
      with a password, a chevron), oldest first, with a quiet full-width
      "Add user" (a plain +, no circle) below a divider under the list, on
      wide and narrow windows alike. The logo, heading and rows hang from a
      fixed top position (on a wide window): opening a row, a wrong password
      or another message grows the card downward and never moves them. In dark
      mode the card stands out from a darker page.
- [ ] With a row or Add user focused, Up and Down move focus between the rows
      and Add user (stopping at the ends); in the password field they move
      the cursor as usual.
- [ ] Add user opens an "Add user" dialog over the list (the list stays
      visible behind it) with the same Name, Email, Password (optional)
      fields and helpers, and "Cancel" and "Create user" in the dialog's
      action row, the cursor in Name (a window narrower than 640px shows it as
      a bottom sheet instead, with the actions pinned to its bottom and no
      field focused on arrival). Enter in a field submits like "Create user".
      Tab stays inside the dialog. Cancel, Escape, the close button and a
      click outside each close it without creating anything, with focus back
      on Add user; reopening it shows empty fields. Creating a user
      there opens the app as the new user at once; a taken email shows
      "User already exists" inside the dialog.
- [ ] Clicking a user without a password signs in with one click (it shows
      "Signing in…" and a spinner in place of its chevron, the row at full
      strength while the others are disabled).
- [ ] Clicking a locked user expands its row in place (the row under the
      pointer does not move): the row becomes one light purple surface with a
      purple border, its chevron turns down, and the other rows and Add user
      stay as they were (no fading). Under the name a
      full-width field reading "Password", already focused, with a show/hide
      eye and a yellow arrow square at its right end inside the field (named
      "Sign in" for a screen reader), also in a 390px-wide window. Tab goes
      from the field to the eye (with a visible focus ring) and on to the
      arrow. Enter signs in like the arrow; while signing in the arrow spins
      and cannot be pressed again. The arrow or Enter with the field empty
      shows "Enter your password." and sends nothing. A wrong password shows
      "Incorrect password. Try again." under the field, with one red outline
      around the field and its arrow (also in dark mode), and clears it; the
      right one opens the app. Escape, or clicking the row again, collapses
      it with focus on the row; clicking another locked user collapses the
      first and expands that one. After
      too many wrong passwords: "Too many attempts. Try again in N min."
      under the field, and the row refuses to send until then, also after
      collapsing and reopening it; other users still open.
- [ ] `http://127.0.0.1:<port>` opened in an ordinary browser tab (no desktop
      key) shows the email + password sign-in instead of the user list,
      and `/profiles` there goes to it.
- [ ] That sign-in page has no "Forgot password?" button.
- [ ] Settings -> Personal settings has no "Change email" row.
- [ ] Settings and Settings -> Personal settings read "Log out", with the
      same "Log out" confirm dialog as a server; confirming lands on "Who is
      using Econumo?" (not Sign in), and no data of the user that was left
      shows on the way.
- [ ] A user without a password shows a "Set a password" row (and no Change
      or Remove password). It opens a dialog with New password, Confirm new
      password and the Terminal helper; empty fields say "Enter a new password."
      / "Confirm your new password.", a short one says the password needs at
      least 8 characters, different ones say "The passwords don't match.".
      "Set password" saves, says "Password set.", the rows become "Change
      password" and "Remove password", and the user's tile on the chooser
      gets a lock icon and asks for the password.
- [ ] A user with a password shows "Change password" and "Remove password".
      Remove password asks for the current password ("Enter your current
      password." when empty; a wrong one says "Incorrect current password. Try
      again." and clears the field) and warns that anyone on this computer can
      then sign in as the user with one click. Removing says "Password
      removed.", focus lands on the new "Set a password" row, and the chooser
      tile signs in with one click.
- [ ] Settings has no App lock row, visiting `/settings/profile/app-lock` lands
      on the home page, and the app never shows the lock screen, even after
      leaving the window or restarting, and even with a lock turned on by an
      earlier build.
- [ ] Settings has no "Shared access" row, and visiting
      `/settings/connections` lands on the home page. Sharing an account or a
      budget still offers every other user.
- [ ] In an ordinary browser tab on the app's address (no desktop key),
      Settings keeps "Log out" (it lands on the email sign-in) and shows no Set
      a password or Remove password row.
- [ ] Settings -> Automatic import (shown only with a bridge or a connection) has no Apple Wallet row and the Getting started Connect
      step does not offer Apple Wallet, even on a Mac.
- [ ] SimpleFIN is off in the local app, also when the app is started from a terminal with
      `ECONUMO_IMPORT_SIMPLEFIN=true`: Settings has no Automatic import row, the Getting started
      Connect step offers no bank, and `/settings/simplefin` shows the not-found page.
- [ ] Settings -> Personal settings -> Connected apps and the Getting started
      Connect step offer "Create a token": it shows the token once, the Claude
      Desktop config, the Claude Code command and the URL + header, each with a
      Copy button; the new token is listed in Settings -> Personal tokens, where
      it can be revoked. Under `econumo serve` with `ECONUMO_MODE=desktop` (no
      app executable) the Claude Desktop config is left out; the rest stays.
- [ ] With the app quit, Claude Desktop's next Econumo tool call answers
      "Econumo is not running. Open the Econumo app and try again."; after the
      app is reopened (even on a new port) the next call works without
      restarting Claude Desktop. While the app is still starting (before its
      window appears) a call answers the same "not running" message.
- [ ] Settings -> Personal settings -> Delete my data, user with a password:
      the "What will be deleted" box without the sharing note (even with
      other users), no "Automatic deletion after inactivity" row, the
      Password field and a "Continue" button. A wrong password shows
      "Password is not correct" and stays; the right one goes straight to
      "Confirm deletion" with no code step and no email. While the request runs,
      the loading dialog does not say "Sending confirmation code…".
- [ ] Delete my data, user without a password: no Password field; "Continue"
      goes straight to "Confirm deletion".
- [ ] "Confirm deletion" keeps the required download: the card reads "You can
      delete your data once you have it.", and "Delete my data" (red) stays
      disabled until "Download my transactions" succeeded or, after a failed
      download, "Continue without the file" was clicked. After step 1 the
      focus is on "Download my transactions". After a download the line reads
      "The download has started. Check that the file was saved before you
      delete your data." and the file is in Downloads. Above the
      button: "Your data is deleted right away. This cannot be undone in the
      app."
- [ ] If more than 15 minutes pass between "Continue" and "Delete my data",
      the click returns to step 1 with "This took too long. Continue again to
      delete your data." (no mention of a code); step 1's button reads
      "Continue" and continuing again works.
- [ ] The last step's wording follows the server's answer: a browser tab whose
      runtime config says server but that talks to a desktop backend (a code in
      the answer) still shows the immediate sentence, "Delete my data" and the
      deleted notice afterwards, never "Schedule deletion".
- [ ] If the final "Delete my data" fails with the app's own server error (HTTP
      500 "Internal Server Error", e.g. a failing wipe), the step stays with
      the message, the download and the unlocked button; nothing was deleted,
      the user is still listed, later requests keep working (no sign-out), and
      a second click deletes. A proxy error (502/503/504) or no answer instead
      keeps the local clean-up armed: if the deletion did happen, the next
      request signs the window out to "Your data was deleted.".
- [ ] A personal token of a desktop user cannot request the deletion
      (`request-user-deletion` answers 403 "Invalid credentials." and no code);
      the window's own session can.
- [ ] Clicking "Delete my data" deletes at once: the window lands on "Who is
      using Econumo?" with the neutral (not red) notice "Your data was deleted.",
      the deleted user is no longer listed (also after a restart), and
      `user:list-pending-deletion` does not show it. Backups in `backups/` made
      before the deletion still hold the user's data until newer starts replace
      them (`docs/desktop.md`). Deleting from an ordinary
      browser tab on the app's address (no desktop key) lands on the sign-in
      page with the same "Your data was deleted." instead of the server's
      "scheduled for deletion" text.
- [ ] "Delete my data" in the desktop app sends no "Your Econumo account was
      deleted" email (the app has no mail setup; with MAILER_DSN unset nothing
      about it is printed to the app's log either).
- [ ] Another user who shared an account with the deleted one keeps their own
      accounts and transactions; a transfer between the two became a
      correction on the remaining user's account that keeps the description.
- [ ] `ECONUMO_INACTIVE_USER_MONTHS` / `ECONUMO_USER_DELETION_DAYS` set in the
      environment have no effect in the desktop app: no inactivity row, and no
      user is marked or wiped by the daily job.
- [ ] Direct build: the dmg built by the Desktop (macOS) workflow sends analytics: events
      carry `app_mode` `desktop` (and `server` on a server install from an
      official build). A local `make desktop-run` or a dmg built by hand
      serves `"PRODUCT_ANALYTICS":false` and sends nothing to `t.econumo.com`, and so does
      the Windows installer, also when built by the workflow.
- [ ] Direct build: when a newer release is published, the desktop app shows the same
      "Econumo <version> is out" sidebar notice and Settings row as a server;
      clicking it opens the release notes on econumo.com in the default
      browser, not inside the app window.
- [ ] Mac (dmg and App Store build): a download that fails, for example with
      access to Downloads refused in System Settings -> Privacy & Security ->
      Files and Folders, shows a "The download failed" alert on the window with
      the reason; the window stays usable.
- [ ] Windows: `Econumo-Setup-<version>.exe` installs without an admin
      prompt into `%LOCALAPPDATA%\Programs\Econumo`, adds an "Econumo"
      Start menu entry (and a desktop shortcut only when its checkbox on the
      last page is ticked) and lists Econumo under Settings -> Apps ->
      Installed apps with its icon and version. "Open Econumo" on the last
      page starts it.
- [ ] Windows: the window opens on the user list, sharp on a 150% scaled
      display; the installed build's data lives in `%LOCALAPPDATA%\Econumo` (database, port,
      logs, backups, `WebView2`). Quitting and reopening keeps the user
      signed in.
- [ ] Windows: Ctrl+C / Ctrl+V and the right-click menu work in text fields;
      a CSV export lands in Downloads with Edge's download bubble; the CSV
      import's file picker opens; What's new and the SimpleFIN bridge link
      open in the default browser, as does any `target=_blank` link, and the
      window stays on the app.
- [ ] Windows: closing the window quits Econumo (no process left, the
      `listening` file gone); starting it again from the Start menu while it
      runs brings the open window forward instead of a second copy, and
      a launch while the first copy is still starting quits silently;
      starting it again right after closing the window (while the closing
      copy is still stopping its server) opens a new window once that copy
      has quit (within about 10 s), rather than doing nothing.
- [ ] Windows installer: running a newer installer while Econumo is open asks to close
      Econumo and quit any AI app that uses it (such as Claude Desktop), then
      retry; with the window closed but Claude Desktop still running, Retry
      keeps asking until Claude Desktop is quit; after that the upgrade
      completes and the data is kept. Uninstalling removes the program, shortcuts and the Installed apps
      entry, says where the data stays, and leaves `%LOCALAPPDATA%\Econumo`.
- [ ] Windows installer: `Econumo.exe help` in a cmd window prints the usage there,
      while `Econumo.exe version > v.txt` puts the version in `v.txt` and
      nothing on screen; the Claude Desktop config in "Connect an AI app" names
      `C:\\Users\\...\\Econumo.exe` with escaped backslashes and works.

### Local or Econumo Cloud (chooser and switching)

Run in the direct build on each shell, then once in each store build. The sections above
describe the local app; they apply after "On this computer" is chosen. None of these is a
phone item.

- [ ] First launch with an empty data folder: the window shows "Where would you like to use
      Econumo?" with "On this computer" ("Keep your data on this computer only.") and "Econumo
      Cloud" ("Use Econumo across your devices."), in the system language, buttons in
      sentence case. With the system in dark mode the page is dark from the first paint, and
      switching the system appearance while it is open restyles it at once. No server
      starts (no `listening` file, no `econumo.sqlite`), and the page is not an Econumo SPA
      screen. Closing the window quits the app.
- [ ] The language pill in the chooser's top-right corner shows the system language; picking
      another one in its list re-renders the chooser in that language at once, without leaving
      it. The next launch starts in the system language again.
- [ ] The "econumo.com" link under the chooser opens the website in the default browser; the
      window stays on the chooser.
- [ ] "On this computer" opens "Create a user" as before. The next launch opens the user list
      with no chooser, and `location.json` in the data folder reads `{"location":"local"}`.
- [ ] Upgrade path: with a data folder holding `econumo.sqlite` and users but no
      `location.json` (a copy of an earlier build's folder), the first launch goes straight
      to the user list with no chooser, and nothing is asked afterwards.
- [ ] "Econumo Cloud" opens the Cloud sign-in page in the window; the title reads
      `Econumo — app.econumo.com`; no local server starts and `econumo.sqlite` is neither
      created nor modified (its modified time is unchanged). The next launch opens Cloud
      directly. With `econumo.sqlite` replaced by a damaged file, a saved Cloud choice still
      opens Cloud.
- [ ] Switch Location… (Mac: Econumo menu; Windows: File menu) in each location opens the
      chooser with the current one marked and a Cancel; Cancel returns to where the window was.
- [ ] Local to Cloud and back, with a user signed in on each side: each side is still signed
      in after the switch, and an edit saved offline while on one side (no network, shown as waiting
      to send) is still waiting when you come back and sends once online. Local
      data is never deleted by a switch. Leaving local stops the server (no second Econumo
      process, `listening` removed) before Cloud shows; switching back right away opens the
      local app without "already running" or a port clash.
- [ ] Cloud unreachable at launch, no cached shell (network off, first visit): "Can't reach
      Econumo Cloud" appears with "Check your internet connection, then try again.", Retry and
      Switch Location…. Retry with the network back
      opens Cloud. Switch Location… opens the chooser, and "On this computer" starts the local
      app. A Cloud page answering 404 or 503 (a stamped test origin) shows the same recovery
      view; a CSV export in Cloud does not.
- [ ] Cloud offline after a visit: with the network off, a relaunch shows the cached app (not
      the recovery view), a transaction can be added, shows as waiting to send and is
      sent once the network is back.
- [ ] Local failure: with `econumo.sqlite` made unreadable (or the port held by another
      program), choosing or relaunching local shows "Econumo couldn't open the data on this
      computer." with Retry and Switch Location…. With the saved port held by another
      program, "This address is in use. A new address opens the same local database." shows
      under the heading, and a "Start on a new address" button with "Changes not yet sent stay
      at the old address." below a divider; using it opens the local app on another port (signed out there),
      and Cancel on the chooser afterwards still offers it.
- [ ] With the window on Cloud, a CLI command (`user:show`) still reaches the local database, and
      the Claude Desktop MCP relay answers "Econumo is not running on this computer. Choose On this
      computer to connect AI apps to local data."
- [ ] Analytics (store or official build): a Cloud launch sends `appDesktopCloud` (with the
      channel), a local launch sends `appDesktopLocal`, never both for one launch; the chooser
      sends nothing; a completed browser sign-in sends `appDesktopBrowserSignIn`.
- [ ] Windows: a PC whose WebView2 Runtime is too old for the shell shows "Econumo needs a
      newer Microsoft Edge WebView2 Runtime than the one on this PC." with the download page
      opening; a PC without it shows the "not installed" message as before.
- [ ] Developer check (a build with `go build -tags inspectable`, DevTools on F12): a page script that
      posts a non-string message to the window (Windows: F12 on the Cloud page, then
      `chrome.webview.postMessage({})` in the console) is ignored and the app keeps answering the
      next sign-in request. Release builds are covered by the Windows workflow's Cloud smoke.
- [ ] After a choice on the chooser ("On this computer", "Econumo Cloud", Retry, "Start on a new
      address") the clicked button shows a spinner and the choices are disabled until the window
      moves; clicking again sends nothing more. Switch Location… stays available. If a new address
      cannot be chosen, the chooser reloads on the local failure view with its buttons enabled.
- [ ] Keyboard on the chooser: Tab reaches each choice, then Cancel, with a clear focus outline;
      Enter or Space picks the focused choice. After Switch Location… on a recovery view, focus
      is on the chooser's question. A screen reader reads the current choice as "… Current".
- [ ] In the desktop window, when the system browser cannot be opened for a provider sign-in or
      link (the shell refuses or does not answer), the sign-in page and Settings → Linked accounts
      show "Couldn't open your browser. Try again."; a server refusing the start still shows "The
      sign-in provider returned an error. Please try again."

### Store builds (Mac App Store, Microsoft Store)

Run in the `mas` build (`desktop-mac.yml`, `channel: mas`, or TestFlight) and the `msstore`
package (`desktop-windows.yml`, `channel: msstore`, or the Store).

- [ ] The first-run "Create a user" form and the "Add user" dialog show "Econumo
      shares anonymous usage data to help improve the app. You can turn this off
      in Settings." with a "Privacy policy" link that opens
      econumo.com's privacy policy in the default browser. A direct build shows no
      such line on either screen.
- [ ] First launch opens the window on "Create a user"; `/econumo-config.js`
      serves `DESKTOP_CHANNEL` `mas` (or `msstore`) and `"PRODUCT_ANALYTICS":true`.
      After creating a user, quitting and reopening, the user is still signed in.
- [ ] Mac App Store build: the data (database, `port`, `logs/`, `backups/`) is in
      `~/Library/Containers/com.econumo.app/Data/Library/Application Support/Econumo`;
      nothing is created in `~/Library/Application Support/Econumo`, and a direct
      build's database there is unchanged.
- [ ] Microsoft Store build: the data (database, `port`, `logs`, `backups`,
      `WebView2`) is in `%LOCALAPPDATA%\Packages\<package family>\LocalState\Econumo`;
      with the installer build also installed, every file in its
      `%LOCALAPPDATA%\Econumo` is unchanged, and starting either build while the
      other runs opens or brings forward its own window only.
- [ ] A CSV export lands in Downloads (Mac: revealed in Finder; Windows: Edge's
      download bubble).
- [ ] The CSV import's file picker opens and the import works.
- [ ] Connected apps -> "Create a token": the Claude Desktop config's `command` is
      `/Applications/Econumo.app/Contents/MacOS/Econumo` (Mac) or
      `%LOCALAPPDATA%\Microsoft\WindowsApps\<package family>\econumo.exe`
      with escaped backslashes (Microsoft Store). That path run from Terminal with
      `user:change-password <email> <new>` exits 0, and the user then signs in
      with the new password in the store build's window.
- [ ] Claude Desktop with that config makes an authenticated tool call while the
      store app runs, and answers "Econumo is not running…" after the app quits.
- [ ] No "Econumo <version> is out" notice in the sidebar or Settings, even when
      a newer release is published and with `ECONUMO_CHECK_UPDATES` set; the app
      sends no request for GitHub releases.
- [ ] Microsoft Store build: updating to a newer package version keeps the users
      and data. Uninstalling removes the app, the `econumo.exe` alias and the whole
      `LocalState\Econumo` folder (database and backups); an installer build's
      `%LOCALAPPDATA%\Econumo` stays.

### Econumo Cloud in the desktop window

Run against a Cloud instance with `ECONUMO_BILLING_URL` set, opened in each build's window
(the shell appends `EconumoDesktop/<version> (<channel>)` to the user agent) and, for
comparison, in a browser.

- [ ] Mac App Store window, one account per case: own trial ending within 3 days, own
      read-only, a sale running, a partner whose trial ends within 3 days, a read-only
      partner. On every screen, the first paint after a relaunch included: no top banner
      with "Manage subscription", "Get the deal", a sale or a subscription countdown; no
      Billing group in Settings; Connections shows no "Pay for {name}" button and no
      "Subscription ends in …" line (a read-only partner still reads "Read-only"). The
      read-only account still sees "Your account is read-only — you can view and export
      your data, but not add or change it", and Settings → Profile → Delete my data opens.
- [ ] The same accounts in a browser, the direct window and the Microsoft Store window
      show the banners, the Billing group and "Pay for {name}" exactly as before.
- [ ] Sign-up in the Mac App Store or Microsoft Store window shows "Econumo shares
      anonymous usage data to help improve the app. You can turn this off in Settings."
      with a "Privacy policy" link under the terms line. The direct window and a browser
      show no such line.
- [ ] In any build's window: Settings → Notifications has no Push notifications row, while
      the Inbox switch and the Telegram row work; no install banner, popup or "Install the
      app" row appears; the sign-in and sign-up forms offer no custom server. A browser on
      the same instance still shows the Push row and its install offers.
- [ ] Mac App Store and Microsoft Store windows show no "Econumo <version> is out" notice.
- [ ] Google sign-in from the Cloud login page: "Finish signing in in your browser" with
      Cancel shows in the window and the provider opens in the default browser; after
      approving, the browser tab shows "You can close this tab and return to Econumo.", the
      address bar no longer holds the code after the page loads, the Econumo window comes to
      the front and is signed in. Repeat in Safari, Chrome and Edge (the form post is accepted
      in each; a browser that sends `Origin: null` on it is refused and the window stays
      waiting until it times out).
- [ ] Sign in with Apple the same way (Apple returns by form POST); also with a custom OIDC
      provider when the instance has one.
- [ ] Settings → Sign-in methods → link a provider from the Cloud window: the
      browser round trip ends with the provider linked and the window in Settings; a provider
      already linked to another account shows its message in Settings.
- [ ] A refused sign-in (denied at the provider, an account that already has a password, an
      unverified email) returns to the window with the same message the login page shows, and
      the waiting dialog closes.
- [ ] Cancel in the waiting dialog closes it; finishing the abandoned attempt in the browser
      afterwards changes nothing in the window. A second provider click while one is waiting
      replaces the first attempt, and only the second's result signs in. Switch Location… or a
      reload during the wait drops the attempt and a late browser return is ignored.
- [ ] With the direct build and a store build both installed and running, a sign-in started
      in one never signs in the other.
- [ ] Log out in Cloud ends the session and shows the login page in the window (an OIDC
      account also opens the provider's end-session page in the browser).
- [ ] In Cloud, a CSV export from Settings → Data downloads to the system Downloads folder,
      and a link that downloads from another origin is refused (no file); an ordinary
      `https:` link opens the default browser, not the window. Both shells.

---

## Maintaining this plan

- This document lives at `docs/regression-test-plan.md` and is part of the
  definition of done for behavior changes: **any PR that changes
  user-observable behavior must update the affected checklist items** (add
  cases for new features, edit changed flows, delete removed ones).
- Keep items phrased as verifiable outcomes ("X happens"), not instructions
  ("click X").
- Keep the 📱 markers accurate — they drive the mobile/tablet passes.
- When a regression escapes to production, add a checklist item that would
  have caught it.
