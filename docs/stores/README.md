# Store listings

What the desktop app's store pages say and show, kept so the next update starts from what is
live. The build and submission steps are in `docs/desktop.md` ("Store builds", "Submission
check-lists").

| Store | Listing | Product |
| --- | --- | --- |
| Mac App Store | [mac-app-store.md](mac-app-store.md) | Apple ID 6797667321, bundle `com.econumo.app`, record shared with the future iPhone/iPad app |
| Microsoft Store | [microsoft-store.md](microsoft-store.md) | Store ID 9PKQD8GRGNKN |

Both stores show the same ten screenshots, in this order, alternating dark and light.

| File | Screen | Caption (Microsoft Store) |
| --- | --- | --- |
| `01-plan-select-dark.png` | Plan, cells selected | Plan your whole year like a spreadsheet |
| `02-plan-wide-light.png` | Plan, sidebar hidden | Income, savings and expenses, month by month |
| `03-budget-dark.png` | Budget | See what is planned, spent and still available |
| `04-account-checking-light.png` | Checking account | Every account with its transactions |
| `05-report-spending-dark.png` | Spending report | See where your money goes |
| `06-report-cashflow-light.png` | Cash flow report | See whether you earn more than you spend |
| `07-report-networth-dark.png` | Net worth report | Follow your net worth over time |
| `08-account-card-light.png` | Credit card account | Cards, cash and savings in one place |
| `09-reports-dark.png` | Reports overview | Clear answers about your money |
| `10-plan-light.png` | Plan, sidebar shown | See your balance months ahead |

The App Store takes no captions.

## Making new screenshots

- Use a demo user on a throwaway server, never a real account. The demo budget is
  "Household", with the accounts Checking, Credit Card, Cash and Emergency fund and invented
  payees.
- Capture the SPA in a headless browser at a 1440 x 900 viewport with device scale factor 2
  (2880 x 1800 PNG), once with `colorScheme: 'light'` and once with `'dark'`. Hide the cursor,
  and wait for fonts, network idle and animations before each shot.
- Both stores accept that size: the Mac App Store needs 16:10 (2880 x 1800 is one of its
  sizes) and the Microsoft Store needs at least 1366 x 768.
- Check a new image for a name, an email or a balance from a real account before committing
  it, and strip PNG text chunks (the files here carry only `IHDR`, `IDAT` and `IEND`).

## What stays out of this folder

Personal details live only in the store consoles: the copyright holder and publisher name,
the reviewer's login, the review contact's name, phone and email, and API keys and signing
identities.
