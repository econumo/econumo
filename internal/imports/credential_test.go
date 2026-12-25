package imports_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestClaimSetupToken(t *testing.T) {
	h, p := bankHarness(t)
	res, err := h.svc.ClaimSetupToken(context.Background(), vo.MustParseId(userA), model.ClaimSetupTokenRequest{SetupToken: "abc"})
	if err != nil || res.AccessUrl != "https://u:p@bridge.example/simplefin" || p.claimed != "abc" {
		t.Fatalf("res = %+v err %v", res, err)
	}
	_, err = h.svc.ClaimSetupToken(context.Background(), vo.MustParseId(userA), model.ClaimSetupTokenRequest{SetupToken: "used"})
	var denied *errs.AccessDeniedError
	if !errorsAs(err, &denied) || denied.Code != errs.CodeImportSetupTokenRejected {
		t.Fatalf("err = %v", err)
	}
}

func TestClaimSetupToken_NoClaimer(t *testing.T) {
	h := setup(t) // no provider registered
	_, err := h.svc.ClaimSetupToken(context.Background(), vo.MustParseId(userA), model.ClaimSetupTokenRequest{SetupToken: "abc"})
	if verr, ok := errs.AsValidation(err); !ok || verr.MsgCode != errs.CodeImportProviderUnsupported {
		t.Fatalf("err = %v", err)
	}
}

func TestClaimSetupToken_DefaultsToSimpleFIN(t *testing.T) {
	h, p := bankHarness(t)
	if _, err := h.svc.ClaimSetupToken(context.Background(), vo.MustParseId(userA), model.ClaimSetupTokenRequest{SetupToken: "abc"}); err != nil || p.claimed != "abc" {
		t.Fatalf("err %v, simplefin claimer saw %q", err, p.claimed)
	}
}

func TestClaimSetupToken_UsesTheNamedBridge(t *testing.T) {
	h, simple := bankHarness(t)
	bridge := &fakeProvider{}
	h.svc.EnableProvider("bridge:monobank", "Monobank", nil)
	h.svc.RegisterProvider("bridge:monobank", bridge)
	_, err := h.svc.ClaimSetupToken(context.Background(), vo.MustParseId(userA), model.ClaimSetupTokenRequest{SetupToken: "  tok-1  ", Provider: "bridge:monobank"})
	if err != nil || bridge.claimed != "tok-1" || simple.claimed != "" {
		t.Fatalf("err %v, bridge saw %q, simplefin saw %q", err, bridge.claimed, simple.claimed)
	}
}

func TestProviderErrors_CarryTheDisplayName(t *testing.T) {
	h, simple := bankHarness(t)
	const bridgeSource = "0192d6d4-0000-7000-8000-0000000000b2"
	h.f.ImportSource(fixture.ImportSource{ID: bridgeSource, UserID: userA, Provider: "bridge:monobank", Name: "Monobank", CredentialCiphertext: "v1:iv:ct"})
	bridge := &fakeProvider{}
	h.svc.EnableProvider("bridge:monobank", "Monobank", nil)
	h.svc.RegisterProvider("bridge:monobank", bridge)
	ctx := context.Background()
	for _, tc := range []struct {
		provider, source, want, rejected string
		p                                *fakeProvider
	}{
		{"bridge:monobank", bridgeSource, "Monobank", errs.CodeImportBridgeTokenRejected, bridge},
		{model.ImportProviderSimpleFIN, bankSource, "SimpleFIN", errs.CodeImportSetupTokenRejected, simple},
	} {
		_, err := h.svc.ClaimSetupToken(ctx, vo.MustParseId(userA), model.ClaimSetupTokenRequest{SetupToken: "used", Provider: tc.provider})
		var denied *errs.AccessDeniedError
		if !errorsAs(err, &denied) || denied.Code != tc.rejected || denied.Params["name"] != tc.want {
			t.Errorf("%s claim: %#v", tc.provider, err)
		}

		tc.p.err = imports.ErrCredentialInvalid
		_, err = h.svc.ListExternalAccounts(ctx, vo.MustParseId(userA), model.ListExternalAccountsRequest{SourceId: tc.source, AccessUrl: "https://u:p@bridge.example/x"})
		if verr, ok := errs.AsValidation(err); !ok || verr.MsgCode != errs.CodeImportAccessUrlInvalid || verr.MsgParams["name"] != tc.want {
			t.Errorf("%s list: %#v", tc.provider, err)
		}

		tc.p.err = imports.ErrProviderUnavailable
		_, err = h.svc.Sync(ctx, vo.MustParseId(userA), syncReq(func(r *model.SyncImportSourceRequest) { r.SourceId = tc.source }))
		if verr, ok := errs.AsValidation(err); !ok || verr.MsgCode != errs.CodeImportProviderUnavailable || verr.MsgParams["name"] != tc.want {
			t.Errorf("%s sync: %#v", tc.provider, err)
		}
		tc.p.err = nil
	}
}

