package mailer

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/shared/reqctx"
)

func TestNew_ProviderSelection(t *testing.T) {
	if _, ok := New(Transport{Provider: "resend", APIKey: "re_test_123"}).(*resendMailer); !ok {
		t.Error(`provider "resend" should give a Resend-backed mailer`)
	}
	if _, ok := New(Transport{Provider: "smtp", SMTP: SMTPConfig{Host: "mail.x.test"}}).(*smtpMailer); !ok {
		t.Error(`provider "smtp" should give an SMTP mailer`)
	}
	if _, ok := New(Transport{Provider: "console"}).(console); !ok {
		t.Error(`provider "console" should give a console mailer`)
	}
	if _, ok := New(Transport{}).(console); !ok {
		t.Error("the empty default provider should give a console mailer")
	}
}

func TestConsole_RendersMessage(t *testing.T) {
	var buf bytes.Buffer
	c := console{out: &buf}
	msg := Message{From: "from@x.test", To: "to@x.test", ReplyTo: "reply@x.test", Subject: "Hi", Text: "body line\nsecond line"}
	if err := c.Send(context.Background(), msg); err != nil {
		t.Fatalf("send: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"from@x.test", "to@x.test", "reply@x.test", "Hi", "body line", "second line"} {
		if !strings.Contains(out, want) {
			t.Errorf("console output missing %q\ngot:\n%s", want, out)
		}
	}
}

// captureMailer records the last Message instead of sending it.
type captureMailer struct {
	msg    Message
	called bool
}

func (c *captureMailer) Send(_ context.Context, m Message) error {
	c.msg, c.called = m, true
	return nil
}

func TestResetSender(t *testing.T) {
	c := &captureMailer{}
	s := NewResetSender(c, "from@econumo.test", "reply@econumo.test", "")
	if err := s.SendResetPasswordCode(context.Background(), "user@x.test", "Alice", "abc123def456"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if !c.called {
		t.Fatal("expected the mailer to be called")
	}
	if c.msg.From != "from@econumo.test" || c.msg.To != "user@x.test" || c.msg.ReplyTo != "reply@econumo.test" || c.msg.Subject != "Reset password confirmation code" {
		t.Errorf("message envelope = %+v", c.msg)
	}
	if !strings.Contains(c.msg.Text, "Alice") || !strings.Contains(c.msg.Text, "abc123def456") {
		t.Errorf("body should contain name + code: %q", c.msg.Text)
	}

	// With no From configured it still hands the message to the transport: the
	// console default must render it, so the From gate is gone.
	c2 := &captureMailer{}
	if err := NewResetSender(c2, "", "", "").SendResetPasswordCode(context.Background(), "u@x", "A", "code"); err != nil {
		t.Fatalf("no-from send: %v", err)
	}
	if !c2.called {
		t.Error("should still send when From is empty (console default renders it)")
	}
}

// sendResetCapture builds a ResetSender over the package's capturing test
// Mailer, sends a reset code through it, and returns the captured Message.
func sendResetCapture(t *testing.T, ctx context.Context, to, name, code string) Message {
	t.Helper()
	c := &captureMailer{}
	s := NewResetSender(c, "from@econumo.test", "reply@econumo.test", "")
	if err := s.SendResetPasswordCode(ctx, to, name, code); err != nil {
		t.Fatalf("send: %v", err)
	}
	if !c.called {
		t.Fatal("expected the mailer to be called")
	}
	return c.msg
}

func TestResetEmailEnglish(t *testing.T) {
	msg := sendResetCapture(t, context.Background(), "u@example.test", "Alice", "123456")
	if msg.Subject != "Reset password confirmation code" {
		t.Fatalf("subject = %q", msg.Subject)
	}
	want := "Hi Alice,\n\nEnter this code in Econumo to choose a new password.\n\nYour confirmation code is: 123456.\n\nIf you didn't request this code, you can ignore this email. Your password stays the same.\n\n--\nEconumo — Plan your year, month by month.\n"
	if msg.Text != want {
		t.Fatalf("en body drifted:\n%q\nwant:\n%q", msg.Text, want)
	}
}

func TestIdentityLinkedSender(t *testing.T) {
	c := &captureMailer{}
	s := NewIdentitySender(c, "from@econumo.test", "reply@econumo.test", "")
	if err := s.SendIdentityLinked(context.Background(), "user@x.test", "Alice", "Google", "en", nil); err != nil {
		t.Fatalf("send: %v", err)
	}
	if !c.called {
		t.Fatal("expected the mailer to be called")
	}
	if c.msg.From != "from@econumo.test" || c.msg.To != "user@x.test" || c.msg.ReplyTo != "reply@econumo.test" ||
		c.msg.Subject != "A new sign-in method was added" {
		t.Errorf("message envelope = %+v", c.msg)
	}
	if !strings.Contains(c.msg.Text, "Alice") || !strings.Contains(c.msg.Text, "Google") {
		t.Errorf("body should contain name + provider: %q", c.msg.Text)
	}
}

func TestIdentityLinkedSender_LangFallsBackToRequestLanguage(t *testing.T) {
	c := &captureMailer{}
	s := NewIdentitySender(c, "from@econumo.test", "reply@econumo.test", "")
	ctx := reqctx.WithLanguage(context.Background(), "ru")
	if err := s.SendIdentityLinked(ctx, "user@x.test", "Алиса", "Google", "", nil); err != nil {
		t.Fatalf("send: %v", err)
	}
	if strings.Contains(c.msg.Text, "linked to your Econumo account") {
		t.Fatalf("empty lang should fall back to reqctx.Language, got English body: %q", c.msg.Text)
	}
	if !strings.Contains(c.msg.Text, "Алиса") || !strings.Contains(c.msg.Text, "Google") {
		t.Errorf("ru body missing name/provider: %q", c.msg.Text)
	}
}

func TestIdentityLinkedEmailEnglish(t *testing.T) {
	c := &captureMailer{}
	s := NewIdentitySender(c, "from@econumo.test", "reply@econumo.test", "")
	if err := s.SendIdentityLinked(context.Background(), "u@example.test", "Alice", "Apple", "en", nil); err != nil {
		t.Fatalf("send: %v", err)
	}
	want := "Hi Alice,\n\nYour Apple account was just linked to your Econumo account and can now be used to sign in.\n\nIf this wasn't you, unlink it in Settings and change your password.\n\n--\nEconumo \u2014 Plan your year, month by month.\n"
	if c.msg.Text != want {
		t.Fatalf("en body drifted:\n%q\nwant:\n%q", c.msg.Text, want)
	}
}

func TestIdentityUnlinkedSender(t *testing.T) {
	c := &captureMailer{}
	s := NewIdentitySender(c, "from@econumo.test", "reply@econumo.test", "")
	if err := s.SendIdentityUnlinked(context.Background(), "user@x.test", "Alice", "Google", "en", nil); err != nil {
		t.Fatalf("send: %v", err)
	}
	if c.msg.From != "from@econumo.test" || c.msg.To != "user@x.test" || c.msg.ReplyTo != "reply@econumo.test" ||
		c.msg.Subject != "A sign-in method was removed" {
		t.Errorf("message envelope = %+v", c.msg)
	}
	want := "Hi Alice,\n\nYour Google account was just unlinked from your Econumo account and can no longer be used to sign in.\n\nIf this wasn't you, change your password and review the linked accounts in Settings.\n\n--\nEconumo \u2014 Plan your year, month by month.\n"
	if c.msg.Text != want {
		t.Fatalf("en body drifted:\n%q\nwant:\n%q", c.msg.Text, want)
	}
}

func TestIdentityUnlinkedSender_LangFallsBackToRequestLanguage(t *testing.T) {
	c := &captureMailer{}
	s := NewIdentitySender(c, "from@econumo.test", "reply@econumo.test", "")
	ctx := reqctx.WithLanguage(context.Background(), "ru")
	if err := s.SendIdentityUnlinked(ctx, "user@x.test", "Алиса", "Google", "", nil); err != nil {
		t.Fatalf("send: %v", err)
	}
	if strings.Contains(c.msg.Text, "unlinked from your Econumo account") {
		t.Fatalf("empty lang should fall back to reqctx.Language, got English body: %q", c.msg.Text)
	}
	if !strings.Contains(c.msg.Text, "Алиса") || !strings.Contains(c.msg.Text, "Google") {
		t.Errorf("ru body missing name/provider: %q", c.msg.Text)
	}
}

func TestResetEmailRussian(t *testing.T) {
	ctx := reqctx.WithLanguage(context.Background(), "ru")
	msg := sendResetCapture(t, ctx, "u@example.test", "Алиса", "123456")
	if !strings.Contains(msg.Text, "Алиса") || !strings.Contains(msg.Text, "123456") {
		t.Fatalf("ru body missing name/code: %q", msg.Text)
	}
	if strings.Contains(msg.Text, "confirmation code is") {
		t.Fatalf("ru body still English: %q", msg.Text)
	}
}

func TestCcAddresses(t *testing.T) {
	cases := []struct {
		name       string
		to         string
		candidates []string
		want       []string
	}{
		{"nil candidates", "to@x.test", nil, nil},
		{"drops the To address, case-insensitively", "To@X.test", []string{"to@x.TEST"}, nil},
		{"keeps a distinct address", "to@x.test", []string{"other@x.test"}, []string{"other@x.test"}},
		{"trims and drops empties", "to@x.test", []string{"  ", "", "  other@x.test  "}, []string{"other@x.test"}},
		{"dedupes case-insensitively, first spelling wins", "to@x.test",
			[]string{"Other@X.test", "other@x.test"}, []string{"Other@X.test"}},
		{"preserves order", "to@x.test",
			[]string{"b@x.test", "a@x.test"}, []string{"b@x.test", "a@x.test"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ccAddresses(tc.to, tc.candidates)
			if len(got) != len(tc.want) {
				t.Fatalf("ccAddresses(%q, %v) = %v, want %v", tc.to, tc.candidates, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("ccAddresses(%q, %v) = %v, want %v", tc.to, tc.candidates, got, tc.want)
				}
			}
		})
	}
}

func TestConsole_RendersCc(t *testing.T) {
	var buf bytes.Buffer
	c := console{out: &buf}
	msg := Message{From: "from@x.test", To: "to@x.test", Cc: []string{"a@x.test", "b@x.test"},
		Subject: "Hi", Text: "body"}
	if err := c.Send(context.Background(), msg); err != nil {
		t.Fatalf("send: %v", err)
	}
	if got := buf.String(); !strings.Contains(got, "Cc: a@x.test, b@x.test") {
		t.Errorf("console output missing the Cc line\ngot:\n%s", got)
	}

	// No CCs: the line is omitted entirely, so the dev output of every code
	// email is unchanged.
	buf.Reset()
	if err := c.Send(context.Background(), Message{To: "to@x.test", Text: "body"}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if strings.Contains(buf.String(), "Cc:") {
		t.Errorf("empty Cc should print no Cc line\ngot:\n%s", buf.String())
	}
}

func TestIdentitySender_CarriesNormalizedCc(t *testing.T) {
	c := &captureMailer{}
	s := NewIdentitySender(c, "from@econumo.test", "reply@econumo.test", "")
	// The primary address is among the candidates (it is, whenever the account
	// was created through a provider) and must not be duplicated.
	cc := []string{"user@x.test", "google@x.test", "apple@x.test"}
	if err := s.SendIdentityLinked(context.Background(), "user@x.test", "Alice", "Google", "en", cc); err != nil {
		t.Fatalf("linked: %v", err)
	}
	if len(c.msg.Cc) != 2 || c.msg.Cc[0] != "google@x.test" || c.msg.Cc[1] != "apple@x.test" {
		t.Errorf("linked Cc = %v, want the linked addresses minus the To address", c.msg.Cc)
	}

	if err := s.SendIdentityUnlinked(context.Background(), "user@x.test", "Alice", "Google", "en",
		[]string{"apple@x.test"}); err != nil {
		t.Fatalf("unlinked: %v", err)
	}
	if len(c.msg.Cc) != 1 || c.msg.Cc[0] != "apple@x.test" {
		t.Errorf("unlinked Cc = %v, want the addresses still attached", c.msg.Cc)
	}
}

func TestChangeEmailSender_NoticeCcsLinkedAddressesButTheCodeDoesNot(t *testing.T) {
	c := &captureMailer{}
	s := NewChangeEmailSender(c, "from@econumo.test", "reply@econumo.test", "")

	if err := s.SendEmailChangeNotice(context.Background(), "old@x.test", "Alice", "new@x.test",
		[]string{"google@x.test"}); err != nil {
		t.Fatalf("notice: %v", err)
	}
	if c.msg.To != "old@x.test" {
		t.Errorf("notice To = %q, want the OLD address", c.msg.To)
	}
	if len(c.msg.Cc) != 1 || c.msg.Cc[0] != "google@x.test" {
		t.Errorf("notice Cc = %v, want the linked address", c.msg.Cc)
	}

	// The code proves control of the NEW mailbox, so it is never copied anywhere.
	if err := s.SendEmailChangeCode(context.Background(), "new@x.test", "Alice", "123456"); err != nil {
		t.Fatalf("code: %v", err)
	}
	if c.msg.To != "new@x.test" || len(c.msg.Cc) != 0 {
		t.Errorf("code message = To %q Cc %v, want the new address only", c.msg.To, c.msg.Cc)
	}
}

func TestResendRequest_CarriesHTMLTextAndInlineLogo(t *testing.T) {
	c := &captureMailer{}
	s := NewResetSender(c, "from@econumo.test", "reply@econumo.test", "")
	if err := s.SendResetPasswordCode(context.Background(), "user@x.test", "Alice", "482913"); err != nil {
		t.Fatalf("send: %v", err)
	}
	p := resendParams(c.msg)
	if p.Html == "" || p.Text == "" {
		t.Fatalf("html/text empty: %q / %q", p.Html, p.Text)
	}
	if len(p.Attachments) != 1 || p.Attachments[0].ContentId != "econumo-logo" || p.Attachments[0].ContentType != "image/png" || len(p.Attachments[0].Content) == 0 {
		t.Fatalf("attachments = %+v", p.Attachments)
	}
	if p.ReplyTo != "reply@econumo.test" {
		t.Errorf("reply-to = %q", p.ReplyTo)
	}
}

func TestResetSender_SendsHTML(t *testing.T) {
	msg := sendResetCapture(t, context.Background(), "user@x.test", "Alice", "482913")
	if !strings.Contains(msg.HTML, "482913") {
		t.Errorf("html missing code: %q", msg.HTML)
	}
	if len(msg.Inline) != 1 {
		t.Errorf("inline = %d, want 1", len(msg.Inline))
	}
}
