package imports

import (
	"context"
	"errors"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// ClaimSetupToken exchanges a one-time setup token with a pull provider
// (SimpleFIN or a bridge) for the access URL and hands it straight back: the
// browser encrypts it, the server never keeps it.
func (s *Service) ClaimSetupToken(ctx context.Context, userID vo.Id, req model.ClaimSetupTokenRequest) (*model.ClaimSetupTokenResult, error) {
	if err := s.countAttempt(ctx, RateScopeClaimSetupToken, userID); err != nil {
		return nil, err
	}
	provider := req.Provider
	if provider == "" {
		provider = model.ImportProviderSimpleFIN
	}
	c, ok := s.claimer(provider)
	if model.ImportProviderIsPush(provider) || !ok || !s.providerEnabled(ctx, provider) {
		return nil, &errs.ValidationError{Msg: "Provider is not supported", MsgCode: errs.CodeImportProviderUnsupported}
	}
	accessURL, err := c.ClaimSetupToken(ctx, strings.TrimSpace(req.SetupToken))
	if err != nil {
		return nil, s.mapProviderErr(err, provider)
	}
	return &model.ClaimSetupTokenResult{AccessUrl: accessURL}, nil
}

// mapProviderErr turns the provider sentinels into coded edge errors whose
// message names the provider. Any other error is passed through unchanged
// (500 at the edge) — it never carries the credential because the client
// never formats it into an error.
func (s *Service) mapProviderErr(err error, provider string) error {
	params := map[string]any{"name": s.providerName(provider)}
	switch {
	case errors.Is(err, ErrSetupTokenRejected):
		// A bridge's token is set by whoever runs the bridge and is not
		// one-use, so SimpleFIN's "used already, create a new one" is wrong there.
		code := errs.CodeImportSetupTokenRejected
		if _, bridge := model.ImportBridgeProviderID(provider); bridge {
			code = errs.CodeImportBridgeTokenRejected
		}
		return &errs.AccessDeniedError{Msg: "Setup token rejected", Code: code, Params: params}
	case errors.Is(err, ErrCredentialInvalid):
		return &errs.ValidationError{Msg: "Access URL is invalid", MsgCode: errs.CodeImportAccessUrlInvalid, MsgParams: params}
	case errors.Is(err, ErrProviderUnavailable):
		return &errs.ValidationError{Msg: "Provider unavailable", MsgCode: errs.CodeImportProviderUnavailable, MsgParams: params}
	}
	return err
}

func (s *Service) GetCredentialKey(ctx context.Context, userID vo.Id) (*model.GetImportCredentialKeyResult, error) {
	k, err := s.repo.GetCredentialKey(ctx, userID)
	if err != nil {
		return nil, err
	}
	if k == nil {
		// No key yet is the ordinary first-visit state, not a failure: the
		// SPA reads an empty wrappedDataKey as "create one".
		return &model.GetImportCredentialKeyResult{}, nil
	}
	return credentialKeyResult(k), nil
}

// SetCredentialKey stores the user's key. A key that opens other connections
// than the one before ends every stored bridge connection: no device could
// open them any more.
func (s *Service) SetCredentialKey(ctx context.Context, userID vo.Id, req model.SetImportCredentialKeyRequest) (*model.GetImportCredentialKeyResult, error) {
	var k *model.ImportCredentialKey
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if s.userLock != nil {
			if err := s.userLock.LockRow(ctx, userID); err != nil {
				return err
			}
		}
		old, err := s.repo.GetCredentialKey(ctx, userID)
		if err != nil {
			return err
		}
		connected, err := s.repo.ListBridgeConnectionSources(ctx, userID)
		if err != nil {
			return err
		}
		if old == nil {
			old = &model.ImportCredentialKey{}
		}
		// A browser that names no key may be older than bridge connections and
		// would end them without a word to its user.
		if (req.Replaces == nil && len(connected) > 0) || (req.Replaces != nil && *req.Replaces != old.Revision) {
			return &errs.ValidationError{Msg: "The passphrase was changed on another device", MsgCode: errs.CodeImportCredentialKeyChanged}
		}
		now := s.clk.Now().UTC()
		k = &model.ImportCredentialKey{
			UserID: userID, WrappedDataKey: req.WrappedDataKey, KDF: req.Kdf, Revision: old.Revision + 1,
			PublicKey: req.PublicKey, PrivateKeyCiphertext: req.PrivateKeyCiphertext, CreatedAt: now, UpdatedAt: now,
		}
		if old.WrappedDataKey != k.WrappedDataKey || (old.PublicKey != "" && old.PublicKey != k.PublicKey) {
			for _, id := range connected {
				if err := s.endConnection(ctx, userID, id); err != nil {
					return err
				}
			}
		}
		return s.repo.UpsertCredentialKey(ctx, k)
	})
	if err != nil {
		return nil, err
	}
	return credentialKeyResult(k), nil
}

