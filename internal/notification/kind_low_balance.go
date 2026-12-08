package notification

import (
	"time"

	"github.com/econumo/econumo/internal/model"
)

type lowBalanceKind struct{ s *Service }

func (lowBalanceKind) lifetime(n *model.Notification) (time.Time, bool) {
	if n.ActivatedAt == nil {
		return time.Time{}, false
	}
	return n.ActivatedAt.Add(deliveryLifetime), true
}
