package oauth

import (
	"context"

	"github.com/econumo/econumo/internal/infra/oidc"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) StartLogin(ctx context.Context, req model.StartOAuthRequest) (*model.StartOAuthResult, error) {
	return s.start(ctx, req, model.OAuthIntentLogin, vo.Id{})
}

func (s *Service) StartLink(ctx context.Context, userID vo.Id, req model.StartOAuthRequest) (*model.StartOAuthResult, error) {
	return s.start(ctx, req, model.OAuthIntentLink, userID)
}

// start creates the state row and returns the provider's authorization URL.
// Expired states are purged opportunistically here, the cheapest moment.
func (s *Service) start(ctx context.Context, req model.StartOAuthRequest, intent string, linkUser vo.Id) (*model.StartOAuthResult, error) {
	if err := s.allowStart(ctx); err != nil {
		return nil, err
	}
	p, err := s.provider(req.Provider)
	if err != nil {
		return nil, err
	}
	state, err := oidc.RandomToken()
	if err != nil {
		return nil, err
	}
	// Prefixed before it is hashed or embedded in the authorization URL, so an
	// unknown/expired state at the callback (the row itself is gone) still
	// carries which surface started the flow. Display hint only: the row,
	// when found, still decides everything.
	state = req.Client + "." + state
	nonce, err := oidc.RandomToken()
	if err != nil {
		return nil, err
	}
	// Minted for every intent, so state and handoff rows have one shape; the
	// link flow ends on a redirect and never presents it.
	flow, err := oidc.RandomToken()
	if err != nil {
		return nil, err
	}
	verifier, challenge := "", ""
	if p.Client.Issuer().UsePKCE {
		if verifier, err = oidc.RandomToken(); err != nil {
			return nil, err
		}
		challenge = oidc.PKCEChallenge(verifier)
	}
	now := s.clock.Now()
	if err := s.sweepExpired(ctx, now); err != nil {
		return nil, err
	}
	if err := s.states.Insert(ctx, &model.OAuthState{
		StateHash: oidc.Sha256Hex(state), Provider: req.Provider, Nonce: nonce, CodeVerifier: verifier,
		FlowHash: oidc.Sha256Hex(flow), Client: req.Client, Intent: intent, LinkUserID: linkUser,
		ReturnPort: req.Port(), ReturnNonce: req.Nonce(), CreatedAt: now, ExpiresAt: now.Add(model.OAuthStateTTL),
	}); err != nil {
		return nil, err
	}
	u, err := p.Client.AuthURL(ctx, state, nonce, challenge, s.RedirectURI(req.Provider))
	if err != nil {
		return nil, err
	}
	return &model.StartOAuthResult{Url: u, Flow: flow}, nil
}
