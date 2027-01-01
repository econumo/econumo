# One order for apps and accounts

**Date:** 2027-01-01
**Status:** Approved for implementation planning

## Problem

The sidebar lists the account folders and, after the last of them, a fixed group "Apps".
Nothing can be placed above the accounts, so a user with a long account list scrolls past all
of it to reach an app they open many times a day.

Example: 24 accounts in three folders and the app Checklists. Checklists is always row 28. The
user wants it as the first row of the first folder.

## Result

- Accounts and apps are rows of one list inside the user's folders. Any of them can stand in
  any folder, in any order.
- The first installed app creates a folder "Apps" (in the user's language) at the end of the
  folder list, so the sidebar looks as before. It is an ordinary folder: it can be renamed,
  moved, hidden, filled with accounts, and deleted.
- In the sidebar a long press (finger or mouse) lifts a row. Settings > Accounts shows the same
  mixed folders with its grips, which also serve the keyboard.

Out of scope: dragging a whole folder in the sidebar (Settings > Accounts does it), reordering
in the collapsed icon rail, moving rows offline.

## Storage

The `account` feature owns the whole order: it already owns folders, memberships and the
per-user account keys. Apps enter it as opaque ids.

```sql
CREATE TABLE app_placements (
    user_id, app_id,            -- PRIMARY KEY (user_id, app_id)
    folder_id NULL,             -- -> folders ON DELETE SET NULL
    sort_key                    -- pgsql: TEXT COLLATE "C"
    created_at, updated_at
)                               -- user_id -> users, app_id -> oauth_clients, both ON DELETE CASCADE
ALTER TABLE folders ADD COLUMN is_apps  -- BOOLEAN NOT NULL, default off
```

- `app_placements.sort_key` and `accounts_options.sort_key` are ONE per-user key space. Every
  place that computes a key counts both kinds as siblings: `MoveAccount`, `CreateAccount`,
  `AcceptAccess` (`nextAccountKey`) and the app moves below. Ties sort by id, as today.
- Placement rows outlive an uninstall of an official app, so reinstalling puts it back where it
  was. An app installed by address loses its client on uninstall, and the row with it. Rows of
  uninstalled apps are harmless siblings: nothing anchors on them.
- `folders.is_apps` marks the folder new apps go to. It survives a rename and never leaves the
  server.

## Placing an installed app

`account.Service.PlaceApp(ctx, userID, appID, folderName)` runs in the install's transaction
(the user row is locked there, so two installs cannot both create the folder). No-op when a row
exists with a folder. Otherwise the app goes, in this order:

1. to the end of the `is_apps` folder, when it is visible;
2. right after the user's last installed app that stands in a visible folder, in that folder
   (the user deleted the Apps folder and keeps apps elsewhere);
3. to the end of a visible folder already named like the default, which becomes `is_apps`;
4. to a new folder with that name, `is_apps`, appended after the last folder. When the user has
   no folder at all, a "General" folder (the name the first account's folder gets) is created
   before it, so the first account does not land among the apps. A name taken by a hidden
   folder gets a number ("Apps 2"), as the onboarding archive folder does.

"To the end" is a key past every key of the user, of either kind.

The name is the catalogue's `apps.sidebar.group` in the user's stored language, not the
request's, since the operator can install an app for everyone. The Chinese name has two
characters; the 3-64 rule is checked on input, not on this name, and a rename still obeys it.

Paths that make an app installed and so call it: `putBackGlobal`, `insertUserApp`, `approveApp`
with `putBack`, `installEachUser` (`app:install`) and
`MakeClientGlobal`'s owner row. The older step `20261227000000`
(`MaterializePreinstalls`) runs today's code against a schema without the table, and cannot move
to a later version: `20261227000001.sql` gives every user a row for each official app, after
which it would install nothing. So it installs without placing, and the new step below places
its apps in the same boot.

An installed app without a placement is never lost: the API answers `folderId: null`,
`sortKey: ""`, and the sidebar shows such apps in a trailing "Apps" group, as today. The same
group holds apps opened only from a saved offline record.

## API

- `POST /api/v1/apps/move-app` `{id, afterId, folderId}`, session only, allowed for a read-only
  account like `set-app-order`. `folderId` is required and must be the user's. `afterId` is the
  id of an account or an app, null for the front. The app must be installed. Empty result; the
  client refetches the list. Nothing is written while apps are switched off.
- `POST /api/v1/account/move-account`: `afterId` may now also be an app's id. Everything else
  is unchanged; a client that knows only accounts keeps working.
- `POST /api/v1/apps/set-app-order` stays for tabs still running the previous build. It hands
  the named apps' current places (folder and key) out again in the given order, so it permutes
  the apps among the slots they hold and moves no account.
- `get-app-list` rows gain `folderId` (or null) and `sortKey`, and come in key order, unplaced
  ones last. Account rows gain `sortKey`. `position` stays the dense index among accounts.
- `replace-folder` also moves the folder's apps. `hide-folder` hides its apps from the sidebar
  and the phone's app menu; they stay installed and listed in Settings > Apps.
- `create-account` and `accept-access` with a blank `folderId`: still allowed only for a user
  without folders, where a user whose only placed things are apps (an `is_apps` folder exists,
  no account stands in any folder) counts as one; the account goes to the first visible folder
  that is not `is_apps`, or to a new "General".

### Why the key goes on the wire

The sort key spec keeps keys on the server and sends a dense `position`. That works for one
list. Here the client merges two lists fetched by separate requests, and the account list is
replaced by the answer of every transaction write. Combined dense positions from two moments
disagree: deleting the first account would shift the accounts by one against the cached apps,
and rows would swap until the next refetch. Keys of rows that did not move never change, so two
lists of different age still merge. The key is opaque: compared bytewise, never computed by
the client. MCP tool answers leave it out.

## Migration

- `20270102000000.sql`: the table and the column, both engines.
- `20270102000001` command `migration:place-apps`: for every user with an installed app that has
  no placement, place the apps in today's launcher order (the `apps_order` option, then the
  rest), creating the folder as above. One transaction per user, idempotent. The option is not
  read after that.

## Web

- `features/sidebar/` holds the combined tree. `buildSidebarTree` takes accounts, folders and
  launcher apps and returns visible, non-empty folders with mixed rows. Accounts keep their
  order by `position`; apps are merged in by key. A folder's total counts its accounts only and
  is not shown when it has none. Folderless accounts and unplaced apps form trailing groups.
- The "create account" prompt shows while the user has no account, whether or not an app is
  installed.
- The rail is the same order, flat.
- The phone's app menu lists the apps in sidebar order, without those in hidden folders except
  the open one.
- Long press: `TouchSensor` and `MouseSensor` with the 500 ms delay of the transaction history.
  The lifted row stays in place, dimmed, and a copy follows the pointer; a line marks where the
  row would land, and a folded folder's header lights up (the row goes to its end). There is no
  live rearrangement: moving the row to another folder would remount it, and a touch drag ends
  when the element it began on leaves the page. It also rules out the reflow loop
  `accountCollisions` guards against. Nearing an edge scrolls the list. The click that ends a
  drag opens nothing.
- The dropped arrangement stays on screen until the server answers; a failure restores the old
  one with the usual error toast.
- Dragging needs a connection. A read-only account can move apps, not accounts.
- Settings > Accounts: rows of both kinds, the existing grips, live preview and keyboard. An
  app row opens that app's settings.
- Deleting a folder moves its rows to the first other visible folder (today it is the last
  folder, which would now be Apps). The first folder can be deleted when it holds no account.
- Settings > Apps follows the sidebar order and loses its own drag, which would be a second
  place to set half of the same order.
- The help lines on both settings pages say that a press and hold moves a row in the menu.

## Tests

- Go: placement rules 1-4 and the hidden-name case; keys with mixed siblings; create and accept
  after a last app; replace-folder with apps; blank `folderId` with an Apps folder only;
  `set-app-order` permutation; every install path places; the step is idempotent, keeps
  `apps_order`, and an upgraded database shows the same order; apps off writes nothing. Both
  engines through the parity and engine-compare suites.
- Web: merging, including lists of different age; drop resolution (before, after, folded
  folder, own slot); long press by touch and mouse, short press still opens; read-only and
  offline; settings page with mixed rows.
- Playwright by hand at phone and desktop widths, with a list longer than the screen.