func TestCredentialKey_RoundTrip(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	if got, err := h.svc.GetCredentialKey(ctx, vo.MustParseId(userA)); err != nil || *got != (model.GetImportCredentialKeyResult{}) {
		t.Fatalf("before set = %+v err %v, want the empty result", got, err)
	}
	res, err := h.svc.SetCredentialKey(ctx, vo.MustParseId(userA), model.SetImportCredentialKeyRequest{WrappedDataKey: "v1:iv:ct", Kdf: `{"alg":"PBKDF2-SHA256","salt":"c2FsdA==","iterations":600000}`})
	if err != nil || res.WrappedDataKey != "v1:iv:ct" || res.UpdatedAt == "" {
		t.Fatalf("set = %+v err %v", res, err)
	}
	res, err = h.svc.SetCredentialKey(ctx, vo.MustParseId(userA), model.SetImportCredentialKeyRequest{WrappedDataKey: "v1:iv2:ct2", Kdf: res.Kdf})
	if err != nil || res.WrappedDataKey != "v1:iv2:ct2" {
		t.Fatalf("overwrite = %+v err %v", res, err)
	}
	got, err := h.svc.GetCredentialKey(ctx, vo.MustParseId(userA))
	if err != nil || got.WrappedDataKey != "v1:iv2:ct2" {
		t.Fatalf("get = %+v err %v", got, err)
	}
	if got, err := h.svc.GetCredentialKey(ctx, vo.MustParseId(userB)); err != nil || got.WrappedDataKey != "" {
		t.Fatalf("other user = %+v err %v, keys are per user", got, err)
	}
}

func TestListExternalAccounts_MergesMappingState(t *testing.T) {
	h, p := bankHarness(t)
	p.accounts = append(p.accounts, model.ExternalAccount{ID: "ACT-2", Name: "Savings", Currency: "USD", Balance: "5"})
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-2", AccountID: acct1})
	res, err := h.svc.ListExternalAccounts(context.Background(), vo.MustParseId(userA), model.ListExternalAccountsRequest{SourceId: bankSource, AccessUrl: "https://u:p@bridge.example/simplefin"})
	if err != nil || len(res.Items) != 2 {
		t.Fatalf("res = %+v err %v", res, err)
	}
	if res.Items[0].ExternalAccountId != "ACT-1" || res.Items[0].State != model.ImportCardStateUnmapped || res.Items[0].Balance != "10" {
		t.Fatalf("item0 = %+v", res.Items[0])
	}
	if res.Items[1].State != model.ImportCardStateMapped || res.Items[1].AccountId != acct1 {
		t.Fatalf("item1 = %+v", res.Items[1])
	}
	if len(p.seen) != 1 || p.seen[0].AccessURL != "https://u:p@bridge.example/simplefin" {
		t.Fatalf("provider saw %+v", p.seen)
	}
	_, err = h.svc.ListExternalAccounts(context.Background(), vo.MustParseId(userA), model.ListExternalAccountsRequest{SourceId: source, AccessUrl: "x"})
	if verr, ok := errs.AsValidation(err); !ok || verr.MsgCode != errs.CodeImportProviderUnsupported {
		t.Fatalf("push provider: %v", err)
	}
}

func TestCreateSource_SimpleFINStoresAndReconnectOverwritesCiphertext(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	res, err := h.svc.CreateSource(ctx, vo.MustParseId(userA), model.CreateImportSourceRequest{Provider: model.ImportProviderSimpleFIN, Name: "Bank", CredentialCiphertext: "v1:a:b"})
	if err != nil || res.Item.CredentialCiphertext != "v1:a:b" || res.Item.LastSyncedAt != "" {
		t.Fatalf("res = %+v err %v", res, err)
	}
	again, err := h.svc.CreateSource(ctx, vo.MustParseId(userA), model.CreateImportSourceRequest{Provider: model.ImportProviderSimpleFIN, Name: "Bank 2", CredentialCiphertext: "v1:c:d"})
	if err != nil || again.Item.Id != res.Item.Id || again.Item.CredentialCiphertext != "v1:c:d" || again.Item.Name != "Bank 2" {
		t.Fatalf("reconnect = %+v err %v", again, err)
	}
	// Apple Wallet keeps its ciphertext empty and its result carries ""
	wallet, err := h.svc.CreateSource(ctx, vo.MustParseId(userA), model.CreateImportSourceRequest{Provider: model.ImportProviderAppleWallet, Name: "iPhone"})
	if err != nil || wallet.Item.CredentialCiphertext != "" {
		t.Fatalf("wallet = %+v err %v", wallet, err)
	}
}

