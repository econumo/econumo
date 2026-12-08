package webpush

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Every error Send returns is one of these classes, a StatusError or a
// RetryAfterError. None carries the endpoint, a key, the payload or text from
// the push service: callers log them.
var (
	ErrPermanent = errors.New("webpush: permanent failure")
	ErrTemporary = errors.New("webpush: temporary failure")
	// ErrUnknown: the request may have reached the push service.
	ErrUnknown = errors.New("webpush: outcome unknown")
	ErrGone    = errors.New("webpush: subscription gone")
	// ErrForbidden is the one permanent answer that is about the device (the
	// subscription refuses this VAPID key), not about our request.
	ErrForbidden = fmt.Errorf("webpush: key refused: %w", ErrPermanent)
	// ErrNotAttempted: under 60 s of TTL remained at transmission; no request was made.
	ErrNotAttempted = errors.New("webpush: not attempted")
)

// StatusError is an HTTP answer classified as Class.
type StatusError struct {
	Code  int
	Class error
}

func (e *StatusError) Error() string   { return "webpush: status " + strconv.Itoa(e.Code) }
func (e *StatusError) Unwrap() error   { return e.Class }
func (e *StatusError) HTTPStatus() int { return e.Code }

// RetryAfterError is a 429, or a 503 with Retry-After, asking to wait After.
type RetryAfterError struct {
	Code  int
	After time.Duration
}

func (e *RetryAfterError) Error() string {
	return "webpush: status " + strconv.Itoa(e.Code) + ", retry after " + e.After.String()
}
func (e *RetryAfterError) Unwrap() error   { return ErrTemporary }
func (e *RetryAfterError) HTTPStatus() int { return e.Code }
