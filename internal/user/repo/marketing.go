package repo

import (
	"context"

	"github.com/econumo/econumo/internal/model"
)

func (r *Repo) ListMarketingUsers(ctx context.Context, afterUserID string, limit int) ([]model.AdminMarketingUserRecord, error) {
	if afterUserID == "" {
		afterUserID = nilUserID
	}
	rows, err := r.q.ListMarketingUsers(ctx, r.db(ctx), afterUserID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]model.AdminMarketingUserRecord, 0, len(rows))
	for _, row := range rows {
		onboarding := ""
		if row.Onboarding != nil {
			onboarding = *row.Onboarding
		}
		lastActive := row.LastActiveAt
		if lastActive == nil {
			lastActive = row.LastUsedAt
		}
		out = append(out, model.AdminMarketingUserRecord{
			ID:            row.ID,
			Email:         model.NormalizeEmail(row.Email),
			Name:          row.Name,
			Language:      row.Language,
			IsActive:      row.IsActive,
			EmailVerified: row.EmailVerified,
			AccessLevel:   model.AccessLevel(row.AccessLevel),
			AccessUntil:   row.AccessUntil,
			CreatedAt:     row.CreatedAt,
			LastActiveAt:  lastActive,
			Onboarding:    onboarding,
		})
	}
	return out, nil
}
