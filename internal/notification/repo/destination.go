package repo

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type DestinationRepo struct {
	tx *backend.TxManager
	q  querier
}

var _ notification.DestinationRepository = (*DestinationRepo)(nil)

func NewDestinationRepo(driver string, tx *backend.TxManager) *DestinationRepo {
	return &DestinationRepo{tx: tx, q: querierFor(driver)}
}

func (r *DestinationRepo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *DestinationRepo) Destinations(ctx context.Context, userID vo.Id, provider string) ([]model.Destination, error) {
	rows, err := r.q.ListNotificationDestinationsByUser(ctx, r.db(ctx), sqlitegen.ListNotificationDestinationsByUserParams{UserID: userID.String(), Provider: provider})
	if err != nil {
		return nil, err
	}
	out := make([]model.Destination, 0, len(rows))
	for _, row := range rows {
		d, err := hydrateDestination(row)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func (r *DestinationRepo) DestinationRefs(ctx context.Context, userID vo.Id, providers []string) ([]notification.DestinationRef, error) {
	if len(providers) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(providers)
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListNotificationDestinationRefsByUser(ctx, r.db(ctx), sqlitegen.ListNotificationDestinationRefsByUserParams{UserID: userID.String(), Providers: string(raw)})
	if err != nil {
		return nil, err
	}
	out := make([]notification.DestinationRef, 0, len(rows))
	for _, row := range rows {
		id, err := vo.ParseId(row.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, notification.DestinationRef{ID: id, Provider: row.Provider})
	}
	return out, nil
}

func (r *DestinationRepo) Destination(ctx context.Context, id vo.Id) (*model.Destination, error) {
	return optionalDestination(r.q.GetNotificationDestination(ctx, r.db(ctx), id.String()))
}

func (r *DestinationRepo) DestinationByAddress(ctx context.Context, provider, senderInstanceID, address string) (*model.Destination, error) {
	return optionalDestination(r.q.GetNotificationDestinationByAddress(ctx, r.db(ctx), sqlitegen.GetNotificationDestinationByAddressParams{
		Provider: provider, SenderInstanceID: senderInstanceID, Address: address,
	}))
}

func (r *DestinationRepo) ConnectDestination(ctx context.Context, d model.Destination, displaced []vo.Id) error {
	data, err := encodeDestinationData(d.Data)
	if err != nil {
		return err
	}
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		sameAddress, err := r.q.ListNotificationDestinationIDsByAddress(ctx, db, sqlitegen.ListNotificationDestinationIDsByAddressParams{Provider: d.Provider, Address: d.Address})
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(displaced)+len(sameAddress))
		for _, id := range displaced {
			ids = append(ids, id.String())
		}
		ids = append(ids, sameAddress...)
		for _, id := range ids {
			if err := r.remove(ctx, db, id); err != nil {
				return err
			}
		}
		return r.q.InsertNotificationDestination(ctx, db, sqlitegen.InsertNotificationDestinationParams{
			ID:               d.ID.String(),
			UserID:           d.UserID.String(),
			Provider:         d.Provider,
			Address:          d.Address,
			SenderInstanceID: d.SenderInstanceID,
			DisplayName:      d.DisplayName,
			Data:             data,
			ConnectedAt:      d.ConnectedAt,
		})
	})
}

// dataTries bounds UpdateDestinationData's compare-and-set loop.
const dataTries = 3

// ErrDataContended: the destination's data changed between every read and
// write.
var ErrDataContended = errors.New("notification destination data changed on every try")

func (r *DestinationRepo) UpdateDestinationData(ctx context.Context, id vo.Id, fn func(d model.DestinationData, corrupt bool) (model.DestinationData, *string, bool)) (bool, error) {
	db := r.db(ctx)
	for range dataTries {
		row, err := r.q.GetNotificationDestination(ctx, db, id.String())
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		cur, err := decodeDestinationData(row.Data)
		corrupt := err != nil
		if corrupt {
			cur = model.DestinationData{}
		}
		next, label, write := fn(cur, corrupt)
		if !write {
			return false, nil
		}
		data, err := encodeDestinationData(next)
		if err != nil {
			return false, err
		}
		name := row.DisplayName
		if label != nil {
			name = *label
		}
		n, err := r.q.UpdateNotificationDestinationData(ctx, db, sqlitegen.UpdateNotificationDestinationDataParams{
			NewData: data, NewDisplayName: name, ID: row.ID, OldData: row.Data, OldDisplayName: row.DisplayName,
		})
		if err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
	}
	return false, ErrDataContended
}

