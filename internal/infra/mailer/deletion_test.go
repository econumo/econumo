package mailer

import (
	"context"
	"html"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/shared/reqctx"
)

func TestDeletionSender_InactivityNotice(t *testing.T) {
	c := &captureMailer{}
	s := NewDeletionSender(c, "from@econumo.test", "reply@econumo.test", "")
	if err := s.SendInactivityNotice(context.Background(), "de", "user@x.test", "Alice", 365); err != nil {
		t.Fatalf("send: %v", err)
	}
	if !c.called {
		t.Fatal("expected the mailer to be called")
	}
	m := c.msg
	if m.From != "from@econumo.test" || m.To != "user@x.test" || m.ReplyTo != "reply@econumo.test" {
		t.Errorf("addressing = %+v", m)
	}
	if m.Subject != "Ihre Econumo-Daten sind zur Löschung vorgemerkt" {
		t.Errorf("subject = %q, want the German one", m.Subject)
	}
	for _, want := range []string{"Alice", "365"} {
		if !strings.Contains(m.Text, want) || !strings.Contains(m.HTML, want) {
			t.Errorf("text or html missing %q:\n%s", want, m.Text)
		}
	}
	if len(m.Cc) != 0 {
		t.Errorf("the notice must not be copied, got cc %v", m.Cc)
	}
}

func TestDeletionSender_InactivityNoticeEnglish(t *testing.T) {
	c := &captureMailer{}
	s := NewDeletionSender(c, "from@econumo.test", "", testAppURL)
	if err := s.SendInactivityNotice(context.Background(), "en", "user@x.test", "Alice", 365); err != nil {
		t.Fatalf("send: %v", err)
	}
	want := "Hi Alice,\n\nUnder our policy we delete the data of users inactive for 365 days.\n\nIf you want to keep your data, sign in.\n\n--\nEconumo — Manage money. Together.\n" + testAppURL + "\n"
	if c.msg.Text != want {
		t.Fatalf("en body drifted:\n%q\nwant:\n%q", c.msg.Text, want)
	}
	if n := strings.Count(c.msg.Text, testAppURL); n != 1 {
		t.Errorf("app URL appears %d times, want once", n)
	}
}

func TestDeletionSender_DeletionCode(t *testing.T) {
	c := &captureMailer{}
	s := NewDeletionSender(c, "from@econumo.test", "reply@econumo.test", "")
	ctx := reqctx.WithLanguage(context.Background(), "en")
	if err := s.SendDeletionCode(ctx, "user@x.test", "Alice", "abc123def456"); err != nil {
		t.Fatalf("send: %v", err)
	}
	m := c.msg
	if m.To != "user@x.test" || m.Subject != "Confirm deleting your data" {
		t.Errorf("message = %+v", m)
	}
	for _, want := range []string{"Alice", "abc123def456"} {
		if !strings.Contains(m.Text, want) || !strings.Contains(m.HTML, want) {
			t.Errorf("text or html missing %q:\n%s", want, m.Text)
		}
	}
	if len(m.Cc) != 0 {
		t.Errorf("a code email must never be copied, got cc %v", m.Cc)
	}
}

