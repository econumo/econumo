package config

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"errors"
	"math/big"
	"net/url"
	"strings"
	"time"
)

// Notify holds the installation's external notification channels. A zero
// value means no channel: warnings reach the Inbox only.
type Notify struct {
	TelegramToken string
	WebPushKey    *ecdsa.PrivateKey // nil = push off
}

func (n Notify) Telegram() bool { return n.TelegramToken != "" }
func (n Notify) WebPush() bool  { return n.WebPushKey != nil }

// ParseWebPushKey reads the VAPID private scalar: 32 bytes, base64url without
// padding (padding is tolerated). Errors never echo the value.
func ParseWebPushKey(raw string) (*ecdsa.PrivateKey, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "=")
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(b) != 32 {
		return nil, errors.New("ECONUMO_NOTIFY_WEBPUSH_KEY: expected 32 bytes as unpadded base64url (generate one with `econumo notify:webpush-key`)")
	}
	// NewPrivateKey rejects zero and values >= the curve order.
	ek, err := ecdh.P256().NewPrivateKey(b)
	if err != nil {
		return nil, errors.New("ECONUMO_NOTIFY_WEBPUSH_KEY: not a valid P-256 private key")
	}
	curve := elliptic.P256()
	x, y := curve.ScalarBaseMult(b)
	return &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: curve, X: x, Y: y},
		D:         new(big.Int).SetBytes(ek.Bytes()),
	}, nil
}

func parseNotifyTelegramToken(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if !telegramTokenRe.MatchString(raw) {
		return "", errors.New("ECONUMO_NOTIFY_TELEGRAM_TOKEN: malformed bot token (expected <digits>:<token> as issued by BotFather)")
	}
	return raw, nil
}

func isHTTPSOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "https" && u.Host != "" && u.User == nil &&
		(u.Path == "" || u.Path == "/") && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.Opaque == ""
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