func (r *DestinationRepo) RemoveDestination(ctx context.Context, id vo.Id) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		return r.remove(ctx, r.db(ctx), id.String())
	})
}

func (r *DestinationRepo) PushDestinationByAddress(ctx context.Context, address string) (*model.Destination, error) {
	return optionalDestination(r.q.GetPushDestinationByAddress(ctx, r.db(ctx), address))
}

func (r *DestinationRepo) InsertDestinationIfAbsent(ctx context.Context, d model.Destination) (bool, error) {
	data, err := encodeDestinationData(d.Data)
	if err != nil {
		return false, err
	}
	_, err = r.q.InsertNotificationDestinationIfAbsent(ctx, r.db(ctx), sqlitegen.InsertNotificationDestinationIfAbsentParams{
		ID:               d.ID.String(),
		UserID:           d.UserID.String(),
		Provider:         d.Provider,
		Address:          d.Address,
		SenderInstanceID: d.SenderInstanceID,
		DisplayName:      d.DisplayName,
		Data:             data,
		ConnectedAt:      d.ConnectedAt,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (r *DestinationRepo) RemoveDestinationOfUser(ctx context.Context, userID vo.Id, provider string, id vo.Id) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		if err := r.q.SkipPendingDeliveriesForUserDestination(ctx, db, sqlitegen.SkipPendingDeliveriesForUserDestinationParams{
			ID: id.String(), UserID: userID.String(), Provider: provider,
		}); err != nil {
			return err
		}
		return r.q.DeleteNotificationDestinationOfUser(ctx, db, sqlitegen.DeleteNotificationDestinationOfUserParams{
			ID: id.String(), UserID: userID.String(), Provider: provider,
		})
	})
}

func (r *DestinationRepo) RemoveDestinationsOfUser(ctx context.Context, userID vo.Id, provider string) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		if err := r.q.SkipPendingDeliveriesForUserProvider(ctx, db, sqlitegen.SkipPendingDeliveriesForUserProviderParams{
			UserID: userID.String(), Provider: provider,
		}); err != nil {
			return err
		}
		return r.q.DeleteNotificationDestinationsOfUserProvider(ctx, db, sqlitegen.DeleteNotificationDestinationsOfUserProviderParams{
			UserID: userID.String(), Provider: provider,
		})
	})
}

func (r *DestinationRepo) CountDestinations(ctx context.Context, userID vo.Id, provider string) (int, error) {
	n, err := r.q.CountNotificationDestinationsOfUser(ctx, r.db(ctx), sqlitegen.CountNotificationDestinationsOfUserParams{
		UserID: userID.String(), Provider: provider,
	})
	return int(n), err
}

