package mailer

import (
	"context"

	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/shared/reqctx"
)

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

func (s *DeletionSender) send(ctx context.Context, lang, to, key string, params map[string]any, name, code string) error {
	c := Compose(lang, key, params, name, code, s.appURL)
	msg, err := newMessage(s.from, to, s.replyTo, i18n.T(lang, "emails."+key+".subject", nil), nil, c)
	if err != nil {
		return err
	}
	return s.m.Send(ctx, msg)
}
