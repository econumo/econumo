package oidc

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
)

const sealedPrefix = "v1:"

var errSealed = errors.New("oidc: sealed token does not open")

// TokenSealer encrypts a provider token at rest with AES-256-GCM. The caller
// binds each ciphertext to the row holding it (the additional data), so a value
// copied onto another row does not open.
type TokenSealer struct {
	aead cipher.AEAD
}

func NewTokenSealer(key []byte) (*TokenSealer, error) {
	if len(key) != 32 {
		return nil, errors.New("oidc: token key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &TokenSealer{aead: aead}, nil
}

// Seal returns "v1:" + base64(nonce || ciphertext).
func (s *TokenSealer) Seal(token, additionalData string) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := s.aead.Seal(nonce, nonce, []byte(token), []byte(additionalData))
	return sealedPrefix + base64.StdEncoding.EncodeToString(out), nil
}

// Open reverses Seal. Every failure is the same opaque error: it never says
// which check failed, and never carries the input.
func (s *TokenSealer) Open(sealed, additionalData string) (string, error) {
	rest, ok := strings.CutPrefix(sealed, sealedPrefix)
	if !ok {
		return "", errSealed
	}
	raw, err := base64.StdEncoding.DecodeString(rest)
	if err != nil || len(raw) < s.aead.NonceSize()+s.aead.Overhead() {
		return "", errSealed
	}
	n := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], []byte(additionalData))
	if err != nil {
		return "", errSealed
	}
	return string(plain), nil
}
