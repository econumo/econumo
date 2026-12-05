package telegram

import (
	"errors"
	"time"
)

// Every error the client returns is one of these sentinels (or a
// RetryAfterError wrapping ErrTemporary): the transport error carries the
// request URL, which contains the bot token.
var (
	ErrPermanent = errors.New("telegram: permanent failure")
	ErrTemporary = errors.New("telegram: temporary failure")
	ErrUnknown   = errors.New("telegram: outcome unknown")
	ErrBlocked   = errors.New("telegram: blocked by the chat")
	ErrConflict  = errors.New("telegram: conflicting update consumer")
)

type RetryAfterError struct{ After time.Duration }

func (e *RetryAfterError) Error() string { return "telegram: rate limited" }

func (e *RetryAfterError) Unwrap() error { return ErrTemporary }