func (r *DestinationRepo) OldestDestinations(ctx context.Context, userID vo.Id, provider string, except vo.Id, n int) ([]vo.Id, error) {
	if n <= 0 {
		return nil, nil
	}
	rows, err := r.q.ListOldestNotificationDestinationIDs(ctx, r.db(ctx), sqlitegen.ListOldestNotificationDestinationIDsParams{
		UserID: userID.String(), Provider: provider, ExceptID: except.String(), N: int64(n),
	})
	if err != nil {
		return nil, err
	}
	out := make([]vo.Id, 0, len(rows))
	for _, row := range rows {
		id, err := vo.ParseId(row)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

func (r *DestinationRepo) ListDestinationsByProvider(ctx context.Context, provider string) ([]notification.StoredDestination, error) {
	rows, err := r.q.ListNotificationDestinationsByProvider(ctx, r.db(ctx), provider)
	if err != nil {
		return nil, err
	}
	out := make([]notification.StoredDestination, 0, len(rows))
	for _, row := range rows {
		d, err := hydrateDestination(row)
		if err != nil {
			return nil, err
		}
		out = append(out, notification.StoredDestination{Destination: d, RawData: row.Data})
	}
	return out, nil
}

func (r *DestinationRepo) StoredDestination(ctx context.Context, id vo.Id) (*notification.StoredDestination, error) {
	row, err := r.q.GetNotificationDestination(ctx, r.db(ctx), id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d, err := hydrateDestination(row)
	if err != nil {
		return nil, err
	}
	return &notification.StoredDestination{Destination: d, RawData: row.Data}, nil
}

// errDataChanged rolls back the skips of a delete whose row no longer
// carries the data it was conditioned on.
var errDataChanged = errors.New("notification destination data changed")

// DeleteDestinationIfData skips before it deletes, the order every removal
// takes, so it never deadlocks with a concurrent removal on PostgreSQL.
func (r *DestinationRepo) DeleteDestinationIfData(ctx context.Context, id vo.Id, rawData string) (bool, error) {
	err := r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		if err := r.q.SkipPendingDeliveriesForDestination(ctx, db, id.String()); err != nil {
			return err
		}
		n, err := r.q.DeleteNotificationDestinationIfData(ctx, db, sqlitegen.DeleteNotificationDestinationIfDataParams{ID: id.String(), Data: rawData})
		if err != nil {
			return err
		}
		if n == 0 {
			return errDataChanged
		}
		return nil
	})
	if errors.Is(err, errDataChanged) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (r *DestinationRepo) remove(ctx context.Context, db backend.DBTX, id string) error {
	if err := r.q.SkipPendingDeliveriesForDestination(ctx, db, id); err != nil {
		return err
	}
	return r.q.DeleteNotificationDestination(ctx, db, id)
}

func (r *DestinationRepo) PutVerification(ctx context.Context, v model.Verification) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		if err := r.q.DeleteNotificationVerificationByStage(ctx, db, sqlitegen.DeleteNotificationVerificationByStageParams{
			UserID: v.UserID.String(), Provider: v.Provider, Stage: string(v.Stage),
		}); err != nil {
			return err
		}
		return r.q.InsertNotificationVerification(ctx, db, sqlitegen.InsertNotificationVerificationParams{
			ID:                    v.ID.String(),
			UserID:                v.UserID.String(),
			Provider:              v.Provider,
			Stage:                 string(v.Stage),
			SecretHash:            v.SecretHash,
			Address:               v.Address,
			SenderInstanceID:      v.SenderInstanceID,
			DisplayName:           v.DisplayName,
			Attempts:              int16(v.Attempts),
			CredentialsGeneration: v.Generation,
			ExpiresAt:             v.ExpiresAt,
		})
	})
}

func (r *DestinationRepo) Verification(ctx context.Context, userID vo.Id, provider string, stage model.VerificationStage) (*model.Verification, error) {
	row, err := r.q.GetNotificationVerificationByStage(ctx, r.db(ctx), sqlitegen.GetNotificationVerificationByStageParams{
		UserID: userID.String(), Provider: provider, Stage: string(stage),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	uid, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	return &model.Verification{
		ID:               id,
		UserID:           uid,
		Provider:         row.Provider,
		Stage:            model.VerificationStage(row.Stage),
		SecretHash:       row.SecretHash,
		Address:          row.Address,
		SenderInstanceID: row.SenderInstanceID,
		DisplayName:      row.DisplayName,
		Attempts:         int(row.Attempts),
		Generation:       row.CredentialsGeneration,
		ExpiresAt:        row.ExpiresAt,
	}, nil
}

func (r *DestinationRepo) ConsumeToken(ctx context.Context, provider, secretHash string, now time.Time) (vo.Id, int64, bool, error) {
	row, err := r.q.ConsumeNotificationToken(ctx, r.db(ctx), sqlitegen.ConsumeNotificationTokenParams{Provider: provider, SecretHash: secretHash, ExpiresAt: now})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return vo.Id{}, 0, false, nil
		}
		return vo.Id{}, 0, false, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return vo.Id{}, 0, false, err
	}
	return userID, row.CredentialsGeneration, true, nil
}

