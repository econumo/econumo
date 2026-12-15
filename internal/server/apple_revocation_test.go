package server_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/oidc"
	"github.com/econumo/econumo/internal/infra/oidc/oidctest"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
)

// The account wipe, through the services as the binary wires them, revokes
// the Apple token of the identity its cascade removes, with the configured
// Services ID and an ES256 client secret.
func TestAppleRevocation_AdminDeleteRevokesTheStoredToken(t *testing.T) {
	db := dbtest.New(t)
	fake := oidctest.New(t)
	fake.PublicURL = oidc.AppleIssuerURL
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	tokenKey := bytes.Repeat([]byte{5}, 32)
	cfg := config.Config{
		DatabaseDriver:       db.Engine,
		CurrencyBase:         "USD",
		RateLimitWindow:      15 * time.Minute,
		UserDeletionDays:     30,
		AppURL:               "https://app.econumo.test",
		OAuthAppleClientID:   "com.example.web",
		OAuthAppleTeamID:     "TEAM123456",
		OAuthAppleKeyID:      "KEY1234567",
		OAuthApplePrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		OAuthAppleTokenKey:   tokenKey,
	}
	built, err := server.BuildWithServices(cfg, db.Raw, server.Seams{
		Avatars:         appuser.FixedAvatarPicker(appuser.DefaultAvatar),
		OAuthHTTPClient: &http.Client{Transport: fake.Transport()},
	})
	if err != nil {
		t.Fatalf("BuildWithServices: %v", err)
	}

	ctx := context.Background()
	uid, err := built.Users.AdminCreateUser(ctx, "Name", "gone@apple.test", "secret-password")
	if err != nil {
		t.Fatal(err)
	}
	identityID := vo.NewId()
	sealer, _ := oidc.NewTokenSealer(tokenKey)
	sealed, _ := sealer.Seal("r.wiped-account-token", identityID.String())
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	if _, err := db.Raw.Exec(db.Rebind(`INSERT INTO users_identities (id, user_id, provider, issuer, subject, email, created_at, updated_at, refresh_token_enc)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`), identityID.String(), uid.String(), model.OAuthProviderApple, oidc.AppleIssuerURL, "apple-sub", "gone@apple.test", now, now, sealed); err != nil {
		t.Fatal(err)
	}
	if err := built.Users.AdminMarkDeleted(ctx, "gone@apple.test"); err != nil {
		t.Fatal(err)
	}
	if out, err := built.Users.AdminDelete(ctx, "gone@apple.test"); err != nil || out != appuser.WipeDone {
		t.Fatalf("AdminDelete = %q, %v", out, err)
	}

	got := fake.Revocations()
	if len(got) != 1 {
		t.Fatalf("revocations = %d, want 1", len(got))
	}
	f := got[0]
	if f.Get("token") != "r.wiped-account-token" || f.Get("client_id") != "com.example.web" || f.Get("token_type_hint") != "refresh_token" ||
		strings.Count(f.Get("client_secret"), ".") != 2 {
		t.Fatalf("revoke form %v", f)
	}
}