func TestDeletionSender_DataDeletedEnglish(t *testing.T) {
	c := &captureMailer{}
	s := NewDeletionSender(c, "from@econumo.test", "reply@econumo.test", testAppURL)
	if err := s.SendDataDeleted(context.Background(), "en", "user@x.test"); err != nil {
		t.Fatalf("send: %v", err)
	}
	m := c.msg
	if m.From != "from@econumo.test" || m.To != "user@x.test" || m.ReplyTo != "reply@econumo.test" {
		t.Errorf("addressing = %+v", m)
	}
	if len(m.Cc) != 0 {
		t.Errorf("the notice must not be copied, got cc %v", m.Cc)
	}
	if m.Subject != "Your Econumo account was deleted" {
		t.Errorf("subject = %q", m.Subject)
	}
	checkGolden(t, "data_deleted.html", m.HTML)
	checkGolden(t, "data_deleted.txt", m.Text)
	for _, body := range []string{m.Text, m.HTML} {
		for _, banned := range []string{testAppURL, "Open Econumo", "Confirmation code", "confirmation code"} {
			if strings.Contains(body, banned) {
				t.Errorf("message carries %q:\n%s", banned, body)
			}
		}
	}
	for _, href := range []string{`href="https://econumo.com/?utm_source=econumo-email&amp;utm_medium=email&amp;utm_campaign=account-deleted"`, `href="https://github.com/econumo/econumo"`} {
		if n := strings.Count(m.HTML, href); n != 1 {
			t.Errorf("html carries %s %d times, want once", href, n)
		}
	}
	if n := strings.Count(m.HTML, "<a "); n != 2 {
		t.Errorf("html carries %d anchors, want 2", n)
	}
	for _, label := range []string{">econumo.com</a>", ">GitHub</a>"} {
		if !strings.Contains(m.HTML, label) {
			t.Errorf("html is missing the button %s", label)
		}
	}
	if first, second := strings.Index(m.HTML, `href="https://econumo.com/?utm_source=econumo-email&amp;utm_medium=email&amp;utm_campaign=account-deleted"`), strings.Index(m.HTML, `href="https://github.com/econumo/econumo"`); first < 0 || second < first || strings.Contains(m.HTML[first:second], "<br>") {
		t.Error("the two links must be separate buttons, not stacked lines")
	}
	body := strings.Index(m.Text, "Here are the Econumo website and our GitHub repository:")
	links := strings.Index(m.Text, projectWebsite("en")+"\nhttps://github.com/econumo/econumo\n")
	note := strings.Index(m.Text, "This cannot be undone.")
	if body < 0 || links < 0 || note < 0 || !(body < links && links < note) {
		t.Errorf("text must hold the two URLs on consecutive lines between body and note:\n%s", m.Text)
	}
	if !strings.Contains(m.HTML, `mso-hide:all;color:#faf6ec;">Your Econumo account has been deleted.</div>`) {
		t.Errorf("preheader must be the first paragraph only:\n%s", m.HTML)
	}
	if !strings.Contains(m.HTML, `<html lang="en">`) {
		t.Error("html lang is not en")
	}
	// The recipient may not have chosen to leave (inactivity, an operator),
	// so the goodbye assumes no departure.
	for _, body := range []string{m.Text, m.HTML} {
		if strings.Contains(body, "sorry to see you go") {
			t.Errorf("message assumes the recipient chose to leave:\n%s", body)
		}
	}
}

func TestDeletionSender_DataDeletedOtherLanguage(t *testing.T) {
	c := &captureMailer{}
	s := NewDeletionSender(c, "from@econumo.test", "", testAppURL)
	if err := s.SendDataDeleted(context.Background(), "de", "user@x.test"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if c.msg.Subject != "Ihr Econumo-Konto wurde gelöscht" {
		t.Errorf("subject = %q, want the German one", c.msg.Subject)
	}
	if !strings.Contains(c.msg.HTML, `<html lang="de">`) || !strings.HasPrefix(c.msg.Text, "Hallo,\n") {
		t.Errorf("not German:\n%s", c.msg.Text)
	}
	if strings.Contains(c.msg.Text, testAppURL) || strings.Contains(c.msg.HTML, testAppURL) {
		t.Error("the app URL must not appear")
	}
	for _, url := range []string{"https://econumo.com/de/?utm_source=econumo-email&utm_medium=email&utm_campaign=account-deleted", "https://github.com/econumo/econumo"} {
		if !strings.Contains(c.msg.Text, url) || !strings.Contains(c.msg.HTML, `href="`+html.EscapeString(url)+`"`) {
			t.Errorf("German notice is missing %s", url)
		}
	}
}

// The recipient may have been deleted for inactivity, so the body confirms
// no request ("a bien été" would).
func TestDeletionSender_DataDeletedFrench(t *testing.T) {
	c := &captureMailer{}
	s := NewDeletionSender(c, "from@econumo.test", "", testAppURL)
	if err := s.SendDataDeleted(context.Background(), "fr", "user@x.test"); err != nil {
		t.Fatalf("send: %v", err)
	}
	for _, body := range []string{c.msg.Text, c.msg.HTML} {
		if !strings.Contains(body, "Votre compte Econumo a été supprimé.") || strings.Contains(body, "bien été") {
			t.Errorf("French body:\n%s", body)
		}
	}
}

func TestDeletionSender_DataDeletedLanguageFallback(t *testing.T) {
	for _, lang := range []string{"", "xx"} {
		c := &captureMailer{}
		s := NewDeletionSender(c, "from@econumo.test", "", testAppURL)
		if err := s.SendDataDeleted(context.Background(), lang, "user@x.test"); err != nil {
			t.Fatalf("%q: send: %v", lang, err)
		}
		if c.msg.Subject != "Your Econumo account was deleted" {
			t.Errorf("%q: subject = %q", lang, c.msg.Subject)
		}
		if !strings.Contains(c.msg.HTML, `<html lang="en">`) {
			t.Errorf("%q: html lang is not en", lang)
		}
		checkGolden(t, "data_deleted.txt", c.msg.Text)
	}
}
