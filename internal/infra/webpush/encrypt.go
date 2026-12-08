// Package webpush implements Web Push message encryption (RFC 8291, aes128gcm
// of RFC 8188) and VAPID signing (RFC 8292) on the standard library.
package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
)

const (
	recordSize = 4096
	// One record carries the plaintext, the 0x02 delimiter and the 16-byte GCM tag.
	maxPlaintext = recordSize - 1 - 16
)

type derivedKeys struct {
	prkKey, ikm, prk, cek, nonce []byte
}

func deriveKeys(ecdhSecret, auth, salt, uaPublic, asPublic []byte) (derivedKeys, error) {
	var k derivedKeys
	var err error
	if k.prkKey, err = hkdf.Extract(sha256.New, ecdhSecret, auth); err != nil {
		return k, err
	}
	info := make([]byte, 0, 14+len(uaPublic)+len(asPublic))
	info = append(info, "WebPush: info\x00"...)
	info = append(info, uaPublic...)
	info = append(info, asPublic...)
	if k.ikm, err = hkdf.Expand(sha256.New, k.prkKey, string(info), 32); err != nil {
		return k, err
	}
	if k.prk, err = hkdf.Extract(sha256.New, k.ikm, salt); err != nil {
		return k, err
	}
	if k.cek, err = hkdf.Expand(sha256.New, k.prk, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return k, err
	}
	k.nonce, err = hkdf.Expand(sha256.New, k.prk, "Content-Encoding: nonce\x00", 12)
	return k, err
}

// Encrypt produces the request body for one push message: a single aes128gcm
// record under a fresh sender key and salt.
func Encrypt(plaintext []byte, uaPublic *ecdh.PublicKey, authSecret []byte) ([]byte, error) {
	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return encryptWith(plaintext, uaPublic, authSecret, asPriv, salt)
}

func encryptWith(plaintext []byte, uaPublic *ecdh.PublicKey, auth []byte, asPriv *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(plaintext) > maxPlaintext {
		return nil, errors.New("webpush: payload exceeds one record")
	}
	secret, err := asPriv.ECDH(uaPublic)
	if err != nil {
		return nil, err
	}
	asPublic := asPriv.PublicKey().Bytes()
	k, err := deriveKeys(secret, auth, salt, uaPublic.Bytes(), asPublic)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(k.cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	record := append(append(make([]byte, 0, len(plaintext)+1), plaintext...), 0x02)

	out := make([]byte, 0, 21+len(asPublic)+len(record)+gcm.Overhead())
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	return gcm.Seal(out, k.nonce, record, nil), nil
}

// ParseSubscriptionKeys decodes a browser subscription's p256dh point and auth
// secret (base64url, padding tolerated).
func ParseSubscriptionKeys(p256dhB64, authB64 string) (*ecdh.PublicKey, []byte, error) {
	raw, err := decodeB64(p256dhB64)
	if err != nil {
		return nil, nil, errors.New("webpush: malformed p256dh")
	}
	pub, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, nil, errors.New("webpush: invalid p256dh point")
	}
	auth, err := decodeB64(authB64)
	if err != nil || len(auth) != 16 {
		return nil, nil, errors.New("webpush: auth secret must be 16 bytes")
	}
	return pub, auth, nil
}

func decodeB64(s string) ([]byte, error) {
	for len(s) > 0 && s[len(s)-1] == '=' {
		s = s[:len(s)-1]
	}
	return base64.RawURLEncoding.DecodeString(s)
}
