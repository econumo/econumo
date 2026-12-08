package notification

import (
	"errors"
	"fmt"
	"time"
)

// A Sender's errors are one of these classes; only the provider's adapter
// knows its transport's errors. A send that may have been delivered is
// ErrSendUnknown and is never retried.
var (
	ErrSendPermanent = errors.New("notification send: permanent failure")
	ErrSendTemporary = errors.New("notification send: temporary failure")
	ErrSendUnknown   = errors.New("notification send: outcome unknown")
	// ErrSendGone: the address no longer exists.
	ErrSendGone = errors.New("notification send: destination gone")
	// ErrSendForbidden: the destination refuses this sender, a per-destination
	// fault.
	ErrSendForbidden = errors.New("notification send: forbidden")
	// ErrSendNotAttempted: the sender decided not to transmit; nothing was
	// sent.
	ErrSendNotAttempted = errors.New("notification send: not attempted")
)

// SendRetryAfter is a temporary failure whose provider named the wait.
type SendRetryAfter struct{ After time.Duration }

func (e SendRetryAfter) Error() string {
	return fmt.Sprintf("notification send: retry after %s", e.After)
}

func (SendRetryAfter) Unwrap() error { return ErrSendTemporary }

// SendStatus is implemented by a send error that carries an HTTP status, for
// the outcome's WARN line.
type SendStatus interface{ HTTPStatus() int }
