# One order for apps and accounts

**Date:** 2027-01-01
**Status:** Approved for implementation planning. Changed by the addendum at the end (a group "Apps"
instead of a real folder), which wins wherever the two disagree.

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
  `AcceptAccess` (`nextKey`) and the app moves below. Ties sort by id, as today.
- Placement rows outlive an uninstall of an official app, so reinstalling puts it back where it
  was. An app installed by address loses its client on uninstall, and the row with it. Rows of
  uninstalled apps are harmless siblings: nothing anchors on them.
- `folders.is_apps` marks the folder new apps go to. It survives a rename and never leaves the
  server. At most one per user (a partial unique index): giving the mark to another folder
  clears the old one first.
- **Repair before an anchored placement** (a move, and rule 2 below). A row can be keyless (legacy accounts) or share its key with another
  (two writes at once picked the same next key, as two account creations can today). No key fits
  between such rows, so a move first runs the existing repair over the mixed list: when the
  sorted list holds an empty or repeated key, `sortkey.Resequence` rewrites it and each changed
  key is saved to its own table. Only then is the row placed.
- **Concurrency.** Installs and the two app order routes hold the user row lock; account and folder
  writes do not, and do not gain one (they run inside larger transactions with their own lock
  orders). Two writes at once can leave a repeated key (id breaks the tie, the next move repairs
  it), two folders named "General", or a move undone by another tab's repair. Each costs at most a
  second drag and can happen today; no row is lost. On PostgreSQL `replace-folder` and a repair
  inside `move-account` write several placement rows without the user lock, so two tabs at the same
  moment can deadlock: one request fails and rolls back, and nothing is lost.
- **Folder-first order.** The order a user sees is folder position, then key, then id; rows
  without a folder come last. One comparator on the server (`get-app-list`, rule 2 below,
  `set-app-order`) and one on the client (sidebar, rail, phone app menu, Settings > Apps) use
  it. Key order alone is only meaningful inside a folder.

## Placing an installed app

`account.Service.PlaceApp(ctx, userID, appID, installed, folderName)` runs in the install's transaction
(the user row is locked there, so two installs cannot both create the folder). No-op when a row
exists with a folder. Otherwise the app goes, in this order:

1. to the end of the `is_apps` folder, when it is visible;
2. right after the user's last installed app that stands in a visible folder, in that folder
   (the user deleted the Apps folder and keeps apps elsewhere);
