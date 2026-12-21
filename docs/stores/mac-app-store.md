# Mac App Store listing

Version 1.9.1 (build 355.0.56), submitted 2026-12-20, released automatically on approval. It
replaced 1.9.0 (build 354.20.24) in review: the same app with SimpleFIN switched off.
Name, subtitle, category and privacy policy belong to the app record, which the future
iPhone/iPad app shares.

## App information

- Name: `Econumo`
- Subtitle: `Plan your year, month by month`
- Category: Finance
- Privacy policy: https://econumo.com/docs/legal/privacy-policy/
- Support URL: https://econumo.com/docs/contact-us/
- Marketing URL: https://econumo.com
- Content rights: yes, the app has the rights to its third-party content (open-source icons and
  fonts, exchange rates).
- Age rating: 4+. Every content question is No or None; not Made for Kids.

The listing mentions no price, purchase or subscription (guideline 3.1.3(f)): Econumo Cloud is
named only as a place to sign in.

## Promotional text

```text
Plan income, savings and expenses for the whole year in one grid, then see what is left to spend in every category. Keep your data on this Mac or in Econumo Cloud.
```

## Keywords

```text
budget,planner,personal finance,expense tracker,money,savings,household,spending,envelope,yearly
```

## Description

```text
Econumo is a budget planner for the whole year, month by month. Set a plan for your income, savings and expenses, record what you actually spend, and see how much is left in each category.

Choose where your data lives
On first launch you pick one of two locations:
- On this Mac: no account needed. Your budget is stored on this Mac and works offline.
- Econumo Cloud: sign in to your Econumo Cloud account to use the same budget on your other devices.

What you can do
- Plan income, savings and expenses for the months ahead in one grid
- Compare planned and actual amounts, with unspent money carried over
- Track bank accounts, cards, cash and savings in several currencies
- Add transactions by hand or import them from a CSV file
- Keep an eye on debts, recurring payments and savings
- See reports on your spending, income and net worth
- Keep separate profiles for people who share the Mac
- Connect Claude or another AI assistant that supports MCP, if you want to
- Use it in 11 languages, in light or dark mode
```

## Screenshots

The eight in [screenshots/](screenshots/), in the order listed in [README.md](README.md).

## App privacy (published 2026-12-20)

Linked to the user, not used for tracking:

- App Functionality: Name, Email Address, Other Financial Info, Customer Support, Other User
  Content, User ID
- Analytics: User ID, Product Interaction

## Encryption

`ITSAppUsesNonExemptEncryption` stays out of Info.plist (see `docs/desktop.md`). Each build is
answered in App Store Connect: "Standard encryption algorithms instead of, or in addition to,
using or accessing the encryption within Apple's operating system" (Go's `crypto/tls` and AES in
the binary), then France: No. Apple then needs no documentation.

## Price and availability

Free, in 173 countries or regions. Not available:

- France, until a declaration to ANSSI is on file.
- China mainland: Apple refuses to start a review without a security assessment report and an
  AI-generated content service filing.

## App Review

The review notes are the draft in `docs/desktop.md` (Mac App Store check-list), with Switch
Location under the Econumo menu. "Sign-in required" is ticked; the reviewer's login and the
contact details are entered in App Store Connect only.

1.9.1 was first rejected by an automated check: `com.apple.security.network.server` "does not
appear to have matching functionality". The entitlement stays (the app's own server listens on
127.0.0.1); the ENTITLEMENT paragraph of the review notes and a reply to App Review with the
same text got it back into review.
