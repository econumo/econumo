package notification_test

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// What a recipient gets, byte for byte, at the sender boundary. These
// literals were captured before the worker became kind-aware: a change here
// is a change users see.

var (
	fixAccount = vo.MustParseId("0d000000-0000-7000-8000-0000000000a1")
	fixPayment = vo.MustParseId("0d000000-0000-7000-8000-0000000000b1")
	fixWarning = vo.MustParseId("0d000000-0000-7000-8000-0000000000c1")
)

// pinWarning gives the env one warning with fixed ids: a 120.5 debit on Dec 7
// against 50.25, promoted at 10:05 on Dec 5. The clock is UTC so the payload's
// expiry does not depend on the zone database.
func pinWarning(e *dispatchEnv, label notification.PaymentLabel) {
	e.t.Helper()
	e.loc = time.UTC
	e.users.locs[e.user] = time.UTC
	e.f.Account(fixture.Account{ID: fixAccount.String(), UserID: e.user.String(), Name: "Checking"})
	e.account = fixAccount
	e.facts.watched[e.user] = []notification.WatchedAccount{{ID: fixAccount, Name: "Checking", CurrencyID: vo.MustParseId(fixture.USD)}}
	e.addTx(model.TransactionTypeIncome, "50.25", date(2026, 12, 1), date(2026, 12, 1))
	e.facts.txs = append(e.facts.txs, notification.RealTx{
		ID: fixPayment, Type: model.TransactionTypeExpense, AccountID: fixAccount, Amount: vo.NewDecimal("120.5"),
		SpentAt: date(2026, 12, 7), CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), SortKey: "a0",
	})
	e.names.labels[fixPayment] = label
	seen := e.at(2026, 12, 5, 10, 0)
	day, amount, needed := date(2026, 12, 7), vo.NewDecimal("120.5"), vo.NewDecimal("70.25")
	if err := e.repo.InsertLowBalance(e.ctx, &model.Notification{
		ID: fixWarning, UserID: e.user, AccountID: fixAccount,
		Kind: model.NotificationKindLowBalance, State: model.NotificationCandidate,
		PaymentKind: model.PaymentKindTransaction, PaymentID: fixPayment,
		PaymentDate: &day, Amount: &amount, Needed: &needed, FirstSeenAt: seen, UpdatedAt: seen,
	}); err != nil {
		e.t.Fatal(err)
	}
	e.reconcile(e.at(2026, 12, 5, 10, 5))
	if n := e.state(model.NotificationActive); !n.ID.Equal(fixWarning) {
		e.t.Fatalf("warning = %+v", n)
	}
}

func labelled(kind notification.NameKind, name string) notification.PaymentLabel {
	if name == "" {
		return notification.PaymentLabel{Kind: kind}
	}
	return notification.PaymentLabel{Kind: kind, Name: &name}
}

func TestFixture_TelegramText(t *testing.T) {
	for _, tc := range []struct {
		name, lang string
		inbox      bool
		label      notification.PaymentLabel
		want       string
	}{
		{
			"payment with the Inbox link", "en", true, labelled(notification.NameKindPayment, `R&D <Lab> "A"`),
			"Low balance ahead on Checking.\nR&D <Lab> \"A\": 120.50 USD, due on Dec 7.\nAdd 70.25 USD to cover it.\n\nOpen the Inbox: https://econumo.example/app/inbox",
		},
		{
			"named transfer, Inbox off", "ru", false, labelled(notification.NameKindTransfer, "Savings"),
			"Скоро не хватит денег на счёте Checking.\nПеревод на Savings: 120.50 USD, срок: 7 декабря.\nПополните счёт на 70.25 USD, чтобы покрыть платёж.",
		},
		{
			"unnamed transfer", "de", true, labelled(notification.NameKindTransfer, ""),
			"Niedriger Kontostand auf Checking absehbar.\nÜberweisung: 120.50 USD, fällig am 7. Dez.\nZahlen Sie 70.25 USD ein, um die Zahlung zu decken.\n\nPosteingang öffnen: https://econumo.example/app/inbox",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDispatchEnv(t)
			e.users.langs[e.user] = tc.lang
			e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: tc.inbox, From: 9, To: 22}
			link := e.link()
			pinWarning(e, tc.label)

			e.dispatch(e.at(2026, 12, 5, 10, 6))
			sent := e.client.Sent()
			if len(sent) != 1 {
				t.Fatalf("sent %d messages, want 1", len(sent))
			}
			if sent[0].ChatID != link.ChatID || sent[0].Text != tc.want {
				t.Fatalf("chat %d, text:\n%q\nwant:\n%q", sent[0].ChatID, sent[0].Text, tc.want)
			}
		})
	}
}

func TestFixture_PushPayload(t *testing.T) {
	for _, tc := range []struct {
		name, lang string
		label      notification.PaymentLabel
		want       string
	}{
		{
			"payment", "en", labelled(notification.NameKindPayment, `R&D <Lab> "A"`),
			`{"v":1,"tag":"0d000000-0000-7000-8000-0000000000c1","title":"Low balance","body":"Low balance ahead on Checking.\nR\u0026D \u003cLab\u003e \"A\": 120.50 USD, due on Dec 7.\nAdd 70.25 USD to cover it.","url":"/account/0d000000-0000-7000-8000-0000000000a1","expires":1796508000}`,
		},
		{
			"unnamed payment", "ru", labelled(notification.NameKindPayment, ""),
			`{"v":1,"tag":"0d000000-0000-7000-8000-0000000000c1","title":"Низкий остаток","body":"Скоро не хватит денег на счёте Checking.\nПлатёж: 120.50 USD, срок: 7 декабря.\nПополните счёт на 70.25 USD, чтобы покрыть платёж.","url":"/account/0d000000-0000-7000-8000-0000000000a1","expires":1796508000}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPushEnv(t)
			e.users.langs[e.user] = tc.lang
			dev := e.device("phone", nil)
			pinWarning(e.dispatchEnv, tc.label)

			e.dispatch(e.at(2026, 12, 5, 10, 6))
			msgs := e.fake.Messages()
			if len(msgs) != 1 {
				t.Fatalf("sent %d messages, want 1", len(msgs))
			}
			// The window closes at 22:00, before the 24 hours since activation.
			if msgs[0].Endpoint != dev.Address || !msgs[0].Deadline.Equal(e.at(2026, 12, 5, 22, 0)) {
				t.Fatalf("endpoint %q, deadline %s", msgs[0].Endpoint, msgs[0].Deadline)
			}
			if got := string(msgs[0].Payload); got != tc.want {
				t.Fatalf("payload:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
