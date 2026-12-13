package server

import (
	appaudit "github.com/econumo/econumo/internal/audit"
	appuser "github.com/econumo/econumo/internal/user"
)

// The audit event list's session check is the user service itself.
var _ appaudit.Sessions = (*appuser.Service)(nil)
