# Microsoft Store listing

Version 1.9.0.0, live since December 2026. The English (United States) listing is the only
one.

## Pricing and availability

- Markets: all. Audience: public, discoverable. Base price: free.

## Properties

- Category: Personal finance
- Accesses, collects or transmits personal information: yes
- Privacy policy: https://econumo.com/docs/legal/privacy-policy/
- Website: https://econumo.com
- Support: https://econumo.com/docs/contact-us/
- Declarations: purchases outside the Microsoft Store commerce system (Econumo Cloud is paid for
  on the website, through Paddle); generative AI (Econumo Cloud suggestions and reading imported
  files). Not ticked: automatic OneDrive backups.

## Age ratings

No violence, sexual content, gambling, drugs or strong language. Two answers are yes: people can
interact or share content (Cloud accounts and budgets can be shared, budgets have comments),
and digital purchases (the Econumo Cloud subscription).

## Description

The App Store text with "PC" for "Mac", plus what the Microsoft Store policies ask to be
disclosed: the paid Econumo Cloud subscription, the generative AI features, the WebView2
dependency, and that uninstalling deletes local data.

```text
Econumo is a budget planner for the whole year, month by month. Set a plan for your income, savings and expenses, record what you actually spend, and see how much is left in each category.

Choose where your data lives
On first launch you pick one of two locations:
- On this PC: no account needed. Your budget is stored on this PC and works offline.
- Econumo Cloud: sign in to your Econumo Cloud account to use the same budget on your other devices. Econumo Cloud is an optional paid subscription with a free trial, bought on the Econumo website.

What you can do
- Plan income, savings and expenses for the months ahead in one grid
- Compare planned and actual amounts, with unspent money carried over
- Track bank accounts, cards, cash and savings in several currencies
- Add transactions by hand or import them from a CSV file
- Keep an eye on debts, recurring payments and savings
- See reports on your spending, income and net worth
- Keep separate profiles for people who share the PC
- Connect Claude or another AI assistant that supports MCP, if you want to
- Use it in 11 languages, in light or dark mode

Optional bank sync uses SimpleFIN Bridge, a separate service you sign up for yourself, which mostly covers banks in the US and Canada. Econumo works fully without it.

Econumo Cloud can use AI to suggest categories and icons and to help read imported files. You can turn this off in Settings. The app uses no AI features of its own when your data is on this PC.

Requires the Microsoft Edge WebView2 Runtime (included in Windows 11 and in up-to-date Windows 10).

Before you uninstall: removing the app also deletes the data stored on this PC. Export your transactions first if you want to keep them.
```

## Short description

```text
Plan your year, month by month. Budget your income, savings and expenses, track every account, and see what is left to spend. Keep your data on this PC or use Econumo Cloud.
```

## Product features

```text
Yearly plan of income, savings and expenses, month by month
Planned, actual and available amounts for every category
Works offline with your data stored on this PC
Accounts in multiple currencies
CSV import and export
Debts, recurring payments and savings
Reports on spending, income and net worth
Available in 11 languages
```

## Search terms

```text
budget
budget planner
personal finance
expense tracker
money manager
savings planner
household budget
```

## Screenshots

The ten in [screenshots/](screenshots/), with the captions in [README.md](README.md).

Partner Center processes each upload for up to a minute. Upload one file, wait until its
preview shows, and save before the next: a file added while another is processing can replace
it or stay stuck, and an unfinished upload that is saved shows no image.

## Submission options: why the app needs runFullTrust

```text
Econumo is a Win32 desktop app: a native window (WebView2) around a local web server bound to 127.0.0.1 only. It also includes a command-line interface for account recovery, and a stdio relay that local AI apps start through the execution alias econumo.exe. These are ordinary desktop processes and cannot run in an app container. The app does not ask for administrator rights, install drivers or services, or accept connections from other computers.
```

## Notes for certification

Entered on the Additional Testing Information page. The demo login goes under Credentials, never
in the notes or in this file.

```text
Econumo is a personal budgeting app. It provides no financial service: it records what the user types or imports from a file. It does not need bank details, card numbers or any other financial account information.

TEST WITHOUT AN ACCOUNT
1. Open the app and choose "On this computer".
2. Create a user: any name, any email, no password. The email only identifies the user on this PC and the app sends no email to it.
3. Add an account and a few transactions, then open Budget & Plan and enter planned amounts.

TEST ECONUMO CLOUD
File menu > Switch Location... > Econumo Cloud, then sign in with the demo login from the Credentials section of this page.

GOOD TO KNOW
- The app runs a small web server on 127.0.0.1 inside the app and shows it in its own window. Nothing listens on other addresses.
- It requires the Microsoft Edge WebView2 Runtime. If it is missing, the app says so and links to Microsoft's download page.
- Connecting a bank (SimpleFIN) is optional and uses a third-party service the user signs up for separately.
- Econumo Cloud subscriptions are bought on our website with a secure third-party provider (Paddle), not through the Microsoft Store.
- Econumo Cloud uses AI for suggestions such as categories and icons, and to read files the user chooses to import. Users can turn it off in Settings and report problems through the feedback form. There are no AI features in local mode.
- The screen that creates a user says the app shares usage data. Each user can turn this off in Settings.
- Settings > Personal settings > Delete my data removes a user and their data.
```
