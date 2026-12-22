package authserver

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func dataDeletionPending() error {
	return coded("This app is still deleting your earlier data. Try again in a few minutes.", errs.CodeAuthServerAppDataDeletionPending)
}

// dataDeletionDue reports whether removing in asks the app to delete the
// user's data: only an app that signed the user in at its current origin
// knows who they are, and an uninstalled row was already asked.
func dataDeletionDue(c *model.OAuthClient, in *model.OAuthAppInstall) bool {
	return c != nil && c.App != nil && c.App.Manifest.DataDeletion != "" &&
		in != nil && in.State != model.AppInstallUninstalled && in.ConnectedOrigin == c.App.Origin
}

// queueDataDeletion stores the request in the caller's transaction, so it
// exists exactly when the removal commits.
func (s *Service) queueDataDeletion(ctx context.Context, userID vo.Id, c *model.OAuthClient, in *model.OAuthAppInstall, reason string) error {
	if !dataDeletionDue(c, in) {
		return nil
	}
	// PostgreSQL's TIMESTAMP(0) rounds and SQLite truncates; whole seconds
	// keep the lease comparisons equal on both.
	now := s.clock.Now().UTC().Truncate(time.Second)
	return s.repo.InsertDataDeletion(ctx, model.AppDataDeletion{
		ID: vo.NewId(), ClientID: c.ID, UserID: userID, Issuer: s.Issuer(), Origin: c.App.Origin,
		URL: c.App.Origin + c.App.Manifest.DataDeletion, Reason: reason,
		NextAttemptAt: now, ClaimedUntil: now, CreatedAt: now,
	})
}

// WakeDataDeletions tells the dispatcher a request is waiting; a wake already
// pending covers this one.
func (s *Service) WakeDataDeletions() {
	select {
	case s.deletionWake <- struct{}{}:
	default:
	}
}

func (s *Service) dataDeletionWake() <-chan struct{} { return s.deletionWake }
