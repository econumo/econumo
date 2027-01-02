package imports

import (
	"context"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// CreateSource is idempotent per (user, provider): the shortcut setup can
// be re-run without leaving duplicate sources behind.
func (s *Service) CreateSource(ctx context.Context, userID vo.Id, req model.CreateImportSourceRequest) (*model.CreateImportSourceResult, error) {
	if strings.HasPrefix(req.Provider, model.EBridgeProviderPrefix) || !s.providerEnabled(ctx, req.Provider) {
		return nil, errs.NewValidation("Validation failed", errs.FieldError{Key: "provider", Message: "This import provider is not supported.", Code: errs.CodeImportProviderUnsupported})
	}
	var out *model.CreateImportSourceResult
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if s.userLock != nil {
			if err := s.userLock.LockRow(ctx, userID); err != nil {
				return err
			}
		}
		src, err := s.repo.GetSourceByUserProvider(ctx, userID, req.Provider)
		if err != nil {
			if _, ok := errs.AsNotFound(err); !ok {
				return err
			}
			now := s.clk.Now().UTC()
			src = &model.ImportSource{
				ID: vo.NewId(), UserID: userID, Provider: req.Provider, Name: req.Name,
				Status: model.ImportSourceStatusActive, CreatedAt: now, UpdatedAt: now, PendingEnabled: true, SyncIntervalHours: model.ImportSyncIntervalDefaultHours,
			}
			if err := s.repo.InsertSource(ctx, src); err != nil {
				return err
			}
		}
		if req.CredentialCiphertext != "" && !model.ImportProviderIsPush(req.Provider) {
			bridge := isBridgeSource(src)
			if bridge {
				if _, err := s.lockSourceForPending(ctx, src); err != nil {
					return err
				}
			}
			ct, at := req.CredentialCiphertext, s.clk.Now().UTC()
			if err := s.repo.ReconnectSource(ctx, src.ID, req.Name, ct, at); err != nil {
				return err
			}
			// Holds read through the old connection may belong to another
			// bank login; the next sync refills them.
			if bridge {
				if err := s.repo.ClearPendingBySource(ctx, src.ID); err != nil {
					return err
				}
			}
			src.CredentialCiphertext, src.Name, src.UpdatedAt = &ct, req.Name, at
		}
		item, err := s.sourceResult(ctx, src)
		if err != nil {
			return err
		}
		out = &model.CreateImportSourceResult{Item: *item}
		return nil
	})
	return out, err
}

func (s *Service) GetSourceList(ctx context.Context, userID vo.Id) (*model.GetImportSourceListResult, error) {
	sources, err := s.enabledSources(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := &model.GetImportSourceListResult{Items: make([]model.ImportSourceResult, 0, len(sources))}
	for i := range sources {
		item, err := s.sourceResult(ctx, &sources[i])
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, *item)
	}
	return out, nil
}

// DeleteSource removes the source and, by FK cascade, its events, runs,
// links and card mappings; imported transactions stay.
func (s *Service) DeleteSource(ctx context.Context, userID vo.Id, req model.DeleteImportSourceRequest) (*model.GetImportSourceListResult, error) {
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		src, err := s.ownedSource(ctx, userID, req.Id)
		if err != nil {
			return err
		}
		if isBridgeSource(src) {
			if _, err := s.lockSourceForPending(ctx, src); err != nil {
				return err
			}
		}
		return s.repo.DeleteSource(ctx, src.ID)
	})
	if err != nil {
		return nil, err
	}
	return s.GetSourceList(ctx, userID)
}

// UpdateSourceSyncInterval sets how often the app's sync button syncs a bank
// source. Only the browser reads it: a sync itself is never refused for it.
func (s *Service) UpdateSourceSyncInterval(ctx context.Context, userID vo.Id, req model.UpdateImportSourceSyncIntervalRequest) (*model.UpdateImportSourceSyncIntervalResult, error) {
	var out *model.UpdateImportSourceSyncIntervalResult
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		src, err := s.ownedSource(ctx, userID, req.Id)
		if err != nil {
			return err
		}
		if !isPullSource(src) {
			return unsupportedProvider()
		}
		if err := s.requireEnabled(ctx, src); err != nil {
			return err
		}
		if _, err := s.lockSourceForPending(ctx, src); err != nil {
			return err
		}
		if err := s.repo.SetSourceSyncInterval(ctx, src.ID, req.Hours, s.clk.Now().UTC()); err != nil {
			return err
		}
		if src, err = s.repo.GetSource(ctx, src.ID); err != nil {
			return err
		}
		item, err := s.sourceResult(ctx, src)
		if err != nil {
			return err
		}
		out = &model.UpdateImportSourceSyncIntervalResult{Item: *item}
		return nil
	})
	return out, err
}

// UpdateSourcePending sets a bridge source's "Show pending transactions"
// switch. It only hides: a sync keeps storing and expiring the holds, so
// switching on again shows the stored ones at once.
func (s *Service) UpdateSourcePending(ctx context.Context, userID vo.Id, req model.UpdateImportSourcePendingRequest) (*model.UpdateImportSourcePendingResult, error) {
	var out *model.UpdateImportSourcePendingResult
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		src, err := s.ownedSource(ctx, userID, req.Id)
		if err != nil {
			return err
		}
		if !isBridgeSource(src) {
			return &errs.ValidationError{Msg: "Provider is not supported", MsgCode: errs.CodeImportProviderUnsupported}
		}
		if err := s.requireEnabled(ctx, src); err != nil {
			return err
		}
		if _, err := s.lockSourceForPending(ctx, src); err != nil {
			return err
		}
		if err := s.repo.SetSourcePendingEnabled(ctx, src.ID, *req.Enabled, s.clk.Now().UTC()); err != nil {
			return err
		}
		// Re-read under the lock: a reconnect may have changed the row since
		// the plain read above.
		if src, err = s.repo.GetSource(ctx, src.ID); err != nil {
			return err
		}
		item, err := s.sourceResult(ctx, src)
		if err != nil {
			return err
		}
		out = &model.UpdateImportSourcePendingResult{Item: *item}
		return nil
	})
	return out, err
}
