# Notifications settings: one row per channel

## Why

On a phone the Notifications page showed seven equal-weight text buttons (Send test three
times, Turn off, Remove, Disconnect), the hours picker wrapped onto its own line, and every
channel switched on and off differently. The owner found it overloaded.

## Approaches

Three were mocked and reviewed with Codex (gpt-6.2-astra, max reasoning):

- **A. Switches everywhere**: every channel becomes a switch, and one "Send a test" goes to
  all channels. Rejected: turning Telegram off is a destructive unlink hidden behind a
  switch, and the broadcast test needs several requests.
- **B. Rows that open a sheet** (picked): each channel is one row with a status line, and its
  actions live in a sheet.
- **C. Status dots + "⋯" menu**: compact, but setup and repair (Telegram code, Add to Home
  Screen) end up hidden in a menu.

Two finishes were compared for B: H1 keeps Send test inside each channel's sheet, H2 adds a
"Send a test…" picker on the main screen. Both reviewers chose H1: a test confirms a channel
right after you connect it, so it belongs where you connect.

## Design (H1)

Main screen, no intro box (the Low balance hint already says it):

- **Send notifications between** group: a Start time row and an End time row, each showing
  its hour as the row's value. Tapping one opens the existing hour picker directly (same
  ranges and end-follows-start rule). "In your time zone." is the group footer. A first build
  put both selects in a sheet behind one "9 AM – 10 PM" row. That stacked the picker sheet on
  top of the range sheet and took three taps to change an hour, so it was dropped.
- **What to notify about** group: the Low balance switch.
- **Channels** group: the Inbox switch inline. "Push notifications ›" shows this device's
  state plus the number of other devices. "Telegram ›" shows Connected · name, Reconnect
  needed, Enter the code, or Not connected. The Telegram row stays hidden when the bot is
  unavailable and nothing is linked. The first-run push prompt card stays as it is.
- **Push sheet**: "This device" is a switch (the tap is a user gesture, so the permission
  prompt is allowed; on refusal it stays off and the blocked hint shows), with Send test
  under it while it is on. Under "Other devices", each device shows its state and a "⋯" menu
  with Send test (active devices only) and Remove. The install, unsupported and checking
  hints read as today.
- **Telegram sheet**: holds the existing flow unchanged: Connect → Open Telegram → code entry
  (Confirm/Cancel), the reconnect hint, and once connected, Send test and Disconnect (still
  behind a confirmation).
- Sheets use `ResponsiveDialog` (a bottom sheet on phones, a centred dialog on desktop). The
  row component owns every piece of state (pairing, link wait, pending-push retry), and only
  the sheet's body unmounts, so closing a sheet loses nothing.
- Offline: every switch, select and button stays disabled through `useOnline`, as today.

## Left to the builder

Exact spacing; the wording of the new short status strings (added to all 11 catalogues).
