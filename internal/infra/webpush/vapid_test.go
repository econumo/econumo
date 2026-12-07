package webpush

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
)

func testKey(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	priv, _, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	k, err := config.ParseWebPushKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return k, priv
}

func parseAuth(t *testing.T, h string) (jwt, k string) {
	t.Helper()
	rest, ok := strings.CutPrefix(h, "vapid t=")
	if !ok {
		t.Fatalf("header %q", h)
	}
	jwt, k, ok = strings.Cut(rest, ", k=")
	if !ok {
		t.Fatalf("header %q", h)
	}
	return jwt, k
}

func TestSigner_JWT(t *testing.T) {
	key, _ := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	s := NewSigner(key, "mailto:ops@example.test", clock)

	h, err := s.Authorization("https://push.example.net")
	if err != nil {
		t.Fatal(err)
	}
	jwt, k := parseAuth(t, h)
	if k != PublicKeyB64(key) {
		t.Fatal("k mismatch")
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt %q", jwt)
	}
	hdr, _ := base64.RawURLEncoding.DecodeString(parts[0])
	if string(hdr) != `{"typ":"JWT","alg":"ES256"}` {
		t.Fatalf("header %s", hdr)
	}
	var claims struct {
		Aud string `json:"aud"`
		Sub string `json:"sub"`
		Exp int64  `json:"exp"`
	}
	cb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if err := json.Unmarshal(cb, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Aud != "https://push.example.net" || claims.Sub != "mailto:ops@example.test" || claims.Exp != now.Add(12*time.Hour).Unix() {
		t.Fatalf("claims %+v", claims)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if len(sig) != 64 {
		t.Fatalf("sig len %d", len(sig))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	der, _ := asn1.Marshal(struct{ R, S *big.Int }{new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])})
	if !ecdsa.VerifyASN1(&key.PublicKey, digest[:], der) {
		t.Fatal("signature does not verify")
	}

	now = now.Add(10*time.Hour + 59*time.Minute)
	h2, _ := s.Authorization("https://push.example.net")
	if h2 != h {
		t.Fatal("token not reused at +10h59m")
	}
	now = now.Add(2 * time.Minute)
	h3, _ := s.Authorization("https://push.example.net")
	if h3 == h {
		t.Fatal("token not renewed at +11h01m")
	}
	h4, _ := s.Authorization("https://other.example.net")
	if h4 == h3 {
		t.Fatal("audiences share a token")
	}
}

func TestGenerateKey_ParsesAndMatches(t *testing.T) {
	priv, pub, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	k, err := config.ParseWebPushKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	if PublicKeyB64(k) != pub {
		t.Fatal("public key mismatch")
	}
	if b, _ := base64.RawURLEncoding.DecodeString(pub); len(b) != 65 || b[0] != 4 {
		t.Fatal("public key not uncompressed")
	}
}

func TestSenderInstance(t *testing.T) {
	a, _ := testKey(t)
	b, _ := testKey(t)
	if SenderInstance(a) != SenderInstance(a) || SenderInstance(a) == SenderInstance(b) {
		t.Fatal("not stable per key")
	}
	if id := SenderInstance(a); !strings.HasPrefix(id, "v1:") || len(id) != 19 {
		t.Fatalf("id %q", id)
	}
}

func TestSigner_DropsTokensPastRenewal(t *testing.T) {
	key, _ := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	s := NewSigner(key, "mailto:ops@example.test", func() time.Time { return now })
	for _, aud := range []string{"https://a.example.net", "https://b.example.net"} {
		if _, err := s.Authorization(aud); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(10 * time.Hour)
	if _, err := s.Authorization("https://c.example.net"); err != nil {
		t.Fatal(err)
	}
	if len(s.cache) != 3 {
		t.Fatalf("cache = %d entries, want 3 while every token is still reusable", len(s.cache))
	}

	now = now.Add(time.Hour)
	if _, err := s.Authorization("https://d.example.net"); err != nil {
		t.Fatal(err)
	}
	_, a := s.cache["https://a.example.net"]
	_, b := s.cache["https://b.example.net"]
	_, c := s.cache["https://c.example.net"]
	if a || b || !c || len(s.cache) != 2 {
		t.Fatalf("cache keys after renewal time: a=%v b=%v c=%v, %d entries", a, b, c, len(s.cache))
	}
}
