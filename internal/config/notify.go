package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// NotifyTelegram is the only external channel built so far; smtp, whatsapp
// and webpush are expected to join it as further schemes of ECONUMO_NOTIFY_URL.
const NotifyTelegram = "telegram"

// Notify is the installation's single external notification channel, from
// ECONUMO_NOTIFY_URL. A zero value means no channel: warnings reach the Inbox only.
type Notify struct {
	Provider      string
	TelegramToken string
}

func (n Notify) Telegram() bool { return n.Provider == NotifyTelegram }

// parseNotifyURL reads a shoutrrr-style URL. The URL carries a secret, so no
// error repeats it or any part of it but the scheme.
func parseNotifyURL(raw string) (Notify, error) {
	if strings.TrimSpace(raw) == "" {
		return Notify{}, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Notify{}, notifyErr("not a valid URL")
	}
	switch u.Scheme {
	case "telegram":
		return parseNotifyTelegram(u)
	case "":
		return Notify{}, notifyErr("the scheme is missing")
	}
	return Notify{}, notifyErr(fmt.Sprintf("unsupported notification channel %q", quoteScheme(u.Scheme)))
}

func parseNotifyTelegram(u *url.URL) (Notify, error) {
	if u.Host != "telegram" || (u.Path != "" && u.Path != "/") || u.Opaque != "" || u.Fragment != "" {
		return Notify{}, notifyErr("telegram: expected telegram://<bot-token>@telegram")
	}
	q := u.Query()
	if _, ok := q["chats"]; ok {
		return Notify{}, notifyErr("telegram: chats is not supported (each user links their own chat in Settings)")
	}
	if len(q) > 0 {
		return Notify{}, notifyErr("telegram: unknown parameter")
	}
	if u.User == nil {
		return Notify{}, notifyErr("telegram: the bot token is missing")
	}
	// A bot token is <id>:<secret>; url.User splits it at the colon.
	token := u.User.Username()
	if pass, ok := u.User.Password(); ok {
		token += ":" + pass
	}
	if !telegramTokenRe.MatchString(token) {
		return Notify{}, notifyErr("telegram: malformed bot token (expected <digits>:<token> as issued by BotFather)")
	}
	return Notify{Provider: NotifyTelegram, TelegramToken: token}, nil
}

func quoteScheme(s string) string {
	if len(s) > 20 {
		s = s[:20]
	}
	return s
}

func notifyErr(problem string) error {
	return errors.New("ECONUMO_NOTIFY_URL: " + problem)
}

const (
	DefaultNotifyCheckInterval = time.Hour
	MinNotifyCheckInterval     = time.Minute
	// The narrowest notification range is one hour; a longer interval with a
	// fixed phase could never land inside it, so candidates would never promote.
	MaxNotifyCheckInterval = time.Hour
)

// parseNotifyCheckInterval reads a Go duration; errors never echo the value.
func parseNotifyCheckInterval(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultNotifyCheckInterval, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, errors.New("ECONUMO_NOTIFY_CHECK_INTERVAL: not a Go duration (e.g. \"1h\", \"15m\")")
	}
	if d < MinNotifyCheckInterval || d > MaxNotifyCheckInterval {
		return 0, errors.New("ECONUMO_NOTIFY_CHECK_INTERVAL: must be between 1m and 1h")
	}
	return d, nil
}
