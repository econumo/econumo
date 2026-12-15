package oidc

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RevokeStatusError is a refusal from the revoke endpoint. It carries only
// the status: the response body could echo the token.
type RevokeStatusError struct{ Status int }

func (e *RevokeStatusError) Error() string {
	return fmt.Sprintf("oidc: revoke endpoint status %d", e.Status)
}

// Revoker calls Sign in with Apple's token revocation endpoint
// (<issuer>/auth/revoke), authenticated like the code exchange.
type Revoker struct {
	endpoint     string
	clientID     string
	clientSecret func(now time.Time) (string, error)
	http         *http.Client
}

func NewRevoker(issuerURL, clientID string, clientSecret func(time.Time) (string, error), hc *http.Client) *Revoker {
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &Revoker{endpoint: strings.TrimSuffix(issuerURL, "/") + "/auth/revoke", clientID: clientID, clientSecret: clientSecret, http: hc}
}

func (r *Revoker) Revoke(ctx context.Context, refreshToken string, now time.Time) error {
	secret, err := r.clientSecret(now)
	if err != nil {
		return err
	}
	form := url.Values{}
	form.Set("client_id", r.clientID)
	form.Set("client_secret", secret)
	form.Set("token", refreshToken)
	form.Set("token_type_hint", "refresh_token")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := r.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return &RevokeStatusError{Status: resp.StatusCode}
	}
	return nil
}
