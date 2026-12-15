package oidc_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/oidc"
	"github.com/econumo/econumo/internal/infra/oidc/oidctest"
)

func TestExchange_DecodesTheRefreshToken(t *testing.T) {
	f := oidctest.New(t)
	c := oidc.NewClient(f.Issuer("apple", true), nil)
	code := f.IssueCode("n", "")
	toks, err := c.Exchange(context.Background(), code, "", "https://app.example.test/cb", time.Now())
	if err != nil || toks.RefreshToken != "" {
		t.Fatalf("no refresh token configured: %+v %v", toks, err)
	}

	f.RefreshToken = "r.refresh-1"
	code = f.IssueCode("n", "")
	toks, err = c.Exchange(context.Background(), code, "", "https://app.example.test/cb", time.Now())
	if err != nil || toks.RefreshToken != "r.refresh-1" {
		t.Fatalf("exchange %+v %v", toks, err)
	}
}

func TestRevoker_PostsTheTokenToTheRevokeEndpoint(t *testing.T) {
	f := oidctest.New(t)
	r := oidc.NewRevoker(f.IssuerURL(), f.ClientID, oidc.StaticSecret(f.Secret), nil)
	if err := r.Revoke(context.Background(), "r.refresh-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	got := f.Revocations()
	if len(got) != 1 {
		t.Fatalf("revocations = %d", len(got))
	}
	form := got[0]
	if form.Get("client_id") != f.ClientID || form.Get("client_secret") != f.Secret || form.Get("token") != "r.refresh-1" ||
		form.Get("token_type_hint") != "refresh_token" || len(form) != 4 {
		t.Fatalf("revoke form %v", form)
	}
}

func TestRevoker_ReportsARefusalWithoutTheToken(t *testing.T) {
	f := oidctest.New(t)
	f.RevokeStatus = http.StatusBadRequest
	r := oidc.NewRevoker(f.IssuerURL(), f.ClientID, oidc.StaticSecret(f.Secret), nil)
	err := r.Revoke(context.Background(), "r.refresh-1", time.Now())
	var st *oidc.RevokeStatusError
	if !errors.As(err, &st) || st.Status != http.StatusBadRequest {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "r.refresh-1") {
		t.Fatalf("error text %q", err.Error())
	}
}

func TestRevoker_SecretFailureSendsNothing(t *testing.T) {
	f := oidctest.New(t)
	boom := errors.New("no key")
	r := oidc.NewRevoker(f.IssuerURL(), f.ClientID, func(time.Time) (string, error) { return "", boom }, nil)
	if err := r.Revoke(context.Background(), "tok", time.Now()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(f.Revocations()) != 0 {
		t.Fatal("a request went out without a client secret")
	}
}
