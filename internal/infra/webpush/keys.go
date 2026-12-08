package webpush

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// PublicKeyB64 is the VAPID public key as the browser's applicationServerKey:
// the uncompressed point, base64url without padding.
func PublicKeyB64(k *ecdsa.PrivateKey) string {
	return base64.RawURLEncoding.EncodeToString(publicPoint(k))
}

// SenderInstance identifies the VAPID key a subscription was created under.
func SenderInstance(k *ecdsa.PrivateKey) string {
	sum := sha256.Sum256(publicPoint(k))
	return "v1:" + base64.RawURLEncoding.EncodeToString(sum[:])[:16]
}

// GenerateKey returns a new VAPID key pair: the 32-byte private scalar (the
// ECONUMO_NOTIFY_WEBPUSH_KEY value) and the 65-byte public point.
func GenerateKey() (privB64, pubB64 string, err error) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.RawURLEncoding.EncodeToString(k.Bytes()),
		base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

func publicPoint(k *ecdsa.PrivateKey) []byte {
	ek, err := k.PublicKey.ECDH()
	if err != nil {
		panic("webpush: VAPID key is not a P-256 key: " + err.Error())
	}
	return ek.Bytes()
}
