package webpush

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"sync"
	"time"
)

const (
	vapidLifetime = 12 * time.Hour
	// A cached token is replaced once less than this remains, so a request
	// never carries a token about to expire at the push service.
	vapidRenewBefore = time.Hour
)

const vapidHeader = `{"typ":"JWT","alg":"ES256"}`

// Signer issues VAPID Authorization headers, reusing a token per audience.
type Signer struct {
	key     *ecdsa.PrivateKey
	subject string
	now     func() time.Time
	pub     string

	mu    sync.Mutex
	cache map[string]cachedToken
}

type cachedToken struct {
	header string
	exp    time.Time
}

func NewSigner(k *ecdsa.PrivateKey, subject string, now func() time.Time) *Signer {
	return &Signer{key: k, subject: subject, now: now, pub: PublicKeyB64(k), cache: map[string]cachedToken{}}
}

// Authorization returns `vapid t=<jwt>, k=<public key>` for a push service origin.
func (s *Signer) Authorization(audience string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if c, ok := s.cache[audience]; ok && now.Before(c.exp.Add(-vapidRenewBefore)) {
		return c.header, nil
	}
	exp := now.Add(vapidLifetime)
	claims, err := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}{audience, exp.Unix(), s.subject})
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString([]byte(vapidHeader)) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	der, err := ecdsa.SignASN1(rand.Reader, s.key, digest[:])
	if err != nil {
		return "", err
	}
	var sig struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &sig); err != nil {
		return "", err
	}
	raw := make([]byte, 64)
	sig.R.FillBytes(raw[:32])
	sig.S.FillBytes(raw[32:])
	header := "vapid t=" + signingInput + "." + base64.RawURLEncoding.EncodeToString(raw) + ", k=" + s.pub
	// Endpoints come and go with browsers, so a token that would never be
	// reused is dropped instead of kept for an audience that may not return.
	for a, c := range s.cache {
		if !now.Before(c.exp.Add(-vapidRenewBefore)) {
			delete(s.cache, a)
		}
	}
	s.cache[audience] = cachedToken{header: header, exp: exp}
	return header, nil
}