func credentialKeyResult(k *model.ImportCredentialKey) *model.GetImportCredentialKeyResult {
	return &model.GetImportCredentialKeyResult{
		WrappedDataKey: k.WrappedDataKey, Kdf: k.KDF, UpdatedAt: k.UpdatedAt.Format(datetime.Layout),
		Revision: k.Revision, PublicKey: k.PublicKey, PrivateKeyCiphertext: k.PrivateKeyCiphertext,
	}
}

// pullSource is ownedSource plus the pull-provider checks every credential
// call shares.
func (s *Service) pullSource(ctx context.Context, userID vo.Id, rawID string) (*model.ImportSource, Provider, error) {
	src, err := s.ownedSource(ctx, userID, rawID)
	if err != nil {
		return nil, nil, err
	}
	p, ok := s.provider(src.Provider)
	if model.ImportProviderIsPush(src.Provider) || !ok || !s.providerEnabled(ctx, src.Provider) {
		return nil, nil, &errs.ValidationError{Msg: "Provider is not supported", MsgCode: errs.CodeImportProviderUnsupported}
	}
	return src, p, nil
}

func (s *Service) ListExternalAccounts(ctx context.Context, userID vo.Id, req model.ListExternalAccountsRequest) (*model.ListExternalAccountsResult, error) {
	src, p, err := s.pullSource(ctx, userID, req.SourceId)
	if err != nil {
		return nil, err
	}
	accounts, err := p.ListAccounts(ctx, Credential{AccessURL: req.AccessUrl})
	if err != nil {
		return nil, s.mapProviderErr(err, src.Provider)
	}
	items, err := s.externalAccountResults(ctx, src, accounts)
	if err != nil {
		return nil, err
	}
	return &model.ListExternalAccountsResult{Items: items}, nil
}

// externalAccountResults joins what the bridge reports with the user's
// mapping state for each account.
func (s *Service) externalAccountResults(ctx context.Context, src *model.ImportSource, accounts []model.ExternalAccount) ([]model.ExternalAccountResult, error) {
	links, err := s.repo.ListAccountLinksBySource(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	ledger, err := s.repo.ListLinksBySource(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	waiting := waitingAccounts(ledger)
	out := make([]model.ExternalAccountResult, 0, len(accounts))
	for _, a := range accounts {
		item := model.ExternalAccountResult{
			ExternalAccountId: a.ID, ExternalName: a.Name, ExternalCurrency: a.Currency, Balance: a.Balance, OrgName: a.OrgName,
			State: model.ImportCardStateIgnored,
		}
		if waiting[strings.ToLower(NormalizeExternalAccountID(a.ID))] {
			item.State = model.ImportCardStateUnmapped
		}
		if al := findAccountLink(links, a.ID); al != nil {
			item.State = model.ImportCardStateMapped
			if al.Mode == model.ImportAccountLinkModeIgnore {
				item.State = model.ImportCardStateIgnored
			}
			item.AccountId = idString(al.AccountID)
		}
		out = append(out, item)
	}
	return out, nil
}
