package notification

import "time"

const (
	AppNotificationDefaultLifetime = 7 * 24 * time.Hour
	AppNotificationMaxLifetime     = 30 * 24 * time.Hour
	AppNotificationsPerApp         = 20

	RateScopeAppNotifySend  = "app-notify-send"
	RateScopeAppNotifyClear = "app-notify-clear"

	// appHoldRecheck is how long a held app delivery waits before it is looked at again.
	appHoldRecheck = 15 * time.Minute
)
