package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type TelegramRepo struct {
	tx *backend.TxManager
	q  querier
}

var _ notification.TelegramRepository = (*TelegramRepo)(nil)

func NewTelegramRepo(driver string, tx *backend.TxManager) *TelegramRepo {
	return &TelegramRepo{tx: tx, q: querierFor(driver)}
}

func (r *TelegramRepo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *TelegramRepo) Link(ctx context.Context, userID vo.Id) (*model.TelegramLink, error) {
	row, err := r.q.GetTelegramLinkByUser(ctx, r.db(ctx), userID.String())
	return hydrateLink(row, err)
}

func (r *TelegramRepo) LinkByChat(ctx context.Context, botID, chatID int64) (*model.TelegramLink, error) {
	row, err := r.q.GetTelegramLinkByChat(ctx, r.db(ctx), sqlitegen.GetTelegramLinkByChatParams{BotID: botID, ChatID: chatID})
	return hydrateLink(row, err)
}

func (r *TelegramRepo) SaveLink(ctx context.Context, l model.TelegramLink) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		replaced, err := r.q.ListTelegramLinkIDsByUserOrChat(ctx, db, sqlitegen.ListTelegramLinkIDsByUserOrChatParams{UserID: l.UserID.String(), ChatID: l.ChatID})
		if err != nil {
			return err
		}
		for _, id := range replaced {
			if err := r.q.SkipPendingDeliveriesForLink(ctx, db, id); err != nil {
				return err
			}
		}
		if err := r.q.DeleteTelegramLinkByUser(ctx, db, l.UserID.String()); err != nil {
			return err
		}
		if err := r.q.DeleteTelegramLinkByChat(ctx, db, l.ChatID); err != nil {
			return err
		}
		return r.q.InsertTelegramLink(ctx, db, sqlitegen.InsertTelegramLinkParams{
			ID:          l.ID.String(),
			UserID:      l.UserID.String(),
			BotID:       l.BotID,
			ChatID:      l.ChatID,
			DisplayName: l.DisplayName,
			ConnectedAt: l.ConnectedAt,
		})
	})
}

func (r *TelegramRepo) DeleteLink(ctx context.Context, id vo.Id) error {
	return r.q.DeleteTelegramLink(ctx, r.db(ctx), id.String())
}

func (r *TelegramRepo) PutCode(ctx context.Context, userID vo.Id, codeHash string, generation int64, expiresAt time.Time) error {
	return r.q.PutTelegramLinkCode(ctx, r.db(ctx), sqlitegen.PutTelegramLinkCodeParams{
		CodeHash:              codeHash,
		UserID:                userID.String(),
		CredentialsGeneration: generation,
		ExpiresAt:             expiresAt,
	})
}

func (r *TelegramRepo) ConsumeCode(ctx context.Context, codeHash string, now time.Time) (vo.Id, int64, bool, error) {
	row, err := r.q.ConsumeTelegramLinkCode(ctx, r.db(ctx), sqlitegen.ConsumeTelegramLinkCodeParams{CodeHash: codeHash, ExpiresAt: now})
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

func (r *TelegramRepo) PutPairing(ctx context.Context, p model.TelegramPairing) error {
	return r.q.PutTelegramPairing(ctx, r.db(ctx), sqlitegen.PutTelegramPairingParams{
		ID:                    p.ID.String(),
		UserID:                p.UserID.String(),
		BotID:                 p.BotID,
		ChatID:                p.ChatID,
		DisplayName:           p.DisplayName,
		ChallengeHash:         p.ChallengeHash,
		Attempts:              int16(p.Attempts),
		CredentialsGeneration: p.Generation,
		ExpiresAt:             p.ExpiresAt,
	})
}

func (r *TelegramRepo) Pairing(ctx context.Context, userID vo.Id) (*model.TelegramPairing, error) {
	row, err := r.q.GetTelegramPairingByUser(ctx, r.db(ctx), userID.String())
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
	return &model.TelegramPairing{
		ID:            id,
		UserID:        uid,
		BotID:         row.BotID,
		ChatID:        row.ChatID,
		DisplayName:   row.DisplayName,
		ChallengeHash: row.ChallengeHash,
		Attempts:      int(row.Attempts),
		Generation:    row.CredentialsGeneration,
		ExpiresAt:     row.ExpiresAt,
	}, nil
}

func (r *TelegramRepo) DeletePairing(ctx context.Context, id vo.Id) error {
	return r.q.DeleteTelegramPairing(ctx, r.db(ctx), id.String())
}

func (r *TelegramRepo) DeletePairingsForChat(ctx context.Context, botID, chatID int64) error {
	return r.q.DeleteTelegramPairingsForChat(ctx, r.db(ctx), sqlitegen.DeleteTelegramPairingsForChatParams{BotID: botID, ChatID: chatID})
}

func (r *TelegramRepo) BumpPairingAttempts(ctx context.Context, id vo.Id) (int, error) {
	n, err := r.q.BumpTelegramPairingAttempts(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, errs.NewNotFound("Pairing not found")
		}
		return 0, err
	}
	return int(n), nil
}

func (r *TelegramRepo) Offset(ctx context.Context, botID int64) (int64, time.Time, error) {
	row, err := r.q.GetTelegramBotState(ctx, r.db(ctx), botID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, time.Time{}, nil
		}
		return 0, time.Time{}, err
	}
	return row.UpdateOffset, row.OffsetUpdatedAt, nil
}

func (r *TelegramRepo) SetOffset(ctx context.Context, botID int64, offset int64, now time.Time) error {
	return r.q.PutTelegramBotState(ctx, r.db(ctx), sqlitegen.PutTelegramBotStateParams{
		BotID:           botID,
		UpdateOffset:    offset,
		OffsetUpdatedAt: now,
	})
}

func (r *TelegramRepo) ClearOffset(ctx context.Context, botID int64) error {
	return r.q.DeleteTelegramBotState(ctx, r.db(ctx), botID)
}

func (r *TelegramRepo) DeleteAllForUser(ctx context.Context, userID vo.Id) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		if err := r.q.DeleteTelegramLinkByUser(ctx, db, userID.String()); err != nil {
			return err
		}
		if err := r.q.DeleteTelegramLinkCodeByUser(ctx, db, userID.String()); err != nil {
			return err
		}
		return r.q.DeleteTelegramPairingByUser(ctx, db, userID.String())
	})
}

func hydrateLink(row sqlitegen.TelegramLink, err error) (*model.TelegramLink, error) {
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
	return &model.TelegramLink{
		ID:          id,
		UserID:      uid,
		BotID:       row.BotID,
		ChatID:      row.ChatID,
		DisplayName: row.DisplayName,
		ConnectedAt: row.ConnectedAt,
	}, nil
}
