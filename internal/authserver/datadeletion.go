package authserver

import (
	"context"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func dataDeletionPending() error {
	return coded("This app is still deleting your earlier data. Try again in a few minutes.", errs.CodeAuthServerAppDataDeletionPending)
}

// ErrDataDeletionInvalid is every refused confirmation: an unknown, finished
// or replaced token, another client, or a malformed one.
var ErrDataDeletionInvalid = errors.New("the app data deletion token is not valid")

// dataDeletionDue reports whether removing in asks the app to delete the
// user's data: only an app that signed the user in at its current origin
// knows who they are, and an uninstalled row was already asked. While the
// OAuth server is off no app can be used, and a request without an issuer
// could never be confirmed.
func (s *Service) dataDeletionDue(c *model.OAuthClient, in *model.OAuthAppInstall) bool {
	return s.Enabled() && c != nil && c.App != nil && c.App.Manifest.DataDeletion != "" &&
		in != nil && in.State != model.AppInstallUninstalled && in.ConnectedOrigin == c.App.Origin
}

// queueDataDeletion stores the request in the caller's transaction, so it
// exists exactly when the removal commits.
func (s *Service) queueDataDeletion(ctx context.Context, userID vo.Id, c *model.OAuthClient, in *model.OAuthAppInstall, reason string) error {
	if !s.dataDeletionDue(c, in) {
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

// ConfirmDataDeletion confirms the attempt in flight for token, whatever the
// app's state now: the origin returned is the stored one, so an app relaying
// its own token to another app gets its own origin back.
func (s *Service) ConfirmDataDeletion(ctx context.Context, token, clientID string) (model.AppDataDeletionConfirmation, error) {
	if !s.Enabled() {
		return model.AppDataDeletionConfirmation{}, &OAuthError{404, "invalid_request", "not available"}
	}
	id, err := vo.ParseId(clientID)
	if err != nil || token == "" {
		return model.AppDataDeletionConfirmation{}, ErrDataDeletionInvalid
	}
	d, err := s.repo.ConfirmDataDeletion(ctx, hashSecret(token), id, wholeSecond(s.clock.Now()))
	if isNotFound(err) {
		return model.AppDataDeletionConfirmation{}, ErrDataDeletionInvalid
	}
	if err != nil {
		return model.AppDataDeletionConfirmation{}, err
	}
	return model.AppDataDeletionConfirmation{
		ID: d.ID.String(), UserID: d.UserID.String(), Origin: d.Origin, Reason: d.Reason, RequestedAt: d.CreatedAt,
	}, nil
}

// wholeSecond: PostgreSQL's TIMESTAMP(0) rounds and SQLite truncates; whole
// seconds keep the lease comparisons equal on both.
func wholeSecond(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

// WakeDataDeletions tells the dispatcher a request is waiting; a wake already
// pending covers this one.
func (s *Service) WakeDataDeletions() {
	select {
	case s.deletionWake <- struct{}{}:
	default:
	}
}

func (s *Service) dataDeletionWake() <-chan struct{} { return s.deletionWake }