3. to the end of a visible folder already named like the default, which becomes `is_apps`;
4. to a new folder with that name, `is_apps`, appended after the last folder. When the user has
   no folder at all, a "General" folder (the name the first account's folder gets) is created
   before it, so the first account does not land among the apps. A name another folder has
   gets a number ("Apps 2"), as the onboarding archive folder does.

"To the end" is a key past every key of the user, of either kind.

The name is the catalogue's `apps.sidebar.group` in the user's stored language, not the
request's, since the operator can install an app for everyone. The Chinese name has two
characters; the 3-64 rule is checked on input, not on this name, and a rename still obeys it.

Paths that make an app installed and so call it: `putBackGlobal`, `insertUserApp`, `approveApp`
with `putBack`, `installEachUser` (`app:install`) and
`MakeAppGlobal`'s owner row. The older step `20261227000000`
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
  id of an account or an app, null for the front. The app must be installed; one without a
  placement gets its first row here. Answers the app's `AppView`, like the other app writes,
  which the client puts into its cached list before refetching. While apps are switched off it
  answers `app_not_found` and writes nothing.
- `POST /api/v1/account/move-account`: `afterId` may now also be an app's id. Everything else
  is unchanged; a client that knows only accounts keeps working.
- `POST /api/v1/apps/set-app-order` stays for tabs still running the previous build. It takes
  the named apps that are installed and placed in a visible folder, and hands their places
  (folder and key) out again in the given order. It moves no account and never an app into or
  out of a hidden folder; every other id is ignored, as unknown ids are today (a repeated id is already refused by
  the request's validation).
- App rows gain `folderId` (or null) and `sortKey`, in every answer that carries an `AppView`;
  `get-app-list` comes in the folder-first order. Account rows gain `sortKey` in every answer
  that carries one (the lists, create, update, the lists embedded in transaction writes), since
  each replaces a cached row; a pending invite has `""`. `position` stays the dense index among
  accounts.
- `replace-folder` also moves the folder's apps, and refuses a folder as its own replacement
  (today that deletes it and leaves its accounts without a folder). `hide-folder` hides its apps from the sidebar
  and the phone's app menu; they stay installed and listed in Settings > Apps.
- `create-account` and `accept-access` with a BLANK `folderId`: an error once the user has a folder,
  with one new exception: the user has no account and a folder holds an app or is `is_apps`. Then
  the account goes to the first visible folder that holds no app and is not `is_apps`, else to a
  hidden "General" of that kind, which is shown again, else to a new "General" (numbered when the
  name is taken). An UNKNOWN `folderId` is handled as before.
- Where the server itself picks the folder (onboarding's `save-accounts` for new and unhidden
  accounts, an account `import-transaction-list` creates), it follows the same rule for a user with
  accounts too: the first visible folder that is not apps-only, else a hidden "General" that is not,
  shown again, else a new one (`account.Service.DefaultFolder`). A folder for apps that holds an
  account is not apps-only. The account and its folder are one unit: a refused account leaves no
  folder made or shown again. The client counts the kept places of uninstalled apps as well, but
  does not know the `is_apps` mark.

### Why the key goes on the wire

The sort key spec keeps keys on the server and sends a dense `position`. That works for one
list. Here the client merges two lists fetched by separate requests, and the account list is
replaced by the answer of every transaction write. Combined dense positions from two moments
disagree: deleting the first account would shift the accounts by one against the cached apps,
and rows would swap until the next refetch. Keys of rows that did not move stay the same, so two
lists of different age still merge. The exception is the repair, so a move refetches both
lists. The key is opaque: compared bytewise, never computed by
the client. MCP tool answers leave it out.

## Migration

- `20270102000000.sql`: the table and the column, both engines.
- `20270102000001` command `migration:place-apps`: places every installed app that has no placement.
  Installed means what the launcher means (`installed()`): a row that is not `uninstalled`, or no
  row at all for an app the user installed by address. It reads the clients directly, not
  `ListUserApps`, so it also covers apps that are inert now and a server with `ECONUMO_APPS` off,
  whose order would otherwise be lost. Every user is covered, inactive ones too. The order is
  today's: the `apps_order` option, then the rest by the client's creation time and id. One
  transaction per user, idempotent. A user whose stored ids or keys are malformed is skipped with a
  warning, so that one corrupt row cannot stop every boot; their apps stay without a place.
  `app:install` treats such a user the same way. Any other error fails the step. Nothing else reads
  the option afterwards.

## Web

- `features/sidebar/` holds the combined tree. `buildSidebarTree` takes accounts, folders and
  launcher apps and returns visible, non-empty folders with mixed rows. Accounts keep their
  order by `position`; apps are merged in by key. A folder's total counts its accounts only and
  is not shown when it has none. Folderless accounts and unplaced apps form trailing groups. A row, app or account, whose folder the cached folder list does not know
  yet goes there too, so it never vanishes between two answers.
- Cache: installing an app refetches folders (one or two may be new); creating or accepting an
  account refetches them when its folder is not in the cache; deleting a folder refetches
  folders, accounts and apps; a move refetches accounts and apps.
- The "create account" prompt shows while no account row is visible in the sidebar (no account, or
  all of them in hidden folders), whether or not an app is installed. Where the client picks a
  folder for a new or accepted account on its own, it takes the first folder that is not apps-only
  (it holds an app and no account), so moving Apps to the top does not turn it into the default.
  With none left it sends a blank id and the server decides; where the server would refuse a blank
  id, the dialogs send a folder instead, a visible one first, and the CSV import makes one.
- The rail is the same order, flat.
- The phone's app menu lists the apps in sidebar order, without those in hidden folders except
  the open one.
- Long press: `TouchSensor` and `MouseSensor` with the 500 ms delay of the transaction history.
  The lifted row stays in place, dimmed, and a copy follows the pointer; a line marks where the
  row would land. In the desktop list the line is horizontal and the halves of a row are upper
  and lower; in the phone and tablet grid it is vertical and the halves are left and right, in
  reading order. Anywhere else inside a folder (its header, folded or not, or the space after
  its last tile) means the folder's end, and its header lights up. Over the space after the
  last tile a line after that tile shows too, since the header of a long folder may be out of view;
  neither shows when the drop would change nothing. There is no
  live rearrangement: moving the row to another folder would remount it, and a touch drag ends
  when the element it began on leaves the page. It also rules out the reflow loop
  `rowCollisions` guards against in Settings. Nearing an edge scrolls the list. The click that ends a
  drag opens nothing.
- While a move is pending a snapshot of the dropped arrangement is shown, with live content: until
  the server has answered and both lists were refetched or the refetch gave up. A failure restores
  the old one with the usual error toast, and one without an answer also refetches both lists.
- Dragging needs a connection and no other move in flight. A read-only account can move apps,
  not accounts. An app can be lifted only when the app list came from the server in this
  session (`isUsableNow`), never one known only from a saved record. While the app list is
  not such an answer, an account's anchor is the nearest account above it, not an app. The trailing groups take
  no drops; their rows can be dragged out into a folder.
- An anchor that is gone by the time the server reads it appends, as for accounts today; the
  refetch then shows the real place.
- `useMoveAccount` patches the account cache with the nearest account above in the target
  folder as its local anchor, since an app id means nothing in that list.
- Settings > Accounts: rows of both kinds, the existing grips, live preview and keyboard. An
  app row opens that app's settings.
- Deleting a folder moves its rows to the first other visible folder (today it is the last
  folder, which would now be Apps). The first folder can be deleted when it holds no account. Without
  another visible folder the rows go to the first other one; the only folder cannot be deleted.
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

## Also in this change

`AppAccessRoutes` and the read-only allowlist for `move-app`, OpenAPI docs, goldens, both
engines, `wipeguard` (the table cascades with its user), the `APP_REORDER` event on the new
call, `useOnline`, the help lines in all 11 catalogues, `regression-test-plan.md`,
`internals/embedded-apps.md`, `internals/database.md`, `docs/apps.md` where it describes the
launcher, and migration tests from a database before and after the older preinstall step.

## Addendum 2027-01-01: review round 1

**Decision.** "Apps" is not a folder. It is the trailing group the sidebar already has for apps
without a place: shown after every folder while it holds an app, gone when it is empty. A newly
installed app always goes there. Nothing creates a folder, on install or in the migration.

### What the user sees

- The group "Apps" holds every installed app that stands in no folder. It cannot be renamed,
  hidden, moved or deleted, and takes no accounts.
- An app dragged into a folder stays there, also over an uninstall and a reinstall of an official
  app. An app dragged back onto the group (while it shows) leaves its folder.
- Order inside the group is the launcher order of before: the saved `apps_order`, then the
  clients' creation. It cannot be changed by dragging: a drop within the group does nothing. An app
  dropped onto the group takes its place in that order, wherever in the group it was dropped.
- To have all apps on top, the user makes a folder in Settings > Accounts.
- After the update nothing has moved: every app is in the group, in the order it had.

### Storage

- `app_placements` holds only apps that stand in a folder: `folder_id NOT NULL`, `ON DELETE
  CASCADE`. No row = the group. `model.AppPlacement.FolderID` is a plain id.
- `folders.is_apps`, its index, `SetAppsFolder` and every read of the mark are dropped. The branch
  was never released, so `20270102000000.sql` is edited in place on both engines, and the command
  step `20270102000001` (`migration:place-apps`) with all its code and queries is removed.
- The shared key space, the repair before an anchored placement, and `replace-folder` moving the
  apps of a folder stay.

### Server

- Removed: `PlaceApp` and every call of it (installs, approvals, `app:install`, `MakeAppGlobal`),
  the savepoint and warning in `app:install`, the folder name in the user's language,
  `ListUsersWithApps`, `PlaceInstalledApps`, `ReorderApps`. Those paths are again as on `main`.
- `get-app-list`: first the placed apps, folder-first as before, then the rest in the launcher order
  (`AppOrderStore.GetAppOrder`, then creation) with `folderId: null`, `sortKey: ""`.
- `set-app-order` is as on `main`: it stores the order, which now only orders the group. It stays for
  tabs of an older build.
- `move-app`: `folderId` may be null = back to the group: the placement is deleted and `afterId` is
  ignored. Everything else is unchanged.
- `create-account` and `accept-access` with a blank or unknown `folderId` are as on `main` again: the
  exception for a user whose only folders were made by apps (`folderBesideApps`) has no reason left.
- `DefaultFolder` and `CreateAccountInDefaultFolder` stay, since a user may keep a folder of their own
  for apps at the top: the first visible folder that does not hold an app and no live account, else a
  hidden "General" that is not such a folder, shown again, else a new "General".

### Web

- An APP that stands in a folder may be dropped on the apps group; an account never, an app already in
  the group never. The target is the whole group, its header, rows and empty space alike: in the
  sidebar its header lights up and no line shows.
- Inside the client the group keeps its id (`LOOSE_APPS_ID`) as `RowMove.folderId`, and `useMoveRow`
  sends null for it. Its `afterId` is the group's last other row, so the pending arrangement shows the
  app last until the lists are fetched again.
- Settings > Accounts: the group takes such an app by pointer and by the arrow keys, as the last
  section. In the preview it always stands last in the group: hovering a row of the group, or stepping
  inside it, gives no other place, and one key press up leaves the group again. `rowCollisions` counts
  the group's section as a target though it is not empty, and never the group for accounts without a
  folder.
- An empty group does not show, so an app cannot be dragged back once every app stands in a folder.
  Accepted: nothing depends on the group, and the next installed app shows it again.
- An install no longer refetches the folders.
- `blankFolderAccepted` is true only for a user without folders. `folderForNewAccount` (first visible
  folder that is not apps-only, else the first visible, else the first) stays. The CSV import takes the
  first visible folder that is not apps-only, else the first visible one, and makes a folder only when
  every folder is hidden.

### Tests

Those of the removed behaviour go. New: an app installed for the first time has no placement and
no install path changes a folder; a reinstalled official app is back in its folder, or in the group
when that folder is gone; the list's order with placed and unplaced apps and a saved order; `move-app` to
null and back; deleting a folder's row leaves its apps in the group; the migration leaves folders
untouched; dropping an app onto the group in the sidebar and in Settings by pointer and keys; an
account over the group is refused. Regression plan, internals, `docs/apps.md`, help lines and the
companion skill say "the group Apps" instead of a folder.