func (r *DestinationRepo) DeleteVerification(ctx context.Context, v model.Verification) error {
	return r.q.DeleteNotificationVerification(ctx, r.db(ctx), sqlitegen.DeleteNotificationVerificationParams{
		ID: v.ID.String(), Provider: v.Provider, Stage: string(v.Stage),
	})
}

func (r *DestinationRepo) BumpChallengeAttempts(ctx context.Context, v model.Verification) (int, error) {
	n, err := r.q.BumpNotificationChallengeAttempts(ctx, r.db(ctx), sqlitegen.BumpNotificationChallengeAttemptsParams{ID: v.ID.String(), Provider: v.Provider})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, errs.NewNotFound("Verification not found")
		}
		return 0, err
	}
	return int(n), nil
}

func (r *DestinationRepo) DeleteChallengesForAddress(ctx context.Context, provider, senderInstanceID, address string) error {
	return r.q.DeleteNotificationChallengesForAddress(ctx, r.db(ctx), sqlitegen.DeleteNotificationChallengesForAddressParams{
		Provider: provider, SenderInstanceID: senderInstanceID, Address: address,
	})
}

func (r *DestinationRepo) Cursor(ctx context.Context, provider, senderInstanceID string) (int64, time.Time, error) {
	row, err := r.q.GetNotificationCursor(ctx, r.db(ctx), sqlitegen.GetNotificationCursorParams{Provider: provider, SenderInstanceID: senderInstanceID})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, time.Time{}, nil
		}
		return 0, time.Time{}, err
	}
	return row.UpdateOffset, row.OffsetUpdatedAt, nil
}

func (r *DestinationRepo) SetCursor(ctx context.Context, provider, senderInstanceID string, offset int64, now time.Time) error {
	return r.q.PutNotificationCursor(ctx, r.db(ctx), sqlitegen.PutNotificationCursorParams{
		Provider:         provider,
		SenderInstanceID: senderInstanceID,
		UpdateOffset:     offset,
		OffsetUpdatedAt:  now,
	})
}

func (r *DestinationRepo) ClearCursor(ctx context.Context, provider, senderInstanceID string) error {
	return r.q.DeleteNotificationCursor(ctx, r.db(ctx), sqlitegen.DeleteNotificationCursorParams{Provider: provider, SenderInstanceID: senderInstanceID})
}

func (r *DestinationRepo) RevokeUser(ctx context.Context, userID vo.Id) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		if err := r.q.SkipPendingDeliveriesForUserDestinations(ctx, db, userID.String()); err != nil {
			return err
		}
		if err := r.q.DeleteNotificationDestinationsByUser(ctx, db, userID.String()); err != nil {
			return err
		}
		return r.q.DeleteNotificationVerificationsByUser(ctx, db, userID.String())
	})
}

func optionalDestination(row sqlitegen.NotificationDestination, err error) (*model.Destination, error) {
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	d, err := hydrateDestination(row)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func hydrateDestination(row sqlitegen.NotificationDestination) (model.Destination, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return model.Destination{}, err
	}
	uid, err := vo.ParseId(row.UserID)
	if err != nil {
		return model.Destination{}, err
	}
	data, err := decodeDestinationData(row.Data)
	corrupt := false
	if err != nil {
		if row.Provider != model.ProviderWebPush {
			return model.Destination{}, err
		}
		data, corrupt = model.DestinationData{}, true
	}
	return model.Destination{
		ID:               id,
		UserID:           uid,
		Provider:         row.Provider,
		Address:          row.Address,
		SenderInstanceID: row.SenderInstanceID,
		DisplayName:      row.DisplayName,
		Data:             data,
		ConnectedAt:      row.ConnectedAt,
		Corrupt:          corrupt,
	}, nil
}

// encodeDestinationData is the only writer of the data column: both engines
// store the same JSON text.
func encodeDestinationData(d model.DestinationData) (string, error) {
	b, err := json.Marshal(d)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func decodeDestinationData(s string) (model.DestinationData, error) {
	var d model.DestinationData
	if !strings.HasPrefix(s, "{") {
		return d, errors.New("destination data: not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, fmt.Errorf("destination data: %w", err)
	}
	if dec.More() {
		return d, errors.New("destination data: trailing content")
	}
	return d, nil
}
