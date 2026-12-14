package api

import (
	"github.com/econumo/econumo/internal/audit"
)

type Handlers struct {
	svc *audit.Service
}

func NewHandlers(svc *audit.Service) *Handlers {
	return &Handlers{svc: svc}
}
