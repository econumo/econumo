package cli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/econumo/econumo/internal/infra/oidc"
	"github.com/econumo/econumo/internal/infra/oidc/oidctest"
	"github.com/econumo/econumo/internal/shared/vo"
)

// user:delete wipes through the services as serve wires them, so it revokes
// the wiped account's Apple token, inline once the wipe commits.
func TestUserDeleteRevokesTheWipedAccountsAppleToken(t *testing.T) {
	dbPath := cliEnvDB(t)
	fake := oidctest.New(t)
	fake.PublicURL = oidc.AppleIssuerURL
	// The CLI builds the revoke client itself, so Apple is reached through the
	// default transport; send its https requests to the fake.
	prev := http.DefaultTransport
	target := fake.Server.Listener.Addr().String()
	tr := prev.(*http.Transport).Clone()
	tr.RegisterProtocol("https", roundTrip(func(r *http.Request) (*http.Response, error) {
		r2 := r.Clone(r.Context())
		r2.URL.Scheme, r2.URL.Host, r2.Host = "http", target, target
		return prev.RoundTrip(r2)
	}))
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = prev })

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	p8 := filepath.Join(t.TempDir(), "apple.p8")
	if err := os.WriteFile(p8, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	tokenKey := bytes.Repeat([]byte{4}, 32)
	t.Setenv("ECONUMO_URL", "https://app.example.test")
	t.Setenv("ECONUMO_OAUTH_APPLE_CLIENT_ID", "com.example.web")
	t.Setenv("ECONUMO_OAUTH_APPLE_TEAM_ID", "TEAM123456")
	t.Setenv("ECONUMO_OAUTH_APPLE_KEY_ID", "KEY1234567")
	t.Setenv("ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE", p8)
	t.Setenv("ECONUMO_OAUTH_APPLE_TOKEN_KEY", base64.StdEncoding.EncodeToString(tokenKey))

	if got := Run([]string{"user:create", "Victim", "victim@example.test", "victim-pw"}); got != 0 {
		t.Fatalf("user:create = %d, want 0", got)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var uid string
	if err := db.QueryRowContext(ctx, `SELECT id FROM users WHERE lower(email) = 'victim@example.test'`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	identityID := vo.NewId().String()
	sealer, _ := oidc.NewTokenSealer(tokenKey)
	sealed, _ := sealer.Seal("r.squatter-token", identityID)
	if _, err := db.ExecContext(ctx, `INSERT INTO users_identities
		(id, user_id, provider, issuer, subject, email, created_at, updated_at, refresh_token_enc)
		VALUES (?, ?, 'apple', 'https://appleid.apple.com', 'squatter-sub', 'squatter@example.test', ?, ?, ?)`,
		identityID, uid, "2026-01-01 00:00:00", "2026-01-01 00:00:00", sealed); err != nil {
		t.Fatal(err)
	}

	if got := Run([]string{"user:mark-deleted", "victim@example.test"}); got != 0 {
		t.Fatalf("user:mark-deleted = %d, want 0", got)
	}
	if got := Run([]string{"user:delete", "victim@example.test"}); got != 0 {
		t.Fatalf("user:delete = %d, want 0", got)
	}
	got := fake.Revocations()
	if len(got) != 1 || got[0].Get("token") != "r.squatter-token" || got[0].Get("client_id") != "com.example.web" {
		t.Fatalf("revocations = %v", got)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Only the commands that build the server's services need the Apple key, as
// serve does: an unreadable one fails user:delete, not user:create.
func TestOnlyUserDeleteNeedsAReadableAppleKey(t *testing.T) {
	cliEnvDB(t)
	p8 := filepath.Join(t.TempDir(), "apple.p8")
	if err := os.WriteFile(p8, []byte("not a private key"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ECONUMO_URL", "https://app.example.test")
	t.Setenv("ECONUMO_OAUTH_APPLE_CLIENT_ID", "com.example.web")
	t.Setenv("ECONUMO_OAUTH_APPLE_TEAM_ID", "TEAM123456")
	t.Setenv("ECONUMO_OAUTH_APPLE_KEY_ID", "KEY1234567")
	t.Setenv("ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE", p8)
	t.Setenv("ECONUMO_OAUTH_APPLE_TOKEN_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32)))
	if got := Run([]string{"user:create", "Victim", "victim@example.test", "victim-pw"}); got != 0 {
		t.Fatalf("user:create = %d, want 0", got)
	}
	if got := Run([]string{"user:mark-deleted", "victim@example.test"}); got != 0 {
		t.Fatalf("user:mark-deleted = %d, want 0", got)
	}
	if got := Run([]string{"user:delete", "victim@example.test"}); got == 0 {
		t.Fatal("user:delete ran without Apple revocation")
	}
}
