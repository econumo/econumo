package server

import (
	connectionrepo "github.com/econumo/econumo/internal/connection/repo"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	appuser "github.com/econumo/econumo/internal/user"
)

// NewUserAutoConnector adapts the connection repository to the user feature's
// UserConnector port. It joins the caller's transaction, so the links commit
// with the new account.
func NewUserAutoConnector(driver string, txm *backend.TxManager) appuser.UserConnector {
	return connectionrepo.NewRepo(driver, txm)
}
