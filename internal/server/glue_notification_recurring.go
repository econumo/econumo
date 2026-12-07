package server

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

// RecurringPostedListener adapts the notification service to recurring's
// PostedListener port.
type RecurringPostedListener struct{ svc *notification.Service }

func NewRecurringPostedListener(svc *notification.Service) *RecurringPostedListener {
	return &RecurringPostedListener{svc: svc}
}

func (l *RecurringPostedListener) RecurringPosted(ctx context.Context, templateID vo.Id, dueAt time.Time, txID vo.Id) error {
	return l.svc.RecurringPosted(ctx, templateID, dueAt, txID)
}
