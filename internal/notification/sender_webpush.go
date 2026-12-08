package notification

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"

	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
)

type webpushSender struct {
	client   webpush.Client
	instance string
}

func newWebpushSender(client webpush.Client, key *ecdsa.PrivateKey) Sender {
	return webpushSender{client: client, instance: webpush.SenderInstance(key)}
}

func (webpushSender) Provider() string { return model.ProviderWebPush }

func (w webpushSender) SenderInstance() (string, bool) { return w.instance, true }

// Send never wraps a key or payload error: their text is not ours to log.
func (w webpushSender) Send(ctx context.Context, r Recipient, m Message) error {
	if m.Push == nil {
		return ErrSendPermanent
	}
	pub, auth, err := webpush.ParseSubscriptionKeys(r.Data.P256dh, r.Data.Auth)
	if err != nil {
		return ErrSendPermanent
	}
	payload, err := encodePush(*m.Push)
	if err != nil {
		return ErrSendPermanent
	}
	return webpushSendError(w.client.Send(ctx, webpush.Message{
		Endpoint: r.Address, P256dh: pub, Auth: auth, Payload: payload, Deadline: m.Deadline,
	}))
}

// webpushSendError classifies a client error and keeps it in the chain, so
// the WARN line reads its HTTP status. ErrForbidden wraps ErrPermanent and a
// retry-after wraps ErrTemporary, so both are checked first.
func webpushSendError(err error) error {
	if err == nil {
		return nil
	}
	var retry *webpush.RetryAfterError
	var class error
	switch {
	case errors.Is(err, webpush.ErrNotAttempted):
		class = ErrSendNotAttempted
	case errors.As(err, &retry):
		class = SendRetryAfter{After: retry.After}
	case errors.Is(err, webpush.ErrForbidden):
		class = ErrSendForbidden
	case errors.Is(err, webpush.ErrGone):
		class = ErrSendGone
	case errors.Is(err, webpush.ErrPermanent):
		class = ErrSendPermanent
	case errors.Is(err, webpush.ErrTemporary):
		class = ErrSendTemporary
	default:
		class = ErrSendUnknown
	}
	return fmt.Errorf("%w: %w", class, err)
}
