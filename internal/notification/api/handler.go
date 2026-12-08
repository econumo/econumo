// Package api wires the notification module's HTTP edge.
package api

import (
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/web/apidoc"
)

// _ keeps the apidoc import alias visible to swag's annotation parser.
var _ = apidoc.JsonResponseOk{}

type Handlers struct {
	svc *appnotification.Service
}

func NewHandlers(svc *appnotification.Service) *Handlers {
	return &Handlers{svc: svc}
}
