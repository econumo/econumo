package audit

import (
	"github.com/econumo/econumo/internal/shared/port"
)

type Service struct {
	repo     Repository
	sessions Sessions
	accounts AccountVisibility
	clock    port.Clock
	// pageSize is lowered by tests; zero means defaultPageSize.
	pageSize int
}

func NewService(repo Repository, sessions Sessions, accounts AccountVisibility, clock port.Clock) *Service {
	return &Service{repo: repo, sessions: sessions, accounts: accounts, clock: clock}
}