func errorsAs(err error, target any) bool { return err != nil && errors.As(err, target) }

func pairOf(first byte) (public, private string) {
	raw := make([]byte, 32)
	raw[0] = first
	return base64.RawURLEncoding.EncodeToString(raw), "v1:iv:private" + string('0'+first)
}

func TestCredentialKey_ReplacesOnlyTheKeyTheBrowserKnows(t *testing.T) {
	h, _ := ebridgeHarness(t, "x")
	ctx, user := context.Background(), vo.MustParseId(userA)
	if err := h.repo.DeleteCredentialKey(ctx, user); err != nil {
		t.Fatal(err)
	}
	other := h.f.ImportSource(fixture.ImportSource{UserID: userB, Provider: cityBank, LoginID: "x"})
	stored := func(id string) bool { return must(h.repo.GetBridgeConnection(ctx, vo.MustParseId(id))) != nil }
	set := func(wrapped string, pair byte, replaces ...int64) (*model.GetImportCredentialKeyResult, error) {
		req := model.SetImportCredentialKeyRequest{WrappedDataKey: wrapped, Kdf: "{}"}
		if pair > 0 {
			req.PublicKey, req.PrivateKeyCiphertext = pairOf(pair)
		}
		if len(replaces) > 0 {
			req.Replaces = &replaces[0]
		}
		return h.svc.SetCredentialKey(ctx, user, req)
	}
	refused := func(name string, err error, wrapped string) {
		t.Helper()
		if codeOf(err) != errs.CodeImportCredentialKeyChanged {
			t.Fatalf("%s: %v", name, err)
		}
		if got := must(h.svc.GetCredentialKey(ctx, user)); got.WrappedDataKey != wrapped || !stored(ebSource) {
			t.Fatalf("%s wrote something: %+v", name, got)
		}
	}
	if _, err := set("one", 1, 3); codeOf(err) != errs.CodeImportCredentialKeyChanged {
		t.Fatalf("a key that is not there: %v", err)
	}
	if res := must(set("one", 0, 0)); res.Revision != 1 || res.PublicKey != "" {
		t.Fatalf("first = %+v", res)
	}
	for _, id := range []string{ebSource, other} {
		if _, err := h.repo.PutBridgeConnection(ctx, vo.MustParseId(id), id+".0", "v1.sealed", now); err != nil {
			t.Fatal(err)
		}
	}
	_, err := set("two", 0)
	refused("a browser that names no key", err, "one")
	_, err = set("two", 1, 0)
	refused("a second first key", err, "one")
	res := must(set("one", 1, 1))
	if pub, priv := pairOf(1); res.Revision != 2 || res.PublicKey != pub || res.PrivateKeyCiphertext != priv || !stored(ebSource) {
		t.Fatalf("a first pair = %+v", res)
	}
	_, err = set("one", 2, 1)
	refused("two first pairs", err, "one")

	mapped(h)
	res = must(set("two", 2, 2))
	if res.Revision != 3 || stored(ebSource) || !stored(other) {
		t.Fatalf("a new passphrase = %+v", res)
	}
	if src := ebRow(t, h); src.ConnectionNumber != 1 || !src.Connected || src.LoginID != "" {
		t.Fatalf("source after it = %+v", src)
	}
	if links := must(h.repo.ListAccountLinksBySource(ctx, vo.MustParseId(ebSource))); len(links) != 1 {
		t.Fatal("the mapping is gone")
	}
	// Nothing is left to lose, so an older browser may set a key again.
	if res := must(set("three", 0)); res.Revision != 4 || res.PublicKey != "" {
		t.Fatalf("an older browser = %+v", res)
	}
}

func TestSetImportCredentialKeyRequest_Validate(t *testing.T) {
	pub, priv := pairOf(1)
	for name, tc := range map[string]struct {
		pub, priv string
		ok        bool
	}{
		"no pair":       {"", "", true},
		"a pair":        {pub, priv, true},
		"half a pair":   {pub, "", false},
		"other half":    {"", priv, false},
		"short key":     {"AAAA", priv, false},
		"not base64url": {strings.Repeat("+", 43), priv, false},
		"too long":      {pub, strings.Repeat("a", 5000), false},
	} {
		err := model.SetImportCredentialKeyRequest{WrappedDataKey: "k", Kdf: "{}", PublicKey: tc.pub, PrivateKeyCiphertext: tc.priv}.Validate()
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
