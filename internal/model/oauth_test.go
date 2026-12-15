package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func TestNewPasswordlessUser(t *testing.T) {
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	u := NewPasswordlessUser(vo.NewId(), "a@example.test", "Alice", "face:sky", now)
	if u.Algorithm != AlgorithmNone || u.Password != "" || u.Salt != "" || !u.EmailVerified || !u.IsActive {
		t.Fatalf("unexpected passwordless user: %+v", u)
	}
	if u.HasPassword() {
		t.Fatal("passwordless user must report no password")
	}
	u.UpdatePassword("hash", AlgorithmArgon2id, now)
	if !u.HasPassword() {
		t.Fatal("after UpdatePassword the user has a password")
	}
}

func TestOAuthStateAndHandoffExpiry(t *testing.T) {
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	s := OAuthState{ExpiresAt: now.Add(OAuthStateTTL)}
	if s.IsExpired(now) || !s.IsExpired(now.Add(OAuthStateTTL)) {
		t.Fatal("state expiry is exclusive of ExpiresAt")
	}
	h := OAuthHandoff{ExpiresAt: now.Add(OAuthHandoffTTL)}
	if h.IsExpired(now) || !h.IsExpired(now.Add(OAuthHandoffTTL)) {
		t.Fatal("handoff expiry is exclusive of ExpiresAt")
	}
}

func TestStartOAuthRequestValidate(t *testing.T) {
	cases := []struct {
		wire string
		want string // field key of the first error, "" when valid
	}{
		{`{"provider":"google","client":"web"}`, ""},
		{`{"provider":"oidc","client":"web"}`, ""},
		{`{"provider":"oidc","client":"app"}`, "client"},
		{`{"provider":"github","client":"web"}`, "provider"},
		{`{"provider":"","client":"web"}`, "provider"},
		{`{"provider":"google","client":"desktop"}`, "returnPort"},
		{`{"provider":"google","client":"desktop","returnPort":50123,"returnNonce":"abcdefghijklmnop"}`, ""},
		{`{"provider":"google","client":"desktop","returnPort":1024,"returnNonce":"` + strings.Repeat("a", 128) + `"}`, ""},
		{`{"provider":"google","client":"desktop","returnPort":65535,"returnNonce":"abc_def-ghijklmnop"}`, ""},
		{`{"provider":"google","client":"desktop","returnPort":0,"returnNonce":"abcdefghijklmnop"}`, "returnPort"},
		{`{"provider":"google","client":"desktop","returnPort":1023,"returnNonce":"abcdefghijklmnop"}`, "returnPort"},
		{`{"provider":"google","client":"desktop","returnPort":65536,"returnNonce":"abcdefghijklmnop"}`, "returnPort"},
		{`{"provider":"google","client":"desktop","returnPort":"50123","returnNonce":"abcdefghijklmnop"}`, "returnPort"},
		{`{"provider":"google","client":"desktop","returnPort":50123.5,"returnNonce":"abcdefghijklmnop"}`, "returnPort"},
		{`{"provider":"google","client":"desktop","returnPort":null,"returnNonce":"abcdefghijklmnop"}`, "returnPort"},
		{`{"provider":"google","client":"desktop","returnPort":50123,"returnNonce":""}`, "returnNonce"},
		{`{"provider":"google","client":"desktop","returnPort":50123,"returnNonce":"short"}`, "returnNonce"},
		{`{"provider":"google","client":"desktop","returnPort":50123,"returnNonce":"abcdefgh ijklmnop"}`, "returnNonce"},
		{`{"provider":"google","client":"desktop","returnPort":50123,"returnNonce":"abcdefghijklmno "}`, "returnNonce"},
		{`{"provider":"google","client":"desktop","returnPort":50123,"returnNonce":"` + strings.Repeat("a", 129) + `"}`, "returnNonce"},
		{`{"provider":"google","client":"desktop","returnPort":50123,"returnNonce":12345678901234567}`, "returnNonce"},
		{`{"provider":"google","client":"desktop","returnPort":50123}`, "returnNonce"},
		// Web clients ignore both fields whatever their type, as unknown fields always were.
		{`{"provider":"google","client":"web","returnPort":50123,"returnNonce":"abcdefghijklmnop"}`, ""},
		{`{"provider":"google","client":"web","returnPort":"x","returnNonce":7}`, ""},
		{`{"provider":"google","client":"web","returnPort":{"a":1},"returnNonce":[1]}`, ""},
	}
	for _, c := range cases {
		var req StartOAuthRequest
		if err := json.Unmarshal([]byte(c.wire), &req); err != nil {
			t.Fatalf("%s: decode: %v", c.wire, err)
		}
		err := req.Validate()
		if c.want == "" {
			if err != nil {
				t.Fatalf("%s: unexpected %v", c.wire, err)
			}
			continue
		}
		v, ok := errs.AsValidation(err)
		if !ok || len(v.Fields) == 0 || v.Fields[0].Key != c.want {
			t.Fatalf("%s: want field %q error, got %v", c.wire, c.want, err)
		}
	}
	if err := (ExchangeHandoffRequest{}).Validate(); err == nil {
		t.Fatal("blank code must fail")
	}
	if err := (UnlinkIdentityRequest{Provider: "apple"}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestStartOAuthRequestReturnAccessors(t *testing.T) {
	var desktop StartOAuthRequest
	_ = json.Unmarshal([]byte(`{"provider":"google","client":"desktop","returnPort":50123,"returnNonce":"abcdefghijklmnop"}`), &desktop)
	if desktop.Port() != 50123 || desktop.Nonce() != "abcdefghijklmnop" {
		t.Fatalf("desktop: port %d nonce %q", desktop.Port(), desktop.Nonce())
	}
	var web StartOAuthRequest
	_ = json.Unmarshal([]byte(`{"provider":"google","client":"web","returnPort":50123,"returnNonce":"abcdefghijklmnop"}`), &web)
	if web.Port() != 0 || web.Nonce() != "" {
		t.Fatalf("web extras must be ignored: port %d nonce %q", web.Port(), web.Nonce())
	}
	var bad StartOAuthRequest
	_ = json.Unmarshal([]byte(`{"provider":"google","client":"desktop","returnPort":"x","returnNonce":5}`), &bad)
	if bad.Port() != 0 || bad.Nonce() != "" {
		t.Fatalf("wrong-typed desktop values read as unset: port %d nonce %q", bad.Port(), bad.Nonce())
	}
}
