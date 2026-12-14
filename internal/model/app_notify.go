package model

import (
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

// AppNotifyAccess is what the access check found for a send or a clear: the
// install's approval generation and its two switches.
type AppNotifyAccess struct {
	ApprovalID vo.Id
	Send, Dot  bool
	SendSince  *time.Time
}

// AppSendEligible reports whether a notification activated at activatedAt may
// go to external channels: Send is on and the activation is not before the
// moment Send was last turned on. Both times are compared at second precision.
func AppSendEligible(send bool, since *time.Time, activatedAt time.Time) bool {
	if !send {
		return false
	}
	if since == nil {
		return true
	}
	return !activatedAt.Truncate(time.Second).Before(since.Truncate(time.Second))
}

type AppNotifyState int

const (
	AppNotifyAllowed AppNotifyState = iota + 1
	// AppNotifyHeld: apps are off, or the app is inert; the delivery is kept.
	AppNotifyHeld
	// AppNotifyGone: no app, or no approved install with notifications; the
	// delivery is skipped.
	AppNotifyGone
)

type AppNotifyEligibility struct {
	State      AppNotifyState
	ApprovalID vo.Id
	Send       bool
	SendSince  *time.Time
	// Name is the manifest's name in the recipient's language.
	Name string
}

type AppNotifyFacts struct {
	ClientID, ApprovalID vo.Id
	Name, Logo, Icon     string
	Send, Dot            bool
}

// AppNotificationPair is an app approval generation with a notification waiting.
type AppNotificationPair struct{ ClientID, ApprovalID vo.Id }
