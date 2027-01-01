package mailer

import (
	"context"
	"slices"
	"strings"

	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/shared/reqctx"
)

const projectRepository = "https://github.com/econumo/econumo"

// projectWebsite is the website's home page in lang, which must be supported:
// the site has one home page per app language, English at the root.
func projectWebsite(lang string) string {
	path := "/"
	if lang != i18n.Supported[0] {
		path = "/" + lang + "/"
	}
	return "https://econumo.com" + path + "?utm_source=econumo-email&utm_medium=email&utm_campaign=account-deleted"
}

// DeletionSender sends the user-deletion emails.
type DeletionSender struct {
	m       Mailer
	from    string
	replyTo string
	appURL  string
}

func NewDeletionSender(m Mailer, from, replyTo, appURL string) *DeletionSender {
	return &DeletionSender{m: m, from: from, replyTo: replyTo, appURL: appURL}
}

// SendInactivityNotice takes lang explicitly: the inactivity pass runs outside
// any request, so there is no Accept-Language to read.
func (s *DeletionSender) SendInactivityNotice(ctx context.Context, lang, to, name string, days int) error {
	return s.send(ctx, lang, to, "inactivity_notice", map[string]any{"days": days}, name, "")
}

func (s *DeletionSender) SendDeletionCode(ctx context.Context, to, name, code string) error {
	return s.send(ctx, reqctx.Language(ctx), to, "delete_data", nil, name, code)
}

// SendDataDeleted is the final notice after a wipe. It carries no name, no
// code and no link to the instance (the account is gone), only the project's
// website and repository.
func (s *DeletionSender) SendDataDeleted(ctx context.Context, lang, to string) error {
	lang = supportedLang(lang)
	c := Compose(lang, "data_deleted", nil, "", "", "")
	c.Links = []Link{
		{Text: "econumo.com", URL: projectWebsite(lang)},
		{Text: "GitHub", URL: projectRepository},
	}
	return s.deliver(ctx, lang, to, "data_deleted", c)
}

// supportedLang keeps an unknown stored language out of <html lang>; the
// catalogue lookup alone would fall back for the text only.
func supportedLang(lang string) string {
	lang = strings.TrimSpace(lang)
	if !slices.Contains(i18n.Supported, lang) {
		return i18n.Supported[0]
	}
	return lang
}

func (s *DeletionSender) send(ctx context.Context, lang, to, key string, params map[string]any, name, code string) error {
	return s.deliver(ctx, lang, to, key, Compose(lang, key, params, name, code, s.appURL))
}

func (s *DeletionSender) deliver(ctx context.Context, lang, to, key string, c Content) error {
	msg, err := newMessage(s.from, to, s.replyTo, i18n.T(lang, "emails."+key+".subject", nil), nil, c)
	if err != nil {
		return err
	}
	return s.m.Send(ctx, msg)
}
