package notification

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	maxPushPayload = 3000
	// A push service keeps a message for at least this long or it is not
	// worth sending.
	minPushTTL = 60
)

var errPushTooLarge = errors.New("push payload over the size limit")

// RenderPush is a warning as a push notification: the full message, linking
// the warned account's page whatever the recipient's Inbox switch.
func RenderPush(lang string, f MessageFacts, notificationID, accountID vo.Id, expires time.Time) PushContent {
	return PushContent{
		Tag:     notificationID.String(),
		Title:   i18n.T(lang, "notifications.push.title", nil),
		Body:    RenderLowBalance(lang, f, ""),
		URL:     "/account/" + accountID.String(),
		Expires: expires.Unix(),
	}
}

type pushPayload struct {
	V       int    `json:"v"`
	Tag     string `json:"tag"`
	Title   string `json:"title"`
	Body    string `json:"body,omitempty"`
	URL     string `json:"url"`
	Expires int64  `json:"expires"`
}

// encodePush is the service worker's payload (version 1). The body is
// dropped when the payload would pass the size limit.
func encodePush(c PushContent) ([]byte, error) {
	p := pushPayload{V: 1, Tag: c.Tag, Title: c.Title, Body: c.Body, URL: c.URL, Expires: c.Expires}
	b, err := json.Marshal(p)
	if err != nil || len(b) <= maxPushPayload {
		return b, err
	}
	p.Body = ""
	if b, err = json.Marshal(p); err != nil {
		return nil, err
	}
	if len(b) > maxPushPayload {
		return nil, errPushTooLarge
	}
	return b, nil
}

// pushTTL is the whole seconds left until deadline; ok is false under the
// minimum worth sending.
func pushTTL(now, deadline time.Time) (int, bool) {
	secs := int(deadline.Sub(now) / time.Second)
	return secs, secs >= minPushTTL
}
