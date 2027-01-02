# Econumo bridges

> **Draft.** No released Econumo speaks this protocol yet, and it can still change. Bridges that work
> today are described in [import-bridges.md](import-bridges.md).

A bridge is a small web server that reads a bank and hands the transactions to Econumo. Econumo
calls the bridge, never the other way round, and a bridge needs no public address.

One bridge can serve many users and many banks. When the bank wants something from the user, such as
a password or an SMS code, the bridge answers with a question. Econumo shows it and sends the same
request again with the answer.

A bridge has no database. What it needs next time, such as a bank token, it encrypts and hands to
Econumo, which stores it and brings it back with the next request.

**What to read:** for a bank with an API token, the next two sections, [The
connection](#the-connection) and the [rules](#rules) G, S, A and C. Read [Questions](#questions)
when you ask for more than one text, and [Sessions](#sessions) only if the bank sends a code, waits
for an approval, signs the user in on its own page or replaces its token at every use. Read [Ending a
connection](#ending-a-connection-optional) if something stays open or costs money after the user left.

## A whole bridge

This is a complete bridge for a bank that gives its customers an API token. It uses only Go's
standard library. The same can be written in any language with a web server and AES-GCM.

```go
// A complete bridge for one bank that gives its customers an API token.
package main

import (
	"cmp"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
)

type request struct {
	Service      string            `json:"service"`
	ConnectionID string            `json:"connection_id"`
	Connection   string            `json:"connection"`
	BalancesOnly bool              `json:"balances_only"`
	StartDate    int64             `json:"start_date"`
	EndDate      int64             `json:"end_date"`
	Interactive  bool              `json:"interactive"`
	Answers      map[string]string `json:"answers"`
}

type object = map[string]any

var (
	secret = os.Getenv("BRIDGE_SECRET")
	keys   = strings.Split(os.Getenv("BRIDGE_KEY"), ",")
)

func main() {
	for _, key := range keys {
		if len(key) < 32 || len(secret) < 32 || key == secret {
			log.Fatal("BRIDGE_SECRET and BRIDGE_KEY need at least 32 characters each and must differ")
		}
	}
	http.HandleFunc("GET /v1/services", withSecret(services))
	http.HandleFunc("POST /v1/accounts", withSecret(accounts))
	log.Fatal(http.ListenAndServe(":"+cmp.Or(os.Getenv("PORT"), "8192"), nil))
}

func withSecret(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		given := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(given, []byte("Bearer "+secret)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		next(w, r)
	}
}

func services(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(object{"services": []object{
		{"id": "examplebank", "name": "Example Bank", "countries": []string{"IE"}, "background": true},
	}})
}

func accounts(w http.ResponseWriter, r *http.Request) {
	var req request
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	json.NewEncoder(w).Encode(answer(req))
}

func answer(req request) object {
	if req.Service != "examplebank" {
		return object{"error": "unsupported"}
	}
	token := strings.TrimSpace(req.Answers["token"])
	typed := token != ""
	if !typed {
		if req.Connection == "" && req.Interactive {
			return askToken("")
		} else if req.Connection == "" {
			return object{"error": "needs_user"}
		}
		var ok bool
		if token, ok = open(req.Connection, req.Service, req.ConnectionID); !ok {
			return object{"error": "sign_in_again"}
		}
	}
	list, err := readBank(token, req)
	switch {
	case errors.Is(err, errBadToken) && typed:
		return askToken("wrong_answer")
	case errors.Is(err, errBadToken):
		return object{"error": "sign_in_again"}
	case err != nil:
		return object{"error": "try_later"}
	}
	return object{"accounts": list, "connection": seal(token, req.Service, req.ConnectionID)}
}

func askToken(problem string) object {
	return object{"ask": object{
		"id": rand.Text(), "error": problem, "text": "Create a token in Example Bank under Profile, API.",
		"fields": []object{{"id": "token", "type": "password", "label": "API token"}},
	}}
}

// The connection is encrypted, and opens only for the same service and user.
func seal(text, service, connectionID string) string {
	sealed := gcm(keys[0]).Seal(nil, nil, []byte(text), []byte(service+"\n"+connectionID))
	return "v1." + base64.RawURLEncoding.EncodeToString(sealed)
}

func open(connection, service, connectionID string) (string, bool) {
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(connection, "v1."))
	for _, key := range keys {
		text, err := gcm(key).Open(nil, nil, raw, []byte(service+"\n"+connectionID))
		if err == nil {
			return string(text), true
		}
	}
	return "", false
}

// The nonce is random and written in front of the encrypted text.
func gcm(key string) cipher.AEAD {
	sum := sha256.Sum256([]byte(key))
	block, _ := aes.NewCipher(sum[:])
	aead, _ := cipher.NewGCMWithRandomNonce(block)
	return aead
}

var errBadToken = errors.New("the bank refused the token")

// Everything about your bank goes here. This made-up one knows a single token.
func readBank(token string, req request) ([]object, error) {
	if token != "demo-token" {
		return nil, errBadToken
	}
	rows := []object{}
	if posted := int64(1772366400); !req.BalancesOnly && req.StartDate <= posted && posted < req.EndDate {
		rows = append(rows, object{"id": "t-1", "posted": posted, "amount": "-4.50", "payee": "Corner Coffee"})
	}
	return []object{{"id": "checking", "name": "Checking", "currency": "EUR",
		"balance": "1520.37", "transactions": rows}}, nil
}
```

What each part does:

- **`main`** reads the settings; `PORT` is optional. `BRIDGE_SECRET` is the password Econumo sends.
  `BRIDGE_KEY` encrypts the users' connections and never leaves the bridge. Both are long random
  texts, and never the same one: Econumo stores the secret, and must not have the key. `BRIDGE_KEY`
  may hold several, separated by commas: the first encrypts, all of them open, so you can replace a
  key without signing anybody out.
- **`withSecret`** refuses every request without the right secret with status 401, and compares in
  constant time.
- **`services`** says which banks the bridge offers.
- **`answer`** is the whole logic. No token yet: ask for it. A token: read the bank and return the
  accounts. A token the bank refuses: ask again, or say that the user has to sign in again.
- **`seal` and `open`** encrypt the token, so that Econumo stores something it cannot read. The service
  and the `connection_id` are part of the encryption, so nobody can use somebody else's copy.
- **`readBank`** is your part. Here it returns one made-up transaction, of 1 March 2026. All its
  requests to the bank together must stay well under 30 seconds, and it must not follow a redirect
  to another host, which would get the user's token.

Try it:

```sh
export BRIDGE_SECRET=$(openssl rand -hex 32) BRIDGE_KEY=$(openssl rand -hex 32)
go run main.go &
curl --retry 10 --retry-connrefused -H "Authorization: Bearer $BRIDGE_SECRET" -d '{"service": "examplebank", "connection_id": "u1.0",
  "session": "s1", "interactive": true, "start_date": 1772316000, "end_date": 1772402400,
  "ask": "any", "answers": {"token": "demo-token"}}' http://localhost:8192/v1/accounts
```

The example does not look at `session` and `ask`. It gets the whole request again with the answers
and needs nothing else, so any id will do.

## The requests

All requests carry `Authorization: Bearer <BRIDGE_SECRET>`. Everything is JSON in UTF-8. Ignore
fields you do not know. A missing optional field, `null` and an empty text mean the same.

### `GET /v1/services`

Which banks can be connected here.

```json
{
  "services": [
    {
      "id": "citybank",
      "name": "City Bank",
      "aliases": ["Сіті Банк"],
      "countries": ["UA"],
      "logo": "data:image/png;base64,iVBORw0KGgo...",
      "background": true,
      "max_days": 90
    }
  ]
}
```

| Field | |
|---|---|
| `id` | Required. 1 to 64 characters from `a-z 0-9 -`. Never changes: connections are stored under it |
| `name` | Required. Shown as it is, up to 100 characters |
| `background` | `true` if a sync can run without the user. Otherwise the user starts each sync from the bank's own page |
| `aliases` | Other names people type, in other alphabets too |
| `countries` | Two-letter codes, such as `UA`. Without them the service is offered everywhere. A service that reaches many banks shows them on its tile |
| `logo` | A PNG or JPEG data URL, up to 32 KiB. Best square, 80 pixels or more: it is shown at 40. Without it Econumo shows the first letter |
| `max_days` | The longest history the bank gives, in days. Without it Econumo may ask for 400 days: return what there is |
| `needs` | Names of protocol features the service cannot work without. There are none yet. An Econumo that does not know one says that it is too old for the service |

The whole answer stays under 4 MiB. Econumo caches it for a few minutes.

**If the service reaches other banks**, as an aggregator does, say which ones, so that a user who
types the bank's name finds it "via" your service:

```json
{
  "services": [
    {
      "id": "bankhub",
      "name": "Bank Hub",
      "countries": ["US", "CA"],
      "background": true,
      "banks": ["Lakeside Bank", "Lakeside Credit Union"],
      "banks_url": "https://bankhub.example.com/search",
      "signup_url": "https://bankhub.example.com"
    }
  ]
}
```

`banks` is a list of up to 20,000 names. Econumo shows them, each "via" your service: the
first 500 of all bridges at once, the rest when the user types. Your service itself has a row above
the banks, because it may reach a bank that is not in the list: chosen there, it asks for the bank itself. If you cannot list all of them, list the
popular ones or none, set `"bank_search": true` and answer `GET /v1/banks`. `banks_url` is a page where the user can look
for themselves: Econumo links to it when they choose your service itself. `signup_url` is where they get an account of their own with you. Both must be https.
Set `signup_url` only if the user needs such an account: Econumo then says so before it connects. Without it, it
connects at once.

### `GET /v1/banks`

Only for a service with `bank_search`. `GET /v1/banks?service=bankhub&query=lake` is answered with

```json
{
  "banks": [
    { "name": "Lakeside Credit Union", "logo": "data:image/png;base64,iVBORw0KGgo..." },
    { "name": "Lakeside Savings" }
  ]
}
```

At most 50 banks, the best match first, within 5 seconds. The query has 3 to 100 characters. If you
cannot search right now, answer with an empty list.

### `POST /v1/accounts`

Everything else is this one request: connecting, syncing and answering questions. To connect,
Econumo asks for the accounts only (`balances_only`), and the user says which account in Econumo
each one belongs to. Every sync after that is a request with dates and a new `session`.

```json
{
  "service": "citybank",
  "connection_id": "0197a1c2-7d1e-7c44-9b0a-3f5d2c1b0a99.0",
  "connection": null,
  "session": "Jx0vQm3nT8yLr5wKc2ZpHg",
  "balances_only": false,
  "start_date": 1772316000,
  "end_date": 1772402400,
  "interactive": true,
  "language": "uk",
  "timezone": "Europe/Kyiv",
  "callback_url": "https://econumo.example.com/import/bridge-callback"
}
```

| Field | |
|---|---|
| `service` | One of your service ids |
| `connection_id` | Stands for one sign-in of one user at one service, on all of the user's devices. A user with two logins at a bank has two. After the user signed out, or you answered `sign_in_again`, the next sign-in has a new number after the dot |
| `connection` | What you returned last time, or `null` the first time |
| `session` | The same in every request of one connect or one sync. See [Sessions](#sessions) |
| `balances_only` | `true`: return the accounts without transactions. Econumo does this to connect. There are no dates then |
| `start_date`, `end_date` | Unix seconds. Return every booked transaction with `start_date <= posted < end_date`. They are the user's local midnights, at most 400 days apart |
| `interactive` | `false`: the user is not there. Do not ask, do not start a sign-in, do not make the bank send a code. If you would have to, answer `needs_user`. Refreshing a token without the user is fine. Answers never come with `false` |
| `language`, `timezone` | The user's, such as `uk` and `Europe/Kyiv` |
| `callback_url` | Where a bank's OAuth page sends the user back. Empty when the operator has not set `ECONUMO_URL` |

All of these are always there, except the dates. Connection ids, sessions, question ids and field
ids have 1 to 128 characters from `A-Z a-z 0-9 . _ -`.

The answer has status 200 and comes within 30 seconds. (Status 401 is for a wrong secret and 400 for
a request you cannot read. Econumo treats every status but 200 and 401 as `try_later`.) It is one of
three things.

**1. The accounts**

```json
{
  "accounts": [
    {
      "id": "checking",
      "name": "Checking",
      "currency": "UAH",
      "balance": "1520.37",
      "transactions": [
        {
          "id": "20260301-17",
          "posted": 1772366400,
          "amount": "-4.50",
          "payee": "Corner Coffee",
          "description": "Card payment"
        },
        {
          "id": "hold-8",
          "pending": true,
          "transacted_at": 1772370000,
          "amount": "-12.00",
          "payee": "Book Store"
        }
      ]
    }
  ],
  "errors": ["Card 1234 could not be read"],
  "connection": "v1.f7Z2jcrpCKdaO7gi6S3InEQiOxaneM_6SODU7F0kbI74FnS_Xgw"
}
```

- An account needs `id`, `name`, `currency` and `balance`, which is the booked balance without the
  holds. With `balances_only`, leave `transactions` empty or out.
- A booked transaction needs `id`, `posted` and `amount`. `payee` and `description` are optional.
- `amount` and `balance` are decimal texts in the account's currency. A negative amount is an
  expense, a positive one is income. If the bank gives the amount only in another currency, leave
  the transaction out and name it in `errors`. If it gives cents, do not convert them through a
  floating-point number.
- `posted` is when the bank booked the transaction, in Unix seconds. **Banks usually filter by their
  own dates, not by yours:** ask the bank for a day more on both sides, then keep what is inside
  `start_date` and `end_date`. If the bank gives a date without a time, use noon of that day in the
  user's `timezone`. A transaction booked late is not lost: each sync asks again for at least the
  last 30 days.
- `pending: true` marks a hold the bank has not booked yet. Return all holds the bank shows now,
  whatever the requested dates; `transacted_at` is optional. A hold you no longer return disappears
  in Econumo, but only after an answer without `errors`, or after 14 days. A hold may keep its id
  when it is booked, but one answer never has an id as both. If your bank does not show holds, leave
  them out.
- An account may carry `"org": {"name": "Lakeside Bank"}` when your service reaches several banks.
- `errors` lists what could not be read, one short sentence each. Econumo keeps 50 of up to 300
  characters, so put many of a kind into one: "80 card payments without an amount in EUR were left
  out". The user finds them in the import history of this sync, so name the same problem again next
  time. Everything else is still imported. If you could not read an account's transactions, return
  the account without them. If you could read nothing, answer `try_later`.
- `fetched_at` (optional, Unix seconds) says when the bank was read. It helps when a
  [session](#sessions) repeats an answer it has kept.
- `connection` is what you need next time. If you leave it out, the old one stays; if there never was
  one, Econumo goes on sending `null`. `disconnect_ticket` may stand next to it, see [Ending a
  connection](#ending-a-connection-optional).

**2. A question**

```json
{
  "ask": {
    "id": "q2",
    "text": "Code from the SMS",
    "fields": [{ "id": "code", "type": "code", "label": "Code" }]
  }
}
```

Econumo shows it and sends the same request again, with two more fields:

```json
{
  "service": "citybank",
  "connection_id": "0197a1c2-7d1e-7c44-9b0a-3f5d2c1b0a99.0",
  "connection": null,
  "session": "Jx0vQm3nT8yLr5wKc2ZpHg",
  "balances_only": true,
  "interactive": true,
  "language": "uk",
  "timezone": "Europe/Kyiv",
  "callback_url": "https://econumo.example.com/import/bridge-callback",
  "ask": "q2",
  "answers": { "code": "004217" }
}
```

The answers belong to the last question only. If you asked for a password first and then for a code,
the request with the code no longer has the password. Of the other fields only `connection` can
change: it is always the newest one you returned.

**3. An error**

```json
{ "error": "try_later", "retry_after": 600 }
```

| `error` | When | What Econumo does |
|---|---|---|
| `sign_in_again` | The connection does not open or the bank no longer accepts it, whatever `interactive` says | Asks the user to connect again, with `connection: null` |
| `needs_user` | `interactive` is `false`, and there is no connection, or it still works but the bank wants the user | Marks the connection "Sign-in needed". The user's next sync brings the same connection, and you may ask |
| `try_later` | The bank or the bridge has a problem. `retry_after`, in seconds, is optional | Says so |
| `unsupported` | This bank or account cannot be used | Says so |

An unknown error code and no answer at all count as `try_later`. An error has no text. If the bank
says something the user should read ("Set a new password in the app"), show it first, as a [question
with `ok`](#questions).

Any of the three may carry a new `connection` and a new `disconnect_ticket`.

## Questions

```json
{
  "ask": {
    "id": "q1",
    "title": "City Bank",
    "text": "Sign in with the login and password of the bank's website.",
    "error": "wrong_answer",
    "fields": [
      { "id": "login", "type": "text", "label": "Login", "hint": "Usually your phone number" },
      { "id": "password", "type": "password", "label": "Password" },
      {
        "id": "method",
        "type": "choice",
        "label": "Send the code by",
        "options": [
          { "value": "sms", "label": "SMS" },
          { "value": "email", "label": "Email" }
        ]
      }
    ]
  }
}
```

- **`id`** is new for every question, also when you ask the same thing again after a wrong answer.
- **`text`** is required, up to 2,000 characters. It is shown as plain text, never as HTML. Write it
  in the user's `language` if you can.
- **`title`** is optional, up to 100 characters.
- **`error`** in a question of any kind says why you ask again: `wrong_answer` or `code_expired`.
  Econumo words it.
- **`fields`**: up to 8, with a `label` and perhaps a `hint` of up to 200 characters each. `type` is
  `text`, `password`, `code`, `choice` or `date` (answered as `2026-03-01`). An unknown type is
  shown as `text`. The ids `resend` and `callback_url` are taken.

Every answer is a text and arrives exactly as typed: `004217` keeps its zeros and a password its
spaces. Do not turn a code into a number. Trim only what cannot have spaces, such as a pasted token.
A field the user left empty arrives as an empty text: ask again without calling the bank.

A question has at most one of `fields`, `ok` and a `link` that returns. The other kinds:

**A message.** Shows the text with an OK button. The answer is `"answers": {}`.

```json
{ "ask": { "id": "q3", "text": "City Bank: your password has expired. Set a new one in the app.", "ok": true } }
```

**A captcha.** `image` is a PNG or JPEG data URL up to 512 KiB.

```json
{
  "ask": {
    "id": "q4",
    "text": "Type the characters from the picture",
    "image": "data:image/png;base64,iVBORw0KGgo...",
    "fields": [{ "id": "captcha", "type": "text", "label": "Characters" }]
  }
}
```

**A code that can be sent again.** `resend`, together with `fields`, adds a "Send the code again"
button. If the user presses it, the answer is `"answers": {"resend": "1"}`: have the bank send a new
code and ask a new question.

```json
{
  "ask": {
    "id": "q5",
    "text": "Code from the SMS to •• 17",
    "fields": [{ "id": "code", "type": "code", "label": "Code" }],
    "resend": true
  }
}
```

**The bank's own page.** `link` is opened in a new tab. Its `url` must be https.

```json
{
  "ask": {
    "id": "q6",
    "text": "Sign in on City Bank's page.",
    "link": {
      "url": "https://login.citybank.example/authorize?client_id=econumo&redirect_uri=https%3A%2F%2Feconumo.example.com%2Fimport%2Fbridge-callback&state=k3J9vT2mQx7LwR5sYb8NdA",
      "returns": true
    }
  }
}
```

With `returns: true` the bank sends the user back to the request's `callback_url`, and the answer is
the whole address: `"answers": {"callback_url":
"https://econumo.example.com/import/bridge-callback?code=a1b2&state=k3J9vT2mQx7LwR5sYb8NdA"}`. The
`url` must carry a random `state` of at least 128 bits, new for every question. Keep it in the
[session](#sessions), compare it with the one that comes back, and accept it once. Without this
check somebody could connect *their* bank account to *your* user. If the bank supports PKCE (S256),
use it with a new `code_verifier` for every question, kept in the session. Without it, somebody who
finds an unused code in a log could use it in a session of their own.

A `link` without `returns` is only a button that opens a page. It may go with `fields` ("Make a token
there and paste it here"), with `ok`, or with a question that has nothing to answer.

**Nothing to answer.** A question without `fields`, `ok` and a returning `link` says that you are
waiting: for an approval in the bank's app, or for a slow bank. It may have an `image`, such as a QR
code to scan with that app.

```json
{ "ask": { "id": "q7", "text": "Approve the sign-in in the City Bank app." } }
```

Econumo shows the text and soon sends the same request with `"ask": "q7"` and without `answers`:
"what now?". Answer with the same question while you still wait, or with whatever comes next. This
is the only kind of question allowed when `interactive` is `false`, and then only for a slow sync,
not for an approval.

## Sessions

**You need this only if a request can make the bank do something**: send a code, ask for an
approval, or replace the token you hold. Also if the bank signs the user in on its own page, because
you have to remember `state`. Also if the bank expects the code in the same sign-in that asked for
it. The example above has no sessions: reading accounts twice with a token harms nobody.

Networks lose answers and people click twice. Without care, each repeat sends another SMS. So
Econumo gives each connect and each sync a random `session`, and the bridge keeps the sign-in in
memory under it:

- **Find the session by `service`, `connection_id` and `session` together.** Never by `session`
  alone.
- **A request without `ask` starts the session, or joins it if it exists.** It gets the question
  that is open now, or the final answer. It never starts a second sign-in.
- **A question is answered once.** If the `ask` id is not the open question, ignore the answers and
  return what is open now. The second of two clicks then does nothing.
- **An `ask` for a session you do not know** gets `{"error": "try_later"}`, never a new sign-in.
- **Answer within 30 seconds.** If the bank needs longer, answer with a question that has nothing to
  answer and go on working in the background.
- **Keep the final answer** (accounts or an error) and return it to every repeat. Forget the session
  5 minutes after it finished.
- **End an unfinished session 10 minutes after its last request**, or when it is cancelled. Stop its
  work at the bank too.
- **Limit the sessions**, finished ones included, so that one user cannot use up the bridge: 3 for
  the same `service` and `connection_id`, where a new one ends the oldest, and a few hundred in
  total, above which you answer `try_later`. No session lasts longer than 30 minutes.
- **Limit the tries.** After 5 wrong answers or 3 codes sent again, end the session with
  `try_later`. Otherwise somebody could guess passwords or flood a stranger's phone through your
  bridge.

A restart of the bridge ends all sessions. That is fine.

To end a session, for example when the user closes the dialog, Econumo sends these fields only. The
answer is `{}`, also for a session you do not know. Econumo does not read it, so a bridge without
sessions needs nothing for this.

```json
{
  "service": "citybank",
  "connection_id": "0197a1c2-7d1e-7c44-9b0a-3f5d2c1b0a99.0",
  "session": "Jx0vQm3nT8yLr5wKc2ZpHg",
  "cancel": true
}
```

The simplest way to write this is to run each sign-in as one ordinary function in a thread of its
own, which waits at every question. In outline:

```text
on a request:
    lock
    s = sessions[service, connection_id, session]
    if request.cancel:     stop and remove s, answer {}
    if s is missing:
        if request.ask:    answer try_later
        s = new session, start sign_in(s, request) in a thread
    else if s.open_question exists and request.ask is its id
            and request.answers is present:
        s.open_question = none
        hand the answers to the waiting thread
    s.last_request = now
    unlock
    wait, at most 25 seconds, until s has an open question or a final answer,
        or s.connection is set and is not request.connection
    answer with the open question or the final answer,
        else with s.working_question ("The bank is still working"),
        and always with s.connection if it is set

sign_in(s, request):
    login = ask(s, login and password)           # waits here
    bank.sign_in(login)                          # the bank sends the SMS, once
    code = ask(s, code from the SMS)             # waits here
    token = bank.confirm(code)
    s.connection = seal(token)                   # reaches Econumo at once
    s.final = accounts
```

`ask` puts up a question with a new id and waits for the answers. The thread belongs to the session,
not to the request that started it: it must go on when that request ends. `working_question` keeps
one id for the whole session, and nobody can answer it. A request that still waits when its session
is cancelled gets `try_later`.

If the user types a wrong code, ask again with `"error": "wrong_answer"` and a new id. Never repeat
a bank request that sends a code by yourself: let the user decide. If the code is dead, because it
expired or was wrong too often, ask with `"error": "code_expired"`, `"ok": true` and a text such as
"Press OK to get a new code", and send it after the OK.

## The connection

`connection` is any text up to 1 MiB: a token, cookies, a device id. Econumo never looks into it.
When you return one, in whatever kind of answer, it replaces the old one at once.

Econumo stores one connection per sign-in, for all devices of the user, and locks it with a passphrase
that the user enters once on each device. Only one device works with a connection at a time, always
with the newest one. A sync therefore needs a device of the user: Econumo's server cannot start one.

- **Encrypt it.** Use a key that only the bridge has, and authenticated encryption (AES-256-GCM, for
  example) with `service` and `connection_id` as additional data. A stolen copy is then useless without the bridge, and useless for any other user.
- **Return a freshly encrypted one with the accounts**, even if nothing in it changed. After you put
  a new key in front, users move to it with their next sync.
- **If it does not open, answer `sign_in_again`.** Econumo then deletes it, and the next sign-in has a
  new `connection_id`. The same happens when the user signs out, sets a new passphrase after
  forgetting the old one, or removes the connection.
- **If the bank replaces its token at every use**, return the new connection as soon as you have it,
  together with a question that has nothing to answer, and go on. The outline above does this. If
  you wait for the end of the sync and the user closes the tab, the token is lost and the user has
  to sign in again.
- **It may be unfinished.** You can return a connection with only a device id before the user has
  signed in. The user counts as connected when accounts arrive, so be ready to go on from such a
  connection. With `interactive: true` you may ask questions whether there is a connection or not.
- Do not put the bank password in it if the bank gives you a token instead.

Your own format is fine. The example's is: `v1.` and then, in base64url without padding, a random
12-byte nonce followed by the AES-256-GCM output. The key is the SHA-256 of one entry of
`BRIDGE_KEY`, and the additional data is the service, a line feed and the connection id. Never use a
nonce twice.

## Ending a connection (optional)

When a user signs out, Econumo deletes the connection, and for most banks that is all. If something
stays open on the other side, such as an access that is billed every month, give Econumo a ticket to
end it with. A bridge that never sends a ticket is never asked and needs nothing for this.

`disconnect_ticket` is a text of up to 16 KiB in any answer that may carry a `connection`:

```json
{ "accounts": [], "connection": "v1.f7Z2jcrp...", "disconnect_ticket": "v1.p2JxQ0sV..." }
```

Some time after the connection is over, Econumo sends it to **`POST /v1/disconnect`**:

```json
{
  "service": "citybank",
  "connection_id": "0197a1c2-7d1e-7c44-9b0a-3f5d2c1b0a99.0",
  "ticket": "v1.p2JxQ0sV..."
}
```

- **Answer `{}` once the connection is over**, also if it was over already: the same ticket can come
  twice. Any other answer, such as `try_later`, makes Econumo send the ticket again later, first after a minute
  and in the end once a day, until you answer `{}`.
- **Encrypt it like the connection, but so that neither opens as the other**: add a word for its purpose
  to the additional data. It is not behind the user's passphrase, because it must work after the user
  forgot it. So put in only what ending the connection takes.
- **A ticket that does not open** gets `{"error": "unsupported"}` and ends nothing. Econumo keeps it, tries once a
  day and tells the operator in its log.
- **Send it together with the `connection` it ends**, not before. Econumo sends a ticket back as soon as it
  has no connection for it. So a ticket without a `connection` belongs only in the error of a sign-in that
  failed after it had opened something: that is then ended within minutes.
- **One connection has one ticket.** A new one replaces the old one. Send a fresh one with each sync, so that
  it is encrypted with your newest key.
- **It only ends.** It never brings accounts or a connection.

After `bridge:remove`, Econumo still sends the tickets of that bridge. `bridge:list` says how many are
left, so stop the bridge when there are none.

## Encrypted answers (optional)

The answers pass through Econumo's server on their way to you, and through any proxy in front of it.
If you publish a public key, the browser encrypts them so that only your bridge can read them. Add
the key next to `services`:

```json
{ "answer_key": "BuP-V6bdcEh-2tn5bO53ko1a7P68gp7kIXXgnlyaOAI", "services": [{ "id": "citybank", "name": "City Bank" }] }
```

Requests then carry `answers_sealed` in place of `answers`:

```json
{
  "service": "citybank",
  "connection_id": "0197a1c2-7d1e-7c44-9b0a-3f5d2c1b0a99.0",
  "connection": null,
  "session": "Jx0vQm3nT8yLr5wKc2ZpHg",
  "balances_only": true,
  "interactive": true,
  "language": "uk",
  "timezone": "Europe/Kyiv",
  "callback_url": "https://econumo.example.com/import/bridge-callback",
  "ask": "q1",
  "answers_sealed": "-ukUjgt4YdcvVEthx0_LKjyhCx0w9vVHhcmvZc3PBxjneOz1..."
}
```

- The encryption is HPKE (RFC 9180) in base mode with X25519, HKDF-SHA256 and AES-256-GCM. Go has it
  as `crypto/hpke`; other languages have packages for it.
- `answer_key` is the 32-byte public key. `answers_sealed` is the 32-byte encapsulated key followed
  by the encrypted text. Both are base64url without padding.
- `info` is these five texts joined by line feeds: `econumo-bridge answers`, `service`,
  `connection_id`, `session` and `ask`. There is no additional data. Take them from the request: a
  sealed answer copied from another request then does not open.
- Inside is the JSON of `answers`, filled up with spaces to a multiple of 256 bytes. JSON parsers
  ignore the spaces.
- **A bridge with a key refuses readable `answers`.** Treat them like answers that do not open.
- **Answers that do not open** get the same question again, with a new id. Never act on them. Leave
  `error` out, as the user typed nothing wrong. With sessions, check first that `ask` is the open
  question: a late repeat changes nothing.
- Once Econumo has seen a key from your bridge, it asks no question without one until the operator
  removes the bridge and adds it again. A key that is not valid counts as unusable, never as missing.

Make the key pair once and keep it. The simplest is to derive it from `BRIDGE_KEY`, so that there is
nothing more to set up: take 32 bytes of HKDF-SHA256 with the first entry as input, no salt and
`econumo-bridge answer key` as info, and use them as the X25519 private key itself. (Do not pass
them to an HPKE library's `DeriveKeyPair`: that gives another key. Some libraries change a few bits
when they print a private key, so compare public keys.) After you put a new entry in front, answers
for the older ones should still open.

[econumo-bridges-vectors.json](econumo-bridges-vectors.json) holds examples to test against.

This hides the answers from proxies, logs and crash dumps. It does not protect against somebody who
controls Econumo's server, because that server delivers the page that encrypts.

## Rules

Every rule has an id. The checker in [bridge-kit](https://github.com/econumo/bridge-kit) tests a
running bridge and prints these ids. An id never changes its meaning, and a dropped one is not used again.

**All requests**

- **G1** A wrong or missing secret gets status 401 and nothing else. The secret has at least 32
  characters and is compared in constant time.
- **G2** Unknown fields are ignored.
- **G3** Every answer is under 16 MiB, `/v1/services` under 4 MiB. Never cut the list of
  transactions to fit. If a year of them could be more, set a smaller `max_days`. Requests up to 2
  MiB are accepted.
- **G4** Never log a request, an answer, a header, a session id or an error text from the bank. Log
  that something failed, and where. Check what your web server and HTTP client log by themselves.
- **G5** No passwords, codes, tokens or keys in a `text`, a `hint` or `errors`.
- **G6** Write nothing about a user to a disk. Keep nothing in memory longer than its session and
  the 5 minutes after it. Without sessions, keep nothing about a user at all.
- **G7** Requests to the bank have a time limit, and do not follow a redirect to a host you did not
  choose.

**Services**

- **S1** Service ids never change and have the allowed characters.
- **S2** `background: true` only if a sync normally runs without the user.
- **S3** `/v1/banks` answers within 5 seconds with at most 50 banks, and with an empty list when it
  cannot search.

**Accounts**

- **A1** Account ids never change, have no spaces at the start or end and none repeated, and are
  unique ignoring case.
- **A2** Transaction ids never change, have no spaces at the start or end, and are unique within
  their account. Econumo uses them to skip what it already imported. If the bank gives none, build
  one from things that never change.
- **A3** Every booked transaction is inside the requested dates, and none is missing without an
  entry in `errors`.
- **A4** Amounts are texts with a dot, such as `-4.50`, in the account's currency. Leave a
  transaction out and name it in `errors` if you do not know that amount.
- **A5** One id is never both held and booked in one answer.
- **A6** With `balances_only` there are accounts and no transactions.
- **A7** An error is one of the four codes, with status 200.

**Questions**

- **Q1** Every question has a new id. Only a question with nothing to answer keeps its id while you
  wait.
- **Q2** Answers are used exactly as typed.
- **Q3** With `interactive: false` you ask nothing, start no sign-in and cause no code. Answer
  `needs_user`. A question with nothing to answer is allowed while a slow sync runs.
- **Q4** Never repeat by yourself a bank request that sends a code.
- **Q5** An OAuth `url` has a new random `state`, which you check and accept once, and uses PKCE if
  the bank supports it.
- **Q6** Addresses in `link` are https and do not come unchecked from the bank's answer.

**Sessions** (if a request can make the bank do something)

- **N1** A session is found by `service`, `connection_id` and `session` together.
- **N2** The same first request again joins the session and causes nothing at the bank.
- **N3** A question is answered once. Late and repeated answers get what is open now.
- **N4** An `ask` for an unknown session gets `try_later`.
- **N5** Every answer comes within 30 seconds.
- **N6** The final answer is kept for 5 minutes, and an unfinished session ends 10 minutes after its
  last request.
- **N7** `cancel` ends the session and gets `{}`.
- **N8** At most 3 sessions per `service` and `connection_id`, a limit in total, and 30 minutes for
  each.
- **N9** A session ends after 5 wrong answers or 3 codes sent again.

**The connection**

- **C1** It is encrypted with a key only the bridge has, with authenticated encryption. The bridge
  does not start if the key is also its secret.
- **C2** It opens only for the `service` and `connection_id` it was made for.
- **C3** One that does not open gets `sign_in_again`.
- **C4** It is at most 1 MiB, and a replaced bank token is returned at once.

**Ending a connection** (if you send tickets)

- **D1** `/v1/disconnect` ends the connection of its ticket and answers `{}`, also the second time.
- **D2** A ticket opens only as a ticket, for the `service` and `connection_id` it was made for. Anything else
  gets an error and ends nothing.
- **D3** A ticket is at most 16 KiB.

**Encrypted answers** (if you publish `answer_key`)

- **E1** Readable `answers` are refused.
- **E2** Answers open only with the `info` of the request they came in.
- **E3** Answers that do not open cause nothing at the bank and get the same question with a new id.

## Running a bridge safely

For whoever runs Econumo and its bridges. Passwords and codes go from the browser through Econumo's
server to the bridge.

1. **Keep the bridge private.** In a container it listens on all addresses, so publish no port. On
   one machine use the Compose network; between machines a WireGuard or Tailscale link, or https.
   With plain http, everybody on the way can read the secret and the answers.
2. **If a CDN or another company's proxy stands in front of Econumo, use bridges with encrypted
   answers.** Without them the proxy can read passwords and codes.
3. **Keep memory off the disk.** Turn off core dumps and swap for Econumo and the bridge.
4. **Lock the bridge down.** It runs code that somebody else wrote. Give it a read-only file system,
   no volumes, no extra rights, no way to Econumo's database, and a firewall that lets it reach only
   its banks.
5. **Do not log bodies.** Check that no proxy or debugging tool between the browser and the bridge
   writes requests to a log.

In Docker Compose, most of points 1, 3 and 4 look like this. Compose cannot limit which hosts a
container reaches; that takes a firewall on the machine.

```yaml
services:
  example-bridge:
    image: example-bridge
    env_file: [bridge.env]      # BRIDGE_SECRET and BRIDGE_KEY, readable only by you
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    ulimits: { core: 0 }
    mem_limit: 256m
    memswap_limit: 256m         # the same as mem_limit: no swap
    networks: [bridges]         # only Econumo is here too, not its database
    restart: unless-stopped

networks:
  bridges: {}
```

What stays possible: whoever controls Econumo's server can read what users type, a bad bridge can
misuse the bank access it is given, and malware on a user's device sees what the user sees.
`BRIDGE_KEY` together with an unlocked connection opens that user's bank connection, and together with
Econumo's database it can end connections, so keep the key as safe as a password. If it leaks, replace it without keeping the old one: everybody signs
in again. Copies made before stay readable for whoever has the old key, so users should also revoke
the access at their bank and change passwords they typed.

## Moving one of today's bridges

If you have a bridge for the [protocol of today](import-bridges.md), the part that reads the bank
stays as it is.

| Today | Here |
|---|---|
| `POST /claim/<token>` | A question for the token, answered in `POST /v1/accounts` |
| `GET /accounts` with the access URL's user and password | `POST /v1/accounts` with `BRIDGE_SECRET` |
| `balances-only=1`, `start-date`, `end-date` | `balances_only`, `start_date`, `end_date` |
| `pending=1` | No request field: always return the holds you know |
| Status 401 or 403 when the access is no longer valid | `{"error": "sign_in_again"}` |
| The bank's token in the bridge's settings, one bridge per person | Each user's token in their own `connection`, one bridge for everybody |
| Accounts, transactions, `errors` | The same |

Keep the account and transaction ids the same, or everything is imported a second time.
