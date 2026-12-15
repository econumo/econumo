package oauth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/infra/oidc"
	"github.com/econumo/econumo/internal/model"
	appoauth "github.com/econumo/econumo/internal/oauth"
	"github.com/econumo/econumo/internal/shared/vo"
)

const appleRefresh = "r.apple-refresh-SECRET-1"

// appleHarness is newHarness plus an Apple slot on the same fake provider,
// with token revocation on: a real sealer under a throwaway key, the real
// revoke client against the fake's /auth/revoke, and the real TxManager's
// after-commit hook.
// appleHarness is newHarness plus an Apple slot on the same fake provider,
// with token revocation on: a real sealer under a throwaway key, the real
// revoke client against the fake's /auth/revoke, and the real TxManager's
// after-commit hook.
func appleHarness(t *testing.T) (*harness, *oidc.TokenSealer) {
	t.Helper()
	h := newHarness(t, false, true)
	sealer, err := oidc.NewTokenSealer(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	h.providers = append(h.providers, appoauth.Provider{Client: oidc.NewClient(h.fake.Issuer(model.OAuthProviderApple, true), nil), Name: "Apple"})
	h.svc = appoauth.NewService(h.providers, h.users, h.ids, h.states, h.hands, h.db.TX, h.clock, nil, "https://app.example.test", true)
	h.svc.SetNotifier(h.notifier)
	h.svc.EnableAppleRevocation(sealer, oidc.NewRevoker(h.fake.IssuerURL(), h.fake.ClientID, oidc.StaticSecret(h.fake.Secret), nil), h.db.TX)
	h.fake.RefreshToken = appleRefresh
	return h, sealer
}

func storedToken(t *testing.T, h *harness, sealer *oidc.TokenSealer, userID vo.Id) string {
	t.Helper()
	tok, err := h.ids.GetRefreshToken(context.Background(), userID, model.OAuthProviderApple)
	if err != nil {
		t.Fatal(err)
	}
	id, sealed := tok.ID, tok.Sealed
	if sealed == "" {
		return ""
	}
	if strings.Contains(sealed, appleRefresh) {
		t.Fatal("the token is stored in the clear")
	}
	plain, err := sealer.Open(sealed, id.String())
	if err != nil {
		t.Fatalf("stored token does not open under its identity id: %v", err)
	}
	return plain
}

func appleUser(t *testing.T, h *harness) vo.Id {
	t.Helper()
	id, err := h.ids.GetByProviderSubject(context.Background(), model.OAuthProviderApple, h.fake.IssuerURL(), h.fake.Subject)
	if err != nil {
		t.Fatal(err)
	}
	return id.UserID
}

func TestAppleSignIn_StoresTheRefreshTokenAndReplacesIt(t *testing.T) {
	h, sealer := appleHarness(t)
	h.fake.Email = "new@example.test"
	if r := h.login(model.OAuthProviderApple, "web"); handoffOf(t, r) == "" {
		t.Fatalf("redirect %s", r)
	}
	uid := appleUser(t, h)
	if got := storedToken(t, h, sealer, uid); got != appleRefresh {
		t.Fatalf("provisioned identity token = %q", got)
	}

	h.fake.RefreshToken = "r.apple-refresh-2"
	h.login(model.OAuthProviderApple, "web")
	if got := storedToken(t, h, sealer, uid); got != "r.apple-refresh-2" {
		t.Fatalf("re-sign-in must store the newest token, got %q", got)
	}

	h.fake.RefreshToken = ""
	h.login(model.OAuthProviderApple, "web")
	if got := storedToken(t, h, sealer, uid); got != "r.apple-refresh-2" {
		t.Fatalf("a response without a token must keep the stored one, got %q", got)
	}
}

func TestAppleAutoLink_StoresTheRefreshToken(t *testing.T) {
	h, sealer := appleHarness(t)
	u := h.users.seed(t, "me@example.test", model.AlgorithmNone)
	h.fake.Email = "me@example.test"
	if r := h.login(model.OAuthProviderApple, "web"); handoffOf(t, r) == "" {
		t.Fatalf("redirect %s", r)
	}
	if got := storedToken(t, h, sealer, u.ID); got != appleRefresh {
		t.Fatalf("auto-linked identity token = %q", got)
	}
}

func TestRefreshToken_NotStoredWithoutTheKeyOrForOtherProviders(t *testing.T) {
	h := newHarness(t, false, true)
	h.providers = append(h.providers, appoauth.Provider{Client: oidc.NewClient(h.fake.Issuer(model.OAuthProviderApple, true), nil), Name: "Apple"})
	h.svc = appoauth.NewService(h.providers, h.users, h.ids, h.states, h.hands, h.db.TX, h.clock, nil, "https://app.example.test", true)
	h.fake.RefreshToken = appleRefresh
	h.fake.Email = "a@example.test"
	h.login(model.OAuthProviderApple, "web")
	if tok, err := h.ids.GetRefreshToken(context.Background(), appleUser(t, h), model.OAuthProviderApple); err != nil || tok.Sealed != "" {
		t.Fatalf("no key: stored %v", err)
	}

	g, _ := appleHarness(t)
	g.fake.Email = "g@example.test"
	g.login(model.OAuthProviderGoogle, "web")
	id, err := g.ids.GetByProviderSubject(context.Background(), model.OAuthProviderGoogle, g.fake.IssuerURL(), g.fake.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if tok, _ := g.ids.GetRefreshToken(context.Background(), id.UserID, model.OAuthProviderGoogle); tok.Sealed != "" {
		t.Fatal("a Google refresh token was stored")
	}
}

func assertRevokedOnce(t *testing.T, h *harness) {
	t.Helper()
	got := h.fake.Revocations()
	if len(got) != 1 {
		t.Fatalf("revocations = %d, want 1", len(got))
	}
	f := got[0]
	if f.Get("token") != appleRefresh || f.Get("token_type_hint") != "refresh_token" || f.Get("client_id") != h.fake.ClientID || f.Get("client_secret") != h.fake.Secret {
		t.Fatalf("revoke form %v", f)
	}
}

// syncBuffer is a slog sink safe to read after the writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

func TestAppleSettingsLink_StoresNoTokenUntilTheNextAppleSignIn(t *testing.T) {
	h, sealer := appleHarness(t)
	u := h.users.seed(t, "me@example.test", model.AlgorithmArgon2id)
	if _, err := h.completeLink(u.ID, h.startLink(u.ID, model.OAuthProviderApple, "web")); err != nil {
		t.Fatal(err)
	}
	if got := storedToken(t, h, sealer, u.ID); got != "" {
		t.Fatalf("a Settings link stored a token: %q", got)
	}
	var parked int
	if err := h.db.Raw.QueryRow(`SELECT COUNT(*) FROM oauth_handoffs`).Scan(&parked); err != nil || parked != 0 {
		t.Fatalf("handoffs left %d %v", parked, err)
	}
	h.login(model.OAuthProviderApple, "web")
	if got := storedToken(t, h, sealer, u.ID); got != appleRefresh {
		t.Fatalf("the next Apple sign-in must store the token, got %q", got)
	}
}

func TestAppleAutoLinkRepoint_OverwritesOrDropsTheTokenAndRevokesNothing(t *testing.T) {
	for _, tc := range []struct{ name, newToken string }{{"new token", "r.apple-new"}, {"no new token", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			h, sealer := appleHarness(t)
			u := h.users.seed(t, "me@example.test", model.AlgorithmNone)
			h.fake.Email = "me@example.test"
			h.fake.Subject = "apple-old"
			h.login(model.OAuthProviderApple, "web")
			if got := storedToken(t, h, sealer, u.ID); got != appleRefresh {
				t.Fatalf("first token = %q", got)
			}
			h.fake.Subject = "apple-new"
			h.fake.RefreshToken = tc.newToken
			if r := h.login(model.OAuthProviderApple, "web"); handoffOf(t, r) == "" {
				t.Fatalf("redirect %s", r)
			}
			if got := storedToken(t, h, sealer, u.ID); got != tc.newToken {
				t.Fatalf("stored token after the repoint = %q, want %q", got, tc.newToken)
			}
			if n := len(h.fake.Revocations()); n != 0 {
				t.Fatalf("a repoint revoked %d tokens", n)
			}
		})
	}
}

// appleSignedUpUser provisions an account through an Apple sign-in, so its
// identity holds the refresh token.
func appleSignedUpUser(t *testing.T, h *harness) vo.Id {
	t.Helper()
	h.fake.Email = "apple@example.test"
	if r := h.login(model.OAuthProviderApple, "web"); handoffOf(t, r) == "" {
		t.Fatalf("redirect %s", r)
	}
	return appleUser(t, h)
}

func TestUnlinkAndReclaim_RevokeNothing(t *testing.T) {
	h, _ := appleHarness(t)
	u := h.users.seed(t, "me@example.test", model.AlgorithmArgon2id)
	h.fake.Email = "squatter@example.test"
	if _, err := saveAppleIdentityWithToken(t, h, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.UnlinkIdentity(context.Background(), u.ID, model.UnlinkIdentityRequest{Provider: model.OAuthProviderApple}); err != nil {
		t.Fatal(err)
	}
	if _, err := saveAppleIdentityWithToken(t, h, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.db.TX.WithTx(context.Background(), func(ctx context.Context) error {
		n, _, err := h.svc.ReclaimAccount(ctx, u.ID, "me@example.test")
		if err == nil && n != 1 {
			t.Errorf("reclaim removed %d identities, want 1", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(h.fake.Revocations()); n != 0 {
		t.Fatalf("unlink or reclaim revoked %d tokens", n)
	}
}

// saveAppleIdentityWithToken signs the user's Apple account in again after a
// Settings link, which stores its token.
func saveAppleIdentityWithToken(t *testing.T, h *harness, userID vo.Id) (string, error) {
	t.Helper()
	if _, err := h.completeLink(userID, h.startLink(userID, model.OAuthProviderApple, "web")); err != nil {
		return "", err
	}
	return h.login(model.OAuthProviderApple, "web"), nil
}

// wipeUser runs the wipe's revocation step and its user delete in one
// transaction, failing it after the delete when fail is set.
func wipeUser(h *harness, userID vo.Id, fail error) error {
	return wipeUserIn(context.Background(), h, userID, fail)
}

func wipeUserIn(ctx context.Context, h *harness, userID vo.Id, fail error) error {
	return h.db.TX.WithTx(ctx, func(ctx context.Context) error {
		if err := h.svc.RevokeAppleTokenOnCommit(ctx, userID); err != nil {
			return err
		}
		if _, err := h.db.TX.Querier(ctx).ExecContext(ctx, h.db.Rebind(`DELETE FROM users WHERE id = ?`), userID.String()); err != nil {
			return err
		}
		if n := len(h.fake.Revocations()); n != 0 {
			h.t.Errorf("revoked %d tokens inside the wipe's transaction", n)
		}
		return fail
	})
}

func TestWipe_RevokesTheAppleTokenAfterCommit(t *testing.T) {
	h, _ := appleHarness(t)
	uid := appleSignedUpUser(t, h)
	if err := wipeUser(h, uid, nil); err != nil {
		t.Fatal(err)
	}
	assertRevokedOnce(t, h)
}

func TestWipe_RolledBackRevokesNothing(t *testing.T) {
	h, _ := appleHarness(t)
	uid := appleSignedUpUser(t, h)
	boom := errors.New("a later wipe step fails")
	if err := wipeUser(h, uid, boom); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if n := len(h.fake.Revocations()); n != 0 {
		t.Fatalf("a rolled-back wipe revoked %d tokens", n)
	}
	if _, err := h.ids.GetByUserProvider(context.Background(), uid, model.OAuthProviderApple); err != nil {
		t.Fatal("the identity must still be there")
	}
}

// A wipe nested in a caller's transaction runs in a savepoint; the commit hook
// survives the savepoint's rollback, so it must find the row still there and
// send nothing.
func TestWipe_RolledBackSavepointRevokesNothing(t *testing.T) {
	h, _ := appleHarness(t)
	uid := appleSignedUpUser(t, h)
	logs := captureLogs(t)
	boom := errors.New("a later wipe step fails")
	err := h.db.TX.WithTx(context.Background(), func(ctx context.Context) error {
		if err := wipeUserIn(ctx, h, uid, boom); !errors.Is(err, boom) {
			t.Errorf("nested wipe err = %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(h.fake.Revocations()); n != 0 {
		t.Fatalf("a rolled-back savepoint revoked %d tokens", n)
	}
	if _, err := h.ids.GetByUserProvider(context.Background(), uid, model.OAuthProviderApple); err != nil {
		t.Fatal("the identity must still be there")
	}
	if !strings.Contains(logs.String(), "oauth apple revoke skipped") {
		t.Fatalf("no skip warning in %q", logs.String())
	}
}

func TestWipe_WithoutAStoredTokenRevokesNothing(t *testing.T) {
	h, _ := appleHarness(t)
	h.fake.RefreshToken = ""
	uid := appleSignedUpUser(t, h)
	plain := h.users.seed(t, "plain@example.test", model.AlgorithmArgon2id)
	for _, id := range []vo.Id{uid, plain.ID} {
		if err := wipeUser(h, id, nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(h.fake.Revocations()); n != 0 {
		t.Fatalf("revocations = %d", n)
	}
}

func TestWipe_AppleDownLogsOneWarningAndTheWipeStillCommits(t *testing.T) {
	logs := captureLogs(t)
	h, _ := appleHarness(t)
	h.fake.RevokeStatus = http.StatusServiceUnavailable
	uid := appleSignedUpUser(t, h)
	identity, _ := h.ids.GetByUserProvider(context.Background(), uid, model.OAuthProviderApple)
	if err := wipeUser(h, uid, nil); err != nil {
		t.Fatalf("a refused revocation must not fail the wipe: %v", err)
	}
	var left int
	if err := h.db.Raw.QueryRow(h.db.Rebind(`SELECT COUNT(*) FROM users WHERE id = ?`), uid.String()).Scan(&left); err != nil || left != 0 {
		t.Fatalf("the wipe did not commit: %d %v", left, err)
	}
	out := logs.String()
	if strings.Count(out, "oauth apple revoke failed") != 1 || !strings.Contains(out, identity.ID.String()) || !strings.Contains(out, `"err_type":"status_503"`) {
		t.Fatalf("logs:\n%s", out)
	}
	if strings.Contains(out, appleRefresh) {
		t.Fatal("a log line carries the token")
	}
}

func TestWipe_UndecryptableTokenLogsAndSendsNothing(t *testing.T) {
	logs := captureLogs(t)
	h, _ := appleHarness(t)
	uid := appleSignedUpUser(t, h)
	other, _ := oidc.NewTokenSealer(bytes.Repeat([]byte{3}, 32))
	h.svc.EnableAppleRevocation(other, oidc.NewRevoker(h.fake.IssuerURL(), h.fake.ClientID, oidc.StaticSecret(h.fake.Secret), nil), h.db.TX)
	if err := wipeUser(h, uid, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(h.fake.Revocations()); n != 0 {
		t.Fatalf("revocations = %d", n)
	}
	if !strings.Contains(logs.String(), `"err_type":"undecryptable"`) {
		t.Fatalf("logs:\n%s", logs.String())
	}
}

func TestAppleRefreshToken_NeverInAResponseOrALogLine(t *testing.T) {
	logs := captureLogs(t)
	h, _ := appleHarness(t)
	h.fake.Email = "new@example.test"
	r := h.login(model.OAuthProviderApple, "web")
	login, err := h.svc.ExchangeHandoff(context.Background(), h.exchangeReq(t, r), "UA/1")
	if err != nil {
		t.Fatal(err)
	}
	uid := appleUser(t, h)
	list, err := h.svc.ListIdentities(context.Background(), uid)
	if err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal([]any{r, login, list})
	if strings.Contains(string(wire), appleRefresh) {
		t.Fatalf("a response carries the token: %s", wire)
	}
	if strings.Contains(logs.String(), appleRefresh) {
		t.Fatal("a log line carries the token")
	}
}
