# Hidden-account transfer alignment: implementation plan

Design: `docs/superpowers/specs/2026-12-17-hidden-account-transfer-alignment-design.md`.

The placeholder, its desktop test and the regression-plan item are already committed
(`fix(web): Keep the actions column on rows without a menu, so amounts align`). What is
left comes from the design review.

## Task 1: compact test covers the hidden transfer

File: `web/src/features/accounts/AccountPage.test.tsx`, test
`compact: rows reserve no actions column`.

1. Extract the hidden transfer (`t-hidden`, `accountId: 'a-not-visible'`,
   `accountRecipientId: 'a1'`) into one `hiddenTransfer` constant used by the desktop and
   the compact test.
2. Render the page on compact with `[hiddenTransfer, ...fixtureTransactions]`; wait for
   both `tx-t-hidden` and `tx-t1`; assert no element with a `data-testid` starting with
   `actions-placeholder-` exists and that neither `actions t1` nor `actions t-hidden` is a
   button on the page.
3. Check it fails against a deliberately broken component (placeholder rendered on
   compact too), then restore the component.
4. Run `pnpm exec vitest run src/features/accounts/AccountPage.test.tsx` and
   `pnpm exec tsc -b --noEmit` in `web/`; commit.
